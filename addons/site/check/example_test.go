package check_test

import (
	"fmt"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro/addons/site"
	"github.com/bernardoforcillo/amaro/addons/site/check"
)

func ExampleRun() {
	m := &site.Manifest{
		Version: 2,
		Origin:  "https://example.com",
		Routes:  []site.Route{{Path: "/", File: "index.html", Kind: site.KindStatic, Index: true}},
	}
	build := fstest.MapFS{"index.html": {Data: []byte("<title>Home</title>")}}

	report := check.Run(check.Input{
		Manifest: m,
		Dist:     build,
		Baseline: &check.Baseline{Source: "previous deploy", Paths: []string{"/", "/old"}},
	}, check.DefaultRules())

	for _, f := range report.Findings {
		fmt.Println(f.Level, f.Rule, f.Path)
	}
	fmt.Println("errors:", report.Errors())
	// Output:
	// error url-lost /old
	// error description-missing /
	// errors: 2
}
