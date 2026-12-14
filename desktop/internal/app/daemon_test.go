package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeProcess struct {
	done   chan error
	killed atomic.Bool
	tail   string
}

func newFakeProcess(tail string) *fakeProcess {
	return &fakeProcess{done: make(chan error, 1), tail: tail}
}
func (p *fakeProcess) Done() <-chan error { return p.done }
func (p *fakeProcess) Terminate() error   { p.killed.Store(true); return nil }
func (p *fakeProcess) Kill() error        { p.killed.Store(true); return nil }
func (p *fakeProcess) OutputTail() string { return p.tail }

func testManager(probe probeFunc, start processStarter) *daemonManager {
	m := newDaemonManager(probe)
	m.start = start
	m.timeout = 2 * time.Second
	m.poll = 5 * time.Millisecond
	return m
}

func startReq(t *testing.T) startRequest {
	t.Helper()
	st := defaultSettings()
	st.DataDir = t.TempDir()
	return startRequest{
		Settings: st, Username: "nexus", Password: "secreta",
		Discover: func(string) (string, error) { return "/fake/nexusd", nil },
	}
}

func TestEnsureRunningNeverDuplicatesDaemon(t *testing.T) {
	for name, result := range map[string]probeResult{
		"healthy":      probeHealthy,
		"unauthorized": probeUnauthorized,
		"foreign":      probeForeign,
	} {
		t.Run(name, func(t *testing.T) {
			spawned := 0
			m := testManager(
				func(context.Context) (probeResult, string) { return result, "HTTP 404" },
				func(string, []string, string) (daemonProcess, error) { spawned++; return newFakeProcess(""), nil },
			)
			outcome, err := m.ensureRunning(context.Background(), startReq(t))
			if spawned != 0 {
				t.Fatalf("no debe iniciar otro daemon (spawned=%d)", spawned)
			}
			if result == probeHealthy && (err != nil || !outcome.AlreadyRunning) {
				t.Fatalf("healthy: %+v %v", outcome, err)
			}
			if result != probeHealthy && err == nil {
				t.Fatalf("%s debe dar error claro", name)
			}
			if result == probeUnauthorized && !strings.Contains(err.Error(), "no inicio otro daemon") {
				t.Fatalf("401 debe decir que no duplica: %v", err)
			}
		})
	}
}

func TestEnsureRunningSpawnsAndWaitsHealth(t *testing.T) {
	var spawned atomic.Bool
	var gotEnv []string
	probes := 0
	m := testManager(
		func(context.Context) (probeResult, string) {
			probes++
			if spawned.Load() && probes > 3 {
				return probeHealthy, ""
			}
			return probeOffline, "connection refused"
		},
		func(binary string, env []string, dir string) (daemonProcess, error) {
			spawned.Store(true)
			gotEnv = env
			if binary != "/fake/nexusd" {
				t.Errorf("binario = %q", binary)
			}
			return newFakeProcess(""), nil
		},
	)
	req := startReq(t)
	req.EnvFile = map[string]string{"NEXUS_OPENCODE_BIN": "/home/raas/.opencode/bin/opencode"}
	outcome, err := m.ensureRunning(context.Background(), req)
	if err != nil || outcome.AlreadyRunning || !strings.Contains(outcome.Notice, "Queda corriendo") {
		t.Fatalf("arranque: %+v %v", outcome, err)
	}
	env := strings.Join(gotEnv, "\n")
	for _, want := range []string{
		"NEXUS_ADDR=127.0.0.1:8080",
		"NEXUS_DATA_DIR=" + req.Settings.DataDir,
		"NEXUS_AUTH_USER=nexus",
		"NEXUS_AUTH_PASSWORD=secreta",
		"NEXUS_OPENCODE_BIN=/home/raas/.opencode/bin/opencode",
	} {
		if !strings.Contains(env, want) {
			t.Fatalf("env del hijo sin %q:\n%s", want, env)
		}
	}
}

func TestEnsureRunningChildDiesRedactsSecrets(t *testing.T) {
	proc := newFakeProcess("bind: address already in use\npassword=secreta")
	proc.done <- errors.New("exit status 1")
	m := testManager(
		func(context.Context) (probeResult, string) { return probeOffline, "" },
		func(string, []string, string) (daemonProcess, error) { return proc, nil },
	)
	_, err := m.ensureRunning(context.Background(), startReq(t))
	if err == nil || !strings.Contains(err.Error(), "address already in use") {
		t.Fatalf("error con salida del hijo: %v", err)
	}
	if strings.Contains(err.Error(), "secreta") {
		t.Fatalf("el diagnóstico filtró la password: %v", err)
	}
}

func TestEnsureRunningTimeoutKillsOnlyOurChild(t *testing.T) {
	proc := newFakeProcess("arrancando…")
	m := testManager(
		func(context.Context) (probeResult, string) { return probeOffline, "" },
		func(string, []string, string) (daemonProcess, error) { return proc, nil },
	)
	m.timeout = 60 * time.Millisecond
	_, err := m.ensureRunning(context.Background(), startReq(t))
	if err == nil || !strings.Contains(err.Error(), "no respondió health") {
		t.Fatalf("timeout: %v", err)
	}
	if !proc.killed.Load() {
		t.Fatal("al vencer el timeout se detiene el hijo que iniciamos")
	}
}

