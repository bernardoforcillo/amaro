package site

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestParseValidManifest(t *testing.T) {
	data, err := os.ReadFile("testdata/valid.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Version != 2 || m.Origin != "https://example.com" || m.TrailingSlash != "never" {
		t.Errorf("header fields wrong: %+v", m)
	}
	if !reflect.DeepEqual(m.AliasHosts, []string{"www.example.com"}) {
		t.Errorf("AliasHosts = %v", m.AliasHosts)
	}
	if m.GeneratedAt.IsZero() {
		t.Error("GeneratedAt not parsed")
	}
	if len(m.Routes) != 4 {
		t.Fatalf("routes = %d, want 4", len(m.Routes))
	}
	dyn := m.Routes[3]
	if dyn.Path != "/notes/:slug" || dyn.Kind != "dynamic" || dyn.Head == nil {
		t.Errorf("dynamic route wrong: %+v", dyn)
	}
	if dyn.Head.Meta[0]["name"] != "robots" || dyn.Head.Scripts[0].Type != "application/ld+json" {
		t.Errorf("head wrong: %+v", dyn.Head)
	}
	if m.Routes[2].Canonical != "/docs" || m.Routes[2].Headers["X-Custom"] != "1" {
		t.Errorf("route 2 wrong: %+v", m.Routes[2])
	}
	if len(m.Redirects) != 1 || m.Redirects[0].Status != 308 || m.NotFound != "404.html" {
		t.Errorf("redirects/notFound wrong: %+v %q", m.Redirects, m.NotFound)
	}
}

func valid() *Manifest {
	return &Manifest{
		Version: 2,
		Origin:  "https://example.com",
		Routes: []Route{
			{Path: "/", File: "index.html", Kind: "static", Index: true},
			{Path: "/about", File: "about.html", Kind: "static", Index: true},
			{Path: "/notes/:slug", File: "n.html", Kind: "dynamic"},
		},
	}
}

