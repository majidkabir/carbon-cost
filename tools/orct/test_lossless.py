"""Tests check_lossless.py: python3 tools/orct/test_lossless.py

A conversion that keeps every amount but under another class (two rows'
rates swapped, a point class's rate under the other class) is a miss: the
check looked only for the amount in the component (29 November 2026).
So is a price under its class but at another time, paid another way, on
another area, or a zone class over another Euro range (2 December 2026)."""
import copy, json, os, subprocess, sys, tempfile

here = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, here)
from check_lossless import check  # noqa: E402

TABLE = {"country": "LU", "currency": "EUR", "valid_from": "2026-01-01", "name": "Test", "law": "Test.", "sources": [{"title": "t", "url": "https://example.org"}],
         "vehicles": "Trucks", "min_kg": 3501, "tolled_roads": "All.",
         "rows": [{"component": "infrastructure", "min_kg": 3501, "max_axles": 3, "rate": 0.1}, {"component": "infrastructure", "min_kg": 3501, "min_axles": 4, "rate": 0.2},
                  {"component": "infrastructure", "road": "motorway", "min_kg": 3501, "rate": 0.3}],
         "point_match_km": 0.1,
         "toll_points": [{"name": "P", "lat": 10.0, "lon": 20.0, "rate": 0, "classes": [{"min_kg": 3501, "max_axles": 3, "rate": 5}, {"min_kg": 3501, "min_axles": 4, "rate": 7}]},
                         # Norway's: a price and one for a class of vehicles (class_rates).
                         {"name": "Q", "lat": 10.5, "lon": 20.5, "rate": 88, "class_rates": [{"criteria": {"co2_class": [5]}, "rate": 0}]}]}

d = tempfile.mkdtemp()
src, out = os.path.join(d, "in"), os.path.join(d, "out")
os.makedirs(src)
json.dump(TABLE, open(os.path.join(src, "lu-2026-01-01.json"), "w"))
subprocess.run([sys.executable, "-B", os.path.join(here, "convert.py"), src, out], check=True, stdout=subprocess.DEVNULL)
doc = json.load(open(os.path.join(out, "lu", "lu-2026-01-01.orct.json")))
bad = 0
if check(TABLE, doc):
    bad += 1
    print("as converted:", check(TABLE, doc))


def swapped(doc, kind):
    x = copy.deepcopy(doc)
    for ch in x["charges"]:
        if ch["type"] == kind:
            i = ch["columns"].index("amount")
            rs = [r for r in ch["rows"] if r[i] not in ("0",)][:2]
            rs[0][i], rs[1][i] = rs[1][i], rs[0][i]
            return x


for kind in ("distance", "point"):
    if not check(TABLE, swapped(doc, kind)):
        bad += 1
        print(f"{kind}: two classes' amounts swapped, not seen")
# Q's rate and its zero-emission class's swapped.
q = copy.deepcopy(doc)
for ch in q["charges"]:
    if ch["type"] == "point":
        i, o = ch["columns"].index("amount"), ch["columns"].index("object")
        rs = [r for r in ch["rows"] if r[o] == "pt2"]
        rs[0][i], rs[1][i] = rs[1][i], rs[0][i]
if not check(TABLE, q):
    bad += 1
    print("a class rate swapped with the point's, not seen")
road = copy.deepcopy(doc)
for ch in road["charges"]:
    if ch["type"] == "distance":
        for r in ch["rows"]:
            if r[0] == "road:motorway":
                r[0] = "roads"
if not check(TABLE, road):
    bad += 1
    print("the motorway row off its road, not seen")


# Fourth review (2 December 2026): what the check still let through.
def converted(t, name, prefix=""):
    os.makedirs(os.path.join(d, name))
    fn = f"{prefix}{t['country'].lower()}-{name}-2026-01-01.json"
    json.dump(t, open(os.path.join(d, name, fn), "w"))
    subprocess.run([sys.executable, "-B", os.path.join(here, "convert.py"), os.path.join(d, name), os.path.join(d, name + "-out")], check=True, stdout=subprocess.DEVNULL)
    return json.load(open(os.path.join(d, name + "-out", t["country"].lower(), fn[:-5] + ".orct.json")))


def rows(doc, cid):
    ch = next(c for c in doc["charges"] if c["id"] == cid)
    return ch, [dict(zip(ch["columns"], r)) for r in ch["rows"]], ch["columns"]


def amend(doc, cid, pick, change):
    """A copy with the rows pick() chooses changed by change(row dicts)."""
    x = copy.deepcopy(doc)
    ch, rs, cols = rows(x, cid)
    chosen = [r for r in rs if pick(r)]
    change(chosen)
    ch["rows"] = [[r.get(c) for c in cols] for r in rs]
    return x


