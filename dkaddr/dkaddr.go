// Package dkaddr finds Danish addresses and their positions in the
// Danish Address Register (DAR), through Klimadatastyrelsen's
// Adressevælger (https://adressevaelger.dk), which replaced DAWA when it
// closed on 1 October 2026: a search by text, and an address's access
// point (adgangspunkt) in ETRS89 / UTM zone 32N, turned into WGS 84.
package dkaddr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultBase is Adressevælger's address.
const DefaultBase = "https://adressevaelger.dk"

// DefaultToken is the shared token Klimadatastyrelsen documents for
// Adressevælger until it brings in user accounts (Brugerstyring).
const DefaultToken = "adressevaelger123"

// MaxText is the longest search text Adressevælger takes.
const MaxText = 73

// Client asks Adressevælger.
type Client struct {
	Base, Token string
	HTTP        *http.Client
}

// Address is a hit: a DAR house number (husnummer), or, for a text with
// no number yet, a street in a postcode area, to search on within.
type Address struct {
	// ID is the DAR husnummer id (a UUID); for a street, its
	// navngivenvejpostnummer id (not one /v1/dk/addresses/{id} takes).
	ID string `json:"id"`
	// Text is the address as DAR writes it, e.g. "Vestergade 1, 1456
	// København K"; for a street, e.g. "Kålagervej, 2300 København S".
	Text string `json:"text"`
	// Street is set for a street: its name, and Postcode and City its
	// postcode area's; search on with Next.
	Street   string `json:"street,omitempty"`
	Postcode string `json:"postcode,omitempty"`
	City     string `json:"city,omitempty"`
	// Next is the text to search on for a street's house numbers, e.g.
	// "Kålagervej , 2300 København S" (the number goes before the comma).
	Next string `json:"next,omitempty"`
}

// Place is an address with its access point in WGS 84.
type Place struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Lat and Lon are the address's access point (adgangspunkt), WGS 84.
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// ErrBadInput is a search text or id Adressevælger won't take.
var ErrBadInput = errors.New("bad input")

var idRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	base, token, hc := c.Base, c.Token, c.HTTP
	if base == "" {
		base = DefaultBase
	}
	if token == "" {
		token = DefaultToken
	}
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	q.Set("token", token)
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		// Not the request's URL, which holds the token.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("adressevaelger: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("adressevaelger: %w", err)
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("adressevaelger: HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("adressevaelger: %w", err)
	}
	return nil
}

// Search gives up to limit addresses matching text, best first.
func (c *Client) Search(ctx context.Context, text string, limit int) ([]Address, error) {
	text = strings.TrimSpace(text)
	if n := utf8.RuneCountInString(text); n < 3 || n > MaxText {
		return nil, fmt.Errorf("%w: give 3 to %d characters", ErrBadInput, MaxText)
	}
	var r struct {
		Status, Beskrivelse string
		Fund                []struct {
			Type, ID, Titel, Vejnavn, Postnr, Postdistrikt string
		}
	}
	if err := c.get(ctx, "/husnumre/soeg", url.Values{"tekst": {text}}, &r); err != nil {
		return nil, err
	}
	if r.Status != "ok" {
		return nil, fmt.Errorf("adressevaelger: %s %s", r.Status, r.Beskrivelse)
	}
	out := []Address{}
	for _, f := range r.Fund {
		if len(out) >= limit || !idRe.MatchString(f.ID) {
			continue
		}
		switch f.Type {
		case "husnummer":
			out = append(out, Address{ID: f.ID, Text: f.Titel})
		case "navngivenvejpostnummer":
			// A street (the text has no number yet): its house numbers
			// are found by searching on with its name and postcode area.
			if f.Vejnavn != "" && f.Postnr != "" {
				out = append(out, Address{ID: f.ID, Text: f.Vejnavn + ", " + f.Postnr + " " + f.Postdistrikt,
					Street: f.Vejnavn, Postcode: f.Postnr, City: f.Postdistrikt, Next: f.Vejnavn + " , " + f.Postnr + " " + f.Postdistrikt})
			}
		}
	}
	return out, nil
}

