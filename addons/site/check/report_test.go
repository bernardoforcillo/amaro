package check_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro/addons/site/check"
)

func sample() check.Report {
	return check.Report{Findings: []check.Finding{
		{Rule: "url-lost", Level: "error", Path: "/gone", Message: "gone", Source: "https://example.com/1"},
		{Rule: "html-weight", Level: "warn", Path: "/", Message: "heavy", Source: "https://example.com/2"},
		{Rule: "baseline-unavailable", Level: "warn", Message: "no baseline", Source: "https://example.com/3"},
	}}
}

func TestReportErrorsCount(t *testing.T) {
	if got := sample().Errors(); got != 1 {
		t.Errorf("Errors() = %d, want 1", got)
	}
	if got := (check.Report{}).Errors(); got != 0 {
		t.Errorf("empty Errors() = %d, want 0", got)
	}
}

func TestWriteText(t *testing.T) {
	var b bytes.Buffer
	if err := sample().WriteText(&b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"error url-lost /gone: gone", "https://example.com/1", "warn baseline-unavailable: no baseline", "1 error(s), 2 warning(s)"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("text output lacks %q:\n%s", want, b.String())
		}
	}
}

func TestWriteJSON(t *testing.T) {
	var b bytes.Buffer
	if err := sample().WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	var got check.Report
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Findings) != 3 || got.Findings[0] != sample().Findings[0] {
		t.Errorf("round trip = %+v", got)
	}
	b.Reset()
	if err := (check.Report{}).WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `"findings": []`) {
		t.Errorf("empty report = %s, want an empty array", b.String())
	}
}

func TestSARIFShape(t *testing.T) {
	var b bytes.Buffer
	if err := sample().WriteSARIF(&b); err != nil {
		t.Fatal(err)
	}
	var log struct {
		Version string `json:"version"`
		Runs    []struct {
			Tool struct {
				Driver struct {
					Name  string `json:"name"`
					Rules []struct {
						ID      string `json:"id"`
						HelpURI string `json:"helpUri"`
					} `json:"rules"`
				} `json:"driver"`
			} `json:"tool"`
			Results []struct {
				RuleID    string            `json:"ruleId"`
				Level     string            `json:"level"`
				Locations []json.RawMessage `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(b.Bytes(), &log); err != nil {
		t.Fatal(err)
	}
	if log.Version != "2.1.0" || len(log.Runs) != 1 || log.Runs[0].Tool.Driver.Name != "amaro-site" {
		t.Fatalf("log = %+v", log)
	}
	ids := map[string]string{}
	for _, r := range log.Runs[0].Tool.Driver.Rules {
		if _, dup := ids[r.ID]; dup {
			t.Errorf("rule %q listed twice", r.ID)
		}
		ids[r.ID] = r.HelpURI
	}
	for _, r := range check.DefaultRules() {
		if ids[r.ID] != r.Source {
			t.Errorf("rule %q helpUri = %q, want %q", r.ID, ids[r.ID], r.Source)
		}
	}
	if ids["baseline-unavailable"] != "https://example.com/3" {
		t.Errorf("extra rule helpUri = %q", ids["baseline-unavailable"])
	}
	res := log.Runs[0].Results
	if len(res) != 3 || res[0].RuleID != "url-lost" || res[0].Level != "error" || res[1].Level != "warning" {
		t.Fatalf("results = %+v", res)
	}
	for _, r := range res {
		if len(r.Locations) == 0 {
			t.Errorf("result %q has no location; code scanning rejects it", r.RuleID)
		}
	}
}

func TestSARIFFingerprints(t *testing.T) {
	fingerprints := func(findings ...check.Finding) []string {
		var b bytes.Buffer
		if err := (check.Report{Findings: findings}).WriteSARIF(&b); err != nil {
			t.Fatal(err)
		}
		var log struct {
			Runs []struct {
				Results []struct {
					PartialFingerprints map[string]string `json:"partialFingerprints"`
				} `json:"results"`
			} `json:"runs"`
		}
		if err := json.Unmarshal(b.Bytes(), &log); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range log.Runs[0].Results {
			// The only fingerprint GitHub code scanning reads.
			out = append(out, r.PartialFingerprints["primaryLocationLineHash"])
		}
		return out
	}
	lost := func(path, message string) check.Finding {
		return check.Finding{Rule: "url-lost", Level: "error", Path: path, Message: message}
	}
	got := fingerprints(lost("/a", "x"), lost("/b", "x"),
		check.Finding{Rule: "title-missing", Level: "error", Path: "/a"}, lost("/a", "y"))
	seen := map[string]bool{}
	for _, f := range got {
		if f == "" || seen[f] {
			t.Fatalf("fingerprints are empty or repeated: %q", got)
		}
		seen[f] = true
	}
	// The same rule and path keep their alert when the rest of the report or
	// the wording changes.
	if again := fingerprints(lost("/b", "reworded")); again[0] != got[1] {
		t.Errorf("fingerprint of /b = %q, then %q", got[1], again[0])
	}
}
