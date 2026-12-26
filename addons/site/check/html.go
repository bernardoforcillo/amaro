package check

import (
	"html"
	"strings"
)

// head says what a page declares.
type head struct {
	title       bool // a <title> with text
	description bool // a <meta name="description"> with content
}

// scanHead is a minimal HTML tokenizer: it reads tags and their attributes and
// skips comments, the text of script, style and textarea, and everything
// inside svg and template, whose <title> is not the page's.
func scanHead(data []byte) head {
	s := string(data)
	lower := asciiLower(s) // same length as s, so offsets are shared
	var h head
	inert := 0 // depth of svg and template
	for i := 0; ; {
		j := strings.IndexByte(s[i:], '<')
		if j < 0 {
			return h
		}
		i += j + 1
		switch {
		case strings.HasPrefix(s[i:], "!--"):
			// Searching from the dashes also closes "<!-->".
			i = skipPast(s, i+1, "-->")
			continue
		case strings.HasPrefix(s[i:], "!"), strings.HasPrefix(s[i:], "?"):
			i = skipPast(s, i, ">")
			continue
		}
		closing := strings.HasPrefix(s[i:], "/")
		if closing {
			i++
		}
		if i >= len(s) || lower[i] < 'a' || lower[i] > 'z' {
			continue // a "<" in text
		}
		start := i
		for i < len(s) && !isSpace(s[i]) && s[i] != '/' && s[i] != '>' {
			i++
		}
		name := lower[start:i]
		attrs, selfClosing, end := scanAttributes(s, i)
		i = end

		switch name {
		case "svg", "template":
			switch {
			case closing && inert > 0:
				inert--
			case !closing && !selfClosing:
				inert++
			}
		case "script", "style", "textarea", "title":
			if closing {
				continue
			}
			text := i
			i = rawTextEnd(lower, i, name)
			if name == "title" && inert == 0 && strings.TrimSpace(html.UnescapeString(s[text:i])) != "" {
				h.title = true
			}
		case "meta":
			if !closing && inert == 0 && strings.EqualFold(strings.TrimSpace(attrs["name"]), "description") &&
				strings.TrimSpace(attrs["content"]) != "" {
				h.description = true
			}
		}
	}
}

// scanAttributes reads from just after a tag name to just after its ">". The
// first of two attributes with the same name wins, as in a browser.
func scanAttributes(s string, i int) (attrs map[string]string, selfClosing bool, end int) {
	attrs = map[string]string{}
	for i < len(s) {
		switch {
		case s[i] == '>':
			return attrs, selfClosing, i + 1
		case isSpace(s[i]):
			i++
			continue
		case s[i] == '/':
			selfClosing = true
			i++
			continue
		}
		selfClosing = false
		start := i
		for i++; i < len(s) && !isSpace(s[i]) && s[i] != '=' && s[i] != '/' && s[i] != '>'; i++ {
		}
		name := asciiLower(s[start:i])
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		value := ""
		if i < len(s) && s[i] == '=' {
			for i++; i < len(s) && isSpace(s[i]); i++ {
			}
			if i < len(s) && (s[i] == '"' || s[i] == '\'') {
				quote := s[i]
				i++
				n := strings.IndexByte(s[i:], quote)
				if n < 0 {
					return attrs, false, len(s)
				}
				value, i = s[i:i+n], i+n+1
			} else {
				start = i
				for i < len(s) && !isSpace(s[i]) && s[i] != '>' {
					i++
				}
				value = s[start:i]
			}
		}
		if _, dup := attrs[name]; !dup {
			attrs[name] = html.UnescapeString(value)
		}
	}
	return attrs, selfClosing, len(s)
}

// rawTextEnd returns where the end tag of a raw text element starts, or the
// end of the document.
func rawTextEnd(lower string, i int, name string) int {
	for {
		j := strings.Index(lower[i:], "</"+name)
		if j < 0 {
			return len(lower)
		}
		i += j
		after := i + len(name) + 2
		if after >= len(lower) || isSpace(lower[after]) || lower[after] == '/' || lower[after] == '>' {
			return i
		}
		i = after
	}
}

func skipPast(s string, i int, marker string) int {
	if j := strings.Index(s[i:], marker); j >= 0 {
		return i + j + len(marker)
	}
	return len(s)
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
