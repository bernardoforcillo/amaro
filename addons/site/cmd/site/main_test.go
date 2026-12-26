package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro/addons/site/check"
)

const (
	routes = `{"path":"/","file":"index.html","kind":"static","index":true},
		{"path":"/about","file":"about.html","kind":"static","index":true}`
	page = `<!doctype html><html><head><title>T</title><meta name="description" content="D"></head><body></body></html>`
)

func manifest(routes, extra string) string {
	return `{"version":2,"origin":"https://example.com","generatedAt":"2026-12-25T10:00:00Z",
		"routes":[` + routes + `]` + extra + `}`
}

// build writes a build directory with the two pages and the given manifest.
func build(t *testing.T, manifestJSON string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"site-manifest.json": manifestJSON,
		"index.html":         page,
		"about.html":         page,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func exec(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestCLIExitCodes(t *testing.T) {
	clean := build(t, manifest(routes, ""))
	loop := build(t, manifest(routes, `,"redirects":[
		{"from":"/a","to":"https://example.com/b"},{"from":"/b","to":"https://example.com/a"}]`))
	corrupt := build(t, `{"version":2,`)
	warnOnly := build(t, manifest(`
		{"path":"/","file":"index.html","kind":"static","index":true,"lastmod":"2026-01-01"},
		{"path":"/about","file":"about.html","kind":"static","index":true,"lastmod":"2026-01-01"}`, ""))
	badAlias := build(t, manifest(routes, `,"aliasHosts":["https://www.example.com"]`))
	noRoute := build(t, manifest(routes+`,{"path":"/x","file":"x.txt","kind":"static","index":false}`, ""))
	noAlternate := build(t, manifest(`{"path":"/","file":"index.html","kind":"static","index":true,
		"alternates":[{"path":"/index.md","type":"text/markdown"}]}`, ""))
	noNotFound := build(t, manifest(routes, `,"notFound":"404.html"`))
	noHead := build(t, manifest(routes+`,{"path":"/u/:id","file":"shell.txt","kind":"dynamic","index":false,
		"head":{"meta":[{"name":"a","content":"b"}]}}`, ""))
	if err := os.WriteFile(filepath.Join(noHead, "shell.txt"), []byte("<html></html>"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		args []string
		code int
		out  string // wanted in stdout
		err  string // wanted in stderr
	}{
		{"clean", []string{"check", clean}, 0, "warn baseline-unavailable: url-lost is skipped", ""},
		{"warnings pass", []string{"check", warnOnly}, 0, "warn lastmod-uniform", ""},
		{"redirect loop", []string{"check", loop}, 1, "error redirect-loop", ""},
		{"missing route file", []string{"check", noRoute}, 1, "error build-files", ""},
		{"missing alternate", []string{"check", noAlternate}, 1, "error build-files", ""},
		{"missing notFound", []string{"check", noNotFound}, 1, "error build-files", ""},
		{"shell without head", []string{"check", noHead}, 1, "error build-files", ""},
		{"no arguments", nil, 2, "", "usage:"},
		{"unknown subcommand", []string{"serve", clean}, 2, "", "usage:"},
		{"no dist", []string{"check"}, 2, "", "usage:"},
		{"two dists", []string{"check", clean, clean}, 2, "", "usage:"},
		{"dashes end flags", []string{"check", clean, "--", "--format"}, 2, "", "usage:"},
		{"unknown flag", []string{"check", clean, "--nope"}, 2, "", "usage:"},
		{"bad format", []string{"check", clean, "--format", "xml"}, 2, "", "format"},
		{"bad build date", []string{"check", clean, "--build-date", "25/12/2026"}, 2, "", "build-date"},
		{"negative limit", []string{"check", clean, "--html-weight-limit", "-1"}, 2, "", "html-weight-limit"},
		{"corrupt manifest", []string{"check", corrupt}, 2, "", "site-manifest.json: decode manifest"},
		{"alias with scheme", []string{"check", badAlias}, 1, "error manifest-schema: aliasHosts[0]", ""},
		{"no manifest", []string{"check", t.TempDir()}, 2, "", "site-manifest.json"},
		{"unwritable output", []string{"check", clean, "--output", t.TempDir()}, 2, "", "site check:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := exec(tt.args...)
			if code != tt.code {
				t.Errorf("exit = %d, want %d\nstdout: %s\nstderr: %s", code, tt.code, out, errOut)
			}
			if !strings.Contains(out, tt.out) {
				t.Errorf("stdout lacks %q:\n%s", tt.out, out)
			}
			if !strings.Contains(errOut, tt.err) {
				t.Errorf("stderr lacks %q:\n%s", tt.err, errOut)
			}
		})
	}
}

func sitemap(locs ...string) string {
	s := `<urlset>`
	for _, l := range locs {
		s += `<url><loc>` + l + `</loc></url>`
	}
	return s + `</urlset>`
}

func TestCLIRepeatedPrevious(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same.xml":
			_, _ = io.WriteString(w, sitemap("https://example.com/about"))
		case "/gone.xml":
			_, _ = io.WriteString(w, sitemap("https://example.com/gone"))
		case "/www.xml":
			_, _ = io.WriteString(w, sitemap("https://www.example.com/gone"))
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	dir := build(t, manifest(routes, ""))
	bare := build(t, manifest(routes, `,"aliasHosts":["WWW.Example.com"]`))

	tests := []struct {
		name string
		args []string
		code int
		want []string
	}{
		{"falls back", []string{"check", dir, "--previous", srv.URL + "/down", "--previous", srv.URL + "/gone.xml"}, 1, []string{"error url-lost /gone", "/gone.xml"}},
		{"first wins", []string{"check", dir, "--previous", srv.URL + "/same.xml", "--previous", srv.URL + "/gone.xml"}, 0, []string{"0 error(s), 0 warning(s)"}},
		{"order kept", []string{"check", dir, "--previous", srv.URL + "/gone.xml", "--previous", srv.URL + "/same.xml"}, 1, []string{"error url-lost /gone"}},
		{"flags before dist", []string{"check", "--previous", srv.URL + "/gone.xml", dir}, 1, []string{"error url-lost /gone"}},
		{"none loads", []string{"check", dir, "--previous", srv.URL + "/down", "--previous=" + srv.URL + "/down2"}, 0, []string{"warn baseline-unavailable", "/down2", "0 error(s), 1 warning(s)"}},
		{"bare alias", []string{"check", bare, "--previous", srv.URL + "/www.xml"}, 1, []string{"error url-lost /gone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := exec(tt.args...)
			if code != tt.code {
				t.Errorf("exit = %d, want %d\nstdout: %s\nstderr: %s", code, tt.code, out, errOut)
			}
			for _, w := range tt.want {
				if !strings.Contains(out, w) {
					t.Errorf("stdout lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

// A build the server refuses would lose URLs, so build-files cites the source
// of url-lost.
func TestCLIBuildFilesSource(t *testing.T) {
	dir := build(t, manifest(routes+`,{"path":"/x","file":"x.txt","kind":"static","index":false}`, ""))
	_, out, errOut := exec("check", dir, "--format", "json")
	var report check.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("%v\n%s%s", err, out, errOut)
	}
	var want string
	for _, rule := range check.DefaultRules() {
		if rule.ID == "url-lost" {
			want = rule.Source
		}
	}
	for _, f := range report.Findings {
		if f.Rule == "build-files" {
			if want == "" || f.Source != want {
				t.Errorf("source = %q, want that of url-lost %q", f.Source, want)
			}
			return
		}
	}
	t.Errorf("no build-files finding:\n%s", out)
}

// Without --previous url-lost cannot run, and the report says so.
func TestCLINoPreviousWarns(t *testing.T) {
	code, out, errOut := exec("check", build(t, manifest(routes, "")), "--format", "json")
	var report check.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 {
		t.Fatalf("exit = %d, err = %v\n%s%s", code, err, out, errOut)
	}
	if len(report.Findings) != 1 {
		t.Fatalf("want one finding:\n%s", out)
	}
	f := report.Findings[0]
	if f.Rule != "baseline-unavailable" || f.Level != check.LevelWarn || f.Source == "" ||
		!strings.Contains(f.Message, "no previous release was given") {
		t.Errorf("finding = %+v", f)
	}
}

func TestCLIFormats(t *testing.T) {
	dir := build(t, manifest(`{"path":"/","file":"index.html","kind":"static","index":true,"lastmod":"2026-03-04"}`, ""))
	args := []string{"check", dir, "--build-date", "2026-03-04", "--html-weight-limit", "1"}

	code, out, errOut := exec(append(args, "--format", "json")...)
	var report check.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil || code != 0 {
		t.Fatalf("exit = %d, err = %v\n%s%s", code, err, out, errOut)
	}
	var rules []string
	for _, f := range report.Findings {
		rules = append(rules, f.Rule)
	}
	if got := strings.Join(rules, ","); got != "lastmod-build-date,html-weight,baseline-unavailable" {
		t.Errorf("rules = %s", got)
	}

	code, out, _ = exec(append(args, "--format=sarif")...)
	var log struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(out), &log); err != nil || code != 0 || log.Version != "2.1.0" {
		t.Errorf("sarif: exit = %d, err = %v\n%s", code, err, out)
	}

	file := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(file, bytes.Repeat([]byte("x"), 10000), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = exec(append(args, "--format", "json", "--output", file)...)
	if code != 0 || out != "" {
		t.Errorf("exit = %d, stdout = %q", code, out)
	}
	if !strings.Contains(errOut, "0 error(s), 3 warning(s)") || strings.Count(errOut, "\n") != 1 {
		t.Errorf("stderr = %q, want a one-line summary", errOut)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &report); err != nil || len(report.Findings) != 3 {
		t.Errorf("file: err = %v\n%s", err, data)
	}
}

// A manifest that parses but is invalid is a finding, not a usage error.
func TestCLIInvalidManifestIsReported(t *testing.T) {
	dir := build(t, manifest(routes, `,"aliasHosts":["https://a","b/c"]`))
	code, out, errOut := exec("check", dir, "--format", "json")
	var report check.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil || code != 1 {
		t.Fatalf("exit = %d, err = %v\n%s%s", code, err, out, errOut)
	}
	if len(report.Findings) != 2 {
		t.Fatalf("want one finding per problem:\n%s", out)
	}
	for _, f := range report.Findings {
		if f.Rule != "manifest-schema" || f.Level != check.LevelError || f.Source == "" || !strings.Contains(f.Message, "aliasHosts[") {
			t.Errorf("finding = %+v", f)
		}
	}

	sarif := filepath.Join(t.TempDir(), "r.sarif")
	code, _, errOut = exec("check", dir, "--format", "sarif", "--output", sarif)
	data, err := os.ReadFile(sarif)
	if code != 1 || err != nil || !strings.Contains(string(data), "manifest-schema") {
		t.Errorf("sarif: exit = %d, err = %v\n%s%s", code, err, data, errOut)
	}
}
