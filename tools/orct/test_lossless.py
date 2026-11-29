"""Tests check_lossless.py: python3 tools/orct/test_lossless.py

A conversion that keeps every amount but under another class (two rows'
rates swapped, a point class's rate under the other class) is a miss: the
check looked only for the amount in the component (29 November 2026)."""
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
import shutil
shutil.rmtree(d)
print(f"{5 - bad}/5 ok")
sys.exit(1 if bad else 0)
