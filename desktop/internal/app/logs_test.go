package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactLogs(t *testing.T) {
	got := redactLog("password=secret token: abc Authorization: Basic xyz safe=ok")
	if strings.Contains(got, "secret") || strings.Contains(got, "abc") || strings.Contains(got, "xyz") {
		t.Fatalf("secretos sin redactar: %q", got)
	}
	if !strings.Contains(got, "safe=ok") {
		t.Fatalf("redactó de más: %q", got)
	}
}

func TestTailFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nexusd.log")
	if err := os.WriteFile(path, []byte("a\nb\nc\nd\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := tailFile(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got != "c\nd" {
		t.Fatalf("tail: %q", got)
	}
}
