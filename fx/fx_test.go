package fx

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const sample = `<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
	<gesmes:subject>Reference rates</gesmes:subject>
	<Cube>
		<Cube time='2026-11-03'>
			<Cube currency='CZK' rate='24.321'/>
			<Cube currency='CHF' rate='0.9312'/>
		</Cube>
	</Cube>
</gesmes:Envelope>`

func TestParse(t *testing.T) {
	r, err := Parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if r.Date != "2026-11-03" || r.PerEUR["CHF"] != 0.9312 || r.PerEUR["CZK"] != 24.321 {
		t.Errorf("got %+v", r)
	}
	if _, err := Parse(strings.NewReader("<x/>")); err == nil {
		t.Error("want an error for a file without rates")
	}
}

func TestCache(t *testing.T) {
	calls, fail := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write([]byte(sample))
	}))
	defer srv.Close()
	clock := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	c := &Cache{URL: srv.URL, now: func() time.Time { return clock }}
	for range 2 {
		if r, err := c.Get(context.Background()); err != nil || r.PerEUR["CHF"] != 0.9312 {
			t.Fatal(r, err)
		}
	}
	if calls != 1 {
		t.Errorf("fetched %d times, want 1", calls)
	}
	clock, fail = clock.Add(7*time.Hour), true
	if r, err := c.Get(context.Background()); err != nil || r.Date != "2026-11-03" || calls != 2 {
		t.Errorf("stale rates should be kept when a refresh fails: %v %v, %d calls", r, err, calls)
	}
}

func TestCacheSingleFlight(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		<-release
		w.Write([]byte(sample))
	}))
	defer srv.Close()
	clock := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	c := &Cache{URL: srv.URL, now: func() time.Time { return clock }}
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r, err := c.Get(context.Background()); err != nil || r.Date == "" {
				errs <- fmt.Errorf("%v %v", r, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("fetched %d times, want 1", n)
	}

	// While a refresh of stale rates runs, callers get the stale rates at once.
	clock = clock.Add(7 * time.Hour)
	block := make(chan struct{})
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-block
		w.Write([]byte(sample))
	})
	done := make(chan struct{})
	go func() { c.Get(context.Background()); close(done) }()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if r, err := c.Get(context.Background()); err != nil || r.Date != "2026-11-03" || time.Since(start) > time.Second {
		t.Errorf("want stale rates without waiting: %v %v", r, err)
	}
	close(block)
	<-done
}

// The NBS's middle rate on a day: a weekend's is Friday's list; before
// 2024 there is none; after the last day embedded, the last one.
func TestRSDOnDate(t *testing.T) {
	for _, tc := range []struct {
		day, from string
		want      float64
		ok        bool
	}{
		{"2024-01-01", "2024-01-01", 117.1737, true},
		{"2024-01-06", "2024-01-06", 117.2343, true},
		{"2026-11-18", "2026-11-18", 117.6240, true},
		{"2023-12-31", "", 0, false},
	} {
		d, _ := time.Parse(time.DateOnly, tc.day)
		v, from, ok := RSDOnDate(d)
		if v != tc.want || from != tc.from || ok != tc.ok {
			t.Errorf("%s: %v %s %v, want %v %s %v", tc.day, v, from, ok, tc.want, tc.from, tc.ok)
		}
	}
	if _, from, ok := RSDOnDate(time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)); !ok || from < "2026-11-18" {
		t.Errorf("after the last day: %s %v", from, ok)
	}
}

// The Bank of Albania's official rate: 1 January 2024 (a holiday) has the
// last working day's, 29 December 2023 (103.88); a Saturday Friday's; an
// unknown currency none.
func TestALLOnDate(t *testing.T) {
	for _, tc := range []struct {
		cur, day string
		want     float64
		ok       bool
	}{
		{"ALL", "2024-01-01", 103.88, true},
		{"ALL", "2024-01-03", 103.24, true},
		{"ALL", "2026-11-14", 90.71, true},
		{"ALL", "2026-11-20", 89.78, true},
		{"ALL", "2023-12-31", 0, false},
		{"XYZ", "2026-11-20", 0, false},
	} {
		d, _ := time.Parse(time.DateOnly, tc.day)
		v, _, src, ok := NationalOnDate(tc.cur, d)
		if v != tc.want || ok != tc.ok || (ok && src != BoASource) {
			t.Errorf("%s %s: %v %v %q, want %v %v", tc.cur, tc.day, v, ok, src, tc.want, tc.ok)
		}
	}
}

// A day's rates from the ECB's history: that day's or the last ECB day's
// before it, never a day not yet followed by a published one.
func TestHistory(t *testing.T) {
	const x90 = `<?xml version="1.0"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube>
<Cube time="2027-01-05"><Cube currency="DKK" rate="7.4604"/></Cube>
<Cube time="2027-01-04"><Cube currency="DKK" rate="7.4601"/></Cube>
<Cube time="2026-12-31"><Cube currency="DKK" rate="7.4599"/></Cube></Cube></gesmes:Envelope>`
	const all = `<?xml version="1.0"?><gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube>
<Cube time="2027-01-05"><Cube currency="DKK" rate="7.4604"/></Cube>
<Cube time="2024-06-03"><Cube currency="DKK" rate="7.4588"/></Cube></Cube></gesmes:Envelope>`
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		if r.URL.Path == "/90" {
			io.WriteString(w, x90)
			return
		}
		io.WriteString(w, all)
	}))
	defer srv.Close()
	h := &History{URL90: srv.URL + "/90", URLAll: srv.URL + "/all"}
	for _, c := range []struct{ day, date, err string }{
		{"2027-01-05", "2027-01-05", ""},
		{"2027-01-01", "2026-12-31", ""}, // a holiday: the last ECB day before
		{"2027-01-06", "", "no rates after 2027-01-05"},
		{"2024-06-04", "2024-06-03", ""}, // before the 90 days: the whole history
		{"1998-01-01", "", "no ECB rates on or before"},
	} {
		d, _ := time.Parse(time.DateOnly, c.day)
		r, err := h.On(context.Background(), d)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %v, want error %q", c.day, err, c.err)
			}
			continue
		}
		if err != nil || r.Date != c.date {
			t.Errorf("%s: %+v %v, want %s", c.day, r, err, c.date)
		}
	}
	if hits["/90"] != 1 || hits["/all"] != 1 {
		t.Errorf("fetched %v, want each file once", hits)
	}
}
