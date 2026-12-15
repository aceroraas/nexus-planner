package assistant

import (
	"net/http"
	"strings"
)

// serveIdleProbe answers the permission/form idle probes with empty lists for
// rewind tests whose fake opencode server does not care about those endpoints.
func serveIdleProbe(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if r.URL.Path == "/api/permission/request" {
		_, _ = w.Write([]byte(`{"data":[]}`))
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/session/") && strings.HasSuffix(r.URL.Path, "/form") {
		_, _ = w.Write([]byte(`{"data":[]}`))
		return true
	}
	return false
}

func serveRewindActiveIdle(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet && r.URL.Path == "/api/session/active" {
		_, _ = w.Write([]byte(`{"data":{}}`))
		return true
	}
	return false
}
