"""Builds Lithuania's distance toll (kelių rinkliava, the Via Toll system)
from 1 January 2027, which replaces the vignette of resolution No 447
(tools/tables/lt.py).

- The rates per km: fetch.py's lt-viatoll-ikainiai.html (viatoll.lt, the
  system's site), as the annex of the Lithuanian Transport Safety
  Administration's order 2BE-97 of 30 June 2026 sets them: N2 (over 3.5 to
  12 t) by two or at least three axles, N3 (over 12 t) by up to three, four
  or at least five; by EURO class in CO2 class 1, and one rate each for CO2
  classes 2 and 3, the low-emission (4) and the zero-emission vehicles (5).
  They must be those read in Chrome from Via Lietuva's page in November
  (browser/lt-viatoll-2027.txt).
- fetch.py's lt-viatoll-duk.html (viatoll.lt): which
  axles count, "motorinės transporto dalies ašių skaičius (be priekabos)",
  the motor vehicle's own, and to when a year's rates apply; checked.
- fetch.py's lt-viatoll-keliai.html (viatoll.lt): the tolled roads, each
  with the kilometre posts between which it is tolled.

Usage: python3 lt_viatoll.py fetched/ out-dir -> out-dir/lt-2027-01-01.json
"""
import html, json, os, re, sys

BROWSER = os.path.join(os.path.dirname(os.path.abspath(__file__)), "browser", "lt-viatoll-2027.txt")
MASS = {"N2": {"min_kg": 3501, "max_kg": 12000}, "N3": {"min_kg": 12001}}
AXLES = {"Dvi ašys": {"max_axles": 2}, "Ne mažiau kaip trys ašys": {"min_axles": 3},
         "Ne daugiau kaip trys ašys": {"max_axles": 3}, "Keturios ašys": {"min_axles": 4, "max_axles": 4},
         "Ne mažiau kaip penkios ašys": {"min_axles": 5}}
CO2 = {"1 klasė": 1, "2 klasė": 2, "3 klasė": 3, "Mažataršė transporto priemonė": 4, "Netarši transporto priemonė": 5}
EURO = {"EURO " + r: n for n, r in enumerate(["0", "I", "II", "III", "IV", "V", "VI"])}
KM = r"\d+(?:[.,]\d+)?"


def cells(path):
    t = open(path, encoding="utf-8", errors="replace").read()
    t = re.sub(r"<(script|style|svg).*?</\1>", "", t, flags=re.S)
    return [c for c in (re.sub(r"\s+", " ", x).strip() for x in html.unescape(re.sub(r"<[^>]+>", "\n", t)).split("\n")) if c]


def captured(path):
    """The rates of browser/lt-viatoll-2027.txt: {(category, CO2 class label, EURO class): [rate by column]}."""
    out = {}
    for l in open(path, encoding="utf-8"):
        f = [x.strip() for x in l.split("|")]
        if not l.startswith("#") and len(f) > 3 and not f[-1].startswith("columns:"):
            out[f[0], f[1], f[2]] = [float(x) for x in f[3:]]
    return out


def rates(path):
    """The same from the page: a category's cells are its code, the heading,
    the axle columns, then a line a class (its CO2 class, its EURO class or
    the class again, the rates)."""
    c, out, columns = cells(path), {}, {}
    for cat, n in (("N2", 2), ("N3", 3)):
        i = next((k for k in range(len(c)) if c[k] == cat and "didžiausio" in c[k + 1]), None)
        if i is None:
            sys.exit(f"viatoll.lt: no rates of {cat}")
        k = c.index("EURO taršos klasė", i) + 1
        columns[cat] = [AXLES[x] for x in c[k:k + n]]
        k += n
        while c[k] in CO2:
            euro = c[k + 1] if c[k + 1] in EURO else ""
            out[cat, c[k], euro] = [float(x.replace(",", ".")) for x in c[k + 2:k + 2 + n]]
            k += 2 + n
    return out, columns


