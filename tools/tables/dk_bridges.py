"""Builds the Storebælt and Øresund bridge table from the operators'
business price pages (fetch.py's dk-storebaelt.html and dk-oresund.html).

Usage: python3 dk_bridges.py fetched/ out-dir -> out-dir/dk-bridges-<year>-01-01.json

From 2027 Storebælt's prices come from its detailed price list for business
customers (fetch.py follows the page's "Download fuld prisliste" link:
dk-storebaelt-erhvervskunder-detaljeret-prisliste-<year>-dansk.txt, "Alle
priser er i DKK inkl. moms og er gældende fra d. 1. januar <year>"), checked
against the page's own table for that year; Øresund's from its prices page
(dk-oresund-priser.html), the part "fra 1. januar <year>". Without such a
list (the archived copies of 2024 and 2025) the page alone, as before.

Storebælt ("Priser for erhverv <year>", DKK including 25% VAT): trucks
up to 10 m, 10-20 m and over 20 m (up to bridge class 100), the
Eksprespris; the Grøn rabat percent from "spare N%". Øresund (DKK
excluding 25% VAT): the normal price in the payment plant and the
ØresundBUSINESS price for the first band of crossings, for vans of
6-9 m and for vehicles over 9 m.

The toll plazas' places are OpenStreetMap's (Storebælt toll booths at
Sprogø-Halsskov, Øresund bridge at Lernacken), fixed here.
"""
import html, json, os, re, sys


def text(path):
    t = html.unescape(open(path, encoding="utf-8", errors="replace").read())
    t = re.sub(r"<script.*?</script>|<style.*?</style>", " ", t, flags=re.S)
    # Some copies (May 2026) hold Storebælt's table as its cells' JSON:
    # keep each cell's value, in order.
    t = re.sub(r'"\s*\}(?:\s*\])?\s*,\s*(?:\[\s*)?\{\s*"rowIndex":\s*"\d+",\s*"columnIndex":\s*"\d+",\s*(?:"colspan":\s*"\d+",\s*)?"value":\s*"', " ", t)
    return re.sub(r"\s+", " ", re.sub(r"<[^>]+>", " ", t))


def kr(s):
    return int(s.replace(".", "").replace(" ", ""))


def price_list(fetched):
    """The newest detailed price list's year and its text, or (None, None)."""
    best = (None, None)
    for f in os.listdir(fetched):
        m = re.fullmatch(r"dk-storebaelt-erhvervskunder-detaljeret-prisliste-(\d{4})-dansk\.txt", f)
        if m and (best[0] is None or m.group(1) > best[0]):
            best = (m.group(1), re.sub(r"\s+", " ", open(os.path.join(fetched, f), encoding="utf-8").read()))
    return best


def from_list(year, pl, sb):
    """Storebælt's truck prices of year (DKK including VAT) from its price list:
    {key: (Ekspres, Grøn rabat)}, each the same in the page's table for year."""
    assert f"Priser for erhvervskunder i {year}" in pl, year
    assert f"Alle priser er i DKK inkl. moms og er gældende fra d. 1. januar {year}" in pl, year
    i = sb.find(f"Priser for erhvervskunder {year}")
    assert i >= 0, f"the page has no table for {year}"
    page = sb[i:].split("Download fuld prisliste")[0]
    rows = {}
    for label, page_label, key in (("Lastbil op til 10 m", "Op til 10 m Kort lastbil", "up to 10 m"),
                                   ("Lastbil 10-20 m", "10-20 m Lastbil med anhænger eller sættevogn", "10-20 m"),
                                   ("Lastbil over 20 m og op til broklasse 100", "Over 20 m Langt vogntog (op til broklasse 100)", "over 20 m")):
        # pdftotext keeps the PDF's thousands spaces ("1 039 kr.") and its
        # footnote marks ("broklasse 100 3 )").
        n = r"(\d+(?:[ .]\d{3})*) kr\."
        m = re.search(re.escape(label) + r"(?: \d+ ?\))? " + n + " " + n + " " + n, pl)
        assert m, label
        express, green, card = kr(m.group(1)), kr(m.group(2)), kr(m.group(3))
        w = re.search(re.escape(page_label) + r" ([\d.]+) kr\. ([\d.]+) kr\. ([\d.]+) kr\.", page)
        assert w and (kr(w.group(1)), kr(w.group(2)), kr(w.group(3))) == (express, green, card), (label, w and w.groups())
        # Trucks without the green discount pay Kort/kontant; the table's
        # undiscounted price is Ekspres, so the two must be the same.
        assert card == express, (label, express, card)
        rows[key] = (express, green)
    return rows


