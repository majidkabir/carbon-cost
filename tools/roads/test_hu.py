"""Tests build.py's Hungarian rule on a small OSM file: only the toll
sections' ways (relations tagged ref:HU:edid), their other carriageways
and the gaps where the annex runs on count; the road between two sections
the annex doesn't join isn't tolled; a road whose sections OSM lacks is
tolled by its ref, but not inside Budapest unless it has a section there.

Usage: python3 test_hu.py
"""
import gzip, json, os, sys, tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import build  # noqa: E402

# Along latitude 47.5 from 19.30° E (1 km is about 0.0132° of longitude).
KM = 1 / (111.32 * 0.6756)
LAT, LON0 = 47.5, 19.30
LOOP = ((1, -0.14), (1.5, -0.1364), (3.5, -0.1364), (4, -0.14))     # road 83's old road: 3.28 km
LOOP2 = ((5, -0.14), (5.5, -0.1436), (7.5, -0.1436), (8, -0.14))    # another, across two sections
BYPASS = ((-0.5, 0), (0, 0), (0, 0.6), (1, 0.6), (1, 0), (1.263, 0))  # road 5's section, km east and north
OLD27 = ((3.0, 0), (3.3, 0.4), (5.2, 0.4), (5.5, 0))                 # road 27's old road (km east, km north)
OLD4 = ((2.0, 0), (2.15, 0.3), (2.65, 0.3), (2.8, 0))                # road 4's
FAR = ((3.5, 0.02), (4, 0.15), (6, 0.15), (6.5, 0.02))               # M3's other carriageway, 150 m off


def path_km(xy):
    """A path's km as run() measures lines ((km east, degrees north))."""
    return sum(((x2 - x1) ** 2 + ((y2 - y1) / KM) ** 2) ** 0.5 for (x1, y1), (x2, y2) in zip(xy, xy[1:]))


