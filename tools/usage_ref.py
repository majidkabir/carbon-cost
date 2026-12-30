#!/usr/bin/env python3
"""Checks carbon-cost's stored-usage pricing against ORCT's reference calculator.

Usage: usage_ref.py <cases dir> <orct_calc.py> <tariffs/data>

Each case (written by `USAGE_REF_DIR=<dir> go test ./cost -run TestUsageIdentity`) is a usage
re-dated and priced by carbon-cost (POST /v1/carbon-cost/usage/price), the dataset files it names
and carbon-cost's statement. The reference calculator prices the same usage with the same files;
totals and lines must be the same decimals. At least 20 cases.
"""
import importlib.util
import json
import os
import sys
from decimal import Decimal


def load_calc(p):
    spec = importlib.util.spec_from_file_location("orct_calc", p)
    m = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(m)
    return m


def dec(s):
    return Decimal(str(s)).normalize()


def lines(st):
    return sorted((l["dataset"], l["charge"], l["currency"], dec(l["amount"])) for l in st.get("lines") or [])


def totals(st):
    return sorted((t["currency"], dec(t["amount"])) for t in st.get("totals") or [])


def main():
    cases, calc_path, data = sys.argv[1], sys.argv[2], sys.argv[3]
    calc = load_calc(calc_path)
    names = sorted(f for f in os.listdir(cases) if f.endswith(".json"))
    bad = []
    for n in names:
        case = json.load(open(os.path.join(cases, n)))
        docs = [json.load(open(os.path.join(data, f))) for f in case["files"]]
        ref = calc.calculate(docs, case["usage"])
        mine = case["statement"]
        why = []
        if totals(ref) != totals(mine):
            why.append("totals: reference %s, carbon-cost %s" % (totals(ref), totals(mine)))
        if lines(ref) != lines(mine):
            only_ref = [l for l in lines(ref) if l not in lines(mine)]
            only_cc = [l for l in lines(mine) if l not in lines(ref)]
            why.append("lines only the reference's %s, only carbon-cost's %s" % (only_ref[:3], only_cc[:3]))
        if bool(ref["complete"]) != bool(mine["complete"]):
            why.append("complete: reference %s (%s), carbon-cost %s" % (ref["complete"], ref.get("issues"), mine["complete"]))
        if why:
            bad.append("%s (%s): %s" % (n, ", ".join(case["files"]), "; ".join(why)))
    print("%d cases, %d differ" % (len(names), len(bad)))
    for b in bad:
        print("DIFF", b)
    if len(names) < 20:
        print("fewer than 20 cases")
        return 1
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
