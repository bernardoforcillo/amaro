package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/bernardoforcillo/amaro/addons/site"
	"github.com/bernardoforcillo/amaro/addons/site/check"
)

const (
	exitOK     = 0
	exitFailed = 1 // at least one error finding
	exitUsage  = 2 // nothing could be checked or reported

	// buildFilesRule reports a build the server would not start with.
	buildFilesRule = "build-files"

	usage = `usage: site check <dist> [--previous REF]... [--format text|json|sarif]
                  [--output FILE] [--build-date YYYY-MM-DD] [--html-weight-limit BYTES]
`
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// refList is a repeatable flag that keeps its order.
type refList []string

func (l *refList) String() string { return strings.Join(*l, " ") }

func (l *refList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

type options struct {
	dist      string
	previous  refList
	format    string
	output    string
	buildDate time.Time
	htmlLimit int
}

// run is the whole command; it returns the exit status.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	o, err := parseArgs(args[1:])
	if err != nil {
		fmt.Fprintf(stderr, "site check: %v\n%s", err, usage)
		return exitUsage
	}
	report, err := checkBuild(context.Background(), o)
	if err != nil {
		fmt.Fprintf(stderr, "site check: %s: %v\n", o.dist, err)
		return exitUsage
	}
	if err := writeReport(o, report, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "site check: %v\n", err)
		return exitUsage
	}
	if report.Errors() > 0 {
		return exitFailed
	}
	return exitOK
}

// parseArgs parses the arguments of "check". Flags may come before and after
// the build directory.
func parseArgs(args []string) (options, error) {
	var o options
	var buildDate string
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run prints the error and the usage
	flags.Var(&o.previous, "previous", "manifest or sitemap of the previous release")
	flags.StringVar(&o.format, "format", "text", "text, json or sarif")
	flags.StringVar(&o.output, "output", "", "file for the report")
	flags.StringVar(&buildDate, "build-date", time.Now().UTC().Format(time.DateOnly), "day of the build")
	flags.IntVar(&o.htmlLimit, "html-weight-limit", 0, "bytes, 0 for the default")

	// flag stops at the first argument that is not a flag, so take it and go on.
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return o, err
		}
		rest := flags.Args()
		if len(rest) == 0 {
			break
		}
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			positional = append(positional, rest...)
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}

	if len(positional) != 1 {
		return o, fmt.Errorf("want one build directory, got %d", len(positional))
	}
	o.dist = positional[0]
	switch o.format {
	case "text", "json", "sarif":
	default:
		return o, fmt.Errorf("--format must be text, json or sarif, got %q", o.format)
	}
	var err error
	if o.buildDate, err = time.Parse(time.DateOnly, buildDate); err != nil {
		return o, fmt.Errorf("--build-date must be YYYY-MM-DD, got %q", buildDate)
	}
	if o.htmlLimit < 0 {
		return o, errors.New("--html-weight-limit must not be negative")
	}
	return o, nil
}

// checkBuild returns an error when the build has no manifest it can read. An
// invalid one is reported by the manifest-schema rule alone: the other rules
// and the server need a valid manifest.
func checkBuild(ctx context.Context, o options) (check.Report, error) {
	dist := os.DirFS(o.dist)
	m, err := site.Load(dist)
	var invalid *site.ValidationError
	if errors.As(err, &invalid) {
		return checkInvalid(dist)
	}
	if err != nil {
		return check.Report{}, err
	}
	baseline, unavailable := check.LoadBaseline(ctx, o.previous, m.Origin, m.AliasHosts,
		&http.Client{Timeout: 30 * time.Second})
	rules := check.DefaultRules()
	report := check.Run(check.Input{
		Manifest:        m,
		Dist:            dist,
		Baseline:        baseline,
		BuildDate:       o.buildDate,
		HTMLWeightLimit: o.htmlLimit,
	}, rules)

	// The server's own startup, so that the two cannot disagree.
	if _, err := site.Handler(m, dist); err != nil {
		report.Findings = append(report.Findings, check.Finding{
			Rule:    buildFilesRule,
			Level:   check.LevelError,
			Message: "the server would not start: " + err.Error(),
			Source:  ruleSource(rules, "url-lost"), // these URLs would disappear
		})
	}
	if len(o.previous) == 0 {
		unavailable = []check.Finding{{
			Rule:    "baseline-unavailable",
			Level:   check.LevelWarn,
			Message: "url-lost is skipped: no previous release was given (--previous)",
			Source:  ruleSource(rules, "url-lost"),
		}}
	}
	// Not rules of Run, which would overwrite their rule and level.
	report.Findings = append(report.Findings, unavailable...)
	return report, nil
}

// checkInvalid reports a manifest that decodes but does not validate.
func checkInvalid(dist fs.FS) (check.Report, error) {
	data, err := fs.ReadFile(dist, site.ManifestFile)
	if err != nil {
		return check.Report{}, err
	}
	var m site.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return check.Report{}, err
	}
	rules := slices.DeleteFunc(check.DefaultRules(), func(r check.Rule) bool { return r.ID != "manifest-schema" })
	return check.Run(check.Input{Manifest: &m}, rules), nil
}

// ruleSource returns the Source of the rule with the given ID, or "".
func ruleSource(rules []check.Rule, id string) string {
	for _, r := range rules {
		if r.ID == id {
			return r.Source
		}
	}
	return ""
}

// writeReport writes the report where o says.
func writeReport(o options, r check.Report, stdout, stderr io.Writer) (err error) {
	write := r.WriteText
	switch o.format {
	case "json":
		write = r.WriteJSON
	case "sarif":
		write = r.WriteSARIF
	}
	if o.output == "" {
		return write(stdout)
	}
	f, err := os.Create(o.output)
	if err != nil {
		return err
	}
	if err := errors.Join(write(f), f.Close()); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "site check: %d error(s), %d warning(s), report in %s\n",
		r.Errors(), len(r.Findings)-r.Errors(), o.output)
	return nil
}
