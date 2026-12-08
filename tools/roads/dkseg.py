"""Denmark's tolled road segments (annex 1 of the vejafgift law) in
OpenStreetMap.

The toll charges the listed length of each segment a truck enters (Lov om
vejafgift § 4 stk. 2), so the tool needs where each segment runs, to tell
which ones a route enters. Annex 1 gives only each segment's ends and
length (dk_network.py, dk-network.json). Each is found here as the
shortest way through OpenStreetMap's roads from the way nodes nearest its
start (within SNAP_M; each way's nearest, the NEAR nearest of those) to those
nearest its end, in each
direction the ways allow (oneway): a dual road's two carriageways are
then both found. A path whose length is off the listed length by more
than max(OFF_M, OFF × length) is the wrong road; one too short is tried
again without its edges (TRIES times), for another road between the ends. Where no direction
allowed by oneway gives a path, one ignoring it may. A segment found no
other way whose ends are at least STRAIGHT × its length apart is the
straight line between them. The rest aren't placed: the build reports
them and fails if they are more than LOST of the annex's km.

Segments whose ends meet the same way nodes are placed together
(place_group): listed the same way round, each on a road of its own, the
one nearest its listed length; listed both ways round on one road (one per
direction), each counts only when driven from its start to its end
("seg_dir"). A
route is so charged the segment it drives, not its twin.

Where the road authority's line of a segment is known (Vejdirektoratet's
map of the segmentation, linked from the toll operator's EETS Annex A;
dk_official.py fetches it), that line is used, matched to the annex by
its road code, ends and length (official_line), with OpenStreetMap's
ways found for the segment that run beside it (a dual road's two
carriageways); the ways off it and straight lines are left out.

Usage: OSM_EXTRACT=... python3 build.py DK roads.osm.pbf out/dk.json.gz [official.geojson]
(build.py calls build(); roads.osm.pbf: the extract's highway ways).
"""
import gzip, heapq, json, math, os, sys
from collections import defaultdict

SNAP_M, NEAR = 40, 6
OFF_M, OFF = 60, 0.25
STRAIGHT, LOST = 0.9, 0.02
# The official line of a segment: its ends within END_M of the annex's,
# its length within max(LEN_M, LEN × the listed); a way of OpenStreetMap's
# kept beside it within ALONG_M (a dual road's carriageways).
END_M, LEN_M, LEN, ALONG_M = 20, 3, 0.01, 60
TRIES = 2
CELL = 0.002  # degrees, the snapping grid
SIMPLIFY_M = 5
# The roads a truck may drive on (what annex 1 can list).
HIGHWAYS = {"motorway", "trunk", "primary", "secondary", "tertiary", "unclassified", "residential", "living_street",
            "service", "road", "motorway_link", "trunk_link", "primary_link", "secondary_link", "tertiary_link"}


def metres(x1, y1, x2, y2):
    k = math.cos(math.radians((y1 + y2) / 2))
    return math.hypot((x2 - x1) * 111_320 * k, (y2 - y1) * 111_320)


