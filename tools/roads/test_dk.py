"""Tests dkseg.py on a small OSM file: annex 1's segments are found on the
roads between their ends: a curved road by its own way (not the straight
line), both carriageways of a dual road, a one-way street listed against
its direction, not a parallel road that is shorter or longer than the
listed length; a segment with no road between nearly straight ends is
the straight line, a bent one with none isn't placed, two listed between
the same ends each on its own road (by length), one listed per direction
each counting its own way, and segment km not
placed past LOST stop the build; the road authority's line of a segment
is taken where its road code, ends and length match, with OpenStreetMap's
ways beside it. And dk_network.py reads annex 1's rows,
their IDs wrapped to the next line, and stops on an annex too short.

Usage: python3 test_dk.py
"""
import gzip, json, math, os, sys, tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import dk_network  # noqa: E402
import dkseg  # noqa: E402

LAT, LON0 = 55.7, 12.0
KM = 1 / (111.32 * math.cos(math.radians(LAT)))


def pt(x, dy=0.0):
    """x km east, dy km north of the origin."""
    return LON0 + x * KM, LAT + dy / 111.32


def osm(path):
    nodes, ways = {}, []

    def node(lon, lat):
        key = (round(lon, 7), round(lat, 7))
        if key not in nodes:
            nodes[key] = len(nodes) + 1
        return nodes[key]

    def way(wid, pts, **tags):
        nds = "".join(f'<nd ref="{node(*p)}"/>' for p in pts)
        tg = "".join(f'<tag k="{k}" v="{v}"/>' for k, v in tags.items())
        ways.append(f'<way id="{wid}" version="1">{nds}{tg}</way>')

    line = lambda x0, x1, dy=0.0, n=10: [pt(x0 + (x1 - x0) * i / n, dy) for i in range(n + 1)]
    # A curved road: a half circle of radius 0.5 km from (0, 0) to (1, 0), 1.571 km.
    way(1, [pt(0.5 - 0.5 * math.cos(math.pi * i / 30), 0.5 * math.sin(math.pi * i / 30)) for i in range(31)], highway="secondary")
    # A dual road at dy=2: carriageways 25 m apart.
    way(2, line(0, 2, 2.0), highway="motorway", oneway="yes")
    way(3, line(2, 0, 2.025), highway="motorway", oneway="yes")
    # A one-way street at dy=4, westbound.
    way(4, line(1, 0, 4.0), highway="residential", oneway="yes")
    # Two roads from (0, 6) to (1, 6): straight (1 km) and a detour (2 km).
    way(5, line(0, 1, 6.0), highway="tertiary")
    way(6, [pt(0, 6.0), pt(0, 6.5), pt(1, 6.5), pt(1, 6.0)], highway="tertiary")
    # A two-way street at dy=14.
    way(7, line(0, 1, 14.0), highway="residential")
    # Two roads between (0, 16) and (1, 16): straight and a detour, listed
    # opposite ways round.
    way(8, line(0, 1, 16.0), highway="tertiary")
    way(9, [pt(0, 16.0), pt(0, 16.5), pt(1, 16.5), pt(1, 16.0)], highway="tertiary")
    # A dual road at dy=18, carriageways 35 m apart, the eastbound one with
    # a node every 10 m: the nearest nodes to its ends are all on it.
    way(10, line(0, 1, 18.0, n=100), highway="trunk", oneway="yes")
    way(11, line(1, 0, 18.035), highway="trunk", oneway="yes")
    pts = "".join(f'<node id="{i}" version="1" lat="{lat:.7f}" lon="{lon:.7f}"/>' for (lon, lat), i in nodes.items())
    open(path, "w").write('<?xml version="1.0"?><osm version="0.6">' + pts + "".join(ways) + "</osm>")


def seg(sid, a, b, m, zone=""):
    return [sid, "Kommunevej", zone, m, round(a[1], 5), round(a[0], 5), round(b[1], 5), round(b[0], 5)]


