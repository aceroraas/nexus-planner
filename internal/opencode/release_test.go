package opencode

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchLatestReleaseFriendlyError(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		_, err := fetchLatestRelease(context.Background(), srv.URL)
		srv.Close()
		if !errors.Is(err, ErrReleaseCheck) {
			t.Fatalf("HTTP %d: err = %v, want ErrReleaseCheck", status, err)
		}
		if strings.Contains(err.Error(), "HTTP") || strings.Contains(err.Error(), "github") {
			t.Fatalf("HTTP %d: error leaks technical detail: %q", status, err.Error())
		}
	}
}

func TestFetchLatestReleaseOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v1.2.3","html_url":"https://example.invalid/r"}`))
	}))
	defer srv.Close()
	rel, err := fetchLatestRelease(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if rel.Tag != "v1.2.3" {
		t.Fatalf("tag = %q", rel.Tag)
	}
}
