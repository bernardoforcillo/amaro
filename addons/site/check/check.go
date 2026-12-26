package check

import (
	"io/fs"
	"time"

	"github.com/bernardoforcillo/amaro/addons/site"
)

// Level says whether a finding blocks a deploy.
type Level string

// Finding levels.
const (
	LevelError Level = "error"
	LevelWarn  Level = "warn"
)

// Finding is one violation of one rule.
type Finding struct {
	Rule    string `json:"rule"`
	Level   Level  `json:"level"`
	Path    string `json:"path,omitempty"` // the URL path concerned, if any
	Message string `json:"message"`
	Source  string `json:"source"`
}

// Baseline is the list of URL paths published before this build.
type Baseline struct {
	Source string   // where the list came from
	Paths  []string // decoded URL paths
}

// Input is what the rules look at.
type Input struct {
	Manifest *site.Manifest
	// Dist is the build directory. When nil, the rules that read files find
	// nothing.
	Dist fs.FS
	// Baseline is nil when there is no previous build; url-lost is then skipped.
	Baseline *Baseline
	// BuildDate is the day of the build. When zero, lastmod-build-date is
	// skipped.
	BuildDate       time.Time
	HTMLWeightLimit int // bytes, 0 = 300*1024
}

// Rule is one check. Check returns findings with their Path and Message; [Run]
// sets Rule, Level and Source from the rule, so changing Level changes how its
// findings are counted.
type Rule struct {
	ID     string
	Level  Level
	Source string // URL of the guideline the rule comes from
	Check  func(Input) []Finding
}

// Run applies the rules in order.
func Run(in Input, rules []Rule) Report {
	r := Report{Findings: []Finding{}}
	for _, rule := range rules {
		for _, f := range rule.Check(in) {
			f.Rule, f.Level, f.Source = rule.ID, rule.Level, rule.Source
			r.Findings = append(r.Findings, f)
		}
	}
	return r
}
