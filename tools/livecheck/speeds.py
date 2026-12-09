"""Measures Sootcase's driving times (duration_h) as a black box, to choose
what carbon-cost times a trip's passages by (each toll station's hour,
Denmark's 24-hour rule, a table's midnight): its fixed avg_speed_kmh (70)
or Sootcase's own time.

For Danish city, rural and motorway legs, and legs with a ferry, for a
small, a medium and a heavy truck, it prints each leg's km, its hours,
the average km/h they make, its ferry km and route parts, and how far
70 km/h puts its end from Sootcase's.

Usage: python3 speeds.py http://localhost:8080

Only reports; exits 0 unless Sootcase can't be reached at all.
"""
import json, sys, urllib.request, urllib.error

BASE = sys.argv[1]

LEGS = [
    ("Copenhagen city: Valby - Norrebro", (55.6626, 12.5160), (55.6950, 12.5500), False),
    ("Copenhagen city: Osterbro - Amager", (55.7080, 12.5770), (55.6420, 12.6100), False),
    ("Aarhus city: C - Brabrand", (56.1567, 10.2108), (56.1530, 10.1000), False),
    ("Rural: Holbaek - Kalundborg", (55.7170, 11.7140), (55.6800, 11.0880), False),
    ("Motorway: Odense - Aalborg", (55.4038, 10.4024), (57.0488, 9.9217), False),
    ("Motorway: Kolding - Hamburg", (55.4904, 9.4722), (53.5511, 9.9937), False),
    ("Copenhagen - Hamburg (ferries allowed)", (55.6761, 12.5683), (53.5511, 9.9937), False),
    ("Copenhagen - Hamburg (no ferries)", (55.6761, 12.5683), (53.5511, 9.9937), True),
    ("Ferry: Esbjerg - Nordby (Fano)", (55.4765, 8.4594), (55.4440, 8.4060), False),
]
TRUCKS = ["rigid_3_5_7_5t", "rigid_7_5_12t", "artic_34_40t"]


def calc(frm, to, vt, avoid_ferries):
    leg = {"id": "road", "mode": "road", "vehicle_type": f"glec/road/eu_sa/{vt}/diesel",
           "from": {"lat": frm[0], "lon": frm[1]}, "to": {"lat": to[0], "lon": to[1]}}
    query = "country_km=true" + ("&avoid=ferries" if avoid_ferries else "")
    body = json.dumps({"id": "trip", "weight_kg": 1000, "add_road_legs": False, "legs": [leg]}).encode()
    req = urllib.request.Request(f"{BASE}/v1/calculate?{query}", body, {"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=180) as r:
            return r.status, json.load(r)
    except urllib.error.HTTPError as e:
        return e.code, {}
    except urllib.error.URLError as e:
        print(f"Sootcase not reached: {e}")
        sys.exit(1)


print("SPEEDS leg | truck | km | duration_h | km/h | ferry km | route_parts_km | end at 70 km/h vs Sootcase (min)")
for name, frm, to, avoid in LEGS:
    for vt in TRUCKS:
        st, res = calc(frm, to, vt, avoid)
        legs = res.get("legs") or []
        if st != 200 or not legs:
            print(f"SPEEDS {name} | {vt} | HTTP {st}")
            continue
        l = legs[0]
        km, h = l.get("distance_km", 0), l.get("duration_h", 0)
        ferry = sum(p.get("distance_km", 0) for p in l.get("parts") or [] if p.get("kind") == "ferry")
        kmh = f"{km / h:.1f}" if h else "-"
        at70 = f"{((km - ferry) / 70 - h) * 60:+.0f}" if h else "-"
        print(f"SPEEDS {name} | {vt} | {km:.1f} | {h} | {kmh} | {ferry:.1f} | {json.dumps(l.get('route_parts_km'))} | {at70}", flush=True)
