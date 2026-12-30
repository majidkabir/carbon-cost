// Package fx gets the euro foreign exchange reference rates the European
// Central Bank publishes each working day around 16:00 CET, for converting
// tolls in other currencies to euros.
package fx

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// ECBURL is the ECB's daily reference rates.
const ECBURL = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml"

// Source names the rates, for notes.
const Source = "ECB euro foreign exchange reference rates"

// Rates are units of each currency per euro on a date.
type Rates struct {
	Date   string             `json:"date"`
	PerEUR map[string]float64 `json:"per_eur"`
}

// Parse reads the ECB's eurofxref XML.
func Parse(r io.Reader) (Rates, error) {
	var doc struct {
		Cube struct {
			Cube []struct {
				Time  string `xml:"time,attr"`
				Rates []struct {
					Currency string `xml:"currency,attr"`
					Rate     string `xml:"rate,attr"`
				} `xml:"Cube"`
			} `xml:"Cube"`
		} `xml:"Cube"`
	}
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return Rates{}, fmt.Errorf("fx: %w", err)
	}
	if len(doc.Cube.Cube) == 0 {
		return Rates{}, fmt.Errorf("fx: no rates in the file")
	}
	day := doc.Cube.Cube[0]
	out := Rates{Date: day.Time, PerEUR: map[string]float64{}}
	for _, r := range day.Rates {
		v, err := strconv.ParseFloat(r.Rate, 64)
		if err != nil || v <= 0 {
			return Rates{}, fmt.Errorf("fx: bad rate %q for %s", r.Rate, r.Currency)
		}
		out.PerEUR[r.Currency] = v
	}
	return out, nil
}