def oresund_year(fetched, year):
    """Øresund's business prices from 1 January year (DKK excluding 25% VAT)
    from its prices page: (van, truck) as the first band's (BUSINESS, normal)
    and (first van band, first truck band)."""
    ob = text(os.path.join(fetched, "dk-oresund-priser.html"))
    head = "Priser for erhvervskunder med personbil, varebil og lastbil "
    i = ob.find(f"{head}fra 1. januar {year}")
    if i < 0:
        # In December the year in force is the table "til og med 31. december".
        i = ob.find(f"{head}til og med 31. december {year}")
    assert i >= 0, f"Øresund: no business prices for {year}"
    part = ob[i:]
    end = part.find("Priser for bus")
    part = part[:end] if end > 0 else part
    assert "eksklusiv 25% moms" in part
    van = re.search(r"Varebil \(6-9m\) 1-(\d+) (\d+) DKK (\d+) DKK", part)
    truck = re.search(r"Lastbil, Varebil \(over 9m\) 1-(\d+) (\d+) DKK (\d+) DKK", part)
    return van, truck


def main(fetched, out):
    sb = text(os.path.join(fetched, "dk-storebaelt.html"))
    year, pl = price_list(fetched)
    if year:
        return build(out, year, from_list(year, pl, sb), sb, oresund_year(fetched, year), True)
    # Until 2025 the page read "Prisliste <year>" with the list price, then
    # the green price; from 2026 "Priser for erhverv <year>" with the green
    # price, then the Eksprespris.
    new = re.search(r"Priser for erhverv (\d{4})", sb)
    year = (new or re.search(r"Prisliste (\d{4})", sb)).group(1)
    assert "inkl. 25 % moms" in sb
    rows = {}
    last = "Lastbil over 20 m og op til broklasse 100" if new else "Lastbil over 20 m og op til 100 t"
    for label, key in (("Lastbil op til 10 m", "up to 10 m"), ("Lastbil 10-20 m", "10-20 m"), (last, "over 20 m")):
        m = re.search(re.escape(label) + r"(?: \d)? ([\d.]+) kr\. ([\d.]+) kr\.", sb)
        green, price = (kr(m.group(1)), kr(m.group(2))) if new else (kr(m.group(2)), kr(m.group(1)))
        rows[key] = (price, green)
    if os.path.exists(os.path.join(fetched, "dk-oresund-priser.html")):
        # Øresund's trucks page no longer gives prices (November 2026); its
        # prices page does, by year.
        return build(out, year, rows, sb, oresund_year(fetched, year), False, True)
    ob = text(os.path.join(fetched, "dk-oresund.html"))
    # Until 2025: "eksklusiv moms", prices without "DKK", "(över 9m)".
    assert "eksklusiv 25% moms" in ob or "Priserne er pr. tur og eksklusiv moms" in ob
    van = re.search(r"Varebil \(6-9m\) (1-(\d+)) (\d+)(?: DKK)? (\d+)(?: DKK)?", ob)
    truck = re.search(r"Lastbil, Varebil \([oö]ver 9m\) (1-(\d+)) (\d+)(?: DKK)? (\d+)(?: DKK)?", ob)
    build(out, year, rows, sb, (_Band(van), _Band(truck)), False)


class _Band:
    """The old page's first band, read like oresund_year's: group(1) the band's
    last crossing, group(2) the BUSINESS price, group(3) the normal price."""

    def __init__(self, m):
        self.m = m

    def group(self, i):
        return self.m.group(i + 1)