def osm(path, areas):
    nodes, ways, rels = [], [], []
    nid = [0]

    def line(x0, x1, dy=0.0, steps=10):
        ids = []
        for i in range(steps + 1):
            nid[0] += 1
            x = LON0 + (x0 + (x1 - x0) * i / steps) * KM
            nodes.append(f'<node id="{nid[0]}" version="1" lat="{LAT + dy:.7f}" lon="{x:.7f}"/>')
            ids.append(nid[0])
        return ids

    def pts(*xy):
        ids = []
        for x, dy in xy:
            nid[0] += 1
            nodes.append(f'<node id="{nid[0]}" version="1" lat="{LAT + dy:.7f}" lon="{LON0 + x * KM:.7f}"/>')
            ids.append(nid[0])
        return ids

    def way(wid, ids, **tags):
        nds = "".join(f'<nd ref="{i}"/>' for i in ids)
        tg = "".join(f'<tag k="{k}" v="{v}"/>' for k, v in tags.items())
        ways.append(f'<way id="{wid}" version="1">{nds}{tg}</way>')

    # Road 3 (the ways in the annex's lengths, as OSM has them).
    W = 0.000108  # 12 m
    way(1, line(0, 2.248), highway="primary", ref="3")                # section 3u22k810m (22+810 - 25+058)
    way(2, line(0, 2.248, dy=0.0002), highway="primary", ref="3")     # its other carriageway, 22 m away
    way(3, line(2.248, 2.808), highway="primary", ref="3")            # 3u25k058m (560 m), missing in OSM's relations
    way(4, line(2.808, 4.576), highway="primary", ref="3")            # section 3u25k636m (25+636 - 27+430)
    way(5, line(-4, -1), highway="primary", ref="3")                  # between 3u17k534m and 3u22k810m: not in the annex
    way(7, line(-5, -4), highway="primary", ref="3")                  # section 3u17k534m (17+534 - 18+428)
    way(8, line(-1, 0), highway="primary", ref="3")                   # ... it too, up to 3u22k810m
    way(6, line(0, 6, dy=0.05), highway="motorway", ref="M1")         # in no section, OSM lacking M1's: by ref
    way(9, line(-10, -7), highway="primary", ref="3")                 # inside Budapest
    way(10, line(-11, -8, dy=0.05), highway="motorway", ref="M1")     # inside Budapest
    way(11, line(-11, -10, dy=-0.05), highway="motorway", ref="M0")   # section M0u0k0m, inside Budapest
    way(12, line(-10, -8, dy=-0.05), highway="motorway", ref="M0")    # M0 by ref there: tolled
    # Road 21, 2.2 km north: a dual carriageway (12 m apart, oneway) whose gap
    # 21u7k310m OSM's relations lack on both carriageways, then a single one
    # whose gap 21u11k1015m has a roundabout without the ref in it.
    D, W = 0.02, 0.000108
    way(20, line(20, 21, dy=D), highway="primary", ref="21", oneway="yes")          # section 21u6k640m
    way(21, line(20, 21, dy=D + W), highway="primary", ref="21", oneway="yes")      # section 21u6k640m
    way(22, line(21, 24, dy=D), highway="primary", ref="21", oneway="yes")          # gap, one carriageway
    way(23, line(21, 24, dy=D + W), highway="primary", ref="21", oneway="yes")      # gap, the other
    way(24, line(24, 26, dy=D), highway="primary", ref="21", oneway="yes")          # section 21u10k715m
    way(25, line(24, 26, dy=D + W), highway="primary", ref="21", oneway="yes")      # section 21u10k715m
    way(26, line(26, 27.48, dy=D), highway="primary", ref="21")       # gap, to the roundabout
    ring = []
    for i in range(12):
        import math
        nid[0] += 1
        a = 2 * math.pi * i / 12
        nodes.append(f'<node id="{nid[0]}" version="1" lat="{LAT + D + 0.00018 * math.sin(a):.7f}" lon="{LON0 + (27.5 + 0.02 * math.cos(a)) * KM:.7f}"/>')
        ring.append(nid[0])
    way(27, ring + ring[:1], highway="primary", junction="roundabout")
    way(28, line(27.52, 29, dy=D), highway="primary", ref="21")       # gap, from the roundabout
    way(29, line(29, 31, dy=D), highway="primary", ref="21")          # section 21u14k263m
    # Road 47, 2.2 km south: annex 1's chainage runs past 1000 m in a km
    # (204+2245); the gap 47u204k2245m between two sections is tolled.
    way(40, line(0, 2.767, dy=-0.02), highway="primary", ref="47")    # section 47u203k452m (203+452 - 204+2245)
    way(41, line(2.767, 3.769, dy=-0.02), highway="primary", ref="47")  # 47u204k2245m, missing in OSM's relations
    way(42, line(3.769, 8.872, dy=-0.02), highway="primary", ref="47")  # section 47u205k517m (205+517 - 210+581)
    # Road 38, 2.2 km further south: 38u0k0m ends at 0+3134, 38u1k565m
    # starts at 1+565: the annex doesn't join them (at least the 565 m
    # after km post 1 between them), so the way between isn't tolled.
    way(43, line(0, 3.125, dy=-0.04), highway="primary", ref="38")    # section 38u0k0m
    way(44, line(3.125, 4.0, dy=-0.04), highway="primary", ref="38")  # between: not in the annex
    way(45, line(4.0, 7.802, dy=-0.04), highway="primary", ref="38")  # section 38u1k565m
    # Road 32, 2.2 km further south: 32u9k695m (727 m) missing in OSM's
    # relations, then a 47 m stretch at a junction the annex leaves
    # between it and 32u10k510m: all tolled.
    way(46, line(0, 1.388, dy=-0.06), highway="primary", ref="32")    # section 32u8k277m
    way(47, line(1.388, 2.115, dy=-0.06), highway="primary", ref="32")  # 32u9k695m, missing in OSM's relations
    way(48, line(2.115, 2.162, dy=-0.06, steps=1), highway="primary", ref="32")  # the 47 m at the junction
    way(49, line(2.162, 4.271, dy=-0.06), highway="primary", ref="32")  # section 32u10k510m
    # Road 12: a 0.8 km hole inside 12u8k756m's relation, tolled at its
    # share (0.088).
    way(50, line(0, 1.0, dy=-0.08), highway="primary", ref="12")      # 12u8k756m
    way(51, line(1.0, 1.8, dy=-0.08), highway="primary", ref="12")    # its hole
    way(52, line(1.8, 2.788, dy=-0.08), highway="primary", ref="12")  # 12u8k756m
    # Road 14: 14u3k670m (0.022) then 14u6k105m (0.428), whose relation
    # lacks its first km: the annex can't say where in that km the two
    # sections meet, so it takes their mean (0.225).
    way(53, line(0, 2.435, dy=-0.10), highway="primary", ref="14")    # 14u3k670m
    way(54, line(2.435, 3.435, dy=-0.10), highway="primary", ref="14")  # 14u6k105m's first km, missing
    way(55, line(3.435, 4.772, dy=-0.10), highway="primary", ref="14")  # 14u6k105m
    # ... then 14u8k390m (4.287 km, annex 1's last of road 14), which OSM
    # has no relation for: by its ref from 14u6k105m's end, not the road
    # past it, nor a spur of its ref from a section's middle, nor the road
    # before 14u3k670m (annex 1's first).
    way(88, line(4.772, 9.059, dy=-0.10), highway="primary", ref="14")  # 14u8k390m: by ref
    way(89, line(9.059, 15, dy=-0.10), highway="primary", ref="14")     # past the annex's end
    way(90, pts((1.0, -0.10), (1.0, -0.10 + 1 / 111.32)), highway="primary", ref="14")  # a spur
    way(91, line(-3, 0, dy=-0.10), highway="primary", ref="14")        # before its first section
    # Road 57: 57u28k530m, a 90 m hole, 57u33k950m (missing in OSM's
    # relations, 0.593), an 83 m hole, 57u34k623m: all tolled.
    way(56, line(0, 2, dy=-0.12), highway="primary", ref="57")        # 57u28k530m
    way(57, line(2, 2.846, dy=-0.12), highway="primary", ref="57")    # 90 m + 57u33k950m + 83 m
    way(58, line(2.846, 4.846, dy=-0.12), highway="primary", ref="57")  # 57u34k623m
    # Road 83: a road of its ref leaving 83u45k322m (complete in its
    # relation) at km 1 and back at km 4, 400 m off: not a hole in it, nor
    # a way on from where the road's sections end: not tolled.
    way(59, line(0, 6.501, dy=-0.14), highway="primary", ref="83")    # 83u45k322m
    way(60, pts(*LOOP), highway="primary", ref="83")                  # the old road beside it
    # ... and one beside 83u45k322m and 83u51k824m (both whole), km 5 to 8.
    way(61, line(6.501, 9.474, dy=-0.14), highway="primary", ref="83")  # 83u51k824m
    way(62, pts(*LOOP2), highway="primary", ref="83")                 # the old road beside both
    # Road 5: 5u98k422m bypasses a village 600 m north; the old road of
    # its ref through the village isn't tolled where OSM has its sections.
    Y = lambda y: -0.17 + y / 111.32
    way(63, pts(*((x, Y(y)) for x, y in BYPASS)), highway="primary", ref="5", oneway="yes")  # 5u98k422m, 2.963 km, one carriageway
    way(76, pts(*((x, Y(y) + W) for x, y in BYPASS)), highway="primary", ref="5", oneway="yes")  # the other, 12 m off: its twin
    way(64, pts((0, Y(0)), (1, Y(0))), highway="primary", ref="5")    # the old road through the village
    # M3: M3u69k928m's relation has one carriageway; the other runs 20 m
    # off, but 150 m off from km 4 to 6 (one way, km 3.5 to 6.5): tolled.
    Z = lambda y: -0.20 + y / 111.32
    way(65, line(0, 8.006, dy=Z(0)), highway="motorway", ref="M3")    # M3u69k928m
    way(66, line(0, 3.5, dy=Z(0.02)), highway="motorway", ref="M3")   # the other carriageway
    way(67, pts(*((x, Z(y)) for x, y in FAR)), highway="motorway", ref="M3")  # it, 150 m off
    way(68, line(6.5, 8.006, dy=Z(0.02)), highway="motorway", ref="M3")
    way(75, line(2, 2.3, dy=Z(-0.05)), highway="motorway_link")       # a slip road in M3u69k928m's relation: not tolled
    # Road 4: a dual carriageway whose relation 4u35k320m (1310 m, 0.979)
    # has only 150 m at each end of both: the hole on both is tolled.
    E = -0.23
    way(69, line(0, 0.15, dy=E), highway="primary", ref="4", oneway="yes")
    way(70, line(1.16, 1.31, dy=E), highway="primary", ref="4", oneway="yes")
    way(71, line(0, 0.15, dy=E + W), highway="primary", ref="4", oneway="yes")
    way(72, line(1.16, 1.31, dy=E + W), highway="primary", ref="4", oneway="yes")
    way(73, line(0.15, 1.16, dy=E), highway="primary", ref="4", oneway="yes")      # the hole, one carriageway
    way(74, line(0.15, 1.16, dy=E + W), highway="primary", ref="4", oneway="yes")  # the other
    # Road 27: 27u1k222m's relation also holds 27u1k854m's ground (no
    # relation of its own), with a hole: tolled, the old road 400 m off
    # from it to 27u5k686m not.
    Q = -0.26
    way(77, line(0, 1.8, dy=Q), highway="primary", ref="27")          # 27u1k222m's relation
    way(78, line(1.8, 2.367, dy=Q), highway="primary", ref="27")      # its hole
    way(79, line(2.367, 4.503, dy=Q), highway="primary", ref="27")    # 27u1k222m's relation
    way(80, line(4.503, 6.67, dy=Q), highway="primary", ref="27")     # 27u5k686m
    way(81, pts(*((x, Q + y / 111.32) for x, y in OLD27)), highway="primary", ref="27")  # the old road
    # Road 4: 4u316k456m's relation has a 1 km hole (tolled) and an old
    # road beside it, which the hole's km don't leave room for.
    R4 = -0.29
    way(82, line(0, 0.5, dy=R4), highway="primary", ref="4")          # 4u316k456m
    way(83, line(0.5, 1.5, dy=R4), highway="primary", ref="4")        # its hole
    way(84, line(1.5, 3.033, dy=R4), highway="primary", ref="4")      # 4u316k456m
    way(85, pts(*((x, R4 + y / 111.32) for x, y in OLD4)), highway="primary", ref="4")  # the old road
    # Road 471 (a 3-digit road): 471u11k577m's relation has one carriageway;
    # the other, 12 m off, is tolled.
    T = -0.32
    way(86, line(0, 3.965, dy=T), highway="primary", ref="471", oneway="yes")
    way(87, line(0, 3.965, dy=T + W), highway="primary", ref="471", oneway="yes")
    secs = (("27u1k222m", [77, 79]), ("27u5k686m", [80]), ("4u316k456m", [82, 84]), ("471u11k577m", [86]), ("83u51k824m", [61]), ("5u98k422m", [63]), ("M3u69k928m", [65, 75]), ("4u35k320m", [69, 70, 71, 72]), ("83u45k322m", [59]), ("12u8k756m", [50, 52]), ("14u3k670m", [53]), ("14u6k105m", [55]), ("57u28k530m", [56]), ("57u34k623m", [58]), ("32u8k277m", [46]), ("32u10k510m", [49]), ("38u0k0m", [43]), ("38u1k565m", [45]), ("47u203k452m", [40]), ("47u205k517m", [42]), ("3u22k810m", [1]), ("3u25k636m", [4]), ("3u17k534m", [7]), ("M0u0k0m", [11]),
            ("21u6k640m", [20, 21]), ("21u10k715m", [24, 25]), ("21u14k263m", [29]))
    for rid, (edid, ws) in enumerate(secs, 1):
        members = "".join(f'<member type="way" ref="{w}" role=""/>' for w in ws)
        rels.append(f'<relation id="{rid}" version="1">{members}<tag k="type" v="route"/><tag k="ref:HU:edid" v="{edid}"/></relation>')
    open(path, "w").write('<?xml version="1.0"?><osm version="0.6">' + "".join(nodes + ways + rels) + "</osm>")
    # Budapest: from 12 to 6 km west, 0.1° either side.
    ring = [(-12, -0.1), (-6, -0.1), (-6, 0.1), (-12, 0.1)]
    ns = "".join(f'<node id="{9000 + i}" version="1" lat="{LAT + dy:.7f}" lon="{LON0 + x * KM:.7f}"/>' for i, (x, dy) in enumerate(ring))
    w = '<way id="9000" version="1">' + "".join(f'<nd ref="{9000 + i}"/>' for i in (0, 1, 2, 3, 0)) + "</way>"
    r = ('<relation id="9000" version="1"><member type="way" ref="9000" role="outer"/><tag k="type" v="boundary"/>'
         '<tag k="boundary" v="administrative"/><tag k="admin_level" v="6"/><tag k="name" v="Budapest"/></relation>')
    open(areas, "w").write('<?xml version="1.0"?><osm version="0.6">' + ns + w + r + "</osm>")