def roads(path):
    """[(road number, name, from km, to km)] of the tolled roads' table,
    held to the page's own count of roads and total length."""
    c, out = cells(path), []
    said = re.search(r"Bendras mokamų kelių ilgis Lietuvoje siekia (\d+) km\. Apmokestintų valstybinės reikšmės kelių tinklą sudaro (\d+)-ies kelių ruožai", " ".join(c))
    if not said:
        sys.exit("viatoll.lt: the tolled roads' count and length not read")
    for n, name, span in zip(c, c[1:], c[2:]):
        if re.fullmatch(r"A\d{1,2}|1\d\d", n) and re.fullmatch(rf"{KM}–{KM} km(?:; {KM}–{KM} km)*", span):
            out += [(n, name, float(a.replace(",", ".")), float(b.replace(",", "."))) for a, b in re.findall(rf"({KM})–({KM}) km", span)]
    km, nr = sum(b - a for _, _, a, b in out), len({r[0] for r in out})
    if nr != int(said.group(2)) or abs(km - int(said.group(1))) > 1:
        sys.exit(f"viatoll.lt: {nr} tolled roads of {km:.0f} km read, not {said.group(2)} of {said.group(1)} km")
    return out, km


def main(fetched, out):
    faq = " ".join(cells(os.path.join(fetched, "lt-viatoll-duk.html")))
    for needle in ("motorinės transporto dalies ašių skaičius (be priekabos)",
                   "Atnaujinti tarifai įsigalioja kitų metų sausio 1 d. ir taikomi iki gruodžio 31 d."):
        if needle not in faq:
            sys.exit(f"viatoll.lt's FAQ no longer says {needle!r}")
    secs, km = roads(os.path.join(fetched, "lt-viatoll-keliai.html"))
    got, columns = rates(os.path.join(fetched, "lt-viatoll-ikainiai.html"))
    if len(got) != 22 or got != captured(BROWSER):
        sys.exit(f"viatoll.lt: its rates aren't those of browser/lt-viatoll-2027.txt: {sorted(set(map(str, got.items())) ^ set(map(str, captured(BROWSER).items())))[:4]}")
    rows = [{"component": "toll", **MASS[cat], **ax, **({"euro": [EURO[euro]]} if euro else {}), "co2_class": [CO2[cls]], "rate": v}
            for (cat, cls, euro), vals in got.items() for ax, v in zip(columns[cat], vals)]
    tb = {
        "country": "LT", "currency": "EUR", "valid_from": "2027-01-01", "valid_to": "2027-12-31",
        "name": "Lithuanian distance toll (kelių rinkliava, Via Toll)",
        "law": "Lietuvos transporto saugos administracijos direktoriaus 2026-06-30 įsakymas Nr. 2BE-97 „Dėl kelių rinkliavos dydžių patvirtinimo“ (TAR 2026-11339), in force 1 January 2027: a toll in euro per km driven on the tolled state roads, "
               "by category (N2 over 3.5 to 12 t, N3 over 12 t), the motor vehicle's own axles (without the trailer's, as the operator's FAQ says), CO2 class and, in CO2 class 1, EURO class. It replaces the vignette of resolution No 447. "
               "The rates apply to 31 December; the administration sets the next year's by 1 July. The operator's FAQ also announces reliefs of 50% for vehicles driven only by electricity or hydrogen and 40% for those only on biomethane; "
               "the act that gives them wasn't read, so they aren't applied: zero-emission trucks (CO2 class 5) are priced at their full rate.",
        "sources": [{"title": "LTSA direktoriaus 2026-06-30 įsakymas Nr. 2BE-97 (e-TAR)", "url": "https://www.e-tar.lt/portal/lt/legalAct/c195d646748911f1b53dfa020e517810"},
                    {"title": "Via Toll (Via Lietuva): the rates (Įkainiai)", "url": "https://viatoll.lt/ikainiai/"},
                    {"title": "Via Toll: FAQ (which axles count; to when the rates apply)", "url": "https://viatoll.lt/duk/"},
                    {"title": "Via Toll: the tolled roads (Mokami keliai)", "url": "https://viatoll.lt/mokami-keliai/"}],
        "vehicles": "Goods vehicles over 3.5 t (categories N2 and N3)",
        "min_kg": 3501,
        "tolled_roads": f"{len(secs)} sections of state roads, {km:.0f} km (road, from km – to km): " + "; ".join(f"{n} {a:g}–{b:g}" for n, _, a, b in secs) + ".",
        "motor_axles": True,
        "rows": rows,
    }
    os.makedirs(out, exist_ok=True)
    path = os.path.join(out, "lt-2027-01-01.json")
    json.dump(tb, open(path, "w"), ensure_ascii=False, indent=1)
    print(path, len(rows), "rows,", len(secs), "sections,", round(km), "km")


if __name__ == "__main__":
    main(*sys.argv[1:])