// Resolve gives a DAR husnummer's text and access point.
func (c *Client) Resolve(ctx context.Context, id string) (Place, error) {
	if !idRe.MatchString(id) {
		return Place{}, fmt.Errorf("%w: id %q is not a DAR id", ErrBadInput, id)
	}
	var r struct {
		Status    string
		Husnummer struct {
			Adgangsadressebetegnelse string
			Adgangspunkt             struct {
				Geometri struct {
					Type        string
					Coordinates []float64
					Crs         struct{ Properties struct{ Name string } }
				}
			}
		}
	}
	if err := c.get(ctx, "/husnumre/"+id, url.Values{}, &r); err != nil {
		return Place{}, err
	}
	g := r.Husnummer.Adgangspunkt.Geometri
	if r.Status != "ok" || g.Type != "Point" || len(g.Coordinates) < 2 || !strings.HasSuffix(g.Crs.Properties.Name, "25832") {
		return Place{}, fmt.Errorf("adressevaelger: %s has no access point in EPSG:25832", id)
	}
	lat, lon := UTM32ToWGS84(g.Coordinates[0], g.Coordinates[1])
	if lat < 54 || lat > 58 || lon < 7.5 || lon > 15.5 {
		return Place{}, fmt.Errorf("adressevaelger: %s is not in Denmark (%.5f, %.5f)", id, lat, lon)
	}
	return Place{id, r.Husnummer.Adgangsadressebetegnelse, math.Round(lat*1e6) / 1e6, math.Round(lon*1e6) / 1e6}, nil
}

// UTM32ToWGS84 turns ETRS89 / UTM zone 32N (EPSG:25832) easting and
// northing into latitude and longitude (GRS80; ETRS89 is WGS 84 within a
// metre), by the series of Snyder, Map Projections: A Working Manual
// (USGS 1987), p. 63.
func UTM32ToWGS84(e, n float64) (lat, lon float64) {
	const (
		a  = 6378137.0
		f  = 1 / 298.257222101
		k0 = 0.9996
	)
	e2 := f * (2 - f)
	ep2 := e2 / (1 - e2)
	x, y := e-500000, n
	m := y / k0
	mu := m / (a * (1 - e2/4 - 3*e2*e2/64 - 5*e2*e2*e2/256))
	e1 := (1 - math.Sqrt(1-e2)) / (1 + math.Sqrt(1-e2))
	phi1 := mu + (3*e1/2-27*e1*e1*e1/32)*math.Sin(2*mu) + (21*e1*e1/16-55*e1*e1*e1*e1/32)*math.Sin(4*mu) +
		(151*e1*e1*e1/96)*math.Sin(6*mu) + (1097*e1*e1*e1*e1/512)*math.Sin(8*mu)
	s, c, t := math.Sin(phi1), math.Cos(phi1), math.Tan(phi1)
	n1 := a / math.Sqrt(1-e2*s*s)
	t1 := t * t
	c1 := ep2 * c * c
	r1 := a * (1 - e2) / math.Pow(1-e2*s*s, 1.5)
	d := x / (n1 * k0)
	latR := phi1 - (n1*t/r1)*(d*d/2-(5+3*t1+10*c1-4*c1*c1-9*ep2)*d*d*d*d/24+
		(61+90*t1+298*c1+45*t1*t1-252*ep2-3*c1*c1)*math.Pow(d, 6)/720)
	lonR := (d - (1+2*t1+c1)*d*d*d/6 + (5-2*c1+28*t1-3*c1*c1+8*ep2+24*t1*t1)*math.Pow(d, 5)/120) / c
	return latR * 180 / math.Pi, 9 + lonR*180/math.Pi
}