def main():
    d = tempfile.mkdtemp()
    src, dst, net = os.path.join(d, "dk.osm"), os.path.join(d, "dk.json.gz"), os.path.join(d, "dk-network.json")
    osm(src)
    segs = [
        seg("curve", pt(0, 0), pt(1, 0), 1571, "København"),
        seg("dual", pt(0, 2.0125), pt(2, 2.0125), 2000),
        seg("oneway", pt(0, 4), pt(1, 4), 1000),
        seg("detour", pt(0, 6), pt(1, 6), 2000),     # the listed length is the detour's
        seg("straight", pt(0, 8), pt(1, 8), 1050),  # no road, ends 1 km apart
        seg("bent", pt(0, 10), pt(1, 10), 1600),    # no road, ends 1 km apart: not placed
        seg("direct", pt(0, 6), pt(1, 6), 1000),    # the detour's twin: the straight road
        seg("east", pt(0, 14), pt(1, 14), 1000),    # the street eastbound ...
        seg("west", pt(1, 14), pt(0, 14), 1000),    # ... and westbound
        seg("roadA", pt(0, 16), pt(1, 16), 1000),   # two roads, listed opposite
        seg("roadB", pt(1, 16), pt(0, 16), 2000),   # ways round: either way counts
        seg("dual2", pt(0, 18), pt(1, 18), 1000),   # on the eastbound carriageway's ends
    ]
    json.dump({"law": "test", "segments": segs}, open(net, "w"))
    dkseg.LOST = 1
    dkseg.build(src, dst, net)
    out = json.load(gzip.open(dst, "rt"))
    by = {}
    for line, i in zip(out["segs"], out["seg_of"]):
        by.setdefault(segs[i][0], []).append([(line[k] / 1e5, line[k + 1] / 1e5) for k in range(0, len(line), 2)])
    bad = []
    # The curve's line runs through its top, 0.5 km north of its ends.
    top = max(p[1] for l in by.get("curve", []) for p in l) if by.get("curve") else 0
    if not (len(by.get("curve", [])) == 1 and abs(top - (LAT + 0.5 / 111.32)) < 0.0005):
        bad.append(f"curve: {by.get('curve')}")
    if len(by.get("dual", [])) != 2 or {round(p[1], 4) for l in by["dual"] for p in l} != {round(LAT + 2 / 111.32, 4), round(LAT + 2.025 / 111.32, 4)}:
        bad.append(f"dual: both carriageways, got {by.get('dual')}")
    if len(by.get("oneway", [])) != 1:
        bad.append(f"oneway: {by.get('oneway')}")
    if len(by.get("detour", [])) != 1 or max(p[1] for p in by["detour"][0]) < LAT + 0.4 / 111.32:
        bad.append(f"detour: the 2 km road, got {by.get('detour')}")
    if len(by.get("straight", [])) != 1 or len(by["straight"][0]) != 2:
        bad.append(f"straight: {by.get('straight')}")
    if "bent" in by:
        bad.append(f"bent: placed {by['bent']}")
    if len(by.get("direct", [])) != 1 or max(p[1] for p in by["direct"][0]) > LAT + 6.1 / 111.32:
        bad.append(f"direct: the 1 km road, got {by.get('direct')}")
    dirs = {segs[i][0]: d for i, d in zip(out["seg_of"], out["seg_dir"])}
    east, west = by.get("east", [[]])[0], by.get("west", [[]])[0]
    if not (dirs.get("east") == dirs.get("west") == 1 and east and west and east[0][0] < east[-1][0] and west[0][0] > west[-1][0]):
        bad.append(f"east/west: each its own direction, got {by.get('east')} {by.get('west')} {dirs}")
    if len(by.get("dual2", [])) != 2:
        bad.append(f"dual2: both carriageways, got {by.get('dual2')}")
    if dirs.get("roadA") != 0 or dirs.get("roadB") != 0 or len(by.get("roadA", [])) != 1 or len(by.get("roadB", [])) != 1 \
            or max(p[1] for p in by["roadB"][0]) < LAT + 16.4 / 111.32:
        bad.append(f"roadA/roadB: two roads, undirected, got {by.get('roadA')} {by.get('roadB')} {dirs}")
    if dirs.get("direct") != 0 or dirs.get("detour") != 0 or dirs.get("curve") != 0:
        bad.append(f"undirected: {dirs}")
    if out["seg_id"] != [s[0] for s in segs]:
        bad.append(f"seg_id {out['seg_id']}")
    if out["seg_m"] != [s[3] for s in segs] or out["seg_zone"] != [1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0]:
        bad.append(f"seg_m {out['seg_m']}, seg_zone {out['seg_zone']}")

    # dk_network.py: rows as pdftotext -layout gives them, the IDs' segment
    # numbers wrapped (whole, or in part) to the next line, a page break
    # between, and a municipality's name wrapped too.
    text = """                                                                                                           Bilag 1
                               Vejsegmenter af vejnettet og disses længde i meter
ID              Kommune­   Vejtype      Miljøzone   Længde       Start_N    Start_E    Slut_N     Slut_E
                navn
101_1010004_ Københavns    Kommunevej   København   162          55.67191   12.55771   55.67126   12.56000
00001
173_150514_0 Lyngby-Taar-   Kommunevej   Ikke miljøzone 268          55.75981   12.49531   55.76222   12.49564
5744         bæk

28. maj 2025. 42 Nr. 647.
860_90_24908 Hjørring    Statsvej   Ikke miljøzone 2980          57.36833   10.02401   57.39464   10.02729
"""
    got = dk_network.parse(text)
    want = [["101_1010004_00001", "Kommunevej", "København", 162, 55.67191, 12.55771, 55.67126, 12.56],
            ["173_150514_05744", "Kommunevej", "", 268, 55.75981, 12.49531, 55.76222, 12.49564],
            ["860_90_24908", "Statsvej", "", 2980, 57.36833, 10.02401, 57.39464, 10.02729]]
    if got != want:
        bad.append(f"dk_network: {got}")
    # The law's XML (lov nr. 1512): a row a segment; an ID cell with a
    # spreadsheet's residue after the ID (as two of Odense's have) is still
    # its segment, and a header row isn't one.
    def tr(*cells):
        return "<Tr>" + "".join(f"<Td><Exitus><Linea><Char>{c}</Char></Linea></Exitus></Td>" for c in cells) + "</Tr>"
    xml = ('<?xml version="1.0"?><Dokument><Char>Vejsegmenter af vejnettet og disses længde i meter</Char><Table>'
           + tr("ID", "Kommunenavn", "Vejtype", "Miljøzone", "Længde", "Start_N", "Start_E", "Slut_N", "Slut_E")
           + tr("101_1010004_00001", "Københavns", "Kommunevej", "København", "162", "55.67191", "12.55771", "55.67126", "12.56")
           + tr("461_4616814_12298+A12401:I12498", "Odense", "Kommunevej", "Odense", "137", "55.39882", "10.36303", "55.39921", "10.36105")
           + "</Table></Dokument>")
    got = dk_network.parse_xml(xml)
    want = [["101_1010004_00001", "Kommunevej", "København", 162, 55.67191, 12.55771, 55.67126, 12.56],
            ["461_4616814_12298", "Kommunevej", "Odense", 137, 55.39882, 10.36303, 55.39921, 10.36105]]
    if got != want:
        bad.append(f"dk_network xml: {got}")
    # The road authority's lines (dk_official.py): a segment matched by its
    # road code, ends and length takes its line, with OpenStreetMap's ways
    # beside it; a line of another length or road isn't taken.
    def feat(fid, m, pts):
        return {"type": "Feature", "properties": {"ID": fid, "Længde": m}, "geometry": {"type": "LineString", "coordinates": [list(p) for p in pts]}}
    off = os.path.join(d, "official.geojson")
    json.dump({"type": "FeatureCollection", "features": [
        feat("bent_1", 1599.4, [pt(0, 10), pt(0.5, 10.6), pt(1, 10)]),          # no road in OSM
        feat("straight_1", 1050, [pt(1, 8), pt(0.5, 8.3), pt(0, 8)]),           # its bend, listed the other way round
        feat("dual2_1", 1000, [pt(x / 10, 18.0175) for x in range(11)]),       # the centre line between the carriageways
        feat("detour_1", 2000, [pt(0, 6.0), pt(0, 6.5), pt(1, 6.5), pt(1, 6.0)]),
        feat("curve_1", 1400, [pt(0, 0), pt(1, 0)]),                           # another length: not taken
        feat("other_1", 1000, [pt(0, 4), pt(1, 4)]),                           # another road's: not taken
    ]}, open(off, "w"))
    dst2 = os.path.join(d, "dk-official.json.gz")
    dkseg.LOST = 1
    dkseg.build(src, dst2, net, off)
    o2 = json.load(gzip.open(dst2, "rt"))
    by2 = {}
    for line, i in zip(o2["segs"], o2["seg_of"]):
        by2.setdefault(segs[i][0], []).append([(line[k] / 1e5, line[k + 1] / 1e5) for k in range(0, len(line), 2)])
    top = lambda ls: max(p[1] for l in ls for p in l)
    if len(by2.get("bent", [])) != 1 or abs(top(by2["bent"]) - (LAT + 10.6 / 111.32)) > 0.0002:
        bad.append(f"bent: the official line, got {by2.get('bent')}")
    if len(by2.get("straight", [])) != 1 or abs(top(by2["straight"]) - (LAT + 8.3 / 111.32)) > 0.0002 or by2["straight"][0][0][0] > by2["straight"][0][-1][0]:
        bad.append(f"straight: the official line from the segment's start, got {by2.get('straight')}")
    if len(by2.get("dual2", [])) != 3:
        bad.append(f"dual2: the centre line and both carriageways, got {by2.get('dual2')}")
    if len(by2.get("detour", [])) != 2:
        bad.append(f"detour: the official line and the OSM road on it, got {by2.get('detour')}")
    if by2.get("curve") != by.get("curve") or by2.get("oneway") != by.get("oneway"):
        bad.append(f"curve/oneway: unchanged, got {by2.get('curve')} {by2.get('oneway')}")
    if "Vejdirektoratet" not in o2["network"]:
        bad.append("network: " + o2["network"])

    # The gate: segment km not placed past LOST stop the build.
    dkseg.LOST = 0.02
    try:
        dkseg.build(src, os.path.join(d, "dk2.json.gz"), net)
        bad.append("1.6 of 9.2 km not placed: the build went on")
    except SystemExit as e:
        if "not found in OpenStreetMap" not in str(e):
            bad.append(f"gate: {e}")
    # dk_network.py's check: an annex too short stops it.
    try:
        dk_network.check(want)
        bad.append("3 segments passed the annex check")
    except SystemExit:
        pass
    if bad:
        sys.exit("test_dk: " + "; ".join(bad))
    print("test_dk: ok")


if __name__ == "__main__":
    main()
