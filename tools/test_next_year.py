"""Tests that the builders still give valid tables when the year turns:
nothing in them may hold a year or a yearly rate written in.

- HU (tables/hu.py): the EUR/HUF rate of the external-cost charge follows
  209/2013 § 3/A on any ECB history: kept while October's first working
  day's rate is within 5%, replaced from the next 1 January when not.
- FR (fr/build.py): the tariff periods run from the 1 February of the
  newest documents' tariff year to the next 31 January, whatever year.

Usage: python3 tools/test_next_year.py
"""
import contextlib, csv, io, json, os, shutil, sys, tempfile

here = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(here, "tables"))
sys.path.insert(0, os.path.join(here, "fr"))
import hu  # noqa: E402
import build as fr  # noqa: E402
import gr  # noqa: E402


def test_hu():
    d = tempfile.mkdtemp()
    hu.ECB = os.path.join(d, "ecb.csv")
    rows = [("2024-10-01", 397.83), ("2025-10-01", 388.70), ("2026-10-01", 367.18), ("2027-10-01", 370.0), ("2028-10-02", 400.0)]
    with open(hu.ECB, "w") as f:
        f.write("date,CHF,HUF\n" + "".join(f"{day},0.94,{r}\n" for day, r in rows))
    want = {"2026-12-31": 388.60, "2027-01-01": 367.18, "2028-06-01": 367.18, "2029-01-01": 400.0}
    got = {day: hu.eur_huf(day)[0] for day in want}
    os.remove(hu.ECB)
    os.rmdir(d)
    assert got == want, got


def test_fr():
    d = tempfile.mkdtemp()
    pairs = os.path.join(d, "pairs.csv")
    for year in (2026, 2027, 2031):
        with open(pairs, "w", newline="") as f:
            w = csv.writer(f)
            w.writerow(["url", "valid_from"])
            w.writerows([["a", f"{year - 1}-02-01"], ["b", f"{year}-02-01"], ["c", f"{year}-05-01"], ["d", ""]])
        tables = []
        real, fr.main = fr.main, lambda *a: tables.append((os.path.basename(a[3]), a[5]))
        try:
            fr.periods(pairs, None, None, d)
        finally:
            fr.main = real
        want = [(f"fr-{year}-02-01.json", f"{year}-04-30"), (f"fr-{year}-05-01.json", f"{year + 1}-01-31")]
        assert tables == want, (year, tables)
    os.remove(pairs)
    os.rmdir(d)


def test_fr_stale():
    """No table for a tariff year an operator's document doesn't reach:
    its prices would be the last year's."""
    d = tempfile.mkdtemp()
    pairs, stations = os.path.join(d, "pairs.csv"), os.path.join(d, "stations.json")
    json.dump({n: [{"gare": n, "lat": 48 + i, "lon": 2.0}] for i, n in enumerate("ABCD")}, open(stations, "w"))
    for y_from, y_read, wrote in (("2026-02-01", "", False), ("2026-02-01", "2027-03-01", True), ("2027-02-01", "", True), ("", "2026-11-04", False)):
        with open(pairs, "w", newline="") as f:
            w = csv.writer(f)
            w.writerow(["operator", "document", "url", "sha256", "valid_from", "entry", "exit", "class3", "class4", "read_on"])
            w.writerow(["X", "x.pdf", "x", "0" * 64, "2027-02-01", "A", "B", "12", "18", ""])
            w.writerow(["Y", "y.txt", "y", "1" * 64, y_from, "C", "D", "6", "9", y_read])
        out = os.path.join(d, "fr-2027-02-01.json")
        with contextlib.redirect_stdout(io.StringIO()) as said:
            fr.periods(pairs, stations, None, d)
        assert os.path.exists(out) == wrote and ("::warning" in said.getvalue()) != wrote, (y_from, y_read, said.getvalue())
        if wrote:
            os.remove(out)
    for f in (pairs, stations):
        os.remove(f)
    os.rmdir(d)


