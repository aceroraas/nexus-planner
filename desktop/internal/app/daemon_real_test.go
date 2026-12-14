//go:build !windows

package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// El starter real contra un "nexusd" de mentira (script): verifica que el
// hijo recibe el entorno preparado y que queda corriendo tras el health.
func TestEnsureRunningRealChildProcess(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "env.txt")
	script := filepath.Join(dir, "nexusd")
	body := "#!/bin/sh\nprintf '%s|%s|%s' \"$NEXUS_ADDR\" \"$NEXUS_DATA_DIR\" \"$NEXUS_AUTH_USER\" > " + marker + "\nsleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	m := testManager(
		func(context.Context) (probeResult, string) {
			if _, err := os.Stat(marker); err == nil {
				return probeHealthy, ""
			}
			return probeOffline, ""
		},
		startRealDaemon,
	)
	req := startReq(t)
	req.Discover = func(string) (string, error) { return script, nil }
	outcome, err := m.ensureRunning(context.Background(), req)
	if err != nil {
		t.Fatalf("arranque real: %v", err)
	}
	if outcome.Binary != script {
		t.Fatalf("binario = %q", outcome.Binary)
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	want := "127.0.0.1:8080|" + req.Settings.DataDir + "|nexus"
	if strings.TrimSpace(string(raw)) != want {
		t.Fatalf("env del hijo = %q, quiero %q", raw, want)
	}
	if m.child == nil {
		t.Fatal("el hijo debe quedar registrado y corriendo")
	}
	_ = m.child.Kill()
	<-m.child.Done()
}
