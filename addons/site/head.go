package site

import (
	"bytes"
	"html"
	"regexp"
	"slices"
	"strings"
)

var (
	// headToken matches, in order of appearance, the constructs that matter
	// inside a shell's head. Comments, scripts and styles are matched so that
	// tags written inside them are never taken for real ones.
	headToken = regexp.MustCompile(`(?is)<!--.*?-->` +
		`|<script\b.*?</script\s*>|<style\b.*?</style\s*>|<title\b.*?</title\s*>` +
		`|<(?:meta|link)\b(?:[^>"']|"[^"]*"|'[^']*')*>|</head\s*>`)
	tagAttr  = regexp.MustCompile(`([^\s"'<>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?`)
	attrName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_:.-]*$`)
)

// injectHead returns shell with h inserted before </head>. The shell's <title>,
// its meta tags with the same name or property and, for a new canonical, its
// canonical link are removed, so none of them appears twice. A meta entry with
// a "title" key is the <title>, as in vite-seo: its value is the text and any
// other key in that entry is ignored. A nil h or a shell without
// </head> is returned unchanged.
func injectHead(shell []byte, h *Head) []byte {
	if h == nil {
		return shell
	}

	replaced := map[string]bool{}
	var add bytes.Buffer
	for _, m := range h.Meta {
		if title, ok := m["title"]; ok {
			replaced["title"] = true
			add.WriteString("<title>" + html.EscapeString(title) + "</title>")
			continue
		}
		for _, k := range metaKeys(m) {
			replaced[k] = true
		}
		writeTag(&add, "meta", m)
	}
	for _, l := range h.Links {
		if strings.EqualFold(l["rel"], "canonical") {
			replaced["canonical"] = true
		}
		writeTag(&add, "link", l)
	}
	for _, s := range h.Scripts {
		add.WriteString(`<script type="` + html.EscapeString(s.Type) + `">` +
			escapeScript(s) + "</script>")
	}

	var out bytes.Buffer
	last := 0
	for _, loc := range headToken.FindAllIndex(shell, -1) {
		tok := string(shell[loc[0]:loc[1]])
		lower := strings.ToLower(tok)
		drop := false
		switch {
		case strings.HasPrefix(lower, "</head"):
			out.Write(shell[last:loc[0]])
			out.Write(add.Bytes())
			out.Write(shell[loc[0]:])
			return out.Bytes()
		case strings.HasPrefix(lower, "<title"):
			drop = replaced["title"]
		case strings.HasPrefix(lower, "<meta"):
			drop = slices.ContainsFunc(metaKeys(attributes(tok[len("<meta"):])),
				func(k string) bool { return replaced[k] })
		case strings.HasPrefix(lower, "<link"):
			drop = replaced["canonical"] &&
				strings.EqualFold(attributes(tok[len("<link"):])["rel"], "canonical")
		}
		if drop {
			out.Write(shell[last:loc[0]])
			last = loc[1]
		}
	}
	return shell
}

// metaKeys identifies a meta tag by its name and property attributes.
func metaKeys(attrs map[string]string) []string {
	var keys []string
	for _, a := range []string{"name", "property"} {
		if v := attrs[a]; v != "" {
			keys = append(keys, a+"="+strings.ToLower(v))
		}
	}
	return keys
}

// attributes parses the attributes of a tag, given without its "<name".
func attributes(tag string) map[string]string {
	attrs := map[string]string{}
	for _, m := range tagAttr.FindAllStringSubmatch(tag, -1) {
		attrs[strings.ToLower(m[1])] = html.UnescapeString(m[2] + m[3] + m[4])
	}
	return attrs
}

// writeTag writes a void element with its attributes in a stable order.
// Names that are not valid attribute names are dropped.
func writeTag(b *bytes.Buffer, tag string, attrs map[string]string) {
	names := make([]string, 0, len(attrs))
	for name := range attrs {
		if attrName.MatchString(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	b.WriteString("<" + tag)
	for _, name := range names {
		b.WriteString(" " + name + `="` + html.EscapeString(attrs[name]) + `"`)
	}
	b.WriteString(">")
}

var closingScript = regexp.MustCompile(`(?i)</(script)`)

// escapeScript keeps an inline script from closing its own element. In JSON,
// "<" only occurs inside strings, where \u003c means the same.
func escapeScript(s Script) string {
	if strings.Contains(strings.ToLower(s.Type), "json") {
		return strings.ReplaceAll(s.Children, "<", `\u003c`)
	}
	return closingScript.ReplaceAllString(s.Children, `<\/$1`)
}