def test_gr():
    """Greece's year is the one its dated pages give; when they disagree
    (one has next year's prices, another not yet: Attiki Odos's new
    article not in sources.json yet), the build stops."""
    d = tempfile.mkdtemp()
    real, gr.BROWSER = gr.BROWSER, d
    try:
        for aegean, want in (("2027", "2027"), ("2026", None)):
            for sid, text in (("olympia", "Όπως ισχύουν από 01/01/2027"), ("aegean", f"Έναρξη ισχύος του τρέχοντος τιμοκαταλόγου 01 Ιανουαρίου {aegean} – 00:01"),
                              ("attiki", "Νέα Αττική Οδός: Τιμαριθμική προσαρμογή διοδίων τελών 2027")):
                open(os.path.join(d, f"gr-{sid}.html"), "w", encoding="utf-8").write(f"<html><p>{text}</p></html>")
            try:
                got = gr.year_of(d)
            except SystemExit:
                got = None
            assert got == want, (aegean, got)
        # Attiki Odos from its Chrome copy (gr-attiki.html not fetched).
        os.remove(os.path.join(d, "gr-attiki.html"))
        open(os.path.join(d, "gr-attiki.txt"), "w", encoding="utf-8").write("# read in Chrome\nΗ «Νέα Αττική Οδός Παραχώρηση Α.Ε.» ανακοινώνει ότι το 2027 και σύμφωνα με το άρθρο 18.4.1\n")
        open(os.path.join(d, "gr-aegean.html"), "w", encoding="utf-8").write("<p>Έναρξη ισχύος του τρέχοντος τιμοκαταλόγου 01 Ιανουαρίου 2027 – 00:01</p>")
        assert gr.price_year(d) == "2027"
        open(os.path.join(d, "gr-attiki.txt"), "w", encoding="utf-8").write("# read in Chrome\nΗ «Νέα Αττική Οδός Παραχώρηση Α.Ε.» ανακοινώνει ότι το 2026 και\n")
        try:
            gr.price_year(d)
            raise AssertionError("Attiki's Chrome copy of 2026 among 2027's pages")
        except SystemExit:
            pass
    finally:
        gr.BROWSER = real
        for f in os.listdir(d):
            os.remove(os.path.join(d, f))
        os.rmdir(d)


def test_fr_read_on():
    """The day each FR page was read, from its capture, as parse.py writes
    it to pairs.csv (build.py's in_force_to goes by it), and how long it
    keeps a page's tariffs: to the end of the tariff year, or 92 days after
    it was read where that is later than its own tariff year's end, not
    past the read's."""
    import parse
    for name in ("alicorne", "alis", "ccise"):
        raw = open(os.path.join(here, "fr", "browser", name + ".txt"), encoding="utf-8").read()
        assert parse.read_day(parse.browser_head(raw)) == "2026-11-04", name
    cases = [({"valid_from": "2025-02-01", "read_on": "2026-11-04"}, "2027-01-31"),
             ({"valid_from": "", "read_on": "2026-11-04"}, "2027-01-31"),
             ({"valid_from": "2026-05-01", "read_on": "2027-02-10"}, "2027-05-13"),
             ({"valid_from": "2026-02-01", "read_on": ""}, "2027-01-31"),
             ({"valid_from": "", "read_on": ""}, "")]
    for r, want in cases:
        assert fr.in_force_to(r) == want, (r, fr.in_force_to(r), want)


def test_es():
    """Spain's Ministry tables: the newest year sources.json has, not one
    written in."""
    import es_ap53, es_ap68, es_stretch
    real = es_stretch.source_years
    es_stretch.source_years = lambda key, since="0": ["2025", "2026", "2027"]
    try:
        d = tempfile.mkdtemp()
        # (AP-68's builder reads its concession's end first.)
        open(os.path.join(d, "es-ap68-concession-end.txt"), "w", encoding="utf-8").write(
            "se gestiona, actualmente y hasta el 10 de noviembre de 2026, a través de un contrato de concesión ... Madrid, 23 de febrero de 2026")
        for b, key in ((es_ap53, "ap53"), (es_ap68, "ap68")):
            try:
                b.main(d, d)
            except FileNotFoundError as e:
                assert f"es-min-{key}-2027.txt" in str(e), (key, e)
            else:
                raise AssertionError(key)
        os.remove(os.path.join(d, "es-ap68-concession-end.txt"))
        os.rmdir(d)
    finally:
        es_stretch.source_years = real