// Fetch gets the latest rates from url (default ECBURL).
func Fetch(ctx context.Context, hc *http.Client, url string) (Rates, error) {
	if url == "" {
		url = ECBURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Rates{}, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Rates{}, fmt.Errorf("fx: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Rates{}, fmt.Errorf("fx: %s: HTTP %d", url, resp.StatusCode)
	}
	return Parse(io.LimitReader(resp.Body, 1<<20))
}

// Cache keeps the rates for TTL (default 6 hours); on a failed refresh it
// keeps serving the last rates it got. Only one refresh runs at a time and
// the lock is never held during it: while it runs, other callers get the
// stale rates, or wait for it when there are none yet.
type Cache struct {
	// URL defaults to ECBURL, HTTP to a client with a 15-second timeout.
	URL  string
	HTTP *http.Client
	TTL  time.Duration

	mu       sync.Mutex
	r        Rates
	at       time.Time
	err      error
	inflight chan struct{}
	now      func() time.Time
}

// Get returns the rates, fetching them when the cached ones are stale.
func (c *Cache) Get(ctx context.Context) (Rates, error) {
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	ttl := c.TTL
	if ttl == 0 {
		ttl = 6 * time.Hour
	}
	c.mu.Lock()
	if c.r.Date != "" && now().Sub(c.at) < ttl {
		r := c.r
		c.mu.Unlock()
		return r, nil
	}
	if ch := c.inflight; ch != nil {
		have := c.r
		c.mu.Unlock()
		if have.Date != "" {
			return have, nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return Rates{}, ctx.Err()
		}
		c.mu.Lock()
		r, err := c.r, c.err
		c.mu.Unlock()
		if r.Date != "" {
			return r, nil
		}
		return Rates{}, err
	}
	ch := make(chan struct{})
	c.inflight = ch
	c.mu.Unlock()

	r, err := Fetch(ctx, c.HTTP, c.URL)

	c.mu.Lock()
	c.inflight = nil
	if err == nil {
		c.r, c.at, c.err = r, now(), nil
	} else {
		c.err = err
	}
	out := c.r
	c.mu.Unlock()
	close(ch)
	if out.Date != "" {
		return out, nil
	}
	return Rates{}, err
}

// ECB's published history of the reference rates: the last 90 days, and
// every day since 1999.
const (
	ECBHist90URL = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-hist-90d.xml"
	ECBHistURL   = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-hist.xml"
)

// ParseHistory reads an ECB eurofxref history file: every day in it,
// oldest first.
func ParseHistory(r io.Reader) ([]Rates, error) {
	var doc struct {
		Cube struct {
			Cube []struct {
				Time  string `xml:"time,attr"`
				Rates []struct {
					Currency string `xml:"currency,attr"`
					Rate     string `xml:"rate,attr"`
				} `xml:"Cube"`
			} `xml:"Cube"`
		} `xml:"Cube"`
	}
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("fx: %w", err)
	}
	var out []Rates
	for _, day := range doc.Cube.Cube {
		if _, err := time.Parse(time.DateOnly, day.Time); err != nil {
			return nil, fmt.Errorf("fx: bad day %q", day.Time)
		}
		d := Rates{Date: day.Time, PerEUR: map[string]float64{}}
		for _, r := range day.Rates {
			v, err := strconv.ParseFloat(r.Rate, 64)
			if err != nil || v <= 0 {
				return nil, fmt.Errorf("fx: bad rate %q for %s on %s", r.Rate, r.Currency, day.Time)
			}
			d.PerEUR[r.Currency] = v
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("fx: no rates in the file")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out, nil
}

// on is the rates of day in a history: that day's, or the last ECB day's
// before it, and only where the history has a later day too (so the
// day's own rates can't still come) and reaches back to it.
func on(hist []Rates, day string) (Rates, bool) {
	if len(hist) == 0 || day < hist[0].Date || hist[len(hist)-1].Date < day {
		return Rates{}, false
	}
	i := sort.Search(len(hist), func(i int) bool { return hist[i].Date > day }) - 1
	if i < 0 {
		return Rates{}, false
	}
	if hist[i].Date != day && i == len(hist)-1 {
		return Rates{}, false
	}
	return hist[i], true
}

// History gives the rates of past days from the ECB's published history,
// fetched when asked and kept a few hours: the 90 days' file, the whole
// one for a day before them.
type History struct {
	HTTP *http.Client
	// URL90 and URLAll default to ECBHist90URL and ECBHistURL.
	URL90, URLAll string

	mu   sync.Mutex
	got  map[string][]Rates
	when map[string]time.Time
}

// On is the rates of day: that day's, or the last ECB day's before it.
// It is an error where the history doesn't have a later day yet (the
// day's own rates may still come) or doesn't reach back to it.
func (h *History) On(ctx context.Context, day time.Time) (Rates, error) {
	d := day.Format(time.DateOnly)
	for _, url := range []string{firstOr(h.URL90, ECBHist90URL), firstOr(h.URLAll, ECBHistURL)} {
		hist, err := h.file(ctx, url)
		if err != nil {
			return Rates{}, err
		}
		if r, ok := on(hist, d); ok {
			return r, nil
		}
		if len(hist) > 0 && hist[len(hist)-1].Date <= d {
			return Rates{}, fmt.Errorf("fx: the ECB has published no rates after %s yet", hist[len(hist)-1].Date)
		}
	}
	return Rates{}, fmt.Errorf("fx: no ECB rates on or before %s", d)
}

func (h *History) file(ctx context.Context, url string) ([]Rates, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t, ok := h.when[url]; ok && time.Since(t) < 3*time.Hour {
		return h.got[url], nil
	}
	hc := h.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fx: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fx: %s: HTTP %d", url, resp.StatusCode)
	}
	hist, err := ParseHistory(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if h.got == nil {
		h.got, h.when = map[string][]Rates{}, map[string]time.Time{}
	}
	h.got[url], h.when[url] = hist, time.Now()
	return hist, nil
}

func firstOr(s, def string) string {
	if s != "" {
		return s
	}
	return def
}