func TestEnsureRunningConcurrentStartsOnce(t *testing.T) {
	var spawned atomic.Bool
	var spawns atomic.Int32
	m := testManager(
		func(context.Context) (probeResult, string) {
			if spawned.Load() {
				return probeHealthy, ""
			}
			return probeOffline, ""
		},
		func(string, []string, string) (daemonProcess, error) {
			spawns.Add(1)
			spawned.Store(true)
			return newFakeProcess(""), nil
		},
	)
	req := startReq(t)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = m.ensureRunning(context.Background(), req)
		}(i)
	}
	wg.Wait()
	if spawns.Load() != 1 || errs[0] != nil || errs[1] != nil {
		t.Fatalf("spawns=%d errs=%v", spawns.Load(), errs)
	}
}

func TestEnsureRunningRejectsRemoteURL(t *testing.T) {
	m := testManager(
		func(context.Context) (probeResult, string) { return probeOffline, "" },
		func(string, []string, string) (daemonProcess, error) {
			t.Fatal("no debe spawnear")
			return nil, nil
		},
	)
	req := startReq(t)
	req.Settings.URL = "http://192.168.1.10:8080"
	if _, err := m.ensureRunning(context.Background(), req); err == nil ||
		!strings.Contains(err.Error(), "URL es local") {
		t.Fatalf("URL remota: %v", err)
	}
}

func writeExecutable(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDiscoverNexusdOrder(t *testing.T) {
	root := t.TempDir()
	resources := filepath.Join(root, "resources")
	home := filepath.Join(root, "home")
	standard := writeExecutable(t, filepath.Join(home, ".local", "bin", "nexusd"))
	env := discoveryEnv{
		goos: "linux", goarch: "amd64", resourcesDir: resources, homeDir: home,
		lookPath:     func(string) (string, error) { return "", errors.New("no") },
		isExecutable: isExecutableFile,
	}
	// Instalación estándar cuando no hay otra cosa.
	if got, err := discoverNexusd("", env); err != nil || got != standard {
		t.Fatalf("estándar: %q %v", got, err)
	}
	// PATH gana a la estándar.
	env.lookPath = func(string) (string, error) { return "/usr/bin/nexusd", nil }
	if got, _ := discoverNexusd("", env); got != "/usr/bin/nexusd" {
		t.Fatalf("PATH: %q", got)
	}
	// Junto a la app/recursos gana a PATH.
	beside := writeExecutable(t, filepath.Join(resources, "nexusd"))
	if got, _ := discoverNexusd("", env); got != beside {
		t.Fatalf("recursos: %q", got)
	}
	// Configurada gana a todo; configurada rota es error claro, no fallback silencioso.
	configured := writeExecutable(t, filepath.Join(root, "mi-nexusd"))
	if got, _ := discoverNexusd(configured, env); got != configured {
		t.Fatalf("configurada: %q", got)
	}
	if _, err := discoverNexusd(filepath.Join(root, "no-existe"), env); err == nil ||
		!strings.Contains(err.Error(), "configurado no existe") {
		t.Fatalf("configurada rota: %v", err)
	}
	// Nada en ningún lado: error que manda a Ajustes.
	env.resourcesDir = filepath.Join(root, "vacio")
	env.homeDir = filepath.Join(root, "sin-home")
	env.lookPath = func(string) (string, error) { return "", errors.New("no") }
	if _, err := discoverNexusd("", env); err == nil || !strings.Contains(err.Error(), "Ajustes") {
		t.Fatalf("no encontrado: %v", err)
	}
}

func TestDaemonEnvFileParsingAndAllowlist(t *testing.T) {
	parsed := parseEnvFile(strings.Join([]string{
		"# comentario",
		"NEXUS_ADDR=0.0.0.0:8080",
		"NEXUS_DATA_DIR=/home/raas/.nexus-planner/data",
		"NEXUS_OPENCODE_BIN=/home/raas/.opencode/bin/opencode",
		"NEXUS_OPENCODE_PORT=4098",
		`NEXUS_AUTH_PASSWORD="de-env-file"`,
		"export PATH=/home/raas/.opencode/bin:/usr/bin",
		"OTRA_COSA=no",
		"linea-rota",
	}, "\n"))
	if parsed["NEXUS_AUTH_PASSWORD"] != "de-env-file" || parsed["NEXUS_OPENCODE_BIN"] == "" {
		t.Fatalf("parseo: %v", parsed)
	}
	child := envFileForChild(parsed)
	if _, ok := child["NEXUS_AUTH_PASSWORD"]; ok {
		t.Fatal("la auth del env file no entra cruda al hijo: la decide Ajustes")
	}
	if _, ok := child["NEXUS_ADDR"]; ok {
		t.Fatal("NEXUS_ADDR del env file no debe exponer el daemon a la LAN")
	}
	if child["PATH"] == "" || child["NEXUS_OPENCODE_PORT"] != "4098" {
		t.Fatalf("allowlist: %v", child)
	}
}