def test_sources_missing():
    """A source a table needs, missing: the build stops (AP-68's concession
    end, London's bank holidays), and London's other zone is still built."""
    import es_ap68, gb_london
    d = tempfile.mkdtemp()
    # Without the workflow's copy, the one read in Chrome gives the end.
    assert es_ap68.concession_end(d) == ("2026-11-10", "2026-02-23"), es_ap68.concession_end(d)
    real_browser, es_ap68.BROWSER = es_ap68.BROWSER, d
    try:
        es_ap68.main(d, d)
        raise AssertionError("AP-68 built without its concession's end")
    except SystemExit:
        pass
    finally:
        es_ap68.BROWSER = real_browser
    for f in ("gb-tfl-cc.html", "gb-gazette-cc-2026.html", "gb-london-ccz-osm.json"):
        open(os.path.join(d, f), "w").write("")
    lez = []
    real, gb_london.lez = gb_london.lez, lambda *a: lez.append(1)
    try:
        with contextlib.redirect_stdout(io.StringIO()):
            gb_london.main(d, d)
        raise AssertionError("London built without GOV.UK's bank holidays")
    except SystemExit:
        assert lez == [1], "the LEZ wasn't built"
    finally:
        gb_london.lez = real
    # A crash in one zone's build (an empty OSM answer) doesn't stop the other.
    lez.clear()
    real_ccz, gb_london.ccz = gb_london.ccz, lambda *a: json.loads("")
    gb_london.lez = lambda *a: lez.append(1)
    try:
        with contextlib.redirect_stdout(io.StringIO()):
            gb_london.main(d, d)
        raise AssertionError("London built with a crash")
    except SystemExit:
        assert lez == [1], "the LEZ wasn't built after the Congestion Charge crashed"
    finally:
        gb_london.ccz, gb_london.lez = real_ccz, real
    # GOV.UK's page fetched but no longer saying a weekend's bank holiday moves.
    open(os.path.join(d, "gb-bank-holidays.html"), "w").write("<p>Bank holidays</p>")
    try:
        gb_london.ccz(d, d)
        raise AssertionError("London built without GOV.UK's substitute day")
    except SystemExit as e:
        assert "GOV.UK" in str(e), e
    for f in os.listdir(d):
        os.remove(os.path.join(d, f))
    os.rmdir(d)
    # An open table lists the substitute days to 2099; a closed one its own years.
    assert gb_london.substitute_years("2030-03-04", None) == (2030, 2099) and gb_london.substitute_years("2026-01-02", "2030-03-03") == (2026, 2030)


def test_check_browser_fr():
    """An FR page read 2027-02-10 is kept by build.py to 2027-05-13 (92 days
    past its tariff year); check_browser asks for it two weeks before. (A
    page kept only to its tariff year's end, 31 January, is asked for at
    the latest from 1 February, the day the new tariffs come.)"""
    import check_browser
    keep = fr.in_force_to({"valid_from": "", "read_on": "2027-02-10"})
    import datetime
    due = datetime.date.fromisoformat(keep) + datetime.timedelta(days=1 - 14)  # 14 days before the first day not kept
    d = tempfile.mkdtemp()
    os.makedirs(os.path.join(d, "browser"))
    open(os.path.join(d, "browser", "x.txt"), "w").write("# read 2027-02-10 in a browser\n")
    real = check_browser.FR
    check_browser.FR = d
    try:
        for day, warn in ((due - datetime.timedelta(days=1), False), (due, True)):
            with contextlib.redirect_stdout(io.StringIO()) as said:
                check_browser.main(day.isoformat())
            assert ("::warning title=tools/fr/browser/x.txt" in said.getvalue()) == warn, (day, [l for l in said.getvalue().splitlines() if "x.txt" in l])
    finally:
        check_browser.FR = real
        os.remove(os.path.join(d, "browser", "x.txt"))
        os.rmdir(os.path.join(d, "browser"))
        os.rmdir(d)