def swap(rs):
    rs[0]["amount"], rs[1]["amount"] = rs[1]["amount"], rs[0]["amount"]


cases = 0


def seen(t, doc, what):
    global bad, cases
    cases += 1
    if not check(t, doc):
        bad += 1
        print(what + ": not seen")


# A tunnel's prices by payment and time; a class with a trailer and one without.
TUN = {**{k: TABLE[k] for k in ("currency", "valid_from", "sources", "vehicles", "min_kg")}, "country": "BE", "name": "T", "law": "T.",
       "tolled_roads": "A tunnel.", "rows": [], "point_match_km": 0.1,
       "toll_points": [{"name": "Tunnel", "lat": 51.0, "lon": 4.0, "rate": 0, "night_hours": ["22:00", "06:00"], "free_dates": ["12-25"],
                        "classes": [{"min_kg": 3501, "max_axles": 3, "trailer": True, "rate": 55, "etc_rate": 17.6, "night_rate": 8, "night_etc_rate": 4.4},
                                    {"min_kg": 3501, "max_axles": 3, "trailer": False, "rate": 32}]},
                       # Seventh review: a point priced by its rate alone, with free hours; one class with a
                       # rush-hour price and no hours (C-16's Vallvidrera); rush hours given; every class 0.
                       {"name": "Plain", "lat": 51.1, "lon": 4.1, "rate": 9, "free_hours": ["00:00", "05:59"]},
                       {"name": "Peak", "lat": 51.2, "lon": 4.2, "rate": 0, "classes": [{"min_kg": 3501, "rate": 8.0992}], "peak_rate": 9.1074},
                       {"name": "Rush", "lat": 51.3, "lon": 4.3, "rate": 88, "peak_rate": 154, "rush": {"hours": [["06:30", "08:59"]]}},
                       {"name": "Zero", "lat": 51.4, "lon": 4.4, "rate": 0, "classes": [{"min_kg": 3501, "max_axles": 3, "rate": 0}, {"min_kg": 3501, "min_axles": 4, "rate": 0}]}]}
tun = converted(TUN, "tun")
if check(TUN, tun):
    print("tunnel as converted:", check(TUN, tun))
    bad += 1
seen(TUN, amend(tun, "points", lambda r: r["amount"] in ("17.6", "8"), swap), "electronic and night prices swapped")
seen(TUN, amend(tun, "points", lambda r: r["amount"] in ("55", "32"), swap), "a trailer's class and the one without swapped")
seen(TUN, amend(tun, "points", lambda r: r.get("time_class") == "free-days", lambda rs: [r.update(time_class=None) for r in rs]), "Christmas Day's 0 at any time")
seen(TUN, amend(tun, "points", lambda r: r["object"] == "pt2" and r["amount"] == "9", lambda rs: [r.update(time_class="free-days") for r in rs]), "a point's rate alone moved to a time")
peak = copy.deepcopy(tun)
peak["coverage"] = [c for c in peak.get("coverage", []) if c.get("scope") != "pt3"]
seen(TUN, peak, "one class's rush-hour price, with no hours, not said not priced")
if any(r.get("time_class") and not next((x for x in tun["time_classes"] if x["id"] == r["time_class"]), {}).get("times") and not next((x for x in tun["time_classes"] if x["id"] == r["time_class"]), {}).get("days")
       for r in rows(tun, "points")[1]):
    bad += 1
    print("a row under an undefined time class (the ORCT calculator leaves the point unpriced at every hour)")
seen(TUN, amend(tun, "points", lambda r: r["object"] == "pt5", lambda rs: [r.update(object="pt1") for r in rs]), "a point's 0 classes gone")
for what, tcid, hours in (("rush hours changed", "rush", [["10:00", "11:00"]]), ("free hours' end changed", "free", [["00:00", "03:00"]])):
    z = copy.deepcopy(tun)
    tc = next((x for x in z["time_classes"] if x["id"] == tcid), None)
    if tc is None:
        bad += 1
        print(f"{what}: no time class {tcid}: {[x['id'] for x in z['time_classes']]}")
        continue
    tc["times"] = hours
    seen(TUN, z, what)

