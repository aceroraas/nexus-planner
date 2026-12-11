package api

import (
	"strings"
	"testing"
)

func TestNormalizeGlobalSecretName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"super secreto", "NEXUS_GLOBAL_SUPER_SECRETO"},
		{"  deploy-token  ", "NEXUS_GLOBAL_DEPLOY_TOKEN"},
		{"foo.bar/baz", "NEXUS_GLOBAL_FOO_BAR_BAZ"},
		{"foo$bar=baz", "NEXUS_GLOBAL_FOO_BAR_BAZ"},
		{"foo\nbar", "NEXUS_GLOBAL_FOO_BAR"},
		{"NEXUS_GLOBAL_FOO", "NEXUS_GLOBAL_FOO"},
		{"nexus_foo", "NEXUS_GLOBAL_FOO"},
		{"123", "NEXUS_GLOBAL_123"},
	}
	for _, tc := range cases {
		got, err := normalizeGlobalSecretName(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeGlobalSecretNameRejectsEmpty(t *testing.T) {
	for _, in := range []string{"", "   ", "NEXUS_GLOBAL_", "NEXUS_"} {
		if _, err := normalizeGlobalSecretName(in); err == nil {
			t.Fatalf("%q: expected an error", in)
		}
	}
}

func TestNormalizeGlobalSecretNameRejectsTooLong(t *testing.T) {
	if _, err := normalizeGlobalSecretName(strings.Repeat("a", 200)); err == nil {
		t.Fatal("expected an error for a name that is too long")
	}
}

func TestNormalizeProjectSecretName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"super secreto", "NEXUS_SUPER_SECRETO"},
		{"deploy-token", "NEXUS_DEPLOY_TOKEN"},
		{"NEXUS_FOO", "NEXUS_FOO"},
		{"nexus_foo", "NEXUS_FOO"},
	}
	for _, tc := range cases {
		got, err := normalizeProjectSecretName(tc.in)
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeProjectSecretNameRejectsGlobal(t *testing.T) {
	if _, err := normalizeProjectSecretName("NEXUS_GLOBAL_FOO"); err == nil {
		t.Fatal("expected an error for a global name in the project scope")
	}
}