def test_reuse_expect():
    """A failed fetch reuses the last run's copy only if it holds what the
    source expects: a bot check's page saved with 200 (IMT's, 29 November
    2026) isn't kept run after run; and pt.py stops on such a page."""
    sys.path.insert(0, os.path.join(here, "history"))
    import reuse, pt
    for body, kept in (("<p>Taxas de Portagem de 2026</p>", True), ("<script>setTimeout(reload, 5000)</script>", False)):
        d = tempfile.mkdtemp()
        out, prev = os.path.join(d, "out"), os.path.join(d, "prev")
        os.makedirs(out), os.makedirs(prev)
        src = os.path.join(d, "sources.json")
        json.dump({"sources": [{"id": "pt-imt-taxas", "url": "u", "expect": ["Taxas de Portagem de"]}]}, open(src, "w"))
        json.dump({"files": [{"file": "pt-imt-taxas.html", "url": "u", "status": 0}]}, open(os.path.join(out, "manifest.json"), "w"))
        json.dump({"files": [{"file": "pt-imt-taxas.html", "url": "u", "status": 200, "fetched": "2026-11-28T09:00:00Z"}]}, open(os.path.join(prev, "manifest.json"), "w"))
        open(os.path.join(prev, "pt-imt-taxas.html"), "w").write(body)
        with contextlib.redirect_stdout(io.StringIO()):
            reuse.main(src, out, prev)
        assert os.path.exists(os.path.join(out, "pt-imt-taxas.html")) == kept, body
        if not kept:
            open(os.path.join(out, "pt-imt-taxas.html"), "w").write(body)
            try:
                with contextlib.redirect_stdout(io.StringIO()):
                    pt.main(out, out)
                raise AssertionError("pt.py built from a bot check's page")
            except SystemExit as e:
                assert "Taxas de Portagem" in str(e), e
        import shutil
        shutil.rmtree(d)

    # A bot check's page (Cloudflare's, naodos.gr's "One moment, please...")
    # isn't reused either, nor taken by fetch.py.
    bot = b"<html><head><title>One moment, please...</title></head><body><script>setTimeout(window.location.reload(),5000)</script></body></html>"
    assert reuse.bot_page(bot) and reuse.bot_page(b"<!DOCTYPE html><title>Just a moment...</title>") and not reuse.bot_page(b"<title>Cennik</title><script src=/cdn-cgi/challenge-platform/x.js></script>")
    import fetch
    sleep, fetch.time.sleep = fetch.time.sleep, lambda s: None
    try:
        fetch.checked({"id": "gr-neaodos"}, 200, bot, lambda: (200, bot))
        raise AssertionError("fetch.py took a bot check's page")
    except RuntimeError as e:
        assert "bot check" in str(e), e
    finally:
        fetch.time.sleep = sleep
    assert fetch.checked({"id": "x"}, 200, b"<title>Tarifa</title>", lambda: (200, b""))[1] == b"<title>Tarifa</title>"


def test_ch_exempt_until():
    """CH and LI end where electric trucks start to pay part of the LSVA:
    the last year of 100 percent in the SVAG's amendment of 2 October 2026
    (Art. 8b para. 2), not a year written in."""
    sys.path.insert(0, os.path.join(here, "history"))
    import build_ch
    # As pdftotext gives fedlex's layout, a word split at a line's end.
    text = lambda pcts: ("Bundesgesetz über die Schwerverkehrsabgabe Änderung vom 2. Oktober 2026 Art. 8b Reduzierter Tarif 1 ... schwere Motorfahrzeuge, die batterieelektrisch oder mit Wasserstoff- brennstoffzellen angetrieben werden 2 "
                         + " ".join(f"{'abcdefg'[i]}. {2029 + i}: {p} Prozent;" for i, p in enumerate(pcts)))
    keep = build_ch.pdf_text
    d = tempfile.mkdtemp()
    open(os.path.join(d, "ch-svag-2026-10-02.pdf"), "w").write("%PDF-1.7")
    try:
        for pcts, want in (((100, 100, 70, 50, 30, 20, 10), "2030-12-31"), ((100, 100, 100, 50, 30, 20, 10), "2031-12-31"), ((100, 90, 100, 50, 30, 20, 10), "2029-12-31")):
            build_ch.pdf_text = lambda p, pcts=pcts: text(pcts)
            assert build_ch.exempt_until(d) == want, (pcts, build_ch.exempt_until(d))
        build_ch.pdf_text = lambda p: text((100, 100, 70))
        try:
            build_ch.exempt_until(d)
            raise AssertionError("3 years read as Art. 8b's")
        except SystemExit:
            pass
        # Not fetched, or an error page in its place: a stop that says so
        # (it was pdftotext's traceback).
        for page in (None, "<html>403 Forbidden</html>"):
            e2 = tempfile.mkdtemp()
            if page:
                open(os.path.join(e2, "ch-svag-2026-10-02.pdf"), "w").write(page)
            try:
                build_ch.exempt_until(e2)
                raise AssertionError("no PDF, no stop")
            except SystemExit as e:
                assert "wasn't fetched" in str(e), e
            shutil.rmtree(e2)
    finally:
        build_ch.pdf_text = keep
        shutil.rmtree(d)