def run(by_ref):
    """nat and mw km with build.BY_REF at by_ref (off: only sections,
    twins, holes and gaps count)."""
    d = tempfile.mkdtemp()
    src, dst, areas = os.path.join(d, "hu.osm"), os.path.join(d, "hu.json.gz"), os.path.join(d, "areas.osm")
    osm(src, areas)
    build.BY_REF, build.HU_OFF = by_ref, float("inf")  # a few roads of the annex: not checked against its total
    build.main("HU", src, dst, areas)
    out = json.load(gzip.open(dst))
    km = lambda lines: sum(sum(((l[i + 2] - l[i]) ** 2 + (l[i + 3] - l[i + 1]) ** 2) ** 0.5 for i in range(0, len(l) - 2, 2)) for l in lines) / 1e5 / KM
    for f in (src, dst, areas):
        os.remove(f)
    os.rmdir(d)
    # The notes name the annex's sections (provenance road_classes).
    named = "25/2013. (V. 31.) NFM" in out.get("network", "")
    # A gap's km take the share of the annex's sections there: road 21's
    # 21u7k310m (0.134) and 21u10k715m to the roundabout and on, 21u11k1015m
    # (0.788), not the share of the section at one end.
    at = lambda x0, x1, dy=0.02: {round(f, 3) for l, f in zip(out["nat"], out["natf"])
                                  if abs(l[1] / 1e5 - LAT - dy) < 0.0002 and x0 < ((l[0] + l[-2]) / 2e5 - LON0) / KM < x1}
    print("shares: road 21's gaps", at(21, 24), at(26, 29), "road 12's hole", at(1.1, 1.7, -0.08), "road 14's", at(2.5, 3.4, -0.10), "road 57's", at(2.1, 2.8, -0.12), "road 4's", at(0.3, 1.0, -0.23), "road 27's hole", at(1.9, 2.3, -0.26))
    named = (named and at(21, 24) == {0.134} and at(26, 27.4) <= {0.788} and at(27.6, 29) <= {0.788}
             and at(1.1, 1.7, -0.08) == {0.088} and at(2.5, 3.4, -0.10) == {0.225} and at(2.1, 2.8, -0.12) == {0.593} and at(0.3, 1.0, -0.23) == {0.979} and at(1.9, 2.3, -0.26) == {0.48})
    return km(out["nat"]), km(out["mw"]), len(out["natf"]) == len(out["nat"]) and named


