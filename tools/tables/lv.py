"""Builds the Latvian road user charge table from the consolidated
Autoceļu lietošanas nodevas likums on likumi.lv (fetch.py's lv-aln.html).

Usage: python3 lv.py fetched/ out-dir -> out-dir/lv-<date>.json

Annex 2 ("Autoceļu lietošanas nodevas likmes") gives the charge in euro
for 1 day, 7 days, 30 days and a year, by maximum mass (3001-3500 kg,
3501-12000 kg, 12001 kg and over), for the heaviest also by axles (2 and
3, 4 and more), and by EURO class (0-II, III, IV, V and EEV, VI;
"Bezemisiju" zero-emission is CO2 class 5). The table keeps the 1-day
rate. The date the annex applies from is read from its heading ("stājas
spēkā 01.03.2026").

A transitional provision may hold back the annex's new rates for
3001-3500 kg to a later day and give the rates until then (provision 5:
the 22 January 2026 amendments apply to them from 1 July 2027, and until
30 June 2027 its own table applies, as amended on 18 December 2026; it
said 1 January 2027 and 31 December 2026 before): the table from the
annex's date then takes the provision's rates for that mass, and a second
table from the later day takes the annex's.
"""
import datetime, html, json, os, re, sys

EURO = [("EURO 0, I, II", [0, 1, 2]), ("EURO III", [3]), ("EURO IV", [4]), ("EURO V, EEV", [5]),
        ("EURO VI un mazāk piesārņojošs", [6]), ("Bezemisiju", None)]
MASS = {"1": {"min_kg": 3001, "max_kg": 3500}, "2": {"min_kg": 3501, "max_kg": 12000}, "3": {"min_kg": 12001}}
AXLES = {"2 un 3 asis": {"max_axles": 3}, "4 un vairāk asis": {"min_axles": 4}}


def text(path):
    t = re.sub(r"<[^>]+>", " ", open(path, encoding="utf-8").read())
    return re.sub(r"\s+", " ", html.unescape(t))


# The annex from 22 August 2017 to 28 February 2026: up to 3500 kg one
# rate; over it EURO 0-II, III, and IV and better ("IV un mazāk
# piesārņojošs"); over 12 t each EURO row by axles (up to 3, 4 or more).
EURO_2017 = [("EURO 0, I, II", [0, 1, 2]), ("EURO III", [3]), ("EURO IV un mazāk piesārņojošs", [4, 5, 6])]
EURO_2017_HEAVY = [("EURO 0 EURO I EURO II", [0, 1, 2]), ("EURO III", [3]), ("EURO IV un mazāk piesārņojošs", [4, 5, 6])]


def rows_2017(parts):
    rows = []
    for no, body in zip(parts[1::2], parts[2::2]):
        mass = MASS[no]
        if no == "1":
            m = re.search(r"gada likme (\d+) (\d+) (\d+) (\d+)", body)
            rows.append({"component": "toll", **mass, "rate": int(m.group(1))})
        elif no == "2":
            for label, euro in EURO_2017:
                m = re.search(re.escape(label) + r" (\d+) (\d+) (\d+) (\d+)", body)
                rows.append({"component": "toll", **mass, "euro": euro, "rate": int(m.group(1))})
        else:
            for label, euro in EURO_2017_HEAVY:
                m = re.search(re.escape(label) + r" ne vairāk kā 3 asis (\d+) \d+ \d+ \d+ ne mazāk kā 4 asis (\d+) \d+ \d+ \d+", body)
                rows.append({"component": "toll", **mass, "max_axles": 3, "euro": euro, "rate": int(m.group(1))})
                rows.append({"component": "toll", **mass, "min_axles": 4, "euro": euro, "rate": int(m.group(2))})
    return rows


# The annex from 1 January 2025 to 28 February 2026.
EURO_2025 = [("EURO 0, I, II", [0, 1, 2]), ("EURO III", [3]), ("EURO IV, V, EEV", [4, 5]),
             ("EURO VI un mazāk piesārņojošs", [6]), ("Bezemisiju", None)]