func TestValidateProblems(t *testing.T) {
	tests := []struct {
		name  string
		edit  func(m *Manifest)
		field string
	}{
		{"version", func(m *Manifest) { m.Version = 1 }, "version"},
		{"origin empty", func(m *Manifest) { m.Origin = "" }, "origin"},
		{"origin relative", func(m *Manifest) { m.Origin = "example.com" }, "origin"},
		{"origin scheme", func(m *Manifest) { m.Origin = "ftp://example.com" }, "origin"},
		{"origin path", func(m *Manifest) { m.Origin = "https://example.com/base" }, "origin"},
		{"origin trailing slash", func(m *Manifest) { m.Origin = "https://example.com/" }, "origin"},
		{"trailingSlash", func(m *Manifest) { m.TrailingSlash = "sometimes" }, "trailingSlash"},
		{"path not normalized", func(m *Manifest) { m.Routes[1].Path = "/about/" }, "routes[1].path"},
		{"path no leading slash", func(m *Manifest) { m.Routes[1].Path = "about" }, "routes[1].path"},
		{"path duplicate", func(m *Manifest) { m.Routes[1].Path = "/" }, "routes[1].path"},
		{"kind", func(m *Manifest) { m.Routes[1].Kind = "weird" }, "routes[1].kind"},
		{"head on static", func(m *Manifest) { m.Routes[1].Head = &Head{} }, "routes[1].head"},
		{"file absolute", func(m *Manifest) { m.Routes[1].File = "/etc/passwd" }, "routes[1].file"},
		{"file dotdot", func(m *Manifest) { m.Routes[1].File = "../x.html" }, "routes[1].file"},
		{"file empty", func(m *Manifest) { m.Routes[1].File = "" }, "routes[1].file"},
		{"notFound dotdot", func(m *Manifest) { m.NotFound = "../404.html" }, "notFound"},
		{"redirect from static", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/about", To: "/"}}
		}, "redirects[0].from"},
		{"redirect to unknown", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old", To: "/nowhere"}}
		}, "redirects[0].to"},
		{"redirect status", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old", To: "/", Status: 302}}
		}, "redirects[0].status"},
		{"redirect param undefined", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old/:a", To: "/notes/:b"}}
		}, "redirects[0].to"},
		{"redirect splat undefined", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old", To: "/notes/*rest"}}
		}, "redirects[0].to"},
		{"redirect splat not last", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old/*rest/x", To: "/"}}
		}, "redirects[0].from"},
		{"redirect from not normalized", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old/", To: "/"}}
		}, "redirects[0].from"},
		{"redirect from double slash", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "//old", To: "/"}}
		}, "redirects[0].from"},
		{"redirect from duplicate", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old", To: "/"}, {From: "/old", To: "/about"}}
		}, "redirects[1].from"},
		{"redirect to backslash", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old", To: "/\\evil.example"}}
		}, "redirects[0].to"},
		{"redirect to backslash with param", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old/:a", To: "/\\:a"}}
		}, "redirects[0].to"},
		{"redirect to protocol relative", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old", To: "//evil.example"}}
		}, "redirects[0].to"},
		{"redirect to protocol relative with param", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old/:a", To: "//evil.example/:a"}}
		}, "redirects[0].to"},
		{"redirect to absolute backslash", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old", To: "https://a.example/\\b"}}
		}, "redirects[0].to"},
		{"redirect to splat not last", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old/*rest", To: "/notes/*rest/x"}}
		}, "redirects[0].to"},
		{"redirect to nameless param", func(m *Manifest) {
			m.Redirects = []Redirect{{From: "/old/:a", To: "/notes/:"}}
		}, "redirects[0].to"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := valid()
			tc.edit(m)
			err := m.Validate()
			ve, ok := err.(*ValidationError)
			if !ok {
				t.Fatalf("Validate() = %v, want *ValidationError", err)
			}
			for _, p := range ve.Problems {
				if p.Field == tc.field {
					return
				}
			}
			t.Errorf("no problem for field %q in %v", tc.field, ve.Problems)
		})
	}

	t.Run("redirect to route with query and fragment", func(t *testing.T) {
		m := valid()
		m.Redirects = []Redirect{{From: "/old", To: "/about?x=1"}, {From: "/older", To: "/about#top"}}
		if err := m.Validate(); err != nil {
			t.Fatalf("Validate() = %v", err)
		}
	})

	t.Run("valid", func(t *testing.T) {
		m := valid()
		m.Redirects = []Redirect{
			{From: "/old", To: "/about"},
			{From: "/blog/:slug", To: "/notes/:slug", Status: 301},
			{From: "/legacy/*rest", To: "https://other.example/x"},
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("Validate() = %v", err)
		}
	})

	t.Run("two violations reported", func(t *testing.T) {
		m := valid()
		m.Version = 3
		m.Routes[1].Kind = "weird"
		ve, ok := m.Validate().(*ValidationError)
		if !ok || len(ve.Problems) != 2 {
			t.Fatalf("got %v, want 2 problems", ve)
		}
		msg := ve.Error()
		if !strings.Contains(msg, "version") || !strings.Contains(msg, "routes[1].kind") {
			t.Errorf("Error() = %q", msg)
		}
	})
}

func TestParseRejectsUnknownFields(t *testing.T) {
	_, err := Parse([]byte(`{"version":2,"origin":"https://a.b","generatedAt":"2026-01-01T00:00:00Z","routes":[],"bogus":1}`))
	if err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("err = %v, want unknown field error", err)
	}
}

func TestLoadFailsLoudly(t *testing.T) {
	_, err := Load(fstest.MapFS{})
	if err == nil || !strings.Contains(err.Error(), "site-manifest.json") {
		t.Errorf("empty FS: err = %v", err)
	}
	_, err = Load(fstest.MapFS{ManifestFile: {Data: []byte(`{"version": 2,`)}})
	if err == nil || !strings.Contains(err.Error(), "site-manifest.json") || !strings.Contains(err.Error(), "unexpected end") {
		t.Errorf("truncated: err = %v", err)
	}
	data, _ := os.ReadFile("testdata/valid.json")
	m, err := Load(fstest.MapFS{ManifestFile: {Data: data}})
	if err != nil || m.Origin != "https://example.com" {
		t.Errorf("valid: %v %v", m, err)
	}
}

// schemaProps returns the keys of properties of a JSON schema object.
func schemaProps(t *testing.T, obj any) map[string]bool {
	t.Helper()
	m, ok := obj.(map[string]any)
	if !ok {
		t.Fatalf("schema node is %T", obj)
	}
	props, ok := m["properties"].(map[string]any)
	if !ok {
		t.Fatalf("no properties in %v", m)
	}
	out := map[string]bool{}
	for k := range props {
		out[k] = true
	}
	return out
}

func jsonTags(typ reflect.Type) map[string]bool {
	out := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		if !typ.Field(i).IsExported() {
			continue
		}
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		out[name] = true
	}
	return out
}

func TestSchemaMatchesTypes(t *testing.T) {
	var root map[string]any
	if err := json.Unmarshal(Schema(), &root); err != nil {
		t.Fatalf("schema is not valid JSON: %v", err)
	}
	if root["$id"] != "https://raw.githubusercontent.com/bernardoforcillo/amaro/main/addons/site/schema/site-manifest.v2.schema.json" {
		t.Errorf("$id = %v", root["$id"])
	}
	if root["additionalProperties"] != false {
		t.Error("root additionalProperties must be false")
	}
	defs, _ := root["$defs"].(map[string]any)
	cases := []struct {
		name string
		node any
		typ  reflect.Type
	}{
		{"manifest", root, reflect.TypeOf(Manifest{})},
		{"route", defs["route"], reflect.TypeOf(Route{})},
		{"alternate", defs["alternate"], reflect.TypeOf(Alternate{})},
		{"redirect", defs["redirect"], reflect.TypeOf(Redirect{})},
		{"head", defs["head"], reflect.TypeOf(Head{})},
		{"script", defs["script"], reflect.TypeOf(Script{})},
	}
	for _, c := range cases {
		if c.node == nil {
			t.Errorf("%s: missing from schema", c.name)
			continue
		}
		got, want := schemaProps(t, c.node), jsonTags(c.typ)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: schema properties %v != struct tags %v", c.name, got, want)
		}
	}
}

// The schema is the producer contract: it may be stricter than Validate, never
// looser.
func TestSchemaAsStrictAsValidate(t *testing.T) {
	type object struct {
		Required []string `json:"required"`
	}
	var schema struct {
		object
		Properties struct {
			Origin struct {
				Pattern string `json:"pattern"`
			} `json:"origin"`
			AliasHosts struct {
				Items struct {
					Pattern string `json:"pattern"`
				} `json:"items"`
			} `json:"aliasHosts"`
		} `json:"properties"`
		Defs map[string]object `json:"$defs"`
	}
	if err := json.Unmarshal(Schema(), &schema); err != nil {
		t.Fatal(err)
	}

	// Drop one field at a time from a full manifest: whatever Validate then
	// rejects, the schema must require.
	const full = `{"version":2,"origin":"https://example.com","generatedAt":"2026-12-25T10:00:00Z",
		"routes":[{"path":"/","file":"index.html","kind":"dynamic","index":true,
			"alternates":[{"path":"/index.md","type":"text/markdown"}],
			"head":{"scripts":[{"type":"text/javascript","children":"1"}]}}],
		"redirects":[{"from":"/a","to":"/"}]}`
	for _, c := range []struct {
		def  string // "" is the manifest itself
		pick func(map[string]any) map[string]any
	}{
		{"", func(m map[string]any) map[string]any { return m }},
		{"route", func(m map[string]any) map[string]any { return first(m, "routes") }},
		{"alternate", func(m map[string]any) map[string]any { return first(first(m, "routes"), "alternates") }},
		{"script", func(m map[string]any) map[string]any {
			return first(first(m, "routes")["head"].(map[string]any), "scripts")
		}},
		{"redirect", func(m map[string]any) map[string]any { return first(m, "redirects") }},
	} {
		required := schema.Required
		if c.def != "" {
			required = schema.Defs[c.def].Required
		}
		var names map[string]any
		if err := json.Unmarshal([]byte(full), &names); err != nil {
			t.Fatal(err)
		}
		for name := range c.pick(names) {
			var m map[string]any
			if err := json.Unmarshal([]byte(full), &m); err != nil {
				t.Fatal(err)
			}
			delete(c.pick(m), name)
			data, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Parse(data); err != nil && !slices.Contains(required, name) {
				t.Errorf("%s: Validate requires %q, the schema does not", c.def, name)
			}
		}
	}

	// Required of producers although the server could do without them.
	for def, names := range map[string][]string{
		"": {"generatedAt"}, "route": {"index"}, "alternate": {"type"}, "script": {"type", "children"},
	} {
		required := schema.Required
		if def != "" {
			required = schema.Defs[def].Required
		}
		for _, name := range names {
			if !slices.Contains(required, name) {
				t.Errorf("%s: the schema must require %q", def, name)
			}
		}
	}

	origin := regexp.MustCompile(schema.Properties.Origin.Pattern)
	for _, o := range []string{
		"https://example.com", "http://localhost:8080", "https://[::1]:8080",
		"", "example.com", "https://", "ftp://example.com", "https://example.com/", "https://example.com/p",
		"https://user@example.com", "https://example.com?x", "https://example.com#x",
		"https://exa mple.com", "https://example.com\n",
		"https://:443", "https://:", "https://[]:80", "https://[::1]",
	} {
		if origin.MatchString(o) && checkOrigin(o) != "" {
			t.Errorf("origin %q: the schema accepts what Validate rejects", o)
		}
		if !origin.MatchString(o) && checkOrigin(o) == "" {
			t.Errorf("origin %q: the schema rejects what Validate accepts", o)
		}
	}

	pattern := schema.Properties.AliasHosts.Items.Pattern
	if pattern == "" {
		t.Fatal("aliasHosts items have no pattern")
	}
	re := regexp.MustCompile(pattern)
	for _, host := range []string{
		"example.org", "WWW.Example.ORG", "www.example.org.", "192.0.2.1", "my_host", "a-b",
		"", ".", "..", "example.org..", ".example.org", "www..example.org", " example.org", "example.org\n",
		"https://example.org", "example.org:443", "example.org/", "user@example.org", "*.example.org",
		"[2001:db8::1]", "caf\u00e9.example",
	} {
		if got, want := re.MatchString(host), isBareHost(host); got != want {
			t.Errorf("%q: schema pattern matches = %v, Validate accepts = %v", host, got, want)
		}
	}
}

// first returns the first object of the array m[key].
func first(m map[string]any, key string) map[string]any {
	return m[key].([]any)[0].(map[string]any)
}

// The server refuses to start on an alternate without a path.
func TestValidateAlternatePath(t *testing.T) {
	m := &Manifest{Version: 2, Origin: "https://example.com", Routes: []Route{{
		Path: "/", File: "index.html", Kind: KindStatic,
		Alternates: []Alternate{{Path: "/index.md", Type: "text/markdown"}, {Type: "text/markdown"}},
	}}}
	var invalid *ValidationError
	if err := m.Validate(); !errors.As(err, &invalid) || len(invalid.Problems) != 1 ||
		invalid.Problems[0].Field != "routes[0].alternates[1].path" {
		t.Errorf("err = %v", err)
	}
}

func TestValidateAliasHosts(t *testing.T) {
	validate := func(host string) error {
		m := &Manifest{Version: 2, Origin: "https://example.com", AliasHosts: []string{"www.example.com", host}}
		return m.Validate()
	}
	for _, host := range []string{"example.org", "WWW.Example.ORG", "www.example.org.", "xn--caf-dma.example", "192.0.2.1", "my_host"} {
		if err := validate(host); err != nil {
			t.Errorf("%q: %v", host, err)
		}
	}
	for _, host := range []string{"", " ", ".", "https://www.example.org", "//www.example.org", "www.example.org:443",
		"www.example.org/", "www.example.org/path", "user@www.example.org", "www.example.org?q", "www.example.org#f",
		"www..example.org", ".example.org", " www.example.org", "*.example.org", "[2001:db8::1]", "caf\u00e9.example"} {
		var invalid *ValidationError
		if err := validate(host); !errors.As(err, &invalid) || len(invalid.Problems) != 1 ||
			invalid.Problems[0].Field != "aliasHosts[1]" || !strings.Contains(invalid.Problems[0].Message, "bare hostname") {
			t.Errorf("%q: err = %v", host, err)
		}
	}
}

func TestValidateOriginDynamicPatternsAndCanonical(t *testing.T) {
	check := func(name string, m *Manifest, field string) {
		t.Helper()
		err := m.Validate()
		if field == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			return
		}
		var invalid *ValidationError
		if !errors.As(err, &invalid) || len(invalid.Problems) != 1 || invalid.Problems[0].Field != field {
			t.Errorf("%s: err = %v, want one problem on %s", name, err, field)
		}
	}
	with := func(policy string, r Route) *Manifest {
		return &Manifest{Version: 2, Origin: "https://example.com", TrailingSlash: policy, Routes: []Route{r}}
	}
	for _, o := range []string{"https://:443", "https://:"} {
		check(o, &Manifest{Version: 2, Origin: o}, "origin")
	}

	dynamic := func(p string) Route { return Route{Path: p, File: "u.html", Kind: KindDynamic} }
	for _, p := range []string{"/u/*", "/u/:", "/u/*x/y", "/*x/:id"} {
		check(p, with("", dynamic(p)), "routes[0].path")
	}
	for _, p := range []string{"/u/:id", "/u/*rest", "/a*b"} {
		check(p, with("", dynamic(p)), "")
	}
	// "always" adds the slash after *name too, and the matcher ignores it.
	check("always", with(TrailingSlashAlways, dynamic("/u/*rest/")), "")
	check("always bare", with(TrailingSlashAlways, dynamic("/u/*rest")), "routes[0].path")
	check("always bad", with(TrailingSlashAlways, dynamic("/u/*/")), "routes[0].path")

	static := func(c string) Route { return Route{Path: "/a", File: "a.html", Kind: KindStatic, Canonical: c} }
	for _, c := range []string{"https://example.com/a", "a", "//a", "/a/", "/a//b"} {
		check(c, with("", static(c)), "routes[0].canonical")
	}
	check("canonical", with("", static("/b")), "")
	check("canonical always", with(TrailingSlashAlways, Route{Path: "/a/", File: "a.html", Kind: KindStatic, Canonical: "/b/"}), "")
}
