# Review of a change

Every change gets, before it is pushed, a review for each area it touches,
by a reviewer who didn't write it, against that area's list below. A
finding counts only with evidence: a request whose result is wrong, a
document the code contradicts, or committed data off its source or the
law's figures. Each mistake that gets past a review becomes a test and a
line here, so the next change is checked for it.

A finding is fixed only if all three hold, else it goes to README's
"Things to know" as a known limit, not into code:
1. it breaks a rule below, on real input: what Sootcase or this tool
   produces, or a file as people edit it, not a shape neither makes;
2. it changes what the user gets: an amount, an emission, or whether
   something is said missing;
3. it is written first as a failing test (or a corpus case) the fix makes
   pass.
A review round is done when it has no such finding; the next round is
for the next change, not the same code again.
Where input can't be read without guessing, it is refused or reported
missing, never guessed (2 December 2026). Rules over all the data run in
CI (TestFerryCorpus: every pair of ports a fare table prices and every
ferries/data crossing both ways, with and without ferries/data, a truck
and a van, and between long roads whose km drift; a fare or a fare
missing of any kind, never both nor neither, free crossings neither); a
change keeps them green.

## Pricing (cost, rates, fuel, ferries, bans, fx)

- An input can be missing or partial (a diesel price, a day count, a
  route, emissions): the result says so (`missing`, `complete`, a null),
  and nothing built on it counts it as free or as one.
- A note, or a missing charge's text, never asks for what the request
  gives.
- What depends on an input not given (the departure time, a table's day
  basis, the route's positions) is taken over every value it can take,
  not one or two samples (every departure minute, so DST days too); the
  test case enters the country mid-trip. What stands for the input (a
  departure of 00:00 for the charges by the day) is the same in every
  country of the trip; a change to how an untimed trip is timed is
  checked against lapsed() and an origin whose time zone is ahead.
- The request and its result are in `TestInvariants` (cost); a new class
  of mistake is a new invariant there.
- A part of the trip no table matches (a crossing ferries/data doesn't
  know) is missing, not free; a "days unknown" or "needs time" is only
  where another count or hour would cost something else.
- A ferry part is placed only by Sootcase's ferry sections (or a
  crossing's terminals where a leg has none), never inferred from km;
  not placed, its fare is missing.
- A part counts as priced only by what pricing did on it (a ticket over
  it), never by geometry alone (ports near the route); each ferry part
  has a fare line or a fare missing, never both nor neither, for a van,
  long trucks and on days before and after its table too, with
  Sootcase's parts as it gives them (its ferries alone, not the road).
- What a price already holds (the CO2 tax in a diesel price) is taken on
  the price's own day, not the trip's.

## API, CLI and documents

- A behaviour is described the same in the README, the doc comments
  (openapi.json is built from them), `--help` and the web page; the change
  updates every one.
- A document that says how to call something has a test that calls it so.
- An input format a change accepts is accepted everywhere the value goes
  in (a flag, a CSV cell, every list that holds such a value, the page),
  what it reads it also writes (`calc -csv`, `report`), and everything that
  reads the value back reads it so (`report`'s date column); a test gives
  each, one case a row.
- A number is read only where it reads one way: 1,200 is refused (in a ;
  CSV, whose decimal symbol is the comma, it is 1.2), and 12.500 where
  the list or file uses decimal commas or counts km or litres (a decimal
  point stays one for prices, rates and shares); an error's advice is
  itself accepted; the
  Go and page parsers run the same cases (testdata/countryvalues.json).
- A CSV row is read whole: more cells than the header names (a list cell
  unquoted) is an error, not cut.
- A claim that a tool's output is read ("as Excel writes it") has a test
  with that output as the tool writes it, quotes and all, and its
  encoding (Windows-1252 too).
- A map keyed by country is keyed as country_km everywhere (upper case,
  ISO): one key a request may give but nothing reads is refused or noted.
- A request has its time: past it, an answer saying so (504), never an
  empty reply; a number that can't be priced (5e-324 kg) is a 400.
- A flag's help lists it, and a flag that does nothing without another is
  refused alone.
- A row per shipment holds a share of each trip amount (litres, hours),
  so sums over mixed rows are the trips', by a share of the same thing
  (road litres by tonne-km, not by a CO2e that holds a ferry's).
- A file the tool can't read unambiguously is refused with a clear
  message, never guessed at: a priced CSV sent to calc again (any of the
  tool's own result columns, trip_date deleted or not). report reads priced files by the last pricing's
  columns, tested with columns deleted, moved and the user's own of
  result names.
- A row refused keeps every cell the user gave.

## Data pipelines (tools/tables, history, fr, orct, ...)

- No year, yearly rate or date a law sets is written in the code: it comes
  from the source, or from the rule the law gives (`tools/test_next_year.py`
  runs next year's case).
- A value is checked against its captured source, not against itself.
- A yearly rate ends with its year (valid_to), the newest too
  (TestYearlyRatesEnd); a concession or law that ends sets its end; prices
  a page gives with no date never change under the same valid_from.
- A rule with exceptions by date (Christmas Day, a substitute bank
  holiday) has a test on the exception's day.
- A workflow step is run on the empty case (no tables built) and on a
  crash (a step piped into tee runs with pipefail: shell: bash) before it
  is pushed.
- A source added for a table, not fetched, stops its build loudly, and
  the builder's other tables are still built, on a stop or a crash
  (older sources fall back on reuse.py's last copy).
- A source's answer that isn't the source (a bot check's page with 200)
  is an error, never reused; a dataset in force no workflow built is
  flagged (tools/orct/unbuilt.py).
- What a table leaves out of its scheme (stations not placed, prices not
  archived) is in not_priced, so its coverage is partial.
- check_lossless finds each value under its own class and object, not
  only its amount: toll points' and closed systems' under their payment
  and time (night, season, weekday, rush and free hours, to the minute),
  per-km rates on their area or tier with all their criteria at once,
  section columns each under a class of its own, zones over their whole
  Euro range; test_lossless.py has a swap for each it checks. A value the
  converter drops (a point's rush-hour price) is a miss, never skipped
  because the check can't place it.
- Dates a builder generates (substitute days) cover every year the table
  can be used in; a reminder to read a page again comes before a page
  kept past its tariff year stops, and on the yearly change's day
  (test_next_year.py runs both).
- A tariff "valid until recall" isn't used past the first day of a newer
  edition the operator links, read or not: a newer file name the fetcher
  doesn't know, or a fetch that failed, leaves those months unbuilt
  (Scandlines' 2027 tariffs, test_next_year.py).

## Road classes (tools/roads)

- A change is judged by the tolled km against the law's (per class, per
  road), measured on the real extract before and after; a rule that only a
  made-up case needs is not added.
- Each gate (a class off the law's km by more than 5%, km not placed) has
  a test that fails it; a missing input stops the build, not skips its
  check.

## Web page

- Each input or output the change touches has a case in
  `tools/web/test_page.cjs`.
- A result's buttons, links and note act on the trip as priced (the
  request kept at submit), not on the form edited since. They price
  without the form's validation and leave nothing behind for the next
  Calculate: the form takes a route picked only while it holds that trip.
- A link or recent trip that can't be read leaves the form as it is
  (all or nothing, its route file and pick too).
- Only the latest request's answer is shown: an older one arriving last
  changes nothing; a pick becomes the form's only when its price comes
  back, for the trip the form still holds (route file and readings too).
- A value a file filled is replaced by the next file's, never one typed;
  every string shown goes through T() and has its seven translations.
