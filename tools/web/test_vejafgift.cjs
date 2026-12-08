// Tests the Danish vejafgift page (cmd/carbon-cost/web/vejafgift.html) in
// jsdom: the request it sends for a delivery round and what it shows.
//
// Usage: npm install jsdom@24 in a folder, then
//   NODE_PATH=<folder>/node_modules node tools/web/test_vejafgift.cjs
const fs = require("fs");
const path = require("path");
const { JSDOM } = require("jsdom");

const html = fs.readFileSync(path.join(__dirname, "../../cmd/carbon-cost/web/vejafgift.html"), "utf8")
  .replace(/<script src="[^"]*"><\/script>/g, ""); // leaflet: the map isn't tested
let failed = 0;
const check = (ok, what) => { if (!ok) { failed++; console.error("FAIL: " + what); } };
const tick = () => new Promise((r) => setTimeout(r, 30));

function page(answer, url = "http://localhost/vejafgift?lang=da") {
  const sent = [];
  const dom = new JSDOM(html, {
    url, runScripts: "dangerously", pretendToBeVisual: true,
    beforeParse(w) {
      w.fetch = async (url, opt) => {
        sent.push({ url: String(url), body: opt && opt.body ? JSON.parse(opt.body) : null });
        const a = answer(String(url), opt) || {};
        return { ok: a.status ? a.status < 400 : true, status: a.status || 200, json: async () => a.json || {} };
      };
    },
  });
  return { w: dom.window, sent };
}

// A round priced: 10 km tolled, 2 of them in a zone; two deliveries at 25 % and 75 %.
const ANSWER = {
  complete: true, distance_km: 31.4, country_km: { DK: 31.4 },
  lines: [
    { charge: "road_toll", country: "DK", component: "infrastructure", km: 10, amount: 4.4, currency: "DKK", amount_eur: 0.59 },
    { charge: "road_toll", country: "DK", component: "co2", km: 10, amount: 3.0, currency: "DKK", amount_eur: 0.4 },
    { charge: "road_toll", country: "DK", component: "air_noise", km: 10, amount: 0.4, currency: "DKK", amount_eur: 0.05 },
    { charge: "road_toll", country: "DK", component: "env_zone_surcharge", km: 2, amount: 0.78, currency: "DKK", amount_eur: 0.1 },
    { charge: "fuel_co2", country: "DK", component: "co2", amount: 5, currency: "DKK", amount_eur: 0.67 },
  ],
  shipments: [
    { id: "Bager", weight_kg: 200, distance_km: 5, share: 0.25 },
    { id: "Levering 2", weight_kg: 300, distance_km: 10, share: 0.75 },
  ],
  notes: ["DK: by OpenStreetMap along the route, it enters 12 of the tolled road segments the toll's law lists."], missing: [],
};