def test_scandlines_new_year():
    """Scandlines' tariffs page links a new year's tariffs (2027: named
    Freight_Tariffs_2027_...): a month of that year isn't built on the older
    year's "until recall" tariff when the new one wasn't fetched or read,
    two small units tariffs of a year that disagree leave it unread, an
    unread year doesn't stop a later year that was read, and a month before
    it ends the day before it."""
    import scandlines as scl
    page = ("Scandlines_Freight_Tariff_2026_Germany_Denmark_10m_2026_01_01_until_recall_6a109ca4de.pdf "
            "Freight_Tariffs_2027_DE_DK_Lorry_10m_26m_88adfe8c11.pdf Freight_Tariffs_2027_small_units_up_to_9m_4f65da0fec.pdf")
    ed = lambda f, d: (f, None, d)  # noqa: E731
    eds = {"std": [ed("2026-01-01", 1)], "transit": [], "small": [ed("2026-01-01", [1])], "oresund": []}
    starts, unread = scl.tariff_years(page, eds, set())
    assert starts == ["2026-01-01", "2027-01-01"] and unread == {"2027-01-01"}, (starts, unread)
    assert scl.unread_cut("2027-01-01", None, starts, unread) == ("2027-01-01", None)
    assert scl.unread_cut("2026-12-01", None, starts, unread) == (None, "2026-12-31")
    assert scl.unread_cut("2026-11-01", "2026-11-30", starts, unread) == (None, "2026-11-30")
    eds = {"std": [ed("2026-01-01", 1), ed("2027-01-01", 2)], "transit": [], "small": [ed("2026-01-01", [1]), ed("2027-01-01", [2]), ed("2027-01-01", [3])], "oresund": []}
    starts, unread = scl.tariff_years(page, eds, set())
    assert unread == {"2027-01-01"} and all(f[:4] == "2026" for k in eds for f, _, _ in eds[k]), (unread, eds)
    eds = {"std": [ed("2026-01-01", 1), ed("2027-01-01", 2)], "transit": [], "small": [ed("2026-01-01", [1]), ed("2027-01-01", [2]), ed("2027-01-01", [2])], "oresund": []}
    assert scl.tariff_years(page, eds, set())[1] == set()
    starts, unread = scl.tariff_years(page + " Freight_Tariffs_2028_DE_DK_x_1234567890.pdf", {"std": [ed("2028-01-01", 3)], "transit": [], "small": [ed("2028-01-01", [3])], "oresund": []}, {"2027"})
    assert unread >= {"2027-01-01"} and "2028-01-01" not in unread and scl.unread_cut("2028-01-01", None, starts, unread)[0] is None, (starts, unread)


if __name__ == "__main__":
    test_hu()
    test_fr()
    test_fr_stale()
    test_gr()
    test_fr_read_on()
    test_es()
    test_sources_missing()
    test_check_browser_fr()
    test_reuse_expect()
    test_ch_exempt_until()
    test_scandlines_new_year()
    print("test_next_year: ok")