class Graph:
    def __init__(self):
        self.xy = {}                  # node id -> (lon, lat)
        self.out = defaultdict(list)  # node id -> [(node id, metres, oneway-respecting)]
        self.grid = defaultdict(set)  # cell -> node ids
        self.way_of = defaultdict(set)  # node id -> the ways it is on
        self.nways = 0

    def add_way(self, nodes, coords, oneway):
        self.nways += 1
        for n, c in zip(nodes, coords):
            self.way_of[n].add(self.nways)
            if n not in self.xy:
                self.xy[n] = c
                self.grid[(int(c[0] // CELL), int(c[1] // CELL))].add(n)
        for a, b in zip(nodes, nodes[1:]):
            m = metres(*self.xy[a], *self.xy[b])
            self.out[a].append((b, m, oneway != -1))
            self.out[b].append((a, m, oneway != 1))

    def near(self, lon, lat):
        """The nearest node within SNAP_M of each way there, the NEAR
        nearest of those: [(metres, node)]. Each way's own, so that a
        dual road's other carriageway is among them however dense the
        nearer one's nodes."""
        cx, cy = int(lon // CELL), int(lat // CELL)
        c = sorted((metres(lon, lat, *self.xy[n]), n) for dx in (-1, 0, 1) for dy in (-1, 0, 1) for n in self.grid.get((cx + dx, cy + dy), ()))
        out, seen = [], set()
        for d, n in c:
            if d > SNAP_M or len(out) >= NEAR:
                break
            if not self.way_of[n] <= seen:
                out.append((d, n))
                seen |= self.way_of[n]
        return out

    def path(self, srcs, dsts, limit, strict, ban=frozenset()):
        """Shortest path from any of srcs to any of dsts ((metres off, node)),
        counting the ends' distances, within limit, not along the edges
        banned: (metres, [nodes])."""
        goal = {n: d for d, n in dsts}
        best, pred, heap = {}, {}, []
        for d, n in srcs:
            if d < best.get(n, math.inf):
                best[n], pred[n] = d, None
                heapq.heappush(heap, (d, n))
        found = None
        while heap:
            c, n = heapq.heappop(heap)
            if c > best[n] or (found and c >= found[0]):
                continue
            if n in goal and (found is None or c + goal[n] < found[0]):
                found = (c + goal[n], n)
            for m, w, ok in self.out.get(n, ()):
                if (strict and not ok) or (n, m) in ban:
                    continue
                cm = c + w
                if cm <= limit and cm < best.get(m, math.inf):
                    best[m], pred[m] = cm, n
                    heapq.heappush(heap, (cm, m))
        if found is None:
            return None
        nodes, n = [], found[1]
        while n is not None:
            nodes.append(n)
            n = pred[n]
        return found[0], nodes[::-1]


def place(g, seg):
    """The lines a segment runs on ([[lon, lat], ...], one a direction the
    roads allow), and how it was found."""
    sid, typ, zone, m, slat, slon, elat, elon = seg
    a, b = g.near(slon, slat), g.near(elon, elat)
    tol = max(OFF_M, OFF * m)
    lines = []
    if a and b:
        for strict in (True, False):
            for s, t in ((a, b), (b, a)):
                p, ban = g.path(s, t, m + tol, strict), set()
                for _ in range(TRIES):
                    # Too short: another road between the ends (the
                    # shortest one's edges left out) may be the segment's.
                    if not p or p[0] >= m - tol:
                        break
                    ban |= {(x, y) for x, y in zip(p[1], p[1][1:])} | {(y, x) for x, y in zip(p[1], p[1][1:])}
                    p = g.path(s, t, m + tol, strict, frozenset(ban))
                if p and abs(p[0] - m) <= tol and len(p[1]) >= 2:
                    line = [g.xy[n] for n in p[1]]
                    if line[::-1] not in lines and line not in lines:
                        lines.append(line)
            if lines:
                return lines, "osm"
    if metres(slon, slat, elon, elat) >= STRAIGHT * m:
        return [[(slon, slat), (elon, elat)]], "straight"
    return [], "lost"


def place_group(g, group):
    """Segments whose ends meet the same way nodes: two roads between one
    pair of junctions, or one road listed once for each direction (a dual
    road's carriageways, or a street's two ways). Those listed the same way
    round are each placed on a road of its own, the one nearest its listed
    length; listed both ways round on the same road, each counts only when
    driven the way it is listed (from its start to its end), so the
    direction tells them apart. Returns {index: ([line], directional)} for those placed."""
    by_dir = defaultdict(list)
    for i, seg in group:
        a = g.near(seg[5], seg[4])
        by_dir[a[0][1]].append((i, seg))
    out, placed = {}, {}  # index -> lines; index -> (start node, edges)
    for start, members in by_dir.items():
        cands = []
        for i, seg in members:
            sid, typ, zone, m, slat, slon, elat, elon = seg
            a, b = g.near(slon, slat), g.near(elon, elat)
            tol = max(OFF_M, OFF * m)
            for strict in (True, False):
                ban = set()
                for _ in range(len(members) + TRIES):
                    p = g.path(a, b, m + tol, strict, frozenset(ban))
                    if not p or len(p[1]) < 2:
                        break
                    if abs(p[0] - m) <= tol:
                        cands.append((abs(p[0] - m), not strict, i, frozenset(frozenset(e) for e in zip(p[1], p[1][1:])), p[1]))
                    ban |= {(x, y) for x, y in zip(p[1], p[1][1:])} | {(y, x) for x, y in zip(p[1], p[1][1:])}
        used = []
        for _, _, i, edges, nodes in sorted(cands, key=lambda c: (c[0], c[1])):
            if i in out or any(edges & u for u in used):
                continue
            out[i] = [[g.xy[n] for n in nodes]]
            placed[i] = (start, edges)
            used.append(edges)
    # Directional only where listed both ways round on the same road (its
    # ways shared with a twin listed the other way round); two roads
    # listed opposite ways round each count either way.
    return {i: (ls, any(st != placed[i][0] and e & placed[i][1] for st, e in placed.values())) for i, ls in out.items()}


def load_official(path):
    """The road authority's segment lines (Vejdirektoratet's map of the
    segmentation, which the toll operator's EETS Annex A points to): a
    GeoJSON FeatureCollection with each feature's ID and Længde (dk_official.py).
    Returns {ID prefix (municipality_road): [(metres, [lon, lat] ...)]}."""
    doc = json.load(gzip.open(path, "rt", encoding="utf-8") if path.endswith(".gz") else open(path, encoding="utf-8"))
    out = defaultdict(list)
    for f in doc["features"]:
        geo, pr = f.get("geometry") or {}, f.get("properties") or {}
        if not pr.get("ID") or pr.get("Længde") is None:
            continue
        parts = geo.get("coordinates") or []
        if geo.get("type") == "MultiLineString":
            # One line of the parts joined end to end, where they are.
            line = []
            for part in parts:
                line += part if not line or tuple(part[0]) != tuple(line[-1]) else part[1:]
            parts = line
        elif geo.get("type") != "LineString":
            continue
        if len(parts) >= 2:
            out[pr["ID"].rsplit("_", 1)[0]].append((float(pr["Længde"]), [tuple(p[:2]) for p in parts]))
    return out


def official_line(official, seg):
    """The official line of an annex segment: one of its road's (the ID's
    municipality and road code) whose ends are the segment's (within
    END_M, either way round: turned to run from the segment's start) and
    whose length is its listed one (within LEN_M or LEN). None if none,
    or if more than one fits."""
    sid, typ, zone, m, slat, slon, elat, elon = seg
    fits = []
    for length, line in official.get(sid.rsplit("_", 1)[0], ()):
        if abs(length - m) > max(LEN_M, LEN * m):
            continue
        a, b = line[0], line[-1]
        if metres(*a, slon, slat) <= END_M and metres(*b, elon, elat) <= END_M:
            fits.append(line)
        elif metres(*b, slon, slat) <= END_M and metres(*a, elon, elat) <= END_M:
            fits.append(line[::-1])
    return fits[0] if len(fits) == 1 else None


def alongside(line, ref):
    """Whether line runs along ref: every point of each within ALONG_M of
    the other (a carriageway beside the road's centre line)."""
    from shapely.geometry import LineString
    lat0 = ref[0][1]
    k = math.cos(math.radians(lat0)) * 111_320
    m = lambda l: LineString([((x - ref[0][0]) * k, (y - lat0) * 111_320) for x, y in l])
    return m(line).hausdorff_distance(m(ref)) <= ALONG_M


def simplify(line):
    from shapely.geometry import LineString
    s = LineString(line).simplify(SIMPLIFY_M / 111_320, preserve_topology=False)
    return [[round(x * 1e5), round(y * 1e5)] for x, y in s.coords]


def build(src, dst, network_json, official_json=None):
    import osmium

    official = load_official(official_json) if official_json else {}
    print("DK official segment lines:", sum(len(v) for v in official.values()))
    doc = json.load(gzip.open(network_json, "rt", encoding="utf-8") if network_json.endswith(".gz") else open(network_json, encoding="utf-8"))
    segs = doc["segments"]
    g = Graph()

    class Ways(osmium.SimpleHandler):
        def way(self, w):
            if w.tags.get("highway") not in HIGHWAYS or w.tags.get("area") == "yes" or w.tags.get("service") in ("driveway", "parking_aisle"):
                return
            try:
                coords = [(n.lon, n.lat) for n in w.nodes]
            except osmium.InvalidLocationError:
                return
            ow = w.tags.get("oneway", "")
            oneway = 1 if ow in ("yes", "1", "true") or w.tags.get("junction") == "roundabout" or w.tags.get("highway") == "motorway" else -1 if ow == "-1" else 0
            g.add_way([n.ref for n in w.nodes], coords, oneway)

    Ways().apply_file(src, locations=True)
    print("DK ways' nodes:", len(g.xy))
    # Segments whose ends meet the same way nodes, each placed on a road
    # of its own (place_group).
    groups = defaultdict(list)
    for i, s in enumerate(segs):
        a, b = g.near(s[5], s[4]), g.near(s[7], s[6])
        if a and b and a[0][1] != b[0][1]:
            groups[frozenset((a[0][1], b[0][1]))].append((i, s))
    grouped = {}
    for grp in groups.values():
        if len(grp) > 1:
            grouped.update(place_group(g, grp))
    print("DK segments sharing their ends with another:", sum(len(v) for v in groups.values() if len(v) > 1), "placed each on its own road:", len(grouped))
    lines, seg_of, seg_dir, how = [], [], [], defaultdict(float)
    lost, dropped = [], defaultdict(int)
    for i, s in enumerate(segs):
        if i in grouped:
            (ls, d), h = grouped[i], "osm"
        else:
            (ls, h), d = place(g, s), False
        ref = official_line(official, s) if official else None
        if ref:
            # The official line, and OpenStreetMap's ways found for the
            # segment that run beside it (both carriageways of a dual road);
            # not a straight line nor a way off it.
            kept = [l for l in ls if h == "osm" and alongside(l, ref)]
            dropped["off the official line"] += len(ls) - len(kept) if h == "osm" else 0
            ls, h = [ref] + kept, "official"
        how[h] += s[3] / 1000
        if h == "lost":
            lost.append(s)
        for l in ls:
            enc = simplify(l)
            if len(enc) >= 2:
                lines.append([v for p in enc for v in p])
                seg_of.append(i)
                seg_dir.append(1 if d else 0)
    total = sum(s[3] for s in segs) / 1000
    nlines = defaultdict(int)
    for i in seg_of:
        nlines[i] += 1
    two = sum(s[3] for i, s in enumerate(segs) if nlines[i] >= 2) / 1000
    print(f"DK segment km on two lines or more (both carriageways or ways of a dual road): {two:.1f}")
    print("DK segment km by how found:", {k: round(v, 1) for k, v in how.items()}, "of", round(total, 1))
    print("DK OpenStreetMap lines left out:", dict(dropped))
    for s in lost[:50]:
        print("  not found:", s)
    if how["lost"] > LOST * total:
        sys.exit(f"DK: {how['lost']:.0f} of {total:.0f} segment km not found in OpenStreetMap")
    network = doc["law"] + ("; the segments' lines: Vejdirektoratet's segmentation map (EETS Annex A), with OpenStreetMap's carriageways beside them" if official else "")
    out = {"country": "DK", "simplify_m": SIMPLIFY_M, "mw": [], "nat": [], "network": network,
           "segs": lines, "seg_of": seg_of, "seg_dir": seg_dir, "seg_id": [s[0] for s in segs], "seg_m": [s[3] for s in segs], "seg_zone": [1 if s[2] else 0 for s in segs]}
    if os.environ.get("OSM_EXTRACT"):
        out["osm_extract"] = os.environ["OSM_EXTRACT"][:10]
    with gzip.open(dst, "wt", encoding="utf-8") as fo:
        json.dump(out, fo, separators=(",", ":"))
    print("DK", len(segs), "segments,", len(lines), "lines")
