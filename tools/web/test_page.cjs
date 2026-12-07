// Tests the calculator page (cmd/carbon-cost/web/index.html) in jsdom:
// what it sends and shows for the inputs a user gives.
//
// Usage: npm install jsdom@24 in a folder, then
//   NODE_PATH=<folder>/node_modules node tools/web/test_page.cjs
const fs = require("fs");
const path = require("path");
const { JSDOM } = require("jsdom");

const html = fs.readFileSync(path.join(__dirname, "../../cmd/carbon-cost/web/index.html"), "utf8")
  .replace(/<script src="[^"]*"><\/script>/g, "") // leaflet: the map isn't tested
  // jsdom has no form named properties (f.date): look them up as browsers do.
  .replace('const f = $("f");', 'const f = new Proxy($("f"), { get: (t, k) => { if (k in t) { const v = t[k]; return typeof v === "function" ? v.bind(t) : v; } return t.elements.namedItem(k); } });');
let failed = 0;
const check = (ok, what) => { if (!ok) { failed++; console.error("FAIL: " + what); } };

// A priced trip, as the server answers it.
const RESULT = { total_eur: 34.8, carbon_eur: 15.8, complete: true, date: "2026-11-03", distance_km: 100, country_km: { DE: 100 }, lines: [], notes: [], missing: [], shipments: [],
  provenance: { carbon_cost_version: "test", tables: [{ area: "DE", name: "Lkw-Maut", valid_from: "2024-07-01", file: "de/de-2024-07-01.orct.json" }] } };

function page(answer = () => ({})) {
  const dom = new JSDOM(html, {
    url: "http://localhost/", runScripts: "dangerously", pretendToBeVisual: true,
    beforeParse(w) {
      w.fetch = async (url, opt) => { const a = answer(String(url), opt) || {}; return { ok: true, status: 200, headers: { get: () => null }, json: async () => a.json || {}, text: async () => a.text || "" }; };
      w.print = () => {};
      w.URL.createObjectURL = () => "blob:test"; w.URL.revokeObjectURL = () => {};
    },
  });
  return dom.window;
}
const tick = () => new Promise((r) => setTimeout(r, 30));
const form = (w) => (n) => w.document.getElementById("f").elements.namedItem(n);

