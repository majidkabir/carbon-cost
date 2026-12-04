"""Denmark's tolled road segments from the vejafgift law's annex 1.

Usage: python3 dk_network.py law.txt > dk-network.json

law.txt: `pdftotext -layout` of the law (Lov om vejafgift, LBK nr. 647 af
28/05/2025, from Retsinformation). Annex 1 (Bilag 1, "Vejsegmenter af
vejnettet og disses længde i meter") lists every tolled segment: its ID,
municipality, road type (Kommunevej, Statsvej), environmental zone (the
zone's name where the zone surcharge of § 4 stk. 6 applies, else "Ikke
miljøzone"), its length in metres (what the toll charges, § 4 stk. 2)
and the coordinates of its start and end. The ID's segment number (5
digits) wraps, wholly or in part, to the next line of the text.

The output: {"law", "segments": [[id, road type, zone ("" none),
metres, start lat, start lon, end lat, end lon], ...]}, one segment a
line, in the annex's order.
"""
import json
import re
import sys

ROW = re.compile(r"^(\d+_\d+_)(\d*)\s+(\S.*?)\s+(Kommunevej|Statsvej)\s+(\S.*?)\s+(\d+)\s+"
                 r"(\d\d\.\d{5})\s+(\d\d?\.\d{5})\s+(\d\d\.\d{5})\s+(\d\d?\.\d{5})\s*$")
NUM = re.compile(r"^\s*(\d+)(?:\s|$)")


def parse(text):
    lines = text.splitlines()
    start = next((i for i, l in enumerate(lines) if "Vejsegmenter af vejnettet og disses længde i meter" in l), None)
    if start is None:
        sys.exit("no annex 1 (Vejsegmenter af vejnettet og disses længde i meter)")
    segs, i = [], start
    while i < len(lines):
        m = ROW.match(lines[i].strip())
        i += 1
        if not m:
            continue
        sid = m.group(1) + m.group(2)
        if len(m.group(2)) < 5:
            # The ID's segment number (5 digits) wraps: its rest starts the
            # next text line (a page break may come between).
            j = i
            while j < len(lines) and j < i + 6 and not NUM.match(lines[j]):
                j += 1
            rest = NUM.match(lines[j]).group(1) if j < len(lines) and NUM.match(lines[j]) else ""
            if len(m.group(2)) + len(rest) != 5:
                sys.exit(f"{sid}: no 5-digit segment number")
            sid += rest
            i = j + 1
        zone = m.group(5)
        zone = "" if zone == "Ikke miljøzone" else zone
        segs.append([sid, m.group(4), zone, int(m.group(6))] + [float(m.group(k)) for k in (7, 8, 9, 10)])
    return segs


def check(segs):
    ids = [s[0] for s in segs]
    if len(set(ids)) != len(ids):
        sys.exit("an ID twice")
    for s in segs:
        if not (54.5 <= s[4] <= 57.8 and 54.5 <= s[6] <= 57.8 and 8 <= s[5] <= 15.3 and 8 <= s[7] <= 15.3):
            sys.exit(f"{s[0]}: not in Denmark")
    km = sum(s[3] for s in segs) / 1000
    # About 10,900 km: the state roads (about 4,600) and parts of the
    # municipal ones (Transportministeriet, 25 March 2025).
    if len(segs) < 20000 or not 10000 <= km <= 12000:
        sys.exit(f"{len(segs)} segments, {km:.0f} km: not the whole annex")


if __name__ == "__main__":
    segs = parse(open(sys.argv[1], encoding="utf-8").read())
    check(segs)
    out = {"law": "Lov om vejafgift, LBK nr. 647 af 28/05/2025, bilag 1", "segments": segs}
    sys.stdout.write("{\"law\": " + json.dumps(out["law"], ensure_ascii=False) + ", \"segments\": [\n"
                     + ",\n".join(json.dumps(s, ensure_ascii=False) for s in segs) + "\n]}\n")
