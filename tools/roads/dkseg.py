"""Denmark's tolled road segments (annex 1 of the vejafgift law) in
OpenStreetMap.

The toll charges the listed length of each segment a truck enters (Lov om
vejafgift § 4 stk. 2), so the tool needs where each segment runs, to tell
which ones a route enters. Annex 1 gives only each segment's ends and
length (dk_network.py, dk-network.json). Each is found here as the
shortest way through OpenStreetMap's roads from the way nodes nearest its
start (within SNAP_M; the NEAR nearest) to those nearest its end, in each
direction the ways allow (oneway): a dual road's two carriageways are
then both found. A path whose length is off the listed length by more
than max(OFF_M, OFF × length) is the wrong road; one too short is tried
again without its edges (TRIES times), for another road between the ends. Where no direction
allowed by oneway gives a path, one ignoring it may. A segment found no
other way whose ends are at least STRAIGHT × its length apart is the
straight line between them. The rest aren't placed: the build reports
them and fails if they are more than LOST of the annex's km.

Usage: OSM_EXTRACT=... python3 build.py DK roads.osm.pbf out/dk.json.gz
(build.py calls build(); roads.osm.pbf: the extract's highway ways).
"""
import gzip, heapq, json, math, os, sys
from collections import defaultdict

SNAP_M, NEAR = 40, 3
OFF_M, OFF = 60, 0.25
STRAIGHT, LOST = 0.9, 0.02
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

    def add_way(self, nodes, coords, oneway):
        for n, c in zip(nodes, coords):
            if n not in self.xy:
                self.xy[n] = c
                self.grid[(int(c[0] // CELL), int(c[1] // CELL))].add(n)
        for a, b in zip(nodes, nodes[1:]):
            m = metres(*self.xy[a], *self.xy[b])
            self.out[a].append((b, m, oneway != -1))
            self.out[b].append((a, m, oneway != 1))

    def near(self, lon, lat):
        """The NEAR nearest nodes within SNAP_M: [(metres, node)]."""
        cx, cy = int(lon // CELL), int(lat // CELL)
        c = [(metres(lon, lat, *self.xy[n]), n) for dx in (-1, 0, 1) for dy in (-1, 0, 1) for n in self.grid.get((cx + dx, cy + dy), ())]
        return sorted(x for x in c if x[0] <= SNAP_M)[:NEAR]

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


def simplify(line):
    from shapely.geometry import LineString
    s = LineString(line).simplify(SIMPLIFY_M / 111_320, preserve_topology=False)
    return [[round(x * 1e5), round(y * 1e5)] for x, y in s.coords]


def build(src, dst, network_json):
    import osmium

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
    lines, seg_of, how = [], [], defaultdict(float)
    lost = []
    for i, s in enumerate(segs):
        ls, h = place(g, s)
        how[h] += s[3] / 1000
        if h == "lost":
            lost.append(s)
        for l in ls:
            enc = simplify(l)
            if len(enc) >= 2:
                lines.append([v for p in enc for v in p])
                seg_of.append(i)
    total = sum(s[3] for s in segs) / 1000
    print("DK segment km by how found:", {k: round(v, 1) for k, v in how.items()}, "of", round(total, 1))
    for s in lost[:50]:
        print("  not found:", s)
    if how["lost"] > LOST * total:
        sys.exit(f"DK: {how['lost']:.0f} of {total:.0f} segment km not found in OpenStreetMap")
    out = {"country": "DK", "simplify_m": SIMPLIFY_M, "mw": [], "nat": [], "network": doc["law"],
           "segs": lines, "seg_of": seg_of, "seg_m": [s[3] for s in segs], "seg_zone": [1 if s[2] else 0 for s in segs]}
    if os.environ.get("OSM_EXTRACT"):
        out["osm_extract"] = os.environ["OSM_EXTRACT"][:10]
    with gzip.open(dst, "wt", encoding="utf-8") as fo:
        json.dump(out, fo, separators=(",", ":"))
    print("DK", len(segs), "segments,", len(lines), "lines")
