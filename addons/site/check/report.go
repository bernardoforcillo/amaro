package check

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"

	"github.com/bernardoforcillo/amaro/addons/site"
)

// Report is the result of [Run].
type Report struct {
	Findings []Finding `json:"findings"`
}

// Errors counts the findings at level error.
func (r Report) Errors() int {
	n := 0
	for _, f := range r.Findings {
		if f.Level == LevelError {
			n++
		}
	}
	return n
}

// WriteText writes one line per finding, each followed by its source, and a
// summary line. Every finding that is not an error counts as a warning.
func (r Report) WriteText(w io.Writer) error {
	for _, f := range r.Findings {
		where := ""
		if f.Path != "" {
			where = " " + f.Path
		}
		if _, err := fmt.Fprintf(w, "%s %s%s: %s\n    %s\n", f.Level, f.Rule, where, f.Message, f.Source); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "%d error(s), %d warning(s)\n", r.Errors(), len(r.Findings)-r.Errors())
	return err
}

// WriteJSON writes the report as {"findings": [...]}.
func (r Report) WriteJSON(w io.Writer) error {
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	return writeIndented(w, r)
}

func writeIndented(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name  string      `json:"name"`
	Rules []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID      string      `json:"id"`
	HelpURI string      `json:"helpUri,omitempty"`
	Default sarifConfig `json:"defaultConfiguration"`
}

type sarifConfig struct {
	Level string `json:"level"`
}

type sarifResult struct {
	RuleID    string          `json:"ruleId"`
	Level     string          `json:"level"`
	Message   sarifMessage    `json:"message"`
	Locations []sarifLocation `json:"locations"`
	// Without these, results at the same file and line are one alert.
	Fingerprints map[string]string `json:"partialFingerprints"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	Physical sarifPhysical `json:"physicalLocation"`
}

type sarifPhysical struct {
	Artifact sarifArtifact `json:"artifactLocation"`
	Region   sarifRegion   `json:"region"`
}

type sarifArtifact struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

func sarifLevel(l Level) string {
	if l == LevelError {
		return "error"
	}
	return "warning"
}

// fingerprint identifies a finding by rule and path, not by message, which may
// change between runs. The number tells apart findings that share both.
func fingerprint(f Finding, seen map[string]int) string {
	sum := sha256.Sum256([]byte(f.Rule + "\x00" + f.Path))
	h := hex.EncodeToString(sum[:16])
	seen[h]++
	return fmt.Sprintf("%s:%d", h, seen[h])
}

// WriteSARIF writes the report as SARIF 2.1.0, for code scanning. It lists the
// default rules and any other rule that has a finding. Code scanning needs a
// file for every result, so each one points at the manifest; the URL path is
// part of the message. Code scanning would take results on one line for one
// alert, so each has a partial fingerprint made of its rule and path.
func (r Report) WriteSARIF(w io.Writer) error {
	driver := sarifDriver{Name: "amaro-site"}
	listed := map[string]bool{}
	add := func(id, source string, level Level) {
		if !listed[id] {
			listed[id] = true
			driver.Rules = append(driver.Rules, sarifRule{ID: id, HelpURI: source, Default: sarifConfig{sarifLevel(level)}})
		}
	}
	for _, rule := range DefaultRules() {
		add(rule.ID, rule.Source, rule.Level)
	}

	manifest := sarifLocation{sarifPhysical{sarifArtifact{site.ManifestFile}, sarifRegion{1}}}
	results := []sarifResult{}
	seen := map[string]int{} // results so far with a rule and path
	for _, f := range r.Findings {
		add(f.Rule, f.Source, f.Level)
		text := f.Message
		if f.Path != "" {
			text = f.Path + ": " + text
		}
		results = append(results, sarifResult{
			RuleID:    f.Rule,
			Level:     sarifLevel(f.Level),
			Message:   sarifMessage{text},
			Locations: []sarifLocation{manifest},
			Fingerprints: map[string]string{
				// The only key code scanning reads.
				"primaryLocationLineHash": fingerprint(f, seen),
			},
		})
	}
	return writeIndented(w, sarifLog{
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Version: "2.1.0",
		Runs:    []sarifRun{{Tool: sarifTool{driver}, Results: results}},
	})
}
