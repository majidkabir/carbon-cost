// Package apidoc writes the HTTP API's OpenAPI 3.1 description from the Go
// types it sends and takes, with each field's doc comment as its
// description, so the description can't drift from the code
// (cmd/carbon-cost's test compares the served file with a fresh one).
package apidoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

// sources are the packages whose types the API uses: import path suffix
// and directory under the module root.
var sources = map[string]string{"cost": "cost", "rates": "rates", "sootcase": "sootcase", "tariffs": "tariffs", "dkaddr": "dkaddr", "main": "cmd/carbon-cost"}

type typeDecl struct {
	pkg  string
	doc  string
	spec *ast.TypeSpec
}

type gen struct {
	types   map[string]typeDecl // "pkg.Name"
	schemas map[string]any
	names   map[string]string // "pkg.Name" -> schema name
}

// Generate reads the module at root and returns the OpenAPI document.
func Generate(root, version string) ([]byte, error) {
	g := &gen{types: map[string]typeDecl{}, schemas: map[string]any{}, names: map[string]string{}}
	fset := token.NewFileSet()
	for pkg, dir := range sources {
		files, err := filepath.Glob(filepath.Join(root, dir, "*.go"))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				return nil, err
			}
			file, err := parser.ParseFile(fset, f, src, parser.ParseComments)
			if err != nil {
				return nil, err
			}
			for _, d := range file.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.TYPE {
					continue
				}
				for _, s := range gd.Specs {
					ts := s.(*ast.TypeSpec)
					doc := ts.Doc.Text()
					if doc == "" && len(gd.Specs) == 1 {
						doc = gd.Doc.Text()
					}
					g.types[pkg+"."+ts.Name.Name] = typeDecl{pkg: pkg, doc: doc, spec: ts}
				}
			}
		}
	}
	ref := func(t string) (map[string]any, error) { return g.ref(t) }
	req, err := ref("cost.Request")
	if err != nil {
		return nil, err
	}
	res, _ := ref("cost.Response")
	uex, err := ref("cost.UsageExport")
	if err != nil {
		return nil, err
	}
	upreq, err := ref("cost.UsagePriceRequest")
	if err != nil {
		return nil, err
	}
	upres, err := ref("cost.UsagePrice")
	if err != nil {
		return nil, err
	}
	breq, _ := ref("main.BatchRequest")
	bres, _ := ref("main.BatchResponse")
	sum, _ := ref("tariffs.Summary")
	place, _ := ref("sootcase.Place")
	dkAddr, _ := ref("dkaddr.Address")
	dkPlace, _ := ref("dkaddr.Place")
	errSchema := map[string]any{"type": "object", "properties": map[string]any{"error": map[string]any{"type": "string", "description": "What was wrong, naming the field."}}, "required": []string{"error"}}
	g.schemas["Error"] = errSchema
	errRef := map[string]any{"$ref": "#/components/schemas/Error"}
	jsonBody := func(s any, desc string) map[string]any {
		return map[string]any{"description": desc, "content": map[string]any{"application/json": map[string]any{"schema": s}}}
	}
	errs := map[string]any{
		"400": jsonBody(errRef, "The request is wrong: its JSON, a field, or a place Sootcase doesn't know."),
		"413": jsonBody(errRef, "The body is over 8 MiB."),
		"502": jsonBody(errRef, "Sootcase (routes and emissions) failed or refused this server."),
		"503": jsonBody(errRef, "Sootcase is busy (it limits requests); try again later."),
		"504": jsonBody(errRef, "The trip took longer to price than its time (half a minute a shipment, at least a minute): with many shipments, give fewer; else try again later."),
	}
	with := func(ok map[string]any) map[string]any {
		out := map[string]any{"200": ok}
		for k, v := range errs {
			out[k] = v
		}
		return out
	}
	doc := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "carbon-cost",
			"version":     version,
			"description": "What carbon and road charges a truck trip pays, per country and per charge, with the carbon part apart. Rates come from the laws and official tariffs (each result names its datasets and sources); routes, km by country and emissions from Sootcase. Generated from the Go types (internal/apidoc).",
			"license":     map[string]any{"name": "MIT", "identifier": "MIT"},
		},
		"paths": map[string]any{
			"/v1/carbon-cost": map[string]any{"post": map[string]any{
				"summary":     "Price one trip",
				"operationId": "price",
				"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": req}}},
				"responses":   with(jsonBody(res, "The priced trip. Check complete: when false, missing lists the charges the total leaves out.")),
			}},
			"/v1/carbon-cost/batch": map[string]any{"post": map[string]any{
				"summary":     "Price up to 100 trips",
				"operationId": "priceBatch",
				"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": breq}}},
				// Each trip's error, Sootcase's too, is in its item.
				"responses": map[string]any{"200": jsonBody(bres, "Each trip's result or error, in the order asked."), "400": jsonBody(errRef, "The request is wrong: its JSON, or not 1 to 100 trips."), "413": errs["413"]},
			}},
			"/v1/carbon-cost/csv": map[string]any{"post": map[string]any{
				"summary": "Price a CSV of up to 100 trips",
				"description": "The CSV calc -csv takes: a header naming calc's flags without the dash (from, to, via, date, cargo-kg, mass-kg, axles, euro, co2-class, " +
					"shipments, l-per-100km, fuel-bought, country-km, ...), a trip a row, separated by commas, or by semicolons with decimal commas and dates such as 03.11.2026 (Excel's where the decimal symbol is a comma; written back so). Other columns are kept as labels (listed in the X-CSV-Labels header); " +
					"path, rfms, vin, csv, json and sootcase can't be set here. The rows come back with the results' columns added (trip_date, distance_km, total_eur, " +
					"carbon_eur, ..., eur_by_country, ..., tkm, wtw_kg, ttw_kg, g_co2e_per_tkm, data_type, complete, fuel_complete, missing, error). With rows=shipments a trip with " +
					"shipments gives a row per shipment (shipment_id, shipment_kg, and the shipment's share of the amounts by cost_share_by, and of the litres, kWh, hours and empty km by tonne-km, else by cost). " +
					"A file priced before (with one of the tool's own result columns: trip_date, carbon_eur, eur_by_country, ...) is refused with 400: send the trips' own file again.",
				"operationId": "priceCSV",
				"parameters": []any{map[string]any{"name": "rows", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"trips", "shipments"}},
					"description": "trips (the default): a row per trip; shipments: a row per shipment of a trip that has them."}},
				"requestBody": map[string]any{"required": true, "content": map[string]any{"text/csv": map[string]any{"schema": map[string]any{"type": "string"}}}},
				"responses": map[string]any{
					"200": map[string]any{"description": "The rows with the results added.", "content": map[string]any{"text/csv": map[string]any{"schema": map[string]any{"type": "string"}}}},
					"400": jsonBody(errRef, "The CSV can't be read, or has more than 100 rows."),
					"413": jsonBody(errRef, "The body is over 2 MiB."),
				},
			}},
			"/v1/carbon-cost/report": map[string]any{"post": map[string]any{
				"summary": "Add up priced CSVs by customer, month or any column",
				"description": "Takes a CSV priced by POST /v1/carbon-cost/csv (or calc -csv; separated by semicolons with decimal commas, and then written so) and adds its rows up by the columns in by: any column of the file " +
					"(a label such as customer, or shipment_id: the file's own column of that name if it has one, else the last pricing's) and month or year (of trip_date). Each group: rows, shipments, km, empty km, litres, tonne-km, " +
					"CO2e well-to-wheel and tank-to-wheel, the charges, g CO2e per tonne-km, EUR per tonne-km, EUR per 100 kg carried (in all, of tolls, of carbon), " +
					"the share of tonne-km priced on primary data, " +
					"and the rows that are incomplete or failed.",
				"operationId": "reportCSV",
				"parameters": []any{map[string]any{"name": "by", "in": "query", "schema": map[string]any{"type": "string"},
					"description": "Columns to group by, separated by commas (e.g. customer,month); blank: one total."}},
				"requestBody": map[string]any{"required": true, "content": map[string]any{"text/csv": map[string]any{"schema": map[string]any{"type": "string"}}}},
				"responses": map[string]any{
					"200": map[string]any{"description": "A row per group.", "content": map[string]any{"text/csv": map[string]any{"schema": map[string]any{"type": "string"}}}},
					"400": jsonBody(errRef, "The CSV isn't one carbon-cost priced, or has no column to group by."),
					"413": jsonBody(errRef, "The body is over 8 MiB."),
				},
			}},
			"/v1/carbon-cost/usage": map[string]any{"post": map[string]any{
				"summary": "Export a trip's ORCT usage",
				"description": "Takes the request of POST /v1/carbon-cost and prices it the same way, then answers with the ORCT usage of its road tolls, ferry fares, area charges and CO2 prices on fuel: " +
					"every event and quantity carbon-cost passes to ORCT, one usage in the order passed (grouped by dataset), with each use's line (events_meta, quantities_meta), the datasets it names with their SHA-256, " +
					"the charges priced without an ORCT dataset (outside_usage), and the usage priced on the trip's date (statement). Store it and price it on other dates with POST /v1/carbon-cost/usage/price. " +
					"A trip priced with more than one vehicle (a fare by the load on board, each leg of a round at its own load) is refused with 422.",
				"operationId": "exportUsage",
				"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": req}}},
				"responses": func() map[string]any {
					r := with(jsonBody(uex, "The trip's usage."))
					r["422"] = jsonBody(errRef, "The trip is priced with more than one vehicle: one ORCT usage can't hold it.")
					return r
				}(),
			}},
			"/v1/carbon-cost/usage/price": map[string]any{"post": map[string]any{
				"summary": "Price a stored usage on another date",
				"description": "Moves every use by the same days so the earliest event's local day is date (each keeping its local time), names each in the table of its scheme in force then " +
					"(the same object, found as carbon-cost finds it; one gone is ORCT's unknown_object issue, a day with no table a no_dataset issue, both making complete false), and prices it with ORCT. " +
					"Never routes. Rates: the ECB's euro rates of date (or of the last ECB day before it) for the totals' currencies, from this release's rates, else the ECB's published history; never today's for another day.",
				"operationId": "priceUsage",
				"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": upreq}}},
				"responses": map[string]any{
					"200": jsonBody(upres, "The usage priced on date."),
					"400": jsonBody(errRef, "The request is wrong: its JSON, the date, a dataset not in this release."),
					"413": errs["413"],
					"502": jsonBody(errRef, "An ECB rate the date needs isn't to be had (not published yet, or the ECB unreachable)."),
				},
			}},
			"/v1/rates/index.json": map[string]any{"get": map[string]any{
				"summary":     "The ORCT feed of the datasets (ORCT 0.3 clause 11)",
				"operationId": "ratesFeed",
				"responses": map[string]any{
					"200": jsonBody(map[string]any{"type": "object", "description": "The feed: each dataset's id, scheme, file, valid_from, valid_to and the SHA-256 of its file."}, "The feed."),
				},
			}},
			"/v1/rates": map[string]any{"get": map[string]any{
				"summary":     "List the rate datasets (ORCT)",
				"operationId": "listRates",
				"responses":   map[string]any{"200": jsonBody(map[string]any{"type": "array", "items": sum}, "Every dataset, past, current and future.")},
			}},
			"/v1/rates/{cc}/{file}": map[string]any{"get": map[string]any{
				"summary":     "One dataset, as published (ORCT 0.3)",
				"operationId": "getRates",
				"parameters": []any{
					map[string]any{"name": "cc", "in": "path", "required": true, "schema": map[string]any{"type": "string"}, "description": "Country code, lower case (e.g. dk)."},
					map[string]any{"name": "file", "in": "path", "required": true, "schema": map[string]any{"type": "string"}, "description": "The dataset's file name (e.g. dk-2026-01-01.orct.json): /v1/rates lists it after its country's folder (dk/dk-2026-01-01.orct.json)."},
				},
				"responses": map[string]any{
					"200": jsonBody(map[string]any{"type": "object", "description": "An ORCT dataset: https://github.com/majidkabir/orct"}, "The dataset."),
					"404": jsonBody(errRef, "No such dataset."),
				},
			}},
			"/v1/places": map[string]any{"get": map[string]any{
				"summary":     "Find a place to start or end a trip",
				"operationId": "places",
				"parameters":  []any{map[string]any{"name": "q", "in": "query", "required": true, "schema": map[string]any{"type": "string", "minLength": 2, "maxLength": 100}, "description": "A city, port, code (UN/LOCODE, IATA) or lat,lon."}},
				"responses": map[string]any{
					"200": jsonBody(map[string]any{"type": "object", "properties": map[string]any{"places": map[string]any{"type": "array", "items": place}}}, "Up to 8 places, best first."),
					"502": errs["502"],
				},
			}},
			"/v1/dk/addresses": map[string]any{"get": map[string]any{
				"summary":     "Find a Danish address (the Danish Address Register, through Klimadatastyrelsen's Adressevælger)",
				"operationId": "dkAddresses",
				"parameters":  []any{map[string]any{"name": "q", "in": "query", "required": true, "schema": map[string]any{"type": "string", "minLength": 3, "maxLength": 73}, "description": "The address or its start, e.g. Vestergade 1 København."}},
				"responses": map[string]any{
					"200": jsonBody(map[string]any{"type": "object", "properties": map[string]any{"addresses": map[string]any{"type": "array", "items": dkAddr}}}, "Up to 8 addresses, best first; none for fewer than 3 or more than 73 characters."),
					"502": jsonBody(errRef, "Adressevælger failed."),
				},
			}},
			"/v1/dk/addresses/{id}": map[string]any{"get": map[string]any{
				"summary":     "A Danish address's position: its access point (adgangspunkt) in WGS 84",
				"operationId": "dkAddress",
				"parameters":  []any{map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string", "format": "uuid"}, "description": "The DAR husnummer id from /v1/dk/addresses."}},
				"responses": map[string]any{
					"200": jsonBody(dkPlace, "The address and its position."),
					"400": jsonBody(errRef, "The id isn't a DAR id."),
					"502": jsonBody(errRef, "Adressevælger failed, or has no position for the address."),
				},
			}},
		},
		"components": map[string]any{"schemas": g.schemas},
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// orctSchemas are ORCT 0.3's documents and values (spec clause 9).
var orctSchemas = map[string]map[string]any{
	"Usage":     {"type": "object", "description": "An ORCT 0.3 usage (spec 9.1; schema/orct-usage-0.3.schema.json of https://github.com/majidkabir/orct): the vehicle, payment, events (km and overlays as numbers) and quantities (values as decimal strings)."},
	"Statement": {"type": "object", "description": "An ORCT 0.3 charge statement (spec 9.2; schema/orct-statement-0.3.schema.json of https://github.com/majidkabir/orct): complete, lines, totals, issues; amounts as decimal strings."},
	"Dec":       {"type": "string", "pattern": "^-?[0-9]+(\\.[0-9]+)?$", "description": "A decimal, as ORCT writes it."},
	"Total": {"type": "object", "properties": map[string]any{"currency": map[string]any{"type": "string"}, "amount": map[string]any{"type": "string"}},
		"required": []string{"currency", "amount"}, "description": "A statement's total in one currency (ORCT 9.2)."},
	"Issue": {"type": "object", "properties": map[string]any{"code": map[string]any{"type": "string"}, "message": map[string]any{"type": "string"},
		"dataset": map[string]any{"type": "string"}, "charge": map[string]any{"type": "string"}}, "required": []string{"code", "message"},
		"description": "Something left unpriced or uncertain (ORCT 9.2's issue codes, and no_dataset: no table of a use's scheme in force on its new day)."},
}