(async () => {
  // The request: the depot, the deliveries, back to the depot; each
  // delivery a shipment from the depot; the truck; DKK.
  {
    const { w, sent } = page(() => ({ json: ANSWER }));
    const $ = (id) => w.document.getElementById(id);
    check($("date").value >= "2027-01-05", "the date is never before the 3.5-12 t trucks pay");
    $("go").click();
    await tick();
    check(sent.length === 0 && /depotet/.test($("msg").textContent), "no request without stops: " + $("msg").textContent);
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55); addStop(55.70, 12.52)");
    const rows = $("stops").querySelectorAll("tr");
    check(rows.length === 3 && rows[0].textContent.includes("Depot") && !rows[0].querySelector("input[type=number]"), "the depot has no weight");
    rows[1].querySelector("input").value = "Bager"; rows[1].querySelector("input").dispatchEvent(new w.Event("input"));
    rows[1].querySelector("input[type=number]").value = "200"; rows[1].querySelector("input[type=number]").dispatchEvent(new w.Event("input"));
    rows[2].querySelector("input[type=number]").value = "300"; rows[2].querySelector("input[type=number]").dispatchEvent(new w.Event("input"));
    $("mass").value = "7490"; $("co2").value = "4"; $("date").value = "2027-02-01"; $("perYear").value = "200";
    $("go").click();
    await tick();
    const b = sent[0] && sent[0].body;
    check(sent[0] && sent[0].url === "v1/carbon-cost", "POSTs to v1/carbon-cost");
    check(b && b.stops.length === 4 && b.stops[0].name === "Depot" && b.stops[3].lat === 55.68 && b.stops[1].name === "Bager", "stops: " + JSON.stringify(b && b.stops));
    check(b && JSON.stringify(b.shipments) === JSON.stringify([{ id: "Bager", weight_kg: 200, from: 0, to: 1 }, { id: "Levering 2", weight_kg: 300, from: 0, to: 2 }]), "shipments: " + JSON.stringify(b && b.shipments));
    check(b && b.truck.max_mass_kg === 7490 && b.truck.co2_class === 4 && b.date === "2027-02-01" && b.currency === "DKK", "truck, date, currency: " + JSON.stringify(b));
    // What it shows: the DK vejafgift only, its km, each delivery's share, the year.
    check($("total").textContent === "8,58 kr.", "total " + $("total").textContent);
    check($("perDrop").textContent === "4,29 kr.", "per delivery " + $("perDrop").textContent);
    check($("year").textContent === "1.716,00 kr.", "per year " + $("year").textContent);
    check(/10 km afgiftsbelagt vej, heraf 2 km i miljøzone/.test($("km").textContent), "km: " + $("km").textContent);
    const drops = [...$("drops").querySelectorAll("tr")].map((tr) => [...tr.cells].map((c) => c.textContent));
    check(JSON.stringify(drops) === JSON.stringify([["Bager", "200", "5", "25 %", "2,15 kr."], ["Levering 2", "300", "10", "75 %", "6,44 kr."]]), "drops: " + JSON.stringify(drops));
    check(/andre afgifter/.test($("other").textContent), "other charges said apart: " + $("other").textContent);
    check(/enters 12/.test($("notes").textContent), "notes shown");
  }
  // A bridge fare is another charge, not vejafgift; a vejafgift missing
  // (no table for the date) is said missing, never 0 kr.
  {
    const bridge = { ...ANSWER, lines: [...ANSWER.lines, { charge: "road_toll", country: "DK", component: "toll", amount: 1000, currency: "DKK", amount_eur: 134.04 }] };
    const { w } = page(() => ({ json: bridge }));
    const $ = (id) => w.document.getElementById(id);
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55); addStop(55.70, 12.52)");
    $("go").click(); await tick();
    check($("total").textContent === "8,58 kr." && /andre afgifter.*1\.00\d,\d\d kr/.test($("other").textContent), "bridge apart: " + $("total").textContent + " / " + $("other").textContent);
    const gone = { ...ANSWER, complete: false, lines: [], shipments: ANSWER.shipments.map((x) => ({ ...x })),
      missing: [{ area: "DK", charge: "road_toll", name: "Danish km-based road toll (vejafgift)", reason: "ended", text: "DK: the vejafgift's rates end on 2027-12-31." }] };
    const p2 = page(() => ({ json: gone }));
    const $2 = (id) => p2.w.document.getElementById(id);
    p2.w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55); addStop(55.70, 12.52)");
    $2("go").click(); await tick();
    const shown = ["total", "perDrop", "year"].map((id) => $2(id).textContent).join(" ") + " " + $2("drops").textContent + " " + $2("km").textContent;
    check(!/0,00 kr|ingen vejafgift/.test(shown) && /mangler/.test(shown) && /end on 2027-12-31/.test(shown), "missing vejafgift: " + shown);
  }
  // Weights for some deliveries only: asked for all or none, nothing sent.
  {
    const { w, sent } = page(() => ({ json: ANSWER }));
    const $ = (id) => w.document.getElementById(id);
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55); addStop(55.70, 12.52)");
    const kg = $("stops").querySelectorAll("input[type=number]")[0];
    kg.value = "200"; kg.dispatchEvent(new w.Event("input"));
    $("go").click(); await tick();
    check(sent.length === 0 && /alle leveringer/.test($("msg").textContent), "some weights: " + $("msg").textContent);
  }
  // Blank weights: equal ones; no way back: the depot not again.
  {
    const { w, sent } = page(() => ({ json: ANSWER }));
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55); addStop(55.70, 12.52)");
    w.document.getElementById("back").checked = false;
    w.document.getElementById("go").click();
    await tick();
    const b = sent[0].body;
    check(b.stops.length === 3 && b.shipments.every((s) => s.weight_kg === 100), "equal weights, no way back: " + JSON.stringify(b));
  }
  // Under 3,501 kg: refused, nothing sent. A server error: its text.
  {
    const { w, sent } = page(() => ({ status: 400, json: { error: "truck: bad" } }));
    const $ = (id) => w.document.getElementById(id);
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55)");
    $("mass").value = "3500"; $("go").click(); await tick();
    check(sent.length === 0 && /3.501/.test($("msg").textContent), "3,500 kg refused: " + $("msg").textContent);
    $("mass").value = "7500"; $("go").click(); await tick();
    check($("msg").textContent === "truck: bad" && $("out").hidden, "server error shown: " + $("msg").textContent);
  }
  // Stops by address: the list from v1/dk/addresses, a pick placed at its
  // position from v1/dk/addresses/{id}, named by its text; a stale list
  // (typed on since) isn't shown; nothing found is said.
  {
    const ADDR = { addresses: [{ id: "0a3f507b-24a4-32b8-e044-0003ba298018", text: "Vestergade 1, 1456 København K" }, { id: "0a3f5089-e3c7-32b8-e044-0003ba298018", text: "Vestergade 1, 5000 Odense C" }] };
    const { w, sent } = page((url) => {
      if (url.startsWith("v1/dk/addresses?q=Vesterg")) return { json: url.includes("Vestergade%201") ? ADDR : { addresses: [] } };
      if (url === "v1/dk/addresses/0a3f5089-e3c7-32b8-e044-0003ba298018") return { json: { id: "0a3f5089-e3c7-32b8-e044-0003ba298018", text: "Vestergade 1, 5000 Odense C", lat: 55.395745, lon: 10.384152 } };
      if (url.startsWith("v1/dk/addresses?q=Nowhere")) return { json: { addresses: [] } };
      return { json: ANSWER };
    });
    const $ = (id) => w.document.getElementById(id);
    const type = async (v) => { $("addr").value = v; $("addr").dispatchEvent(new w.Event("input")); await new Promise((r) => setTimeout(r, 320)); };
    await type("Vestergade 1");
    const opts = [...$("addrlist").querySelectorAll("li")].map((li) => li.textContent);
    check(!$("addrlist").hidden && opts.length === 2 && opts[1] === "Vestergade 1, 5000 Odense C", "address list: " + JSON.stringify(opts));
    // Down to the second, Enter.
    $("addr").dispatchEvent(new w.KeyboardEvent("keydown", { key: "ArrowDown" }));
    $("addr").dispatchEvent(new w.KeyboardEvent("keydown", { key: "Enter" }));
    await tick();
    const st = w.eval("stops");
    check(st.length === 1 && st[0].lat === 55.395745 && st[0].name === "Vestergade 1, 5000 Odense C" && $("addr").value === "" && $("addrlist").hidden, "picked: " + JSON.stringify(st));
    check($("stops").querySelector("input").value === "Vestergade 1, 5000 Odense C", "the stop named by its address");
    await type("Nowhere 99");
    check($("addrlist").hidden && $("msg").textContent === "Ingen adresse fundet.", "nothing found: " + $("msg").textContent);
    // Typed on while a search is out: its late list isn't shown.
    let release;
    const orig = w.fetch;
    w.fetch = async (u, o) => { if (String(u).includes("Vestergade%201")) await new Promise((r) => { release = r; }); return orig(u, o); };
    $("addr").value = "Vestergade 1"; $("addr").dispatchEvent(new w.Event("input"));
    await new Promise((r) => setTimeout(r, 320)); // the search is sent, unanswered
    $("addr").value = "Ve"; $("addr").dispatchEvent(new w.Event("input"));
    release(); await tick();
    check($("addrlist").hidden && $("addr").value === "Ve", "a late list not shown");
    // A pick while a newer search waits for its debounce: the pick stands,
    // no list opens after it, and text typed after the pick is kept.
    w.fetch = orig;
    await type("Vestergade 1");
    $("addr").value = "Vestergade 10"; $("addr").dispatchEvent(new w.Event("input"));
    $("addrlist").querySelectorAll("li")[1].dispatchEvent(new w.Event("pointerdown"));
    $("addr").value = "Vestergade 10x";
    await new Promise((r) => setTimeout(r, 320));
    const st2 = w.eval("stops");
    check(st2.length === 2 && st2[1].name === "Vestergade 1, 5000 Odense C" && $("addrlist").hidden && $("addr").value === "Vestergade 10x", "pick with a search pending: " + st2.length + " " + $("addr").value);
    w.eval("stops.splice(1)"); w.eval("drawStops()");
    w.eval("addStop(55.68, 12.57)");
    $("go").click(); await tick();
    const b = sent.find((x) => x.url === "v1/carbon-cost").body;
    check(b.stops[0].name === "Vestergade 1, 5000 Odense C" && b.stops[0].lat === 55.395745, "depot by address in the request: " + JSON.stringify(b.stops[0]));
  }
  // A street with no number yet ("KÅLAGER"): its streets are listed; a pick
  // searches its house numbers, the caret where the number goes.
  {
    const STREETS = { addresses: [{ id: "54eaa229-9558-4e87-8a6f-f90554f43436", text: "Kålagervej, 2300 København S", street: "Kålagervej", postcode: "2300", city: "København S", next: "Kålagervej , 2300 København S" }] };
    const NUMS = { addresses: [{ id: "0a3f507b-0000-32b8-e044-0003ba298018", text: "Kålagervej 1, 2300 København S" }] };
    const { w } = page((url) => {
      if (url === "v1/dk/addresses?q=" + encodeURIComponent("KÅLAGER")) return { json: STREETS };
      if (url === "v1/dk/addresses?q=" + encodeURIComponent("Kålagervej , 2300 København S")) return { json: NUMS };
      return { json: { addresses: [] } };
    });
    const $ = (id) => w.document.getElementById(id);
    $("addr").value = "KÅLAGER"; $("addr").dispatchEvent(new w.Event("input"));
    await new Promise((r) => setTimeout(r, 320));
    check($("addrlist").textContent === "Kålagervej, 2300 København S …" && !$("addrlist").hidden, "streets listed: " + $("addrlist").textContent + " / " + $("msg").textContent);
    $("addr").dispatchEvent(new w.KeyboardEvent("keydown", { key: "Enter" }));
    await new Promise((r) => setTimeout(r, 320));
    check($("addr").value === "Kålagervej , 2300 København S" && $("addr").selectionStart === 11 && $("addrlist").textContent === "Kålagervej 1, 2300 København S",
      "street picked, its numbers listed: " + $("addr").value + " @" + $("addr").selectionStart + " " + $("addrlist").textContent);
  }
  // Typed on (a search out, unanswered), then the street still listed
  // picked: the late answer for the typed text isn't shown.
  {
    const STREETS = { addresses: [{ id: "54eaa229-9558-4e87-8a6f-f90554f43436", text: "Kålagervej, 2300 København S", next: "Kålagervej , 2300 København S" }] };
    let release;
    const { w } = page((url) => (url.includes(encodeURIComponent("Kålagervej , 2300")) ? { json: { addresses: [] } } : { json: STREETS }));
    const $ = (id) => w.document.getElementById(id);
    $("addr").value = "KÅLAGER"; $("addr").dispatchEvent(new w.Event("input"));
    await new Promise((r) => setTimeout(r, 320));
    const orig = w.fetch;
    w.fetch = async (u, o) => { if (String(u).includes("KÅLAGERV") || String(u).includes(encodeURIComponent("KÅLAGERV"))) await new Promise((r) => { release = r; }); return orig(u, o); };
    $("addr").value = "KÅLAGERV"; $("addr").dispatchEvent(new w.Event("input"));
    await new Promise((r) => setTimeout(r, 320)); // its search is out
    $("addr").dispatchEvent(new w.KeyboardEvent("keydown", { key: "Enter" })); // the street still listed
    release(); await tick();
    check($("addrlist").hidden, "late street list not shown: " + $("addrlist").textContent);
  }
  // The stops on the map: badges drawn in the page (D, 1, 2…), not
  // Leaflet's pin images.
  {
    const icons = [];
    const L = { map: () => ({ setView() { return this; }, on() {}, getZoom: () => 7 }), tileLayer: () => ({ addTo() {} }),
    divIcon: (o) => o, marker: (ll, o) => { const m = { addTo() { return this; }, on(e, f) { this[e] = f; }, remove() {}, getLatLng: () => ({ lat: 55.7, lng: 12.6 }) }; icons.push(o.icon); markers.push(m); return m; },
      polyline: (pts) => { lines.push(pts); return { addTo() { return this; }, remove() {} }; } };
    const lines = [], markers = [];
    const dom = new JSDOM(html, { url: "http://localhost/vejafgift?lang=da", runScripts: "dangerously", beforeParse(w) { w.L = L; } });
    dom.window.eval("addStop(55.68, 12.57); addStop(55.69, 12.55)");
    const last = icons.slice(-2);
    check(last.length === 2 && last[0] && /depot/.test(last[0].className) && last[0].html === "<span>D</span>" && last[1].html === "<span>1</span>" && !last[1].iconUrl,
      "badges: " + JSON.stringify(last));
    // The order driven, back to the depot: depot, 1, depot.
    check(JSON.stringify(lines[lines.length - 1]) === JSON.stringify([[55.68, 12.57], [55.69, 12.55], [55.68, 12.57]]), "order line: " + JSON.stringify(lines[lines.length - 1]));
    dom.window.document.getElementById("back").checked = false; dom.window.document.getElementById("back").dispatchEvent(new dom.window.Event("change"));
    check(JSON.stringify(lines[lines.length - 1]) === JSON.stringify([[55.68, 12.57], [55.69, 12.55]]), "no way back: " + JSON.stringify(lines[lines.length - 1]));
    // A marker dragged: the stop moves, the line follows.
    markers[markers.length - 1].dragend();
    check(JSON.stringify(dom.window.eval("stops.map(s => [s.lat, s.lon])")) === JSON.stringify([[55.68, 12.57], [55.7, 12.6]]) &&
      JSON.stringify(lines[lines.length - 1]) === JSON.stringify([[55.68, 12.57], [55.7, 12.6]]), "dragged: " + JSON.stringify(lines[lines.length - 1]));
  }
  // After pricing, the map shows the answer's route (not straight lines);
  // stops moved since: the route goes, the dashed order line is back.
  {
    const drawn = [];
    let removed = 0;
    const mk = () => ({ addTo() { return this; }, on(e, f) { this[e] = f; }, remove() { removed++; }, getLatLng: () => ({ lat: 55.7, lng: 12.6 }) });
    const L = { map: () => ({ setView() { return this; }, on() {}, getZoom: () => 7, fitBounds() { drawn.push("fit"); } }), tileLayer: () => ({ addTo() {} }),
      divIcon: (o) => o, marker: () => { const m = mk(); markers.push(m); return m; },
      polyline: (pts, o) => { const l = { pts, o, bindTooltip(f) { this.tip = f; return this; }, addTo(g) { if (g && g.lines) g.lines.push(this); else drawn.push(this); return this; }, remove() { this.gone = true; } }; return l; },
      featureGroup: () => ({ lines: [], addTo() { drawn.push(this); return this; }, remove() { this.gone = true; }, getBounds() { return {}; } }) };
    const markers = [];
    const routed = { ...ANSWER, route: [{ kind: "road", country: "DK", km: 12, points: [[12.57, 55.68], [12.56, 55.685], [12.55, 55.69]] }, { kind: "road", country: "DK", km: 1, points: [[12.55, 55.69], [12.57, 55.68]] }],
      toll_segments: [{ country: "DK", id: "101_0001", km: 0.63, count: 2, lines: [[[12.57, 55.68], [12.565, 55.682]]] },
        { country: "DK", id: "101_0002", km: 1.4, zone: true, count: 1, lines: [[[12.565, 55.682], [12.56, 55.685]], [[12.5651, 55.682], [12.5601, 55.685]]] }] };
    const dom = new JSDOM(html, { url: "http://localhost/vejafgift?lang=da", runScripts: "dangerously",
      beforeParse(w) { w.L = L; w.fetch = async () => ({ ok: true, status: 200, json: async () => routed }); } });
    const w = dom.window, $ = (id) => w.document.getElementById(id);
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55)");
    $("go").click(); await tick();
    const group = drawn.filter((x) => x.lines).at(-1);
    check(group && !group.gone && group.lines.length === 5 && JSON.stringify(group.lines[0].pts) === JSON.stringify([[55.68, 12.57], [55.685, 12.56], [55.69, 12.55]]) && !group.lines[0].o.dashArray,
      "the priced route drawn: " + JSON.stringify(group && group.lines.map((l) => l.pts)));
    // Over it the segments entered, each line, zone ones in their colour.
    const segs = group.lines.slice(2);
    check(group.lines[0].o.color === "#8C96A3" && segs[0].o.color === "#1F5E8C" && segs[1].o.color === "#D9480F" && segs[2].o.color === "#D9480F"
      && JSON.stringify(segs[0].pts) === JSON.stringify([[55.68, 12.57], [55.682, 12.565]]), "the tolled segments drawn: " + JSON.stringify(segs.map((l) => [l.o.color, l.pts])));
    check(segs[0].tip() === "Segment 101_0001: 0,63 km, talt 2 gange" && segs[1].tip() === "Segment 101_0002: 1,4 km, miljøzone", "segment tooltips: " + segs[0].tip() + " | " + segs[1].tip());
    check(!$("legend").hidden, "the legend shown with the route");
    const dashed = drawn.filter((x) => x.o && x.o.dashArray === "6 6");
    check(dashed.length && dashed.at(-1).gone, "no straight order line over the route");
    check(drawn.includes("fit"), "the map fits the route");
    $("lang").value = "en"; $("lang").dispatchEvent(new w.Event("change"));
    check(!group.gone, "the route stays on a language change");
    check(segs[1].tip() === "Segment 101_0002: 1.4 km, environmental zone" && $("legend").textContent.includes("environmental zone"), "tooltips and legend in English: " + segs[1].tip());
    markers.at(-1).dragend();
    const after = drawn.filter((x) => x.o && x.o.dashArray === "6 6").at(-1);
    check(group.gone && after && !after.gone && $("legend").hidden, "a stop moved: the route and legend go, the order line is back");
  }
  // A round that pays no vejafgift (a 7.5 t truck before 2027): the route,
  // no segments, no legend.
  {
    const drawn = [];
    const L = { map: () => ({ setView() { return this; }, on() {}, getZoom: () => 7, fitBounds() {} }), tileLayer: () => ({ addTo() {} }),
      divIcon: (o) => o, marker: () => ({ addTo() { return this; }, on() {}, remove() {} }),
      polyline: (pts, o) => ({ pts, o, bindTooltip() { return this; }, addTo(g) { if (g && g.lines) g.lines.push(this); return this; }, remove() {} }),
      featureGroup: () => ({ lines: [], addTo() { drawn.push(this); return this; }, remove() {}, getBounds() { return {}; } }) };
    const free = { ...ANSWER, lines: (ANSWER.lines || []).filter((l) => !(l.charge === "road_toll" && l.country === "DK")), missing: [],
      route: [{ kind: "road", country: "DK", km: 2, points: [[12.57, 55.68], [12.55, 55.69]] }],
      toll_segments: [{ country: "DK", id: "101_0001", km: 0.63, count: 1, lines: [[[12.57, 55.68], [12.565, 55.682]]] }] };
    const dom = new JSDOM(html, { url: "http://localhost/vejafgift?lang=da", runScripts: "dangerously",
      beforeParse(w) { w.L = L; w.fetch = async () => ({ ok: true, status: 200, json: async () => free }); } });
    const w = dom.window, $ = (id) => w.document.getElementById(id);
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55)");
    $("go").click(); await tick();
    const g = drawn.at(-1);
    check(g && g.lines.length === 1 && $("legend").hidden, "no vejafgift: only the route, no segments or legend: " + (g && g.lines.length));
  }
  // While a round is priced, Beregn waits (one answer at a time).
  {
    const { w, sent } = page(() => ({ json: ANSWER }));
    const $ = (id) => w.document.getElementById(id);
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55)");
    $("go").click();
    check($("go").disabled, "Beregn disabled while pricing");
    $("go").click();
    await tick();
    check(sent.length === 1 && !$("go").disabled, "one request, then Beregn again: " + sent.length);
  }
  // In English: ?lang=en, the browser's language if not Danish, and the
  // picker, which turns the result shown too; the request is the same.
  {
    const { w, sent } = page(() => ({ json: ANSWER }), "http://localhost/vejafgift?lang=en");
    const $ = (id) => w.document.getElementById(id);
    check(w.document.documentElement.lang === "en" && $("go").textContent === "Calculate" && /From 5 January 2027/.test(w.document.querySelector(".sub").textContent), "English page");
    w.eval("addStop(55.68, 12.57); addStop(55.69, 12.55); addStop(55.70, 12.52)");
    check($("stops").textContent.includes("Delivery 2"), "English stops: " + $("stops").textContent);
    $("perYear").value = "200";
    $("go").click(); await tick();
    check(sent[0].body.shipments[1].id === "Delivery 2", "English shipment ids: " + JSON.stringify(sent[0].body.shipments));
    check($("total").textContent === "DKK 8.58" && $("year").textContent === "DKK 1,716.00" && /10 km of tolled road, 2 km of it in an environmental zone/.test($("km").textContent), "English result: " + $("total").textContent + " " + $("year").textContent + " " + $("km").textContent);
    $("perYear").value = "100"; // edited after pricing: the result keeps 200
    $("lang").value = "da"; $("lang").dispatchEvent(new w.Event("change"));
    check($("year").textContent === "1.716,00 kr.", "per year as priced: " + $("year").textContent);
    check($("total").textContent === "8,58 kr." && $("go").textContent === "Beregn" && /afgiftsbelagt vej/.test($("km").textContent) && $("stops").textContent.includes("Levering 2"), "picker to Danish: " + $("total").textContent + " " + $("km").textContent);
    const p2 = page(() => ({ json: ANSWER }), "http://localhost/vejafgift");
    check(p2.w.document.getElementById("go").textContent === "Calculate", "a browser in English gets English");
    const p3 = page(() => ({ json: ANSWER }), "http://localhost/vejafgift");
    p3.w.document.getElementById("go").click(); await tick();
    check(p3.w.document.getElementById("msg").textContent === "Give the depot and at least one delivery (an address or a click on the map).", "English message: " + p3.w.document.getElementById("msg").textContent);
  }
  // On the site's header (the server puts Sootcase's in): the picker sits
  // in its tools and the header is relabelled in the page's language.
  {
    const themed = html.replace("<!--top-->", '<header id="sc-top"><div class="top-tools" id="top-tools"></div></header>')
      .replace("<!--topscript-->", "<script>window.sootcaseTop = (c) => { window._top = c; };</script>");
    const dom = new JSDOM(themed, { url: "http://localhost/vejafgift?lang=en", runScripts: "dangerously" });
    const w = dom.window, $ = (id) => w.document.getElementById(id);
    check($("top-tools").contains($("lang")) && w._top === "en", "picker in the header, header in English: " + w._top);
    $("lang").value = "da"; $("lang").dispatchEvent(new w.Event("change"));
    check(w._top === "da" && $("lang").getAttribute("aria-label") === "Sprog", "header relabelled: " + w._top);
  }
  // Every key has both languages.
  {
    const { w } = page(() => ({}));
    const da = Object.keys(w.eval("STR.da")).sort().join(), en = Object.keys(w.eval("STR.en")).sort().join();
    check(da === en, "keys differ: " + da + " / " + en);
  }
  if (failed) { console.error(failed + " failed"); process.exit(1); }
  console.log("test_vejafgift: ok");
})();
