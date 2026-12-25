package site

import "testing"

func TestNormalizePathTable(t *testing.T) {
	tests := []struct{ in, policy, want string }{
		{"/a/", "never", "/a"},
		{"/a//b/", "never", "/a/b"},
		{"/a", "always", "/a/"},
		{"/", "never", "/"},
		{"/", "always", "/"},
		{"/a/../b", "never", "/b"},
		{"/a.md", "always", "/a.md"},
		{"/a//b", "always", "/a/b/"},
		{"", "never", "/"},
		{"/a/", "ignore", "/a/"},
		{"/a", "ignore", "/a"},
		{"/a/", "", "/a"},
		{"/../..", "never", "/"},
	}
	for _, tc := range tests {
		if got := NormalizePath(tc.in, tc.policy); got != tc.want {
			t.Errorf("NormalizePath(%q, %q) = %q, want %q", tc.in, tc.policy, got, tc.want)
		}
	}
}
