package site

import (
	"strings"
	"testing"
)

func TestInjectHeadReplacesAndInserts(t *testing.T) {
	shell := `<!doctype html><html><HEAD>
<!-- </head> <title>comment</title> -->
<script>var s = "</head><title>js</title>";</script>
<TITLE data-x="1">Old</TITLE>
<meta charset="utf-8">
<meta name='description' content="old > desc">
<meta property="og:title" content="old og">
<meta name="viewport" content="width=device-width">
<link rel="canonical" href="https://example.com/old">
<link rel="icon" href="/favicon.ico">
</HEAD><body><title>svg title</title></body></html>`
	got := string(injectHead([]byte(shell), &Head{
		Meta: []map[string]string{
			{"title": "New <&>"},
			{"name": "description", "content": `a "b"`},
			{"property": "og:title", "content": "new og"},
		},
		Links:   []map[string]string{{"rel": "canonical", "href": "https://example.com/notes"}},
		Scripts: []Script{{Type: "application/ld+json", Children: `{"a":"</script><!--"}`}},
	}))
	for _, want := range []string{
		`<title>New &lt;&amp;&gt;</title>`,
		`<meta content="a &#34;b&#34;" name="description">`,
		`<meta content="new og" property="og:title">`,
		`<link href="https://example.com/notes" rel="canonical">`,
		`<script type="application/ld+json">{"a":"\u003c/script>\u003c!--"}</script>`,
		`<!-- </head> <title>comment</title> -->`,
		`var s = "</head><title>js</title>";`,
		`<meta charset="utf-8">`,
		`name="viewport"`,
		`rel="icon"`,
		`<body><title>svg title</title></body>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, gone := range []string{"Old", "old > desc", "old og", "example.com/old"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q was not replaced:\n%s", gone, got)
		}
	}
	if strings.Index(got, "New &lt;") > strings.Index(got, "</HEAD><body>") {
		t.Errorf("not inserted before </head>:\n%s", got)
	}
}

func TestInjectHeadLeavesShell(t *testing.T) {
	for name, tc := range map[string]struct {
		shell string
		head  *Head
	}{
		"nil head":   {"<head><title>a</title></head>", nil},
		"no </head>": {"<title>a</title>", &Head{Meta: []map[string]string{{"title": "b"}}}},
	} {
		if got := string(injectHead([]byte(tc.shell), tc.head)); got != tc.shell {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestInjectHeadDropsUnsafeAttributeNames(t *testing.T) {
	got := string(injectHead([]byte("<head></head>"), &Head{
		Meta: []map[string]string{{`x><script`: "1", "name": "a"}},
	}))
	if got != `<head><meta name="a"></head>` {
		t.Errorf("got %q", got)
	}
}
