// Package theme is Sootcase's look for carbon-cost's pages, which are
// served under sootcase.org/carbon-cost: its colours (light and dark), type,
// header with the site's navigation, panels, buttons, fields and footer,
// as sootcase.org has them (December 2026).
package theme

import (
	"encoding/json"
	"html"
	"net/url"
	"strings"
)

// CSS is the shared stylesheet: Sootcase's tokens and components, plus
// --carbon and --co2bg for the CO2 parts carbon-cost marks.
const CSS = `
:root { --paper: #EEF1F4; --sheet: #fff; --ink: #1D2A38; --muted: #5A6878; --rule: #C9D2DC; --blue: #1F5E8C; --signal: #F2B705; --error: #B42318; --green: #2F8F5B;
  --carbon: #B4532A; --co2bg: #FBF1EC; --soft: #F6F8FA; --hl: #EAF2F8; --warnbg: #FFF8E6; --warnline: #E3B341;
  --font: "Bahnschrift","DIN Alternate","D-DIN","DIN 2014","Barlow Semi Condensed","Roboto Condensed","Arial Narrow","DejaVu Sans Condensed",sans-serif; color-scheme: light dark; }
@media (prefers-color-scheme: dark) {
  :root { --paper: #121B25; --sheet: #1A2633; --ink: #E6ECF2; --muted: #9AA8B7; --rule: #2E3E4F; --blue: #7FB4DD; --error: #FF8A80; --green: #5CC48A;
    --carbon: #F0936A; --co2bg: #2C221E; --soft: #1F2D3B; --hl: #1E3346; --warnbg: #2E2716; --warnline: #8A6D1F; }
}
* { box-sizing: border-box; }
html { font-family: var(--font); color: var(--ink); background: var(--paper); }
body { margin: 0; line-height: 1.5; }
.wrap { max-width: 1240px; margin: 0 auto; padding: 0 24px 48px; }
h1, h2, h3 { font-weight: 600; letter-spacing: .01em; }
a { color: var(--blue); }
.top { padding: 24px 0 8px; margin-bottom: 16px; line-height: 1.45; display: flex; flex-wrap: wrap; align-items: center; gap: 4px 18px; }
.brand { font-size: 2rem; font-weight: 600; letter-spacing: .02em; line-height: 1.2; color: inherit; text-decoration: none; display: inline-flex; align-items: center; gap: 8px; }
.brand svg { flex: 0 0 auto; }
.top p { margin: 0; color: var(--muted); }
.top-tools { margin-left: auto; display: flex; align-items: center; gap: 10px; }
.top-tools select { width: auto; border-radius: 6px; padding: 8px 12px; }
nav.site { flex-basis: 100%; display: flex; flex-wrap: wrap; gap: 0 16px; font-size: .95rem; }
nav.site a, .site-menu a { text-decoration: none; padding: 4px 0; }
nav.site a:hover { text-decoration: underline; }
nav.site a[aria-current], .site-menu a[aria-current] { text-decoration: underline 2px; text-underline-offset: 4px; }
details.menu { position: relative; display: none; }
details.menu > summary { list-style: none; cursor: pointer; border: 1px solid var(--rule); border-radius: 6px; padding: 8px 14px; background: var(--sheet); color: var(--ink); }
details.menu > summary::-webkit-details-marker { display: none; }
details.menu > summary::before { content: "\2630  "; color: var(--muted); }
.site-menu { position: absolute; right: 0; z-index: 40; margin-top: 6px; width: min(300px, calc(100vw - 32px)); padding: 6px 0; background: var(--sheet); border: 1px solid var(--rule); border-radius: 8px; box-shadow: 0 8px 24px rgba(0,0,0,.16); display: flex; flex-direction: column; }
.site-menu a { padding: 11px 16px; }
.site-menu a:hover { background: var(--paper); }
details.i18n-langs { position: relative; }
details.i18n-langs summary { cursor: pointer; list-style: none; color: var(--ink); border: 1px solid var(--rule); border-radius: 6px; padding: 8px 12px; background: var(--sheet); user-select: none; }
details.i18n-langs summary::-webkit-details-marker { display: none; }
details.i18n-langs summary::after { content: " \25BE"; color: var(--muted); }
details.i18n-langs ul { position: absolute; right: 0; z-index: 30; margin: 4px 0 0; padding: 6px 0; list-style: none; background: var(--sheet); border: 1px solid var(--rule); border-radius: 8px; box-shadow: 0 6px 18px rgba(0,0,0,.12); min-width: 160px; max-height: 70vh; overflow-y: auto; }
details.i18n-langs li a, details.i18n-langs li b { display: block; padding: 4px 14px; white-space: nowrap; text-decoration: none; }
details.i18n-langs li b { color: var(--ink); background: var(--paper); }
details.i18n-langs li a:hover { background: var(--paper); }
@media (max-width: 700px) {
  .top { gap: 4px 10px; }
  .brand { font-size: 1.45rem; gap: 6px; }
  .brand svg { width: 26px; height: 26px; }
  .top-tools { gap: 6px; }
  details.menu > summary { padding: 8px 11px; }
  .top .tagline { order: 3; flex-basis: 100%; font-size: .9rem; }
  details.menu { display: block; }
  nav.site { display: none; }
  .top-tools details.i18n-langs summary { padding: 8px 10px; }
}
@media (max-width: 900px) {
  .wrap { padding: 0 16px 40px; }
  .top { padding: 16px 0 4px; margin-bottom: 12px; }
}
.skip { position: absolute; left: -9999px; top: 8px; z-index: 60; background: var(--sheet); color: var(--blue); padding: 10px 14px; border: 2px solid var(--blue); border-radius: 4px; }
.skip:focus { left: 16px; }
:focus-visible { outline: 3px solid var(--signal); outline-offset: 2px; }
.sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
.panel { background: var(--sheet); border: 1px solid var(--rule); border-radius: 6px; padding: 20px; margin-bottom: 18px; }
.btn { display: inline-block; border: 1px solid var(--blue); background: transparent; color: var(--blue); padding: 10px 16px; border-radius: 4px; cursor: pointer; font: inherit; text-decoration: none; }
.btn.primary { background: var(--blue); color: var(--sheet); }
input, select, textarea { font: inherit; padding: 10px 12px; border: 1px solid var(--rule); border-radius: 4px; background: var(--sheet); color: var(--ink); min-width: 0; max-width: 100%; }
input[type=checkbox], input[type=radio] { width: auto; padding: 0; }
table { width: 100%; border-collapse: collapse; font-size: .9rem; }
td, th { text-align: left; padding: 6px 8px 6px 0; border-bottom: 1px solid var(--rule); }
code, pre { font-family: ui-monospace, Consolas, monospace; font-size: .85rem; }
footer { color: var(--muted); font-size: .8rem; margin-top: 28px; }
footer a { color: var(--blue); }
`

