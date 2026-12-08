package amaro

import (
	"net/url"
	"testing"
)

// lookupQuery must agree with url.ParseQuery(raw).Get(key) everywhere.
func TestLookupQueryMatchesParseQuery(t *testing.T) {
	queries := []string{
		"", "a=1", "a=1&b=2", "a=1&a=2", "a", "a=", "=1", "&&a=1&&",
		"a=hello+world", "a=hello%20world", "a%20b=1", "a+b=1",
		"a=%zz&a=ok", "a%zz=1&a=2", "a=1;b=2&a=3", "a=1&b=2;c&b=4",
		"q=%E2%9C%93", "k=v=w", "a=%", "a=%2", "%61=1",
	}
	keys := []string{"a", "b", "c", "q", "k", "", "a b", "missing"}
	for _, raw := range queries {
		want, _ := url.ParseQuery(raw)
		for _, k := range keys {
			if got := lookupQuery(raw, k); got != want.Get(k) {
				t.Errorf("lookupQuery(%q, %q) = %q, want %q", raw, k, got, want.Get(k))
			}
		}
	}
}

func FuzzLookupQuery(f *testing.F) {
	f.Add("a=1&b=%20x&c=+;d", "b")
	f.Fuzz(func(t *testing.T, raw, key string) {
		want, _ := url.ParseQuery(raw)
		if got := lookupQuery(raw, key); got != want.Get(key) {
			t.Fatalf("lookupQuery(%q, %q) = %q, want %q", raw, key, got, want.Get(key))
		}
	})
}