def rows_euro(parts, classes=EURO):
    """Rows of annex 2 by EURO class with a zero-emission ("Bezemisiju")
    row, as worded from 1 January 2025."""
    rows = []
    for no, body in zip(parts[1::2], parts[2::2]):
        mass = MASS[no]
        # One group per "EURO 0, I, II" row; over 12 t each names its axles.
        groups = []
        for g in body.split("EURO 0, I, II ")[1:]:
            ax = {}
            for lab, v in AXLES.items():
                if g.startswith(lab + " "):
                    g, ax = g[len(lab) + 1:], v
            groups.append(("EURO 0, I, II " + g, ax))
        if len(groups) != (2 if no == "3" else 1):
            sys.exit(f"annex 2 part {no}: {len(groups)} groups")
        for g, ax in groups:
            for label, euro in classes:
                m = re.search(re.escape(label) + r" (\d+) (\d+) (\d+) (\d+)", g)
                if m is None:
                    sys.exit(f"annex 2 part {no}: no {label} row")
                row = {"component": "toll", **mass, **ax}
                if euro is None:
                    row["co2_class"] = [5]
                else:
                    row["euro"] = euro
                row["rate"] = int(m.group(1))
                rows.append(row)
    # Zero-emission rows first: such a truck matches them whatever its EURO class.
    rows.sort(key=lambda r: "co2_class" not in r)
    return rows


LV_MONTHS = {"janvāra": 1, "februāra": 2, "marta": 3, "aprīļa": 4, "maija": 5, "jūnija": 6, "jūlija": 7,
             "augusta": 8, "septembra": 9, "oktobra": 10, "novembra": 11, "decembra": 12}
# "Grozījumi šā likuma 2. pielikuma 1. punktā attiecībā uz nodevas likmi
# transportlīdzekļiem ar pilnu masu no 3001 kilograma līdz 3500 kilogramiem
# piemērojami no 2027. gada 1. janvāra. Līdz 2026. gada 31. decembrim
# transportlīdzekļiem ar pilnu masu no 3001 kilograma līdz 3500 kilogramiem
# piemērojamas šādas likmes: <table>"
HELD = re.compile(r"(\d+)\. Grozījumi šā likuma 2\. pielikuma 1\. punktā attiecībā uz nodevas likmi transportlīdzekļiem ar pilnu masu no 3001 kilograma līdz 3500 kilogramiem piemērojami no (\d{4})\. gada (\d+)\. (\w+)\. Līdz \d{4}\. gada \d+\. \w+ transportlīdzekļiem ar pilnu masu no 3001 kilograma līdz 3500 kilogramiem piemērojamas šādas likmes: (.*?Bezemisiju \d+ \d+ \d+ \d+)")


MONTHS_EN = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"]