def build(out, year, rows, sb, oresund, from_price_list, oresund_prices_page=None):
    """The table for year: Storebælt's rows {key: (Ekspres incl. VAT, green
    incl. VAT)}, Øresund's (van, truck) first bands."""
    van, truck = oresund
    p = {}
    for key, (price, green) in rows.items():
        # Danish VAT is 25% (momsloven § 33): the prices here exclude it.
        p[key] = price / 1.25
        p[key + " green"] = green
    pct = int(re.search(r"spare (\d+) ?% på turen over Storebæltsbroen", sb).group(1))
    for k in ("up to 10 m", "10-20 m", "over 20 m"):
        # The green price on the page is the express price less the discount.
        assert abs(p[k] * 1.25 * (1 - pct / 100) - p[k + " green"]) <= 1, k
    first_van, first_truck = van.group(1), truck.group(1)
    sb_source = ({"title": f"Storebælt: detailed price list for business customers {year} (prices including VAT, from 1 January {year})",
                  "url": "https://storebaelt.dk/priser-rabatter/erhverv/"} if from_price_list else
                 {"title": f"Storebælt: prices for business customers {year}", "url": "https://storebaelt.dk/priser-rabatter/erhverv/"})
    ob_source = ({"title": f"Øresundsbron: prices for business customers {'in' if oresund_prices_page else 'from 1 January'} {year}", "url": "https://www.oresundsbron.com/da/erhverv/priser"}
                 if (oresund_prices_page or from_price_list) else {"title": "Øresundsbron: prices for trucks and vans (business)", "url": "https://www.oresundsbron.com/da/erhverv/lastbil"})
    t = {
        "country": "DK", "currency": "DKK", "valid_from": f"{year}-01-01", "valid_to": f"{year}-12-31", "crossings": True,
        "name": "Storebælt and Øresund bridge tolls",
        "law": f"Fixed price per crossing by vehicle length, on top of the km-based vejafgift: Storebælt (A/S Storebælt) and Øresund (Øresundsbro Konsortiet) price lists for {year}.",
        "sources": [sb_source, ob_source],
        "vehicles": "Vehicles over 3.5 t, by length", "min_kg": 3501,
        "tolled_roads": "The Storebælt bridge (E20 Funen-Zealand) and the Øresund bridge (E20 Copenhagen-Malmö).",
        "closed_systems": [
            {"name": "Storebælt bridge",
             "law": f"Storebæltsforbindelsen: prices set by the transport minister (lov om Sund & Bælt Holding A/S); A/S Storebælt's business price list {year}, DKK including 25% VAT, here excluding it. Green discount (Grøn rabat) {pct}% for EURO VI and electric or hydrogen trucks on a Storebælt Erhverv agreement paying automatically.",
             "groups": [{"name": "up to 10 m", "min_kg": 3501, "min_length_m": 0, "max_length_m": 10},
                        {"name": "10-20 m", "min_kg": 3501, "min_length_m": 10, "max_length_m": 20},
                        {"name": "over 20 m", "min_kg": 3501, "min_length_m": 20}],
             "stations": [{"name": "Storebælt", "points": [{"name": "booth", "lat": 55.34993, "lon": 11.10876}, {"name": "booth", "lat": 55.34967, "lon": 11.10882}]}],
             "prices": {"Storebælt|Storebælt": {k: round(p[k], 2) for k in ("up to 10 m", "10-20 m", "over 20 m")}},
             "discounts": [{"name": "Grøn rabat", "etc": True, "euro": [6], "co2_class": [5], "percent": pct}]},
            {"name": "Øresund bridge",
             "law": f"Øresundsbron: Øresundsbro Konsortiet's business prices per crossing, DKK excluding 25% VAT; with ØresundBUSINESS (etc) the price for the first {int(first_truck):,} crossings a year by a truck over 9 m ({truck.group(2)} DKK) or the first {int(first_van):,} by a van of 6-9 m ({van.group(2)} DKK).",
             "groups": [{"name": "up to 9 m", "min_kg": 3501, "max_length_m": 9}, {"name": "over 9 m", "min_kg": 3501, "min_length_m": 9}],
             "stations": [{"name": "Øresundsbron", "points": [{"name": "bridge", "lat": 55.57047, "lon": 12.84879}, {"name": "bridge", "lat": 55.57027, "lon": 12.84989}]}],
             "prices": {"Øresundsbron|Øresundsbron": {"up to 9 m": int(van.group(3)), "over 9 m": int(truck.group(3))}},
             "etc_prices": {"Øresundsbron|Øresundsbron": {"up to 9 m": int(van.group(2)), "over 9 m": int(truck.group(2))}}},
        ],
    }
    os.makedirs(out, exist_ok=True)
    path = os.path.join(out, f"dk-bridges-{year}-01-01.json")
    json.dump(t, open(path, "w"), ensure_ascii=False, indent=1)
    print(path)


if __name__ == "__main__":
    main(*sys.argv[1:])