# A ferry's closed system with a season's and a weekday's prices.
FER = {**{k: TABLE[k] for k in ("currency", "valid_from", "sources", "vehicles", "min_kg")}, "country": "EE", "name": "F", "law": "F.",
       "tolled_roads": "A ferry.", "rows": [], "crossings": True, "ferry": True,
       "closed_systems": [{"name": "F1", "groups": [{"name": "small", "min_kg": 3501, "max_length_m": 12}, {"name": "big", "min_kg": 3501, "min_length_m": 12}],
                           "stations": [{"name": "A", "points": [{"lat": 58.0, "lon": 23.0}]}, {"name": "B", "points": [{"lat": 58.1, "lon": 23.1}]}],
                           "prices": {"A|B": {"small": 16, "big": 26.8}}, "season": [["2026-06-01", "2026-08-31"]], "season_prices": {"A|B": {"small": 20.32, "big": 30}},
                           "time_prices": [{"label": "Friday", "weekdays": [5], "times": [["13:00", "24:00"]], "prices": {"A|B": {"small": 19.2, "big": 32}}}],
                           "etc_prices": {"A|B": {"small": 14, "big": 24}}, "free_hours": ["00:00", "04:59"]}]}
fer = converted(FER, "fer")
if check(FER, fer):
    print("ferry as converted:", check(FER, fer))
    bad += 1
seen(FER, amend(fer, "system1", lambda r: r["amount"] == "20.32", lambda rs: [r.update(amount="99") for r in rs]), "a season price changed")
seen(FER, amend(fer, "system1", lambda r: r["amount"] == "19.2", lambda rs: [r.update(amount="99") for r in rs]), "a weekday price changed")
seen(FER, amend(fer, "system1", lambda r: r["amount"] in ("20.32", "19.2"), swap), "a season price and a weekday price swapped")
seen(FER, amend(fer, "system1", lambda r: r.get("entry") is None, lambda rs: [r.update(amount="5") for r in rs]), "a system's free hours priced")
free_tc = next((r.get("time_class") for r in rows(fer, "system1")[1] if r.get("entry") is None), None)
seen(FER, amend(fer, "system1", lambda r: r.get("user_class"), lambda rs: [r.update(time_class=free_tc) for r in rs]), "electronic prices moved into the free hours")

# Sections by group and axles, on two sections; per-km rates by class, emission and area.
SEC = {**{k: TABLE[k] for k in ("currency", "valid_from", "sources", "vehicles", "min_kg")}, "country": "SI", "name": "S", "law": "S.",
       "tolled_roads": "Sections.", "rows": [],
       "sections": {"law": "S.", "tariff_groups": "E, A; 2, 3 axles",
                    "list": [{"id": "a", "road": "A1", "name": "a", "from": {"name": "x", "lat": 46.0, "lon": 14.0}, "to": {"name": "y", "lat": 46.1, "lon": 14.1},
                              "classes": {"R2": [1.2389, 1.7347, 1.81, 1.83, 1.83, 1.84, 1.85, 1.86, 1.87], "R3": [4.9536, 6.9346, 6.91, 6.92, 6.93, 6.94, 6.95, 6.96, 6.97], "R4": [7.1, 7.2, 7.3, 7.4, 7.5, 7.6, 7.7, 7.8, 7.9]}},
                             {"id": "b", "road": "A1", "name": "b", "from": {"name": "y", "lat": 46.1, "lon": 14.1}, "to": {"name": "z", "lat": 46.2, "lon": 14.2},
                              "classes": {"R2": [3.0175, 4.225, 4.31, 4.33, 4.33, 4.34, 4.35, 4.36, 4.37], "R3": [12.0653, 16.8904, 16.91, 16.92, 16.93, 16.94, 16.95, 16.96, 16.97], "R4": [17.1, 17.2, 17.3, 17.4, 17.5, 17.6, 17.7, 17.8, 17.9]}}],
                    "per_km": [{"component": "air_noise", "name": "N", "law": "N.", "key": "class/emission/area",
                                "rates": {"R2/euro0/interurban": 0.115, "R2/euro0/suburban": 0.216, "R2/euro6/interurban": 0.006, "R2/euro6/suburban": 0.012,
                                          "R3/euro0/interurban": 0.13, "R3/euro0/suburban": 0.25, "R3/euro6/interurban": 0.008, "R3/euro6/suburban": 0.015,
                                          "R2/euro1/suburban": 0.146, "R2/euro2/suburban": 0.146, "R3/euro1/suburban": 0.183, "R3/euro2/suburban": 0.183,
                                          "R2/euro1/interurban": 0.075, "R3/euro1/interurban": 0.09, "R2/euro2/interurban": 0.073, "R3/euro2/interurban": 0.088}},
                               {"component": "rail_surcharge", "name": "R", "law": "R.", "key": "class/tier",
                                "rates": {"R2/a": 0.018921, "R3/a": 0.020829, "R2/b": 0.006307, "R3/b": 0.006943}}]}}
try:
    sec = converted(SEC, "sec")
except subprocess.CalledProcessError:
    sec = None
    bad += 1
    print("the sections' table doesn't convert")