// Origin is the scheme and host of a public URL (https://sootcase.org for
// https://sootcase.org/carbon-cost): where Sootcase's own pages are.
func Origin(public string) string {
	u, err := url.Parse(public)
	if err != nil || u.Host == "" {
		return "https://sootcase.org"
	}
	return u.Scheme + "://" + u.Host
}

type navItem struct{ Label, Path string }

type lang struct {
	Tagline, Menu string
	Nav           []string // the labels, in navPaths' order
}

// navPaths are Sootcase's pages in its navigation, Truck carbon cost (this)
// fourth ("" marks it).
var navPaths = []string{"app/", "recommend", "targets", "", "guides", "learn", "comparison", "methodology", "mcp", "#signin"}

// langs are sootcase.org's languages, its own labels (December 2026);
// carbon-cost's other languages get the English ones.
var langs = map[string]lang{
	"en": {"Freight CO₂e following the GLEC Framework and ISO 14083", "Menu", []string{"Calculator", "Recommendations", "Reduction targets", "Truck carbon cost", "Guides", "Learn", "Compared with other tools", "Methodology", "For AI assistants", "Sign in"}},
	"da": {"CO₂e fra godstransport efter GLEC Framework og ISO 14083", "Menu", []string{"Beregner", "Anbefalinger", "Reduktionsmål", "CO2-omkostninger for lastbiler", "Vejledninger", "Lær", "Sammenlignet med andre værktøjer", "Metode", "Til AI-assistenter", "Log ind"}},
	"de": {"CO₂e im Güterverkehr nach dem GLEC Framework und ISO 14083", "Menü", []string{"Rechner", "Empfehlungen", "Reduktionsziele", "CO2-Kosten für Lkw", "Leitfäden", "Lernen", "Vergleich mit anderen Tools", "Methodik", "Für KI-Assistenten", "Anmelden"}},
	"pl": {"CO₂e w transporcie towarowym zgodnie z GLEC Framework i ISO 14083", "Menu", []string{"Kalkulator", "Rekomendacje", "Cele redukcji", "Koszt CO2 ciężarówki", "Poradniki", "Nauka", "Porównanie z innymi narzędziami", "Metodyka", "Dla asystentów AI", "Zaloguj się"}},
	"fr": {"Le CO₂e du fret selon le GLEC Framework et l’ISO 14083", "Menu", []string{"Calculateur", "Recommandations", "Objectifs de réduction", "Coût carbone du camion", "Guides", "Apprendre", "Comparaison avec d’autres outils", "Méthodologie", "Pour les assistants IA", "Se connecter"}},
	"es": {"CO₂e del transporte de mercancías según el GLEC Framework y la ISO 14083", "Menú", []string{"Calculadora", "Recomendaciones", "Objetivos de reducción", "Coste de carbono del camión", "Guías", "Aprender", "Comparación con otras herramientas", "Metodología", "Para asistentes de IA", "Iniciar sesión"}},
	"it": {"La CO₂e del trasporto merci secondo il GLEC Framework e la ISO 14083", "Menu", []string{"Calcolatore", "Raccomandazioni", "Obiettivi di riduzione", "Costo del carbonio del camion", "Guide", "Impara", "Confronto con altri strumenti", "Metodologia", "Per assistenti IA", "Accedi"}},
	"nl": {"CO₂e van goederenvervoer volgens het GLEC Framework en ISO 14083", "Menu", []string{"Calculator", "Aanbevelingen", "Reductiedoelen", "CO2-kosten van vrachtwagens", "Handleidingen", "Leren", "Vergeleken met andere tools", "Methodiek", "Voor AI-assistenten", "Inloggen"}},
}

