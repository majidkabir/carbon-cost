package dkaddr

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// EPSG:25832 to WGS 84 within 1e-6 degrees (about 0.1 m) of PROJ's, across
// Denmark: Copenhagen, the southwest and Bornholm.
func TestUTM32ToWGS84(t *testing.T) {
	for _, c := range []struct{ e, n, lat, lon float64 }{
		{724533.07, 6176026.84, 55.67801452692666, 12.571357038449946},
		{441000, 6050000, 54.594027984465164, 8.086855296914992},
		{892000, 6125000, 55.116134902376864, 15.149872738658978},
	} {
		lat, lon := UTM32ToWGS84(c.e, c.n)
		if math.Abs(lat-c.lat) > 1e-6 || math.Abs(lon-c.lon) > 1e-6 {
			t.Errorf("%v,%v: %v,%v want %v,%v", c.e, c.n, lat, lon, c.lat, c.lon)
		}
	}
}

// Search and Resolve as Adressevælger answers (its replies of 4 December
// 2026, cut short), the token sent, bad input refused before asking.
func TestClient(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.RawQuery)
		switch {
		case r.URL.Path == "/husnumre/soeg" && r.URL.Query().Get("tekst") == "KÅLAGER":
			w.Write([]byte(`{"status":"ok","beskrivelse":"","fund":[{"id":"e0dc2048-ec39-4902-93cb-43956b50150d","type":"navngivenvejpostnummer","titel":"Kålager 6400 Sønderborg","vejnavn":"Kålager","postnr":"6400","postdistrikt":"Sønderborg","antal_husnumre":2},{"id":"54eaa229-9558-4e87-8a6f-f90554f43436","type":"navngivenvejpostnummer","titel":"Kålagervej 2300 København S","vejnavn":"Kålagervej","postnr":"2300","postdistrikt":"København S","antal_husnumre":49}]}`))
		case r.URL.Path == "/husnumre/soeg":
			w.Write([]byte(`{"status":"ok","beskrivelse":"","fund":[{"type":"husnummer","id":"0a3f507b-24a4-32b8-e044-0003ba298018","titel":"Vestergade 1, 1456 København K","vejnavn":"Vestergade","husnummer":"1"},{"type":"navngivenvej","id":"x","titel":"Vestergade"},{"type":"husnummer","id":"0a3f5082-5bc1-32b8-e044-0003ba298018","titel":"Vestergade 1, Karlstrup, 2690 Karlslunde","vejnavn":"Vestergade","husnummer":"1"}]}`))
		case strings.HasPrefix(r.URL.Path, "/husnumre/0a3f507b"):
			w.Write([]byte(`{"status":"ok","husnummer":{"id_lokalid":"0a3f507b-24a4-32b8-e044-0003ba298018","husnummertekst":"1","adgangsadressebetegnelse":"Vestergade 1, 1456 København K","adgangspunkt":{"geometri":{"type":"Point","crs":{"type":"name","properties":{"name":"EPSG:25832"}},"coordinates":[724533.07,6176026.84]}}}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, Token: "tok1234567"}
	got, err := c.Search(context.Background(), " Vestergade 1 ", 8)
	if err != nil || len(got) != 2 || got[0].Text != "Vestergade 1, 1456 København K" || got[1].ID != "0a3f5082-5bc1-32b8-e044-0003ba298018" {
		t.Fatalf("search: %v %v", got, err)
	}
	if !strings.Contains(asked[0], "tekst=Vestergade+1") || !strings.Contains(asked[0], "token=tok1234567") {
		t.Errorf("asked %s", asked[0])
	}
	// A street with no number yet: Adressevælger gives the street in each
	// postcode area (its reply to "KÅLAGER"), to search on within.
	streets, err := c.Search(context.Background(), "KÅLAGER", 8)
	if err != nil || len(streets) != 2 || streets[1].Text != "Kålagervej, 2300 København S" || streets[1].Street != "Kålagervej" ||
		streets[1].Postcode != "2300" || streets[1].Next != "Kålagervej , 2300 København S" {
		t.Errorf("streets: %+v %v", streets, err)
	}
	if got, _ := c.Search(context.Background(), "Vestergade 1", 1); len(got) != 1 {
		t.Errorf("limit: %v", got)
	}
	p, err := c.Resolve(context.Background(), "0a3f507b-24a4-32b8-e044-0003ba298018")
	if err != nil || p.Text != "Vestergade 1, 1456 København K" || p.Lat != 55.678015 || p.Lon != 12.571357 {
		t.Errorf("resolve: %+v %v", p, err)
	}
	n := len(asked)
	for _, q := range []string{"ab", strings.Repeat("a", 74)} {
		if _, err := c.Search(context.Background(), q, 8); !errors.Is(err, ErrBadInput) {
			t.Errorf("search %q: %v", q, err)
		}
	}
	if _, err := c.Resolve(context.Background(), "../x"); !errors.Is(err, ErrBadInput) {
		t.Errorf("resolve ../x: %v", err)
	}
	if _, err := c.Resolve(context.Background(), "0a3f5082-5bc1-32b8-e044-0003ba298018"); err == nil {
		t.Error("resolve of a 404: no error")
	}
	if len(asked) != n+1 {
		t.Errorf("bad input asked Adressevælger: %v", asked[n:])
	}
}

// An error never shows the token (its request URL holds it).
func TestErrorHidesToken(t *testing.T) {
	c := &Client{Base: "http://127.0.0.1:1", Token: "SECRET-TOKEN-123"}
	if _, err := c.Search(context.Background(), "Vestergade 1", 8); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("search: %v", err)
	}
	if _, err := c.Resolve(context.Background(), "0a3f507b-24a4-32b8-e044-0003ba298018"); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("resolve: %v", err)
	}
}
