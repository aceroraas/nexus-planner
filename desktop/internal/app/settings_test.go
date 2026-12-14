package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fakeKeyring struct {
	value  string
	getErr error
	setErr error
	sets   int
}

func (f *fakeKeyring) Get() (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	if f.value == "" {
		return "", errNoPassword
	}
	return f.value, nil
}
func (f *fakeKeyring) Set(pw string) error {
	f.sets++
	if f.setErr != nil {
		return f.setErr
	}
	f.value = pw
	return nil
}
func (f *fakeKeyring) Delete() error { f.value = ""; return nil }

func TestSettingsStoreRoundtripNoSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nexus-desktop", "settings.json")
	store := newFileSettingsStore(path)

	st, existed, err := store.Load()
	if err != nil || existed {
		t.Fatalf("primer arranque: existed=%v err=%v", existed, err)
	}
	if !st.TrayEnabled || !st.NotificationsEnabled || st.URL != defaultNexusURL {
		t.Fatalf("defaults = %+v", st)
	}

	st.URL = "http://127.0.0.1:9090"
	st.Username = "raas"
	st.TrayEnabled = false // explicit false must survive the roundtrip
	st.AutoStartDaemon = true
	st.NexusdPath = "/home/raas/.local/bin/nexusd"
	st.WatchedProjects = map[string]bool{"p1": true}
	if err := store.Save(st); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "password") {
		t.Fatalf("el archivo de ajustes no debe mencionar passwords:\n%s", raw)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("permisos del archivo = %v, quiero 0600", info.Mode().Perm())
	}
	loaded, existed, err := store.Load()
	if err != nil || !existed || !reflect.DeepEqual(loaded, st) {
		t.Fatalf("roundtrip: %+v existed=%v err=%v", loaded, existed, err)
	}
}

func TestSettingsStoreCorruptFallsBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{roto"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, existed, err := newFileSettingsStore(path).Load()
	if err == nil || !existed || st.URL != defaultNexusURL {
		t.Fatalf("corrupto: %+v existed=%v err=%v", st, existed, err)
	}
}

func TestResolvePasswordPrecedence(t *testing.T) {
	kr := &fakeKeyring{value: "del-keyring"}
	pw, source, err := resolvePassword("del-entorno", kr)
	if pw != "del-entorno" || source != passwordEnv || err != nil {
		t.Fatalf("env manda: %q %q %v", pw, source, err)
	}
	pw, source, err = resolvePassword("", kr)
	if pw != "del-keyring" || source != passwordKeyring || err != nil {
		t.Fatalf("keyring: %q %q %v", pw, source, err)
	}
	pw, source, err = resolvePassword("", &fakeKeyring{})
	if pw != "" || source != passwordNone || err != nil {
		t.Fatalf("sin password: %q %q %v", pw, source, err)
	}
	unsupported := &fakeKeyring{getErr: fmt.Errorf("sin libsecret: %w", errors.ErrUnsupported)}
	pw, source, err = resolvePassword("", unsupported)
	if pw != "" || source != passwordNone || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("sin keyring: %q %q %v", pw, source, err)
	}
	if note := keyringUnavailableNote(err); !strings.Contains(note, "NEXUS_AUTH_PASSWORD") {
		t.Fatalf("la nota debe ofrecer el fallback honesto: %q", note)
	}
}

func TestLoadBootstrapEnvOverrides(t *testing.T) {
	store := &memorySettingsStore{st: Settings{
		URL: "http://127.0.0.1:8080", Username: "nexus", TrayEnabled: true, NotificationsEnabled: true,
	}}
	env := map[string]string{
		"NEXUS_URL":                 "http://127.0.0.1:7070",
		"NEXUS_AUTH_USER":           "raas",
		"NEXUS_DATA_DIR":            "/tmp/datos",
		"NEXUS_DESKTOP_NEXUSD_PATH": "/opt/nexusd",
		"NEXUS_AUTH_PASSWORD":       "",
	}
	boot := LoadBootstrap(store, &fakeKeyring{value: "guardada"}, func(k string) string { return env[k] })
	if boot.Settings.URL != "http://127.0.0.1:7070" || boot.Settings.Username != "raas" ||
		boot.Settings.DataDir != "/tmp/datos" || boot.Settings.NexusdPath != "/opt/nexusd" {
		t.Fatalf("overrides = %+v", boot.Settings)
	}
	if boot.Password != "guardada" || boot.PasswordSource != passwordKeyring || !boot.FirstRun {
		t.Fatalf("password = %q %q first=%v", boot.Password, boot.PasswordSource, boot.FirstRun)
	}
}

func TestValidateNexusURL(t *testing.T) {
	for _, bad := range []string{"", "127.0.0.1:8080", "ftp://x", "http://user:pass@127.0.0.1:8080"} {
		if _, err := validateNexusURL(bad); err == nil {
			t.Fatalf("URL %q debería ser inválida", bad)
		}
	}
	got, err := validateNexusURL(" http://127.0.0.1:8080/ ")
	if err != nil || got != "http://127.0.0.1:8080" {
		t.Fatalf("válida: %q %v", got, err)
	}
	if addr, err := daemonAddr("http://localhost:9090"); err != nil || addr != "127.0.0.1:9090" {
		t.Fatalf("addr localhost: %q %v", addr, err)
	}
	if _, err := daemonAddr("http://192.168.1.10:8080"); err == nil {
		t.Fatal("iniciar daemon local con URL remota debe rechazarse")
	}
}

func TestBuildDiagnostic401IsClear(t *testing.T) {
	diag := buildDiagnostic(diagnosticInput{
		URL: "http://127.0.0.1:8080", Username: "nexus", Probe: probeUnauthorized,
		Binary: "/home/raas/.local/bin/nexusd", DataDir: "/home/raas/.nexus-planner/data",
		ConfigPath: "/home/raas/.config/nexus-desktop/settings.json", PasswordSource: passwordKeyring,
	})
	for _, want := range []string{"rechazó la autenticación", "no inicies otro", "keyring del sistema", "opencode: sin datos"} {
		if !strings.Contains(diag, want) {
			t.Fatalf("diagnóstico sin %q:\n%s", want, diag)
		}
	}
}
