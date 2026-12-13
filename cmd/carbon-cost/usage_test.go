package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/majidkabir/carbon-cost/cost"
	"github.com/majidkabir/carbon-cost/sootcase"
)

// A trip's usage exported (POST /v1/carbon-cost/usage), priced again on
// its date (POST /v1/carbon-cost/usage/price) to the statement's totals,
// with the datasets it names served as the feed says
// (GET /v1/rates/index.json).
func TestUsageEndpoints(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(sootcase.Result{TTWKg: 90, WTWKg: 110, Legs: []sootcase.LegResult{{DistanceKm: 120, TTWKg: 90, WTWKg: 110,
			CountryKm: map[string]float64{"DK": 60, "DE": 60}}}})
	}))
	defer fake.Close()
	c, err := calculator(&sootcase.Client{BaseURL: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	c.FXHistory = nil // this release's rates only
	h := Handler(c, DefaultTiles)
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec
	}
	rec := post("/v1/carbon-cost/usage", `{"from":{"lat":54.83,"lon":9.36},"to":{"lat":53.55,"lon":9.99},"date":"2026-12-01","cargo_kg":20000,
		"truck":{"max_mass_kg":40000,"axles":5,"euro":6,"co2_class":1}}`)
	if rec.Code != 200 {
		t.Fatalf("usage: %d %s", rec.Code, rec.Body)
	}
	var ex struct {
		Usage      json.RawMessage `json:"usage"`
		EventsMeta []cost.UseMeta  `json:"events_meta"`
		Datasets   []cost.UsageDataset
		Statement  struct {
			Totals []struct{ Currency, Amount string }
		}
		Request        struct{ Date string }
		OutsideUsage   []cost.OutsideCharge `json:"outside_usage"`
		QuantitiesMeta []cost.UseMeta       `json:"quantities_meta"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ex); err != nil || len(ex.EventsMeta) == 0 || len(ex.Datasets) == 0 || len(ex.Statement.Totals) == 0 ||
		ex.Request.Date != "2026-12-01" || ex.OutsideUsage == nil || ex.QuantitiesMeta == nil {
		t.Fatalf("%v: %.500s", err, rec.Body)
	}
	rec = post("/v1/carbon-cost/usage/price", `{"usage":`+string(ex.Usage)+`,"date":"2026-12-01","include_quantities":true}`)
	if rec.Code != 200 {
		t.Fatalf("usage/price: %d %s", rec.Code, rec.Body)
	}
	var pr cost.UsagePrice
	if err := json.Unmarshal(rec.Body.Bytes(), &pr); err != nil || !pr.Complete || len(pr.Totals) != len(ex.Statement.Totals) {
		t.Fatalf("%v: %.500s", err, rec.Body)
	}
	for i, tot := range pr.Totals {
		if tot.Currency != ex.Statement.Totals[i].Currency || tot.Amount != ex.Statement.Totals[i].Amount {
			t.Errorf("total %v, the statement's %v", tot, ex.Statement.Totals[i])
		}
	}
	// The feed lists every dataset named, with its file's SHA-256.
	feed := httptest.NewRecorder()
	h.ServeHTTP(feed, httptest.NewRequest("GET", "/v1/rates/index.json", nil))
	var idx struct {
		Datasets []struct{ ID, File, SHA256, Scheme string } `json:"datasets"`
	}
	if err := json.Unmarshal(feed.Body.Bytes(), &idx); err != nil || feed.Code != 200 {
		t.Fatalf("feed: %d %v", feed.Code, err)
	}
	for _, d := range ex.Datasets {
		file := httptest.NewRecorder()
		h.ServeHTTP(file, httptest.NewRequest("GET", "/v1/rates/"+d.File, nil))
		sum := sha256.Sum256(file.Body.Bytes())
		var in bool
		for _, f := range idx.Datasets {
			in = in || f.ID == d.ID && f.File == d.File && f.SHA256 == d.SHA256 && f.Scheme != ""
		}
		if hex.EncodeToString(sum[:]) != d.SHA256 || !in {
			t.Errorf("%s: served %x, listed %s, in the feed %v", d.File, sum, d.SHA256, in)
		}
	}
	// The caller's mistakes: 400.
	for _, body := range []string{`{"usage":{"orct_usage":"0.3"},"date":"5 Jan"}`, `{"usage":{"orct_usage":"0.3"},"date":"2027-01-05","extra":1}`,
		`{"usage":{"orct_usage":"0.3","events":[{"dataset":"nope","object":"x","time":"2027-01-05T12:00:00Z"}]},"date":"2027-01-05"}`} {
		if rec := post("/v1/carbon-cost/usage/price", body); rec.Code != 400 {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

// The API's answers and data files aren't for search indexes; the toll
// pages are.
func TestNoindexAPI(t *testing.T) {
	c, err := calculator(&sootcase.Client{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	h := Handler(c, DefaultTiles)
	for path, want := range map[string]string{"/v1/rates/index.json": "noindex", "/v1/rates": "noindex", "/tolls/de": ""} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if got := rec.Header().Get("X-Robots-Tag"); got != want || rec.Code != 200 {
			t.Errorf("%s: %d, X-Robots-Tag %q, want %q", path, rec.Code, got, want)
		}
	}
}