// On the site's header (the server puts Sootcase's in): the language
// picker sits in its tools and the header takes the page's language.
{
  const themed = html.replace("<!--top-->", '<header id="sc-top"><div class="top-tools" id="top-tools"></div></header>')
    .replace("<!--topscript-->", "<script>window.sootcaseTop = (c) => { window._top = c; };</script>");
  const dom = new JSDOM(themed, { url: "http://localhost/?lang=da", runScripts: "dangerously", pretendToBeVisual: true,
    beforeParse(w) { w.fetch = async () => ({ ok: true, status: 200, headers: { get: () => null }, json: async () => ({}), text: async () => "" }); } });
  const w = dom.window;
  check(w.document.getElementById("top-tools").contains(w.document.getElementById("lang")) && w._top === "da", "picker in the header, header in Danish: " + w._top);
  check(w.document.querySelector(".skip").textContent === "Spring til indhold", "skip link translated: " + w.document.querySelector(".skip").textContent);
  // A printed cost note leaves the site header and skip link out (jsdom
  // doesn't print: the print rule is read).
  const print = html.slice(html.indexOf("@media print"));
  check(/main > :not\(#out\)[^{]*#sc-top[^{]*\.skip[^{]*\{ display: none/.test(print), "print hides the header");
}

// The cost note for a trip priced by km by country names the km, not the
// stops left in the form.
{
  const w = page();
  const f = (n) => w.document.getElementById("f").elements.namedItem(n);
  f("country_km").value = "DE=320, PL=410";
  w.document.getElementById("print").click();
  const t = w.document.getElementById("printtrip").textContent;
  check(t.startsWith("Km by country: DE=320, PL=410."), "cost note header: " + t);
}

// Driving back empty with several shipments: a new shipment is unloaded,
// by default, at the last stop before the way back, and the request says so.
{
  const w = page();
  const f = (n) => w.document.getElementById("f").elements.namedItem(n);
  f("from").value = "DKCPH"; f("to").value = "DEHAM";
  f("back").checked = true; f("back").dispatchEvent(new w.Event("change"));
  f("multi").checked = true; f("multi").dispatchEvent(new w.Event("change"));
  w.document.querySelector(".skg").value = "10000";
  const req = w.eval("buildRequest()");
  check(req.stops && req.stops.length === 3 && req.shipments.length === 1 && req.shipments[0].from === 0 && req.shipments[0].to === 1,
    "back empty, several shipments: " + JSON.stringify({ stops: req.stops, shipments: req.shipments }));
}

// A decimal comma in the diesel price is the decimal; two bare prices are
// refused, not read as the last.
{
  const w = page(), f = form(w);
  f("from").value = "DEHAM"; f("to").value = "DEBER";
  f("diesel_price").value = "1,5";
  check(w.eval("buildRequest()").diesel_eur_per_l === 1.5, "diesel 1,5: " + w.eval("buildRequest()").diesel_eur_per_l);
  f("diesel_price").value = "1.4, 1.5";
  let err = "";
  try { w.eval("buildRequest()"); } catch (e) { err = e.message; }
  check(err !== "", "diesel 1.4, 1.5 refused: " + (err || "no error"));
  // A country's price with a decimal comma, and several with ; between.
  f("diesel_price").value = "DE=1,5";
  let req = w.eval("buildRequest()");
  check(!req.diesel_eur_per_l && req.diesel_eur_per_l_by_country.DE === 1.5, "diesel DE=1,5: " + JSON.stringify(req));
  f("diesel_price").value = "1,45;PL=1,25";
  req = w.eval("buildRequest()");
  check(req.diesel_eur_per_l === 1.45 && req.diesel_eur_per_l_by_country.PL === 1.25, "diesel 1,45;PL=1,25: " + JSON.stringify(req));
  f("diesel_price").value = "1,459";
  err = "";
  try { w.eval("buildRequest()"); } catch (e) { err = e.message; }
  check(err.includes("1459 or 1.459"), "diesel 1,459: " + (err || "no error"));
  // Km by country the same way.
  f("diesel_price").value = "";
  f("country_km").value = "DE=320,5;PL=410";
  req = w.eval("buildRequest()");
  check(req.country_km && req.country_km.DE === 320.5 && req.country_km.PL === 410, "km DE=320,5;PL=410: " + JSON.stringify(req.country_km));
  f("country_km").value = "DE=320,5";
  check(w.eval("buildRequest()").country_km.DE === 320.5, "km DE=320,5");
  f("country_km").value = "";
  f("fuel_bought").value = "DE=300, PL=150,5; CZ=20";
  req = w.eval("buildRequest()");
  check(JSON.stringify(req.fuel_purchases) === JSON.stringify([{ country: "DE", litres: 300 }, { country: "PL", litres: 150.5 }, { country: "CZ", litres: 20 }]), "diesel bought: " + JSON.stringify(req.fuel_purchases));
  // A country twice: two purchases; km add up; a price of 0 is refused.
  f("fuel_bought").value = "DE=300, PL=150, DE=200";
  check(w.eval("buildRequest()").fuel_purchases.length === 3, "diesel bought DE twice: " + JSON.stringify(w.eval("buildRequest()").fuel_purchases));
  f("fuel_bought").value = "";
  f("country_km").value = "DE=120, PL=300, DE=80";
  check(w.eval("buildRequest()").country_km.DE === 200, "km DE twice: " + JSON.stringify(w.eval("buildRequest()").country_km));
  f("country_km").value = "";
  for (const [field, v] of [["country_km", "DE=3.200, PL=4.100"], ["fuel_bought", "DE=1.200"], ["diesel_price", "DE=1.234,5"], ["diesel_price", "DE=1.5, DE=1.6"], ["country_km", "DE=1" + "0".repeat(400)]]) {
    f(field).value = v;
    err = "";
    try { w.eval("buildRequest()"); } catch (e) { err = e.message; }
    check(err !== "", `${field} ${v.slice(0, 20)} refused: ` + (err || "no error"));
    f(field).value = "";
  }
  f("diesel_price").value = "0";
  err = "";
  try { w.eval("buildRequest()"); } catch (e) { err = e.message; }
  check(err.includes("EUR per litre"), "diesel 0: " + (err || "no error"));
  f("diesel_price").value = "";
}

// An error's advice is itself read one way (as calc's).
{
  const w = page();
  for (const [input, value, counts] of [["DE=1,200", "1,200", false], ["CHF=0,93;CZK=24.305", "24.305", false], ["DE=412.345", "412.345", true], ["DE=3.200", "3.200", true]]) {
    let msg = "";
    try { w.eval(`countryValues(${JSON.stringify(input)}, "x", ${counts})`); } catch (e) { msg = e.message; }
    const m = msg.match(/write (\S+), or (\S+)$/);
    check(m, `${input}: advice in ${JSON.stringify(msg)}`);
    for (const way of m ? m.slice(1) : []) {
      let err = "";
      try { w.eval(`countryValues(${JSON.stringify(input.replace(value, way))}, "x", ${counts})`); } catch (e) { err = e.message; }
      check(err === "", `${input}: the advice ${way} is refused: ${err}`);
    }
  }
}

// Lists by country as calc reads them: the cases both run.
{
  const w = page();
  const { cases } = JSON.parse(require("fs").readFileSync(require("path").join(__dirname, "../../cmd/carbon-cost/testdata/countryvalues.json"), "utf8"));
  for (const [input, want] of cases) {
    let got = null;
    try { got = JSON.parse(JSON.stringify(w.eval(`countryValues(${JSON.stringify(input)}, "x")`))); } catch (e) { got = null; }
    check(JSON.stringify(got) === JSON.stringify(want), `countryValues(${JSON.stringify(input)}): ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
  }
}

// The CSV's separator is counted outside quotes, as the server does.
{
  const w = page(), rows = w.eval(`parseCSV('country-km;cargo-kg;"Kunde, Ort, PLZ"\\nDE=100,PL=100;1000;"A, B"\\n')`);
  check(rows.length === 2 && rows[1].length === 3 && rows[1][2] === "A, B", "; CSV with commas in a label: " + JSON.stringify(rows));
}

// A stop added in between keeps a shipment unloaded where it was.
{
  const w = page(), f = form(w);
  f("from").value = "DKCPH"; f("to").value = "DEHAM";
  f("multi").checked = true; f("multi").dispatchEvent(new w.Event("change"));
  w.document.querySelector(".skg").value = "10000";
  w.document.getElementById("addstop").click();
  const stop = w.document.querySelector('input[name^="stop"]');
  stop.value = "DEBER"; stop.dispatchEvent(new w.Event("change"));
  const req = w.eval("buildRequest()");
  check(req.stops.length === 3 && req.shipments[0].to === 2, "stop added: " + JSON.stringify(req.shipments));
  // Removed again, and the way back ticked and unticked: still at DEHAM.
  stop.closest(".row").querySelector("button").click();
  check(w.eval("buildRequest()").shipments[0].to === 1, "stop removed: " + JSON.stringify(w.eval("buildRequest()").shipments));
  for (const on of [true, false]) {
    f("back").checked = on; f("back").dispatchEvent(new w.Event("change"));
    const r = w.eval("buildRequest()");
    check(r.shipments[0].to === 1, "back " + on + ": " + JSON.stringify(r.shipments));
  }
}

// A route picked with "Price this route" is its trip's: a trip loaded
// that was priced on Sootcase's route is so again; one priced on alt1 too.
{
  const w = page();
  w.eval('const s = state(); pickRoute = "alt1"; restore(s);');
  check(w.eval("pickRoute") === "", "route picked after restore: " + w.eval("pickRoute"));
  w.eval('pickRoute = "alt1"; const s2 = state(); pickRoute = ""; restore(s2);');
  check(w.eval("pickRoute") === "alt1", "a trip priced on alt1, restored: " + w.eval("pickRoute"));
}

(async () => {
  // The cost note is the priced trip's, not the form changed since.
  {
    const w = page((url) => url.endsWith("v1/carbon-cost") ? { json: RESULT } : null), f = form(w);
    f("from").value = "DEHAM"; f("to").value = "DEBER";
    w.document.getElementById("f").dispatchEvent(new w.Event("submit", { cancelable: true }));
    await tick();
    f("to").value = "DEMUC"; f("max_mass_kg").value = "18000";
    w.document.getElementById("print").click();
    const t = w.document.getElementById("printtrip").textContent;
    check(t.startsWith("DEHAM → DEBER.") && t.includes("40,000 kg"), "cost note after the form changed: " + t);
  }
  // The CSV box counts the rows priced and those with an error.
  {
    const w = page((url) => url.includes("v1/carbon-cost/csv") ? { text: 'from;to;error\nDEHAM;DEBER;\nXXX;DEBER;"leg 1 from: unknown location ""XXX"""\n' } : null);
    Object.defineProperty(w.document.getElementById("csvfile"), "files", { value: [{ name: "trips.csv", text: async () => "from;to\nDEHAM;DEBER\nXXX;DEBER\n" }] });
    w.document.getElementById("csvgo").click();
    await tick();
    const t = w.document.getElementById("csvinfo").textContent;
    check(t.startsWith("1 of 2 rows priced, 1 with an error"), "CSV box: " + t);
  }
  await reviewed();
  done();
})();

// The last round's findings (29 November 2026), each as a user meets it.
async function reviewed() {
  const submit = (w) => w.document.getElementById("f").dispatchEvent(new w.Event("submit", { cancelable: true }));
  const load = async (w, files) => { const el = form(w)("pathfile"); Object.defineProperty(el, "files", { value: files, configurable: true }); el.dispatchEvent(new w.Event("change")); await tick(); };
  const rfms = (fuel, kwh) => JSON.stringify({ vehicleStatusResponse: { vehicleStatuses: [
    { vin: "V1", createdDateTime: "2026-11-03T05:00:00Z", engineTotalFuelUsed: fuel == null ? null : 0, totalElectricEnergyUsed: kwh == null ? null : 0, snapshotData: { gnssPosition: { latitude: 55.6, longitude: 12.5 } } },
    { vin: "V1", createdDateTime: "2026-11-03T10:00:00Z", engineTotalFuelUsed: fuel, totalElectricEnergyUsed: kwh, snapshotData: { gnssPosition: { latitude: 53.5, longitude: 10.0 } } }] } });
  { // a second rFMS file's litres replace the first file's, not typed ones
    const w = page(), f = form(w);
    await load(w, [{ name: "a.json", text: async () => rfms(100000) }]);
    await load(w, [{ name: "b.json", text: async () => rfms(250000) }]);
    check(w.eval("buildRequest()").diesel_l === 250, "second rFMS file: diesel_l " + w.eval("buildRequest()").diesel_l);
    f("diesel_l").value = "90"; f("diesel_l").dispatchEvent(new w.Event("input", { bubbles: true }));
    await load(w, [{ name: "c.json", text: async () => rfms(300000) }]);
    check(w.eval("buildRequest()").diesel_l === 90, "litres typed, then a file: " + w.eval("buildRequest()").diesel_l);
  }
  { // the kWh per 100 km typed win over the file's kWh
    const w = page(), f = form(w); f("kwh_per_100km").value = "120";
    await load(w, [{ name: "e.json", text: async () => rfms(null, 300000) }]);
    const r = w.eval("buildRequest()");
    check(r.kwh_per_100km === 120 && r.electricity_kwh === undefined, "kWh typed and an rFMS file: " + JSON.stringify([r.kwh_per_100km, r.electricity_kwh]));
  }
  { // with an rFMS file, its start, not the page's clock; a date typed stays
    const w = page(), f = form(w);
    await load(w, [{ name: "a.json", text: async () => rfms(100000) }]);
    let r = w.eval("buildRequest()");
    check(r.date === "2026-11-03T05:00:00.000Z" && r.time === undefined, "rFMS start: " + JSON.stringify([r.date, r.time]));
    const w2 = page(), f2 = form(w2); f2("date").value = "2026-12-01"; f2("date").dispatchEvent(new w2.Event("input", { bubbles: true }));
    await load(w2, [{ name: "a.json", text: async () => rfms(100000) }]);
    r = w2.eval("buildRequest()");
    check(r.date === "2026-12-01", "date typed, then an rFMS file: " + r.date);
  }
  { // the result's buttons act on the trip shown, not the form edited since
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const sent = [];
    const w = page((u, o) => { if (u.endsWith("v1/carbon-cost")) { sent.push(JSON.parse(o.body)); return { json: { ...RESULT, routes } }; } return null; }), f = form(w);
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true; submit(w); await tick();
    f("to").value = "DEMUC"; f("to").dispatchEvent(new w.Event("input", { bubbles: true }));
    w.document.getElementById("share").click(); await tick();
    check(JSON.parse(decodeURIComponent(w.location.hash.slice(6))).to.v === "DEBER", "copy link after an edit: " + w.location.hash.slice(0, 80));
    w.document.querySelector("#routelines button").click(); await tick();
    const q = sent.at(-1);
    check(q.to.code === "DEBER" && q.route === "alt1", "price this route after an edit: " + JSON.stringify([q.to, q.route]));
    check(JSON.parse(w.localStorage.getItem("carbon-cost.trips"))[0].label.startsWith("DEHAM → DEBER"), "recent trip: " + w.localStorage.getItem("carbon-cost.trips").slice(0, 80));
  }
  { // a picked route ends when a stop is removed or a truck loaded
    const w = page(), f = form(w); f("from").value = "DEHAM"; f("to").value = "DEBER"; w.eval('addStop("DEHAN")');
    w.eval('pickRoute = "leg2:alt1"'); w.document.querySelector("#stops button.x").click();
    check(w.eval("buildRequest()").route === undefined, "route after a stop removed: " + w.eval("buildRequest()").route);
    w.eval('pickRoute = "alt1"'); w.localStorage.setItem("carbon-cost.trucks", JSON.stringify({ Low: { max_mass_kg: "18000" } })); w.eval("fillTrucks()");
    const t = w.document.getElementById("trucks"); t.value = "Low"; t.dispatchEvent(new w.Event("change"));
    check(w.eval("buildRequest()").route === undefined, "route after a truck loaded: " + w.eval("buildRequest()").route);
  }
  { // back empty with km by country: refused, as calc does
    const w = page(), f = form(w); f("back").checked = true; f("country_km").value = "DE=320, PL=410";
    let e = ""; try { w.eval("buildRequest()"); } catch (x) { e = x.message; }
    check(e.includes("way back empty"), "back empty and km by country: " + (e || "sent"));
  }
  { // a priced file priced again: the server's error column is the last
    const w = page((u) => u.includes("v1/carbon-cost/csv") ? { text: 'order;from;to;error;total_eur;error\nA-1;DEHAM;DEBER;;12,3;\nA-2;DEHAN;DEBER;"leg 1 from: unknown";9,1;\n' } : null);
    Object.defineProperty(w.document.getElementById("csvfile"), "files", { value: [{ name: "t-priced.csv", text: async () => "x" }] });
    w.document.getElementById("csvgo").click(); await tick();
    check(w.document.getElementById("csvinfo").textContent.startsWith("2 rows priced"), "CSV priced again: " + w.document.getElementById("csvinfo").textContent);
  }
  { // "+ Shipment" after a removal: a new id
    const w = page(), f = form(w); f("multi").checked = true; f("multi").dispatchEvent(new w.Event("change"));
    w.document.getElementById("addship").click(); w.document.querySelector("#ships .ship button.x").click(); w.document.getElementById("addship").click();
    const ids = [...w.document.querySelectorAll("#ships .sid")].map((i) => i.value);
    check(new Set(ids).size === ids.length, "shipment ids after a removal: " + ids);
  }
  { // two GPX files: refused, not the second dropped
    const gpx = `<gpx><trk><trkseg><trkpt lat="55.6" lon="12.5"/><trkpt lat="54.5" lon="11.2"/></trkseg></trk></gpx>`;
    const w = page(); await load(w, [{ name: "d1.gpx", text: async () => gpx }, { name: "d2.gpx", text: async () => gpx }]);
    check(!w.document.getElementById("error").hidden && w.eval("driven") === null, "two GPX files: " + w.document.getElementById("error").textContent);
  }
  { // a day's statuses every 5 s
    const t0 = Date.parse("2026-11-03T05:00:00Z"), st = Array.from({ length: 70000 }, (_, i) => ({ vin: "V1", createdDateTime: new Date(t0 + i * 5000).toISOString(), engineTotalFuelUsed: 1000 * i, snapshotData: { gnssPosition: { latitude: 55 + i * 1e-5, longitude: 12 + i * 1e-5 } } }));
    const w = page(); await load(w, [{ name: "st.json", text: async () => JSON.stringify({ vehicleStatusResponse: { vehicleStatuses: st } }) }]); await new Promise((r) => setTimeout(r, 1500));
    check(w.document.getElementById("error").hidden && w.eval("buildRequest()").date === "2026-11-03T05:00:00.000Z", "70,000 statuses: " + w.document.getElementById("error").textContent);
  }
  { // part labels: every underscore, and translated
    const lines = [["road_toll", "env_zone_surcharge"], ["ferry_uk_ets", ""], ["road_toll", "km_charge"]].map(([charge, component]) => ({ charge, component, country: "XX", km: 1, rate: 1, rate_unit: "EUR/km", amount: 1, currency: "EUR", amount_eur: 1 }));
    const w = new JSDOM(html, { url: "http://localhost/?lang=de", runScripts: "dangerously", pretendToBeVisual: true }).window;
    w.eval(`show(${JSON.stringify({ ...RESULT, lines })})`);
    const t = [...w.document.querySelectorAll("#lines tr")].map((r) => r.cells[0].textContent + "/" + r.cells[2].textContent).join("; ");
    check(!/_/.test(t) && t.includes("Umweltzonenzuschlag") && t.includes("Kilometergebühr"), "de part labels: " + t);
    check(w.document.title.startsWith("carbon-cost: was") && w.document.querySelector('[name="electricity_eur_per_kwh"]').placeholder.startsWith("leer"), "de title and placeholder: " + w.document.title);
  }
  { // the note's "Priced" time is the pricing's
    const w = page((u) => u.endsWith("v1/carbon-cost") ? { json: RESULT } : null); submit(w); await tick();
    const at = w.eval("lastNote.at.toISOString().slice(0, 16).replace('T', ' ')");
    w.eval(`{ const D = Date; Date = class extends D { constructor(...a) { if (a.length) super(...a); else super(D.now() + 3 * 3600e3); } }; }`);
    w.document.getElementById("print").click();
    check(w.document.getElementById("printmeta").textContent.includes(at), "note's priced time: " + w.document.getElementById("printmeta").textContent.slice(0, 40) + " vs " + at);
  }
  { // a trip link opened in a tab that has the page
    const sent = [];
    const w = page((u, o) => { if (u.endsWith("v1/carbon-cost")) sent.push(JSON.parse(o.body)); return { json: RESULT }; }), f = form(w);
    const s = JSON.parse(w.eval("JSON.stringify(state())")); s.from = { v: "DEHAM" }; s.to = { v: "PLWAW" };
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify(s)); await tick();
    check(f("to").value === "PLWAW" && sent.length === 1, "trip link in an open tab: " + f("to").value + " " + sent.length);
  }
  { // status messages are announced
    const w = page(), d = w.document;
    check(d.getElementById("error").getAttribute("role") === "alert" && d.getElementById("flash").getAttribute("aria-live") === "polite" && d.getElementById("csvinfo").getAttribute("aria-live") === "polite", "roles");
  }
  { // second review: a recent trip's own litres after an rFMS file; typed flags cleared by it
    const w = page(), f = form(w);
    await load(w, [{ name: "a.json", text: async () => rfms(100000) }]);
    f("date").value = "2026-11-25"; f("date").dispatchEvent(new w.Event("input", { bubbles: true })); // typed, before the trip loaded
    const s = JSON.parse(w.eval("JSON.stringify(state())")); s.diesel_l = "55"; s.date = "2026-11-20";
    w.localStorage.setItem("carbon-cost.trips", JSON.stringify([{ label: "x", s }])); w.eval("fillRecent()");
    const sel = w.document.getElementById("recent"); sel.value = "0"; sel.dispatchEvent(new w.Event("change"));
    check(w.eval("buildRequest()").diesel_l === 55, "recent trip after an rFMS file: diesel_l " + w.eval("buildRequest()").diesel_l);
    await load(w, [{ name: "b.json", text: async () => rfms(100000) }]);
    check(w.eval("buildRequest()").date === "2026-11-03T05:00:00.000Z", "an rFMS file after a recent trip: date " + w.eval("buildRequest()").date);
  }
  { // l/100 km typed after a file: the file's litres yield
    const w = page(), f = form(w);
    f("date").value = "2026-11-20";
    await load(w, [{ name: "a.json", text: async () => rfms(100000) }]);
    f("l_per_100km").value = "31";
    const r = w.eval("buildRequest()");
    check(r.diesel_l === undefined && r.l_per_100km === 31, "l/100 km after a file: " + JSON.stringify([r.diesel_l, r.l_per_100km]));
    // a GPX file after it: no rFMS litres nor date left
    f("l_per_100km").value = "";
    await load(w, [{ name: "d.gpx", text: async () => `<gpx><trk><trkseg><trkpt lat="55.6" lon="12.5"/><trkpt lat="54.5" lon="11.2"/></trkseg></trk></gpx>` }]);
    const g = w.eval("buildRequest()");
    check(g.diesel_l === undefined && g.date === "2026-11-20", "a GPX file after an rFMS file: " + JSON.stringify([g.diesel_l, g.date]));
  }
  { // Price this route: the trip as priced (its blank time, its rFMS start), not a date typed since
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const sent = [];
    const w = page((u, o) => { if (u.endsWith("v1/carbon-cost")) { sent.push(JSON.parse(o.body)); return { json: { ...RESULT, routes } }; } return null; }), f = form(w);
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true; f("date").value = ""; f("time").value = ""; submit(w); await tick();
    f("date").value = "2027-03-01"; f("date").dispatchEvent(new w.Event("input", { bubbles: true })); f("time").value = "06:00";
    w.document.querySelector("#routelines button").click(); await tick();
    const q = sent.at(-1);
    check(q.date === undefined && q.time === undefined && q.route === "alt1", "price this route, blank date and time: " + JSON.stringify(q));
    // its link keeps the route picked
    w.document.getElementById("share").click(); await tick();
    check(JSON.parse(decodeURIComponent(w.location.hash.slice(6))).pick === "alt1", "link after alt1: " + w.location.hash.slice(0, 60));
  }
  { // "$" typed stays as typed; rFMS errors translated
    const w = page(), d = w.document;
    d.getElementById("truckname").value = "Volvo $'"; d.getElementById("savetruck").click();
    check(d.getElementById("flash").textContent === 'Saved "Volvo $\'" in this browser.', "$ in a truck's name: " + d.getElementById("flash").textContent);
    const de = new JSDOM(html, { url: "http://localhost/?lang=de", runScripts: "dangerously", pretendToBeVisual: true }).window;
    let e = ""; try { de.eval(`parseRFMS([{ vehicleStatusResponse: { vehicleStatuses: [{ vin: "V1", createdDateTime: "2026-11-03T05:00:00Z" }, { vin: "V2", createdDateTime: "2026-11-03T06:00:00Z" }] } }])`); } catch (x) { e = x.message; }
    check(e.startsWith("Fahrzeuge V1, V2"), "de rFMS error: " + e);
  }
  { // a trip link of the trip shown, opened after the form was edited: priced
    const sent = [];
    const w = page((u, o) => { if (u.endsWith("v1/carbon-cost")) sent.push(JSON.parse(o.body)); return { json: RESULT }; }), f = form(w);
    f("from").value = "DEHAM"; f("to").value = "DEBER"; submit(w); await tick();
    const url = w.eval("lastNote.url");
    f("to").value = "DEMUC"; w.location.hash = url.split("#")[1] === undefined ? "" : "#" + url.split("#")[1]; await tick();
    check(f("to").value === "DEBER" && sent.length === 2, "the shown trip's link opened: " + f("to").value + " " + sent.length);
  }
  { // third review: Price this route resends the request as priced (rFMS kWh, a typed time, litres that yielded)
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const sent = [];
    const w = page((u, o) => { if (u.endsWith("v1/carbon-cost")) { sent.push(JSON.parse(o.body)); return { json: { ...RESULT, routes } }; } return null; }), f = form(w);
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true; f("co2_class").value = "1";
    await load(w, [{ name: "a.json", text: async () => rfms(100000, 300000) }]);
    f("time").value = "06:00"; f("time").dispatchEvent(new w.Event("input", { bubbles: true }));
    f("l_per_100km").value = "31";
    submit(w); await tick();
    const priced = sent.at(-1);
    f("to").value = "DEMUC"; f("to").dispatchEvent(new w.Event("input", { bubbles: true }));
    w.document.querySelector("#routelines button").click(); await tick();
    const again = sent.at(-1);
    const canon = (x) => JSON.stringify(Object.fromEntries(Object.entries(x).sort()));
    check(canon({ ...priced, route: "alt1", alternatives: 3 }) === canon(again), "price this route resends the request: " + canon(priced) + " vs " + canon(again));
    check(priced.diesel_l === undefined && again.electricity_kwh === 300 && again.time === "06:00", "as priced: " + JSON.stringify(again));
    // the trip's link and recent trip have no litres that yielded
    const st = JSON.parse(decodeURIComponent(w.eval("lastNote.url").split("#trip=")[1]));
    check(st.diesel_l === undefined && st.pick === "alt1", "the link's state: " + JSON.stringify([st.diesel_l, st.pick]));
    check(f("to").value === "DEMUC", "the form left as edited: " + f("to").value);
  }
  { // a link's route picked, no longer among its routes: priced on Sootcase's, said so
    const sent = [];
    const w = new JSDOM(html, { url: "http://localhost/", runScripts: "dangerously", pretendToBeVisual: true, beforeParse(win) {
      win.fetch = async (u, o) => {
        const q = o && o.body ? JSON.parse(o.body) : {};
        if (String(u).endsWith("v1/carbon-cost")) sent.push(q);
        const bad = String(u).endsWith("v1/carbon-cost") && q.route;
        return { ok: !bad, status: bad ? 400 : 200, headers: { get: () => null }, json: async () => bad ? { error: 'route "alt2": this trip\'s routes are primary, alt1' } : RESULT, text: async () => "" };
      };
      win.print = () => {};
    } }).window;
    const s = JSON.parse(w.eval("JSON.stringify(state())")); s.from = { v: "DEHAM" }; s.to = { v: "DEBER" }; s.pick = "alt2";
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify(s)); await tick(); await tick();
    check(sent.length === 2 && sent[0].route === "alt2" && sent[1].route === undefined, "a stale route pick: " + JSON.stringify(sent.map((q) => q.route)));
  }
  { // fourth review: Price this route on a form made invalid since, then fixed
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const sent = [];
    const w = page((u, o) => { if (u.endsWith("v1/carbon-cost")) { sent.push(JSON.parse(o.body)); return { json: { ...RESULT, routes } }; } return null; }), f = form(w);
    const edit = (k, v) => { f(k).value = v; f(k).dispatchEvent(new w.Event("input", { bubbles: true })); };
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true; submit(w); await tick();
    edit("cargo_kg", "0"); edit("to", "DEMUC");
    w.document.querySelector("#routelines button").click(); await tick();
    check(sent.length === 2 && sent[1].route === "alt1" && sent[1].to.code === "DEBER", "price this route, form invalid: " + JSON.stringify(sent.map((q) => [q.to, q.route])));
    check(w.eval("pickRoute") === "" && w.eval("state()").pick === undefined, "an edited form takes no pick: " + w.eval("pickRoute"));
    edit("cargo_kg", "15000"); submit(w); await tick();
    const q = sent.at(-1);
    check(q.to.code === "DEMUC" && q.cargo_kg === 15000 && q.route === undefined, "calculate after: " + JSON.stringify([q.to, q.cargo_kg, q.route]));
    // the form as priced: the route is its pick
    w.document.querySelector("#routelines button").click(); await tick();
    check(w.eval("pickRoute") === "alt1" && sent.at(-1).to.code === "DEMUC", "the form as priced takes the pick: " + w.eval("pickRoute"));
  }
  { // a stale pick: the result's link without it; no routes table asked if none was
    const sent = [];
    const w = new JSDOM(html, { url: "http://localhost/", runScripts: "dangerously", pretendToBeVisual: true, beforeParse(win) {
      win.fetch = async (u, o) => {
        const q = o && o.body ? JSON.parse(o.body) : {};
        if (String(u).endsWith("v1/carbon-cost")) sent.push(q);
        const bad = String(u).endsWith("v1/carbon-cost") && q.route;
        return { ok: !bad, status: bad ? 400 : 200, headers: { get: () => null }, json: async () => bad ? { error: 'route "alt2": this trip\'s routes are primary' } : RESULT, text: async () => "" };
      };
      win.print = () => {};
    } }).window;
    const s = JSON.parse(w.eval("JSON.stringify(state())")); s.from = { v: "DEHAM" }; s.to = { v: "DEBER" }; s.pick = "alt2"; s.routes = false;
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify(s)); await tick(); await tick();
    const st = JSON.parse(decodeURIComponent(w.eval("lastNote.url").split("#trip=")[1]));
    check(sent.length === 2 && st.pick === undefined && sent[1].alternatives === undefined, "stale pick's link: " + JSON.stringify([sent.length, st.pick, sent[1] && sent[1].alternatives]));
    check(w.document.getElementById("flash").textContent.includes("isn't among its routes"), "stale pick said: " + w.document.getElementById("flash").textContent);
  }
  { // a broken link keeps the route file; a recent trip drops it
    const gpx = `<gpx><trk><trkseg><trkpt lat="55.6" lon="12.5"/><trkpt lat="54.5" lon="11.2"/></trkseg></trk></gpx>`;
    const w = page(), f = form(w);
    await load(w, [{ name: "d.gpx", text: async () => gpx }]);
    w.location.hash = "#trip=%7Bbad"; await tick();
    check(w.eval("driven") !== null && !w.document.getElementById("error").hidden, "broken link: route file " + (w.eval("driven") ? "kept" : "dropped"));
    const s = JSON.parse(w.eval("JSON.stringify(state())"));
    w.localStorage.setItem("carbon-cost.trips", JSON.stringify([{ label: "x", s }])); w.eval("fillRecent()");
    const sel = w.document.getElementById("recent"); sel.value = "0"; sel.dispatchEvent(new w.Event("change"));
    check(w.eval("driven") === null, "recent trip: route file dropped");
    void f;
  }
  { // state(): the clock time beside an rFMS start left out; a typed one kept
    const w = page(), f = form(w);
    await load(w, [{ name: "a.json", text: async () => rfms(100000) }]);
    f("time").value = "08:00";
    check(w.eval("state()").time === undefined, "time beside an rFMS start: " + w.eval("state()").time);
    f("time").dispatchEvent(new w.Event("input", { bubbles: true }));
    check(w.eval("state()").time === "08:00", "a typed time: " + w.eval("state()").time);
  }
  { // recent trip label: Sootcase's route translated
    const w = new JSDOM(html, { url: "http://localhost/?lang=de", runScripts: "dangerously", pretendToBeVisual: true }).window;
    w.eval('{ const s = state(); s.from = { v: "DEHAM" }; s.to = { v: "DEBER" }; s.pick = "primary"; remember(s); }');
    const l = JSON.parse(w.localStorage.getItem("carbon-cost.trips"))[0].label;
    check(l.endsWith("· " + w.eval('T("Sootcase\'s route")')) && !l.includes("primary"), "de label: " + l);
  }
  { // Price this route with rFMS readings and no positions: kWh and start resent, no path
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const sent = [];
    const w = page((u, o) => { if (u.endsWith("v1/carbon-cost")) { sent.push(JSON.parse(o.body)); return { json: { ...RESULT, routes } }; } return null; }), f = form(w);
    const nopos = JSON.stringify({ vehicleStatusResponse: { vehicleStatuses: [
      { vin: "V1", createdDateTime: "2026-11-03T05:00:00Z", totalElectricEnergyUsed: 0 }, { vin: "V1", createdDateTime: "2026-11-03T10:00:00Z", totalElectricEnergyUsed: 300000 }] } });
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true;
    await load(w, [{ name: "n.json", text: async () => nopos }]);
    submit(w); await tick();
    f("to").value = "DEMUC"; f("to").dispatchEvent(new w.Event("input", { bubbles: true }));
    w.document.querySelector("#routelines button").click(); await tick();
    const q = sent.at(-1);
    check(q.path === undefined && q.electricity_kwh === 300 && q.date === "2026-11-03T05:00:00.000Z" && q.route === "alt1" && q.to.code === "DEBER", "rFMS without positions, resent: " + JSON.stringify(q));
  }
  { // fifth review: answers out of order, a failed pick, a link restore() can't take, cheapest
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 },
      { id: "alt2", distance_km: 330, total_eur: 45, complete: true, diff_eur: -5 }];
    const pending = [], sent = [];
    const w = new JSDOM(html, { url: "http://localhost/", runScripts: "dangerously", pretendToBeVisual: true, beforeParse(win) {
      win.fetch = (u, o) => new Promise((res) => {
        const q = o && o.body ? JSON.parse(o.body) : {};
        if (String(u).endsWith("v1/carbon-cost")) sent.push(q);
        const answer = (status, json) => res({ ok: status === 200, status, headers: { get: () => null }, json: async () => json, text: async () => "" });
        if (String(u).endsWith("v1/carbon-cost")) pending.push({ q, answer }); else answer(200, {});
      });
      win.print = () => {};
    } }).window;
    const f = form(w);
    const ok = (p, total) => p.answer(200, { ...RESULT, total_eur: total, route: p.q.route, routes });
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true; submit(w); await tick(); ok(pending.shift(), 50); await tick();
    const [b1, b2] = [...w.document.querySelectorAll("#routelines button")];
    b1.click(); b2.click(); await tick();
    const [p1, p2] = pending.splice(0);
    check(w.document.getElementById("go").disabled, "go disabled while requests are in flight");
    ok(p2, 45); await tick();
    check(!w.document.getElementById("go").disabled && w.eval("pickRoute") === "alt2", "the latest answer: " + w.eval("pickRoute"));
    ok(p1, 40); await tick();
    check(w.eval("last").total_eur === 45 && w.eval("pickRoute") === "alt2" && w.eval("lastNote.state.pick") === "alt2", "an older answer dropped: shown " + w.eval("last").total_eur + ", pick " + w.eval("pickRoute"));
    // Price this route refused (the route gone): no pick left for Calculate.
    w.eval("pickRoute = ''");
    w.document.querySelector("#routelines button").click(); await tick();
    pending.shift().answer(400, { error: 'route "alt1": this trip\'s routes are primary' }); await tick();
    check(w.eval("pickRoute") === "", "a refused pick left: " + w.eval("pickRoute"));
    // A link restore() can't take, and a recent trip: the form as it was.
    const before = JSON.stringify(w.eval("state()"));
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify({ from: { v: "PLWAW" }, stops: 5 })); await tick();
    check(JSON.stringify(w.eval("state()")) === before && !w.document.getElementById("error").hidden, "a link restore() fails on: " + JSON.stringify(w.eval("state()")).slice(0, 120));
    w.localStorage.setItem("carbon-cost.trips", JSON.stringify([{ label: "x", s: { from: { v: "PLWAW" }, ships: [null] } }])); w.eval("fillRecent()");
    const sel = w.document.getElementById("recent"); sel.value = "0"; sel.dispatchEvent(new w.Event("change"));
    check(JSON.stringify(w.eval("state()")) === before, "a recent trip restore() fails on: " + JSON.stringify(w.eval("state()")).slice(0, 120));
    // A stale pick on a trip asking the cheapest: said so.
    const s = JSON.parse(before); s.pick = "alt2"; s.route = "cheapest";
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify(s)); await tick();
    pending.shift().answer(400, { error: 'route "alt2": this trip\'s routes are primary' }); await tick();
    const retry = pending.shift();
    check(retry && retry.q.route === "cheapest" && w.document.getElementById("flash").textContent.includes("the cheapest"), "stale pick, cheapest: " + (retry && retry.q.route) + " / " + w.document.getElementById("flash").textContent);
    if (retry) ok(retry, 40);
    await tick();
  }
  { // sixth review: load() all or nothing; a cleared field kept in links; picks and loads racing
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const pending = [];
    const mk = (url = "http://localhost/") => new JSDOM(html, { url, runScripts: "dangerously", pretendToBeVisual: true, beforeParse(win) {
      win.fetch = (u, o) => new Promise((res) => {
        const q = o && o.body ? JSON.parse(o.body) : {};
        const answer = (status, json) => res({ ok: status === 200, status, headers: { get: () => null }, json: async () => json, text: async () => "" });
        if (String(u).endsWith("v1/carbon-cost")) pending.push({ q, answer }); else answer(200, {});
      });
      win.print = () => {};
    } }).window;
    const w = mk(), f = form(w);
    const input = (k, v) => { f(k).value = v; f(k).dispatchEvent(new w.Event("input", { bubbles: true })); };
    const ok = (p) => p.answer(200, { ...RESULT, route: p.q.route, routes });
    f("from").value = "DEHAM"; f("to").value = "DEBER";
    input("eua_eur_per_t", ""); input("trips_per_year", "");
    f("multi").checked = true; f("multi").dispatchEvent(new w.Event("change"));
    w.document.getElementById("addship").click();
    const kgs = [...w.document.querySelectorAll("#ships .skg")];
    kgs[0].value = "7000"; kgs[1].value = "9000";
    f("multi").checked = false; f("multi").dispatchEvent(new w.Event("change"));
    const snap = () => JSON.stringify([w.eval("state()"), [...w.document.querySelectorAll("#ships .skg")].map((x) => x.value), w.eval("JSON.stringify(buildRequest())")]);
    const before = snap();
    w.location.hash = "#trip=" + encodeURIComponent('{"from":{"v":"PLW'); await tick();
    check(snap() === before && !w.document.getElementById("error").hidden, "a cut-off link changed the form: " + snap().slice(0, 200));
    w.eval("{ const r0 = restore; restore = function (s) { r0(s); throw new Error('midway'); }; }");
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify({ from: { v: "PLWAW" }, to: { v: "DEBER" } })); await tick();
    check(snap() === before, "a link restore() fails on midway changed the form: " + snap().slice(0, 300));
    w.eval("restore = restore.r0 || restore");
    // A cleared EUA in the link: priced without it again.
    const s = w.eval("state()");
    check(s.eua_eur_per_t === "", "a cleared EUA left out of the state: " + JSON.stringify(s.eua_eur_per_t));
    const w2 = mk("http://localhost/#trip=" + encodeURIComponent(JSON.stringify(s))); await tick();
    const q2 = pending.at(-1).q;
    check(q2.eua_eur_per_t === undefined && w2.document.getElementById("f").elements.namedItem("eua_eur_per_t").value === "", "a cleared EUA's link priced with " + q2.eua_eur_per_t);
    pending.length = 0;
  }
  { // a pick's answer after the form took another trip, and a stale pick's dropped answer
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const pending = [];
    const w = new JSDOM(html, { url: "http://localhost/", runScripts: "dangerously", pretendToBeVisual: true, beforeParse(win) {
      win.fetch = (u, o) => new Promise((res) => {
        const q = o && o.body ? JSON.parse(o.body) : {};
        const answer = (status, json) => res({ ok: status === 200, status, headers: { get: () => null }, json: async () => json, text: async () => "" });
        if (String(u).endsWith("v1/carbon-cost")) pending.push({ q, answer }); else answer(200, {});
      });
      win.print = () => {};
    } }).window;
    const f = form(w);
    const ok = (p) => p.answer(200, { ...RESULT, route: p.q.route, routes });
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true; submit(w); await tick(); ok(pending.shift()); await tick();
    // alt1 clicked; the same trip with pick alt2 loaded before its answer.
    w.document.querySelector("#routelines button").click(); await tick();
    const s = w.eval("state()"); s.pick = "alt2";
    w.localStorage.setItem("carbon-cost.trips", JSON.stringify([{ label: "x", s }, { label: "bad", s: { from: 5 } }])); w.eval("fillRecent()");
    const sel = w.document.getElementById("recent");
    sel.value = "1"; sel.dispatchEvent(new w.Event("change"));
    check(w.document.getElementById("error").textContent.includes("recent trip"), "a broken recent trip: " + w.document.getElementById("error").textContent);
    sel.value = "0"; sel.dispatchEvent(new w.Event("change"));
    check(w.document.getElementById("error").hidden, "a good recent trip after a broken one: the error still shown");
    ok(pending.shift()); await tick();
    check(w.eval("pickRoute") === "alt2", "a pick's answer after a recent trip was loaded: " + w.eval("pickRoute"));
    // A link with a stale pick, then Price this route before its 400 comes.
    const st = w.eval("state()"); st.pick = "alt9"; st.to = { v: "DEMUC" };
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify(st)); await tick();
    const link = pending.shift();
    w.document.querySelector("#routelines button").click(); await tick();
    link.answer(400, { error: 'route "alt9": this trip\'s routes are primary' }); await tick();
    ok(pending.shift()); await tick();
    check(w.eval("pickRoute") !== "alt9", "a stale pick left after its answer was dropped: " + w.eval("pickRoute"));
    submit(w); await tick();
    check(pending.length && pending.at(-1).q.route !== "alt9", "Calculate after: route " + (pending.at(-1) && pending.at(-1).q.route));
  }
  { // seventh review: a stale pick's 400 after another trip with the same pick loaded; a blank date kept
    const pending = [];
    const w = new JSDOM(html, { url: "http://localhost/", runScripts: "dangerously", pretendToBeVisual: true, beforeParse(win) {
      win.fetch = (u, o) => new Promise((res) => {
        const q = o && o.body ? JSON.parse(o.body) : {};
        const answer = (status, json) => res({ ok: status === 200, status, headers: { get: () => null }, json: async () => json, text: async () => "" });
        if (String(u).endsWith("v1/carbon-cost")) pending.push({ q, answer }); else answer(200, {});
      });
      win.print = () => {};
    } }).window;
    const f = form(w);
    const base = w.eval("state()");
    const x = { ...base, from: { v: "DEHAM" }, to: { v: "DEBER" }, pick: "alt1" }, y = { ...base, from: { v: "DEHAM" }, to: { v: "PLWAW" }, pick: "alt1" };
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify(x)); await tick();
    const px = pending.shift();
    w.location.hash = "#trip=" + encodeURIComponent(JSON.stringify(y)); await tick();
    const py = pending.shift();
    px.answer(400, { error: 'route "alt1": this trip\'s routes are primary' }); await tick();
    check(w.eval("pickRoute") === "alt1", "another trip's pick cleared by a stale answer: " + w.eval("pickRoute"));
    py.answer(200, { ...RESULT, route: "alt1" }); await tick();
    // A trip priced with its date blank, loaded after one with a date: blank.
    const dated = { ...base, from: { v: "DEHAM" }, to: { v: "DEBER" }, date: "2026-11-20", time: "06:00" };
    f("from").value = "DEHAM"; f("to").value = "PLWAW"; f("date").value = ""; f("time").value = "";
    const blank = w.eval("state()");
    check(blank.date === "" && blank.time === "", "a blank date left out: " + JSON.stringify([blank.date, blank.time]));
    w.localStorage.setItem("carbon-cost.trips", JSON.stringify([{ label: "a", s: dated }, { label: "b", s: blank }])); w.eval("fillRecent()");
    const sel = w.document.getElementById("recent");
    sel.value = "0"; sel.dispatchEvent(new w.Event("change"));
    sel.value = "1"; sel.dispatchEvent(new w.Event("change"));
    check(f("date").value === "" && f("time").value === "", "a blank date after a dated trip: " + f("date").value + " " + f("time").value);
    // A recent trip saved before blank dates were kept (no date key): the
    // same trip priced again replaces it, not a second entry.
    const old = w.eval("state()"); delete old.date; delete old.time;
    w.localStorage.setItem("carbon-cost.trips", JSON.stringify([{ label: "old", s: old }]));
    w.eval("remember(state())");
    check(JSON.parse(w.localStorage.getItem("carbon-cost.trips")).length === 1, "an old recent trip twice: " + w.localStorage.getItem("carbon-cost.trips").slice(0, 200));
  }
  { // Remove route takes the pick; rFMS readings without positions count in sameTrip
    const routes = [{ id: "primary", chosen: true, distance_km: 300, total_eur: 50, complete: true, diff_eur: 0 }, { id: "alt1", distance_km: 320, total_eur: 40, complete: true, diff_eur: -10 }];
    const w = page((u) => u.endsWith("v1/carbon-cost") ? { json: { ...RESULT, routes } } : null), f = form(w);
    const nopos = JSON.stringify({ vehicleStatusResponse: { vehicleStatuses: [
      { vin: "V1", createdDateTime: "2026-11-03T05:00:00Z", totalElectricEnergyUsed: 0 }, { vin: "V1", createdDateTime: "2026-11-03T10:00:00Z", totalElectricEnergyUsed: 300000 }] } });
    f("from").value = "DEHAM"; f("to").value = "DEBER"; f("routes").checked = true;
    f("date").value = "2026-11-03"; f("date").dispatchEvent(new w.Event("input", { bubbles: true })); // typed: only the kWh are the file's
    await load(w, [{ name: "n.json", text: async () => nopos }]);
    submit(w); await tick();
    w.document.getElementById("clearpath").click();
    check(!w.eval("sameTrip(lastNote)"), "the rFMS readings removed: still the same trip");
    w.document.querySelector("#routelines button").click(); await tick();
    check(w.eval("pickRoute") === "", "a pick for a trip the form no longer holds: " + w.eval("pickRoute"));
  }
  { // downloads with a BOM; the counter error translated
    const blobs = [];
    const w = page((u) => u.includes("/csv") ? { text: "order;from;to;error\nA-1;DEHAM;DEBER;\n" } : null);
    w.URL.createObjectURL = (b) => { blobs.push(b); return "blob:x"; };
    Object.defineProperty(w.document.getElementById("csvfile"), "files", { value: [{ name: "t.csv", text: async () => "order;from;to\nA-1;DEHAM;DEBER\n" }] });
    w.document.getElementById("csvgo").click(); await tick();
    const bytes = blobs.length ? await new Promise((res) => { const r = new w.FileReader(); r.onload = () => res(new Uint8Array(r.result)); r.readAsArrayBuffer(blobs[0]); }) : [];
    check(bytes[0] === 0xef && bytes[1] === 0xbb && bytes[2] === 0xbf, "the priced CSV's BOM: " + Array.from(bytes.slice(0, 3)));
    const de = new JSDOM(html, { url: "http://localhost/?lang=de", runScripts: "dangerously", pretendToBeVisual: true }).window;
    let e = ""; try { de.eval(`parseRFMS([{ vehicleStatusResponse: { vehicleStatuses: [{ vin: "V1", createdDateTime: "2026-11-03T05:00:00Z", engineTotalFuelUsed: 500 }, { vin: "V1", createdDateTime: "2026-11-03T06:00:00Z", engineTotalFuelUsed: 100 }] } }])`); } catch (x) { e = x.message; }
    check(e === "engineTotalFuelUsed sinkt: der Zähler wurde zurückgesetzt; geben Sie die Stunden der Fahrt danach an", "de counter error: " + e);
  }
  { // a Windows-1252 CSV (Excel's "CSV (semicolon)")
    const bytes = Buffer.concat([Buffer.from("order;from;to;Kunde\nA-1;DEHAM;DEBER;M"), Buffer.from([0xfc]), Buffer.from("ller GmbH\n")]);
    let body = "";
    const w = page((u, o) => { if (u.includes("/csv")) body = o.body; return { text: "order;from;to;Kunde;error\n" }; });
    w.TextDecoder = TextDecoder; // jsdom has none; browsers do
    Object.defineProperty(w.document.getElementById("csvfile"), "files", { value: [{ name: "t.csv", arrayBuffer: async () => bytes.buffer.slice(bytes.byteOffset, bytes.byteOffset + bytes.length), text: async () => new TextDecoder().decode(bytes) }] });
    w.document.getElementById("csvgo").click(); await tick();
    check(body.includes("Müller GmbH"), "Windows-1252 CSV: " + JSON.stringify(body.split("\n")[1]));
  }
}

// The data used names the datasets' folder.
{
  const w = page();
  w.eval(`show(${JSON.stringify(RESULT)})`);
  const t = w.document.getElementById("provlist").textContent;
  check(t.includes("(tariffs/data/de/de-2024-07-01.orct.json)"), "data used: " + t);
}

function done() {
  if (failed) { console.error(`test_page: ${failed} FAILED`); process.exit(1); }
  console.log("test_page: ok");
}
