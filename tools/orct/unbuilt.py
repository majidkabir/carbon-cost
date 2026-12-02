#!/usr/bin/env python3
"""The datasets in tariffs/data in force on a day that no data workflow
built in its last run: a builder that skipped them, quietly ("not
fetched; not built", a bot check's page in place of a source). Their
rates stay as published, unchecked against today's sources.

Usage: python3 tools/orct/unbuilt.py tariffs/data built.txt [day]
  built.txt: the workflows' dataset files (cc/name.orct.json), a line each.
Prints an ::error for each and exits 1 when there is one.
"""
import datetime
import json
import os
import sys


def unbuilt(data, built, day):
    idx = json.load(open(os.path.join(data, "index.json"), encoding="utf-8"))
    return sorted(e["file"] for e in idx["datasets"] if (not e.get("valid_to") or e["valid_to"] >= day) and e["file"] not in built)


def main(data, built_path, day=None):
    day = day or datetime.date.today().isoformat()
    built = {l.strip() for l in open(built_path, encoding="utf-8") if l.strip()}
    miss = unbuilt(data, built, day)
    for p in miss:
        print(f"::error title=Not built: {p}::in force on {day}, but no data workflow built it in its last run (its builder skipped it: a source not fetched?)")
    return 1 if miss else 0


if __name__ == "__main__":
    sys.exit(main(*sys.argv[1:]))