// ref is a reference to the named type's schema, made the first time.
func (g *gen) ref(full string) (map[string]any, error) {
	if n, ok := g.names[full]; ok {
		return map[string]any{"$ref": "#/components/schemas/" + n}, nil
	}
	td, ok := g.types[full]
	if !ok {
		return nil, fmt.Errorf("apidoc: no type %s", full)
	}
	name := td.spec.Name.Name
	pkg, _, _ := strings.Cut(full, ".")
	if pkg != "cost" && pkg != "main" {
		name = strings.ToUpper(pkg[:1]) + pkg[1:] + name // RatesSource, TariffsSource, SootcasePlace
	}
	g.names[full] = name
	g.schemas[name] = nil // reserved while it's made (recursive types)
	s, err := g.schemaOf(td, td.spec.Type)
	if err != nil {
		return nil, err
	}
	if d := clean(td.doc); d != "" {
		s["description"] = d
	}
	g.schemas[name] = s
	return map[string]any{"$ref": "#/components/schemas/" + name}, nil
}

func (g *gen) schemaOf(td typeDecl, e ast.Expr) (map[string]any, error) {
	switch t := e.(type) {
	case *ast.Ident:
		switch t.Name {
		case "string":
			return map[string]any{"type": "string"}, nil
		case "bool":
			return map[string]any{"type": "boolean"}, nil
		case "int", "int64", "int32":
			return map[string]any{"type": "integer"}, nil
		case "float64", "float32":
			return map[string]any{"type": "number"}, nil
		case "any":
			return map[string]any{}, nil
		}
		return g.ref(td.pkg + "." + t.Name)
	case *ast.SelectorExpr:
		pkg := t.X.(*ast.Ident).Name
		if pkg == "json" && t.Sel.Name == "RawMessage" {
			return map[string]any{}, nil
		}
		if pkg == "orct" {
			// ORCT's own documents, as its schemas give them.
			if s, ok := orctSchemas[t.Sel.Name]; ok {
				out := map[string]any{}
				for k, v := range s {
					out[k] = v
				}
				return out, nil
			}
			return nil, fmt.Errorf("apidoc: no schema for orct.%s", t.Sel.Name)
		}
		return g.ref(pkg + "." + t.Sel.Name)
	case *ast.StarExpr:
		return g.schemaOf(td, t.X)
	case *ast.ArrayType:
		items, err := g.schemaOf(td, t.Elt)
		if err != nil {
			return nil, err
		}
		s := map[string]any{"type": "array", "items": items}
		if t.Len != nil {
			if n, ok := t.Len.(*ast.BasicLit); ok {
				s["minItems"], s["maxItems"] = json.Number(n.Value), json.Number(n.Value)
			}
		}
		return s, nil
	case *ast.MapType:
		v, err := g.schemaOf(td, t.Value)
		if err != nil {
			return nil, err
		}
		return map[string]any{"type": "object", "additionalProperties": v}, nil
	case *ast.StructType:
		props, req := map[string]any{}, []string{}
		group := "" // the last field comment, which may describe the fields after it by name
		for _, f := range t.Fields.List {
			if f.Doc != nil {
				group = clean(f.Doc.Text())
			}
			if len(f.Names) == 0 || !f.Names[0].IsExported() || f.Tag == nil {
				continue
			}
			tag := reflect.StructTag(strings.Trim(f.Tag.Value, "`")).Get("json")
			name, opts, _ := strings.Cut(tag, ",")
			if name == "-" || name == "" {
				continue
			}
			s, err := g.schemaOf(td, f.Type)
			if err != nil {
				return nil, err
			}
			doc := clean(f.Doc.Text())
			if doc == "" {
				doc = clean(f.Comment.Text())
			}
			if doc == "" && names(group, f.Names[0].Name) {
				doc = group // "TTWKg and WTWKg are ...": WTWKg's too
			}
			if doc != "" {
				if _, isRef := s["$ref"]; isRef {
					s = map[string]any{"allOf": []any{s}, "description": doc}
				} else {
					s["description"] = doc
				}
			}
			if _, ptr := f.Type.(*ast.StarExpr); ptr && !strings.Contains(opts, "omitempty") {
				s = nullable(s) // a nil pointer is written as null
			}
			props[name] = s
			if !strings.Contains(opts, "omitempty") {
				req = append(req, name)
			}
		}
		sort.Strings(req)
		out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(req) > 0 {
			out["required"] = req
		}
		return out, nil
	}
	return nil, fmt.Errorf("apidoc: %s: can't describe %T", td.spec.Name.Name, e)
}

// nullable lets a schema be null too.
func nullable(s map[string]any) map[string]any {
	if t, ok := s["type"].(string); ok {
		s["type"] = []any{t, "null"}
		return s
	}
	desc := s["description"]
	delete(s, "description")
	out := map[string]any{"anyOf": []any{s, map[string]any{"type": "null"}}}
	if desc != nil {
		out["description"] = desc
	}
	return out
}

// clean makes a doc comment one paragraph.
func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// names says whether a comment names the Go identifier as a word.
func names(comment, ident string) bool {
	for _, w := range strings.FieldsFunc(comment, func(r rune) bool {
		return !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) {
		if w == ident {
			return true
		}
	}
	return false
}