def test_by_ref():
    """A road's other ways by their ref: the nearest its tolled lines first,
    while they bring its km nearer the annex's. M4: 104 of 129 km placed,
    25 km of ways on from Abony (0 to 24 km away), 30 km past the annex's
    end (51 km and more away): the 25 km taken, not the 30 (all or none
    took neither, 29 November 2026)."""
    near = [(1.0, 1000.0 * k) for k in range(25)]
    far = [(1.0, 51000.0 + 1000 * k) for k in range(30)]
    keep = build.by_ref(104, 129, far + near)
    ok = keep == [False] * 30 + [True] * 25
    # A road whose ways all fit: all taken; one already at the annex's km: none.
    ok = ok and all(build.by_ref(10, 40, near)) and not any(build.by_ref(129, 129, near))
    print("by ref, nearest first:", ok)
    return ok


def main():
    sections = 7.824 + 6 + 6 + 2 + 2.96 + 8.872 + 6.927 + 4.271 + 2.788 + 4.772 + 4.846 + 6.501 + 2.973 + 2 * path_km([(x, y / 111.32) for x, y in BYPASS]) + 2.62 + 6.67 + 3.033 + 2 * 3.965  # roads 12, 14, 57, 83 (2), 5, 4 (both carriageways); road 32: 1.388 + 0.727 + 0.047 + 2.109; road 47: 2.767 + 1.002 + 5.103; road 38: 3.125 + 3.802; road 3: 2.248 + 1.768 + 1, the other carriageway 2.248, the gap 0.56; road 21: 2 x 1 + 2 x 2 + 2, its dual gap 2 x 3, the gap across the roundabout 2.96
    # By ref: road 14's 14u8k390m from its last section (the old roads
    # beside sections, roads 83, 5, 27 and 4, are no way on from where the
    # sections end: not tolled).
    loop = 4.287
    m3 = 8.006 + 3.5 + path_km([(x, y / 111.32) for x, y in FAR]) + 1.506  # M3's section and other carriageway
    nat, mw, shares = run(True)
    ok = abs(nat - sections - loop) < 0.2 and abs(mw - 9 - m3) < 0.2 and shares
    print(f"nat {nat:.2f} km (want {sections + loop:.2f}), mw {mw:.2f} km (want {9 + m3:.2f}: M3's, M1 by ref outside Budapest 6, M0's section 1 and by ref in Budapest 2)")
    # Far off the annex's total, the build stops.
    build.HU_OFF, stopped = 0.05, ""
    d = tempfile.mkdtemp()
    try:
        osm(os.path.join(d, "hu.osm"), os.path.join(d, "areas.osm"))
        build.main("HU", os.path.join(d, "hu.osm"), os.path.join(d, "hu.json.gz"), os.path.join(d, "areas.osm"))
    except SystemExit as e:
        stopped = str(e)
    for f in os.listdir(d):
        os.remove(os.path.join(d, f))
    os.rmdir(d)
    print("with the total checked:", stopped)
    ok = ok and "off annex 1's" in stopped
    nat, mw, shares = run(False)
    ok = ok and abs(nat - sections) < 0.2 and abs(mw - 1 - m3) < 0.2 and shares
    print(f"no ref rule: nat {nat:.2f} km (want {sections:.2f}: the gaps found as gaps), mw {mw:.2f} km (want {1 + m3:.2f}: M3's, M0's section)")
    ok = test_by_ref() and ok
    if not ok:
        sys.exit("test_hu: FAILED")
    print("test_hu: ok")


if __name__ == "__main__":
    main()
