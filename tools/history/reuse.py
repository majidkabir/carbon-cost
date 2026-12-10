"""Keeps copies from the last run. For each history source this run
failed to fetch (any status but 200), the copy the last run fetched from
the same URL (in prev/, from the history-out branch) is used, with its
manifest entry marked reused: an Internet Archive capture never changes,
and the archive and some law portals (wetten.overheid.nl) at times refuse
the workflow's requests.

Usage: python3 reuse.py tools/history/sources.json out/ prev/

Before the fetch, "python3 reuse.py todo sources.json prev/ todo.json"
writes the sources less those Wayback copies the last run has, so the
fetch doesn't ask the archive for them again."""
import datetime, glob, json, os, re, shutil, sys

# A copy older than this, of a page that may change (not one Internet
# Archive capture), gets a warning: the source may have moved or closed.
STALE_DAYS = 14
CAPTURE = re.compile(r"web\.archive\.org/web/\d{14}id_/")

# A bot check's page in place of the source (Cloudflare's "Just a
# moment...", "One moment, please..." with a reload after 5 s), answered
# with 200: imt-ip.pt, naodos.gr, the Bosnian and Montenegrin motorways in
# November 2026.
BOT_TITLE = re.compile(rb"<title>\s*(?:Just a moment\.\.\.|One moment, please\.\.\.|Attention Required! \| Cloudflare)\s*</title>", re.I)


def bot_page(body):
    """Whether an answer is a bot check's page, not the source."""
    return len(body) < 65536 and bool(BOT_TITLE.search(body[:8192]))


def stale(entry, now):
    """Days since the copy was fetched, if it may be out of date."""
    try:
        t = datetime.datetime.strptime(entry.get("fetched", ""), "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=datetime.timezone.utc)
    except ValueError:
        return None
    days = (now - t).days
    return days if days > STALE_DAYS and not CAPTURE.search(entry.get("url", "")) else None


def same_source(asked, url):
    """Whether a copy asked of `asked` is the source at `url`: the same URL,
    or the same Overpass query asked of another instance (fetch.py asks the
    next one when the first doesn't answer, and records the one asked)."""
    if asked == url:
        return True
    a, b = asked.split("/api/interpreter?", 1), url.split("/api/interpreter?", 1)
    return len(a) == 2 and len(b) == 2 and a[1] == b[1]


def main(sources, out, prev, now=None):
    now = now or datetime.datetime.now(datetime.timezone.utc)
    srcs = json.load(open(sources, encoding="utf-8"))["sources"]
    ids = {s["id"]: s["url"] for s in srcs}
    expect = {s["id"]: s.get("expect", []) for s in srcs}
    man = json.load(open(os.path.join(out, "manifest.json")))
    try:
        old = {f["file"]: f for f in json.load(open(os.path.join(prev, "manifest.json")))["files"]}
    except FileNotFoundError:
        return
    cur = {f["file"]: f for f in man["files"]}
    for sid, url in ids.items():
        if any(f.startswith(sid + ".") and v.get("status") == 200 for f, v in cur.items()):
            continue
        hit = [v for f, v in old.items() if f.startswith(sid + ".") and v.get("status") == 200 and same_source(v.get("url", ""), url)]
        # Not a copy without what the source expects, nor a bot check's
        # page saved with 200: it would be kept run after run.
        held = lambda f: (lambda b: all(x.encode() in b for x in expect.get(sid, [])) and not bot_page(b))(open(os.path.join(prev, f), "rb").read())
        hit = [v for v in hit if os.path.exists(os.path.join(prev, v["file"])) and held(v["file"])]
        if not hit:
            continue
        for p in glob.glob(os.path.join(out, sid + ".*")):
            os.remove(p)
        for p in glob.glob(os.path.join(prev, sid + ".*")):
            shutil.copy(p, out)
        man["files"] = [f for f in man["files"] if not f["file"].startswith(sid + ".")] + [dict(hit[0], reused=True)]
        print("reused", sid, "fetched", hit[0].get("fetched", "?"))
        days = stale(hit[0], now)
        if days is not None:
            print(f"::warning title=reused {sid}::{hit[0]['url']} hasn't answered for {days} days; the copy of {hit[0]['fetched'][:10]} is used")
    json.dump(man, open(os.path.join(out, "manifest.json"), "w"), indent=1)


def todo(sources, prev, out):
    d = json.load(open(sources, encoding="utf-8"))
    try:
        old = {f["file"]: f for f in json.load(open(os.path.join(prev, "manifest.json")))["files"]}
    except FileNotFoundError:
        old = {}
    have = {s["id"] for s in d["sources"] if "web.archive.org/web/" in s["url"]
            and any(f.startswith(s["id"] + ".") and v.get("status") == 200 and v.get("url") == s["url"] for f, v in old.items())}
    d["sources"] = [s for s in d["sources"] if s["id"] not in have]
    json.dump(d, open(out, "w"), ensure_ascii=False, indent=1)
    print(len(have), "archived copies kept from the last run;", len(d["sources"]), "sources to fetch")


if __name__ == "__main__":
    if sys.argv[1] == "todo":
        todo(*sys.argv[2:])
    else:
        main(*sys.argv[1:])