if sec:
    if check(SEC, sec):
        print("sections as converted:", check(SEC, sec))
        bad += 1
    sid = next(c["id"] for c in sec["charges"] if c["type"] == "section")
    seen(SEC, amend(sec, sid, lambda r: r["object"] == "sec:a" and r["amount"] in ("1.2389", "4.9536"), swap), "two classes' values on one section swapped")
    seen(SEC, amend(sec, "km-air_noise", lambda r: r["amount"] in ("0.115", "0.006"), swap), "two Euro classes' per-km rates swapped")
    seen(SEC, amend(sec, "km-air_noise", lambda r: r["amount"] in ("0.115", "0.13"), swap), "two classes' per-km rates swapped")
    # (columns equal on every section, as Slovenia's EEV and Euro VI: one
    # swapped between sections, or Euro 1 and 2 equal per km)
    cid = next(r["vehicle_class"] for r in rows(sec, sid)[1] if r["object"] == "sec:a" and r["amount"] == "1.83")
    seen(SEC, amend(sec, sid, lambda r: r["vehicle_class"] == cid, lambda rs: [r.update(amount={"1.83": "4.33", "4.33": "1.83"}[r["amount"]]) for r in rs]), "a twin column's values swapped between sections")
    seen(SEC, amend(sec, "km-air_noise", lambda r: r["amount"] in ("0.146", "0.183") and "euro2" in r["vehicle_class"] and r["object"] == "area:suburban", swap), "two classes' Euro 2 rates swapped, Euro 1 equal")
    seen(SEC, amend(sec, "km-rail_surcharge", lambda r: r["amount"] in ("0.018921", "0.006307"), swap), "two tiers' rates swapped")

# A zone's Euro ranges: 100 for Euro 4-5 and EEV, 0 from Euro 6.
ZON = {"country": "GB", "currency": "GBP", "valid_from": "2026-01-01", "name": "Z", "law": "Z.", "sources": TABLE["sources"], "min_kg": 3501,
       "charge": 300.0, "exempt_euro": 6, "euro_charges": [{"min_euro": 4, "charge": 100.0}], "osm_extract": "2026-01-01",
       "polygons": [[[[-0.1, 51.5], [-0.1, 51.6], [0.0, 51.6], [0.0, 51.5], [-0.1, 51.5]]]]}
try:
    zon = converted(ZON, "zon", "zone-")
except subprocess.CalledProcessError:
    zon = None
    bad += 1
    print("the zone's table doesn't convert")
if zon:
    if check(ZON, zon):
        print("zone as converted:", check(ZON, zon))
        bad += 1
    cls = {c["id"]: c for s_ in zon["vehicle_class_sets"] for c in s_["classes"]}
    for what, cid, euros in (("the 100 class narrowed to Euro 4", "100", ["4"]), ("the 100 class widened to Euro 7", "100", ["4", "5", "EEV", "6", "7"]),
                             ("the exempt class narrowed to Euro 6", "0", ["6"])):
        z = copy.deepcopy(zon)
        zc = {c["id"]: c for s_ in z["vehicle_class_sets"] for c in s_["classes"]}
        _, rs, _ = rows(z, "zone-charge")
        vc = next(r["vehicle_class"] for r in rs if r["amount"] == cid)
        zc[vc]["criteria"]["euro_class"] = euros
        seen(ZON, z, what)
# A congestion tax's slot and its high season's price (Stockholm's 06:30:
# 25, 30 in the high season) swapped (third review).
CON = {"country": "SE", "currency": "SEK", "valid_from": "2026-01-01", "osm_extract": "2026-01-01", "name": "C", "law": "C.", "sources": TABLE["sources"],
       "vehicles": "All vehicles", "tolled_roads": "Stations.", "crossings": True, "point_match_km": 0.03, "rows": [],
       "congestion": {"schedules": {"inner": [{"from": "06:00", "to": "06:29", "amount": 15, "high": 15}, {"from": "06:30", "to": "06:59", "amount": 25, "high": 30},
                                              {"from": "07:00", "to": "08:29", "amount": 35, "high": 45}]},
                      "high_season": [["03-01", "midsummer_eve-1"], ["08-15", "11-30"]], "day_cap": 105, "day_cap_high": 135, "july": "first5", "eve_taxed": ["may_1"]},
       "toll_points": [{"name": "D", "lat": 59.3, "lon": 18.1, "rate": 0, "schedule": "inner"}]}
con = converted(CON, "con")
if check(CON, con):
    print("congestion as converted:", check(CON, con))
    bad += 1
pid = next(c["id"] for c in con["charges"] if c["type"] == "point")
seen(CON, amend(con, pid, lambda r: r["amount"] in ("25", "30"), swap), "a slot's price and its high season's swapped")
import shutil
shutil.rmtree(d)
print(f"{5 + cases - bad}/{5 + cases} ok")
sys.exit(1 if bad else 0)