// nav is a language's navigation: label and href, Sootcase's pages under
// origin (in the language's folder), Truck carbon cost under base.
func nav(code, origin, base string) (lang, []navItem) {
	l, ok := langs[code]
	if !ok {
		l, code = langs["en"], "en"
	}
	pre := origin + "/"
	if code != "en" {
		pre += code + "/"
	}
	items := make([]navItem, len(navPaths))
	for i, p := range navPaths {
		href := pre + p
		if p == "" {
			href = strings.TrimRight(base, "/") + "/"
			if code != "en" {
				href += "?lang=" + code
			}
		}
		items[i] = navItem{l.Nav[i], href}
	}
	return l, items
}

// SitePage is a sootcase.org page in a language: in the language's folder
// when sootcase.org has the language, else the English page.
func SitePage(code, origin, path string) string {
	pre := strings.TrimRight(origin, "/") + "/"
	if _, ok := langs[code]; ok && code != "en" {
		pre += code + "/"
	}
	return pre + strings.TrimLeft(path, "/")
}

const logo = `<svg width="30" height="30" viewBox="0 0 64 64" aria-hidden="true"><path d="M24 22V17a4 4 0 0 1 4-4h8a4 4 0 0 1 4 4v5" fill="none" stroke="currentColor" stroke-width="4"/><rect x="8" y="22" width="48" height="34" rx="7" fill="none" stroke="currentColor" stroke-width="4"/><path d="M18 47C27 47 25 34 33 34S41 30 46 31" fill="none" stroke="var(--green)" stroke-width="3" stroke-linecap="round" stroke-dasharray="0.1 5.5"/><circle cx="18" cy="47" r="3.5" fill="currentColor"/><circle cx="46" cy="31" r="4" fill="var(--green)"/></svg>`

// Header is sootcase.org's header for a carbon-cost page in a language:
// the brand, tagline, tools (the page's own language picker, HTML) and the
// site's navigation with Truck carbon cost current, a menu on narrow
// screens. origin: Sootcase's (Origin); base: carbon-cost's public URL.
func Header(code, origin, base, tools string) string {
	a, b := HeaderParts(code, origin, base)
	return a + tools + b
}

// HeaderParts is Header before and after the tools, for a template that
// renders its own.
func HeaderParts(code, origin, base string) (string, string) {
	l, items := nav(code, origin, base)
	home := origin + "/"
	if _, ok := langs[code]; ok && code != "en" {
		home += code + "/"
	}
	var b strings.Builder
	b.WriteString(`<header class="top" id="sc-top"><a class="brand" href="` + html.EscapeString(home) + `">` + logo + `Sootcase</a> <p class="tagline">` + html.EscapeString(l.Tagline) + `</p> <div class="top-tools" id="top-tools">`)
	before := b.String()
	b.Reset()
	b.WriteString(`<details class="menu"><summary>` + html.EscapeString(l.Menu) + `</summary><nav class="site-menu" aria-label="Site">`)
	links := func() {
		for i, it := range items {
			cur := ""
			if navPaths[i] == "" {
				cur = ` aria-current="page"`
			}
			b.WriteString(`<a href="` + html.EscapeString(it.Href()) + `"` + cur + `>` + html.EscapeString(it.Label) + `</a>`)
		}
	}
	links()
	b.WriteString(`</nav></details></div><nav class="site" aria-label="Site">`)
	links()
	b.WriteString(`</nav></header>`)
	return before, b.String()
}

// Href is the item's link.
func (n navItem) Href() string { return n.Path }

// Script relabels the header for a language the page switches to in the
// browser: window.sootcaseTop(code).
func Script(origin, base string) string {
	data := map[string][]navItem{}
	tags := map[string][]string{}
	for code := range langs {
		l, items := nav(code, origin, base)
		data[code] = items
		tags[code] = []string{l.Tagline, l.Menu, origin + "/" + map[bool]string{true: "", false: code + "/"}[code == "en"]}
	}
	j, _ := json.Marshal(map[string]any{"nav": data, "tags": tags})
	s := strings.ReplaceAll(string(j), "</", `<\/`)
	return `<script>window.sootcaseTop = (function (D) { return function (code) {
  const items = D.nav[code] || D.nav.en, t = D.tags[code] || D.tags.en, top = document.getElementById("sc-top");
  if (!top) return;
  top.querySelector(".tagline").textContent = t[0];
  top.querySelector("details.menu summary").textContent = t[1];
  top.querySelector(".brand").href = t[2];
  for (const nav of top.querySelectorAll("nav")) nav.querySelectorAll("a").forEach((a, i) => { a.textContent = items[i].Label; a.href = items[i].Path; });
}; })(` + s + `);</script>`
}
