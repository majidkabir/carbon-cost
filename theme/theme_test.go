package theme

import (
	"strings"
	"testing"
)

// The header links Sootcase's pages under the origin, in the page's
// language folder, with Truck carbon cost (this site) current; a language
// sootcase.org hasn't gets English.
func TestHeader(t *testing.T) {
	h := Header("da", "https://sootcase.org", "https://sootcase.org/carbon-cost", `<select id="lang"></select>`)
	for _, want := range []string{
		`<a class="brand" href="https://sootcase.org/da/">`,
		`<a href="https://sootcase.org/da/app/">Beregner</a>`,
		`<a href="https://sootcase.org/carbon-cost/?lang=da" aria-current="page">CO2-omkostninger for lastbiler</a>`,
		`<a href="https://sootcase.org/da/#signin">Log ind</a>`,
		`<select id="lang"></select>`, `class="tagline">CO₂e fra godstransport`,
	} {
		if !strings.Contains(h, want) {
			t.Errorf("da header lacks %s", want)
		}
	}
	if strings.Count(h, `aria-current="page"`) != 2 { // the menu and the bar
		t.Error("current page not marked twice")
	}
	en := Header("sv", "https://example.org", "https://example.org/cc/", "")
	if !strings.Contains(en, `<a href="https://example.org/app/">Calculator</a>`) || !strings.Contains(en, `<a href="https://example.org/cc/" aria-current="page">Truck carbon cost</a>`) || !strings.Contains(en, `href="https://example.org/">`) {
		t.Errorf("sv falls back to English: %s", en)
	}
	if Origin("https://sootcase.org/carbon-cost") != "https://sootcase.org" || Origin("") != "https://sootcase.org" {
		t.Error("Origin")
	}
	if s := Script("https://sootcase.org", "https://sootcase.org/carbon-cost"); !strings.Contains(s, `"Label":"Beregner","Path":"https://sootcase.org/da/app/"`) || strings.Contains(s[8:], "</script") && !strings.HasSuffix(s, "</script>") {
		t.Errorf("script: %.300s", s)
	}
}