def main(fetched, out):
    t = text(os.path.join(fetched, "lv-aln.html"))
    i = re.search(r"2\. pielikums (?:Autoceļu lietošanas nodevas likmes )?\(Pielikums", t).start()
    annex = t[i:t.index("Tiesību akta pase", i)]
    d = re.search(r"stājas spēkā (\d\d)\.(\d\d)\.(\d{4})", annex)
    valid_from = f"{d.group(3)}-{d.group(2)}-{d.group(1)}"
    # "(Pielikums 22.01.2026. likuma redakcijā, kas stājas spēkā 01.03.2026."
    w = re.search(r"\(Pielikums (\d\d)\.(\d\d)\.(\d{4}) ?\. likuma redakcijā", annex)
    worded = f"{int(w.group(1))} {MONTHS_EN[int(w.group(2)) - 1]} {w.group(3)}" if w else None
    since = f"{int(d.group(1))} {MONTHS_EN[int(d.group(2)) - 1]} {d.group(3)}"
    parts = re.split(r" ([123])\. Transportlīdzekļiem ", annex)
    if "Bezemisiju" not in annex:
        return write(out, valid_from, rows_2017(parts), "Autoceļu lietošanas nodevas likums, Annex 2 as worded by the amendments of 28 July 2017 (in force 22 August 2017): a time-based charge in euro for 1 day, 7 days, 30 days or a year, by maximum mass (3001-3500 kg, 3501-12000 kg, 12001 kg and over), axles (up to 3, or 4 and more, over 12 t) and EURO class (0-II, III, IV and better). The table keeps the 1-day rate. A fee, without VAT.")
    if not worded:
        sys.exit("Latvia: Annex 2's wording law (\"Pielikums <date>. likuma redakcijā\") not read")
    law = f"Autoceļu lietošanas nodevas likums, Annex 2 as worded by the amendments of {worded} (in force {since}): a time-based charge in euro for 1 day, 7 days, 30 days or a year, by maximum mass (3001-3500 kg, 3501-12000 kg, 12001 kg and over), axles (2 and 3, or 4 and more, over 12 t) and EURO class; zero-emission vehicles pay nothing. The table keeps the 1-day rate. A fee, without VAT."
    rows = rows_euro(parts)
    # The provision that holds back this annex's rates: the one whose day
    # is after the annex's (a later one may hold back a later annex).
    trans = t[t.find("Pārejas noteikumi"):]
    held_by = [h for h in HELD.finditer(trans) if h.group(4) in LV_MONTHS
               and f"{h.group(2)}-{LV_MONTHS[h.group(4)]:02d}-{int(h.group(3)):02d}" > valid_from]
    h = held_by[0] if held_by else None
    if h:
        later = f"{h.group(2)}-{LV_MONTHS[h.group(4)]:02d}-{int(h.group(3)):02d}"
        held = rows_euro(["", "1", " " + h.group(5)])
        until = f"{int(h.group(3))} {MONTHS_EN[LV_MONTHS[h.group(4)] - 1]} {h.group(2)}"
        end = (datetime.date.fromisoformat(later) - datetime.timedelta(days=1)).isoformat()
        # Zero-emission rows first, as rows_euro orders them, so each
        # class keeps its place (and id) in both tables.
        write(out, valid_from, sorted(held + [r for r in rows if r.get("max_kg") != 3500], key=lambda r: "co2_class" not in r),
              law + f" Transitional provision {h.group(1)} holds the annex's new rates for 3001-3500 kg back to {until}: until then that mass pays the provision's own rates, which this table uses.",
              valid_to=end)
        write(out, later, rows, law + f" For 3001-3500 kg the annex's rates apply from {until} (transitional provision {h.group(1)}).")
        return
    # A provision on annex 2 point 1 (3001-3500 kg) not read: its rates
    # may still apply, so nothing is built rather than the annex's.
    read_spans = [x.span() for x in HELD.finditer(trans) if x.group(4) in LV_MONTHS]
    for m in re.finditer(r"2\. pielikuma 1\. punkt", trans):
        near = trans[max(0, m.start() - 100):m.start() + 400]
        years = re.findall(r"(20\d\d)\. gada", near)
        if "3001 kilogram" in near and years and max(years) >= valid_from[:4] \
                and not any(a0 <= m.start() < b0 for a0, b0 in read_spans):
            sys.exit(f"Latvia: a transitional provision on 3001-3500 kg wasn't read: {near[:200]}")
    write(out, valid_from, rows, law)


def write(out, valid_from, rows, law, valid_to=None):
    tb = {
        "country": "LV", "currency": "EUR", "valid_from": valid_from,
        "name": "Latvian road user charge (autoceļu lietošanas nodeva)",
        "law": law,
        "sources": [{"title": "Autoceļu lietošanas nodevas likums, consolidated (likumi.lv)", "url": "https://likumi.lv/ta/id/185656-autocelu-lietosanas-nodevas-likums"}],
        "vehicles": "Goods vehicles and combinations from 3001 kg maximum mass",
        "min_kg": 3001,
        "tolled_roads": "The state main and regional road sections listed in Annex 1 of the law. Any use of them on a day needs that day's charge.",
        "per_day": True,
        "rows": rows,
    }
    if valid_to:
        tb["valid_to"] = valid_to
    os.makedirs(out, exist_ok=True)
    path = os.path.join(out, f"lv-{valid_from}.json")
    json.dump(tb, open(path, "w"), ensure_ascii=False, indent=1)
    print(path, len(rows), "rows")


if __name__ == "__main__":
    main(*sys.argv[1:])
