package app

import (
	"encoding/json"

	"errors"
	"fmt"
	"net"
	"net/url"
	"nexus/desktop/internal/nexusapi"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

// Ajustes y primer arranque (P0):
//
//   - Los ajustes NO secretos viven en un JSON en la carpeta de config del
//     usuario (os.UserConfigDir()/nexus-desktop/settings.json: ~/.config en
//     Linux, %AppData% en Windows). Nunca se escribe la password ahí.
//   - La password de Basic Auth vive en el keyring del sistema vía
//     mygo.Secrets (beta.13): Secret Service en Linux (GNOME Keyring,
//     KWallet, KeePassXC… vía libsecret), Credential Manager en Windows,
//     Keychain en macOS. Sin keyring (p. ej. Linux sin libsecret, sin bus
//     de sesión o sin Secret Service) el fallback honesto es la variable
//     NEXUS_AUTH_PASSWORD; no hay archivo en texto plano de reemplazo.
//   - El servicio del keyring se fija a mano ("com.aceroraas.nexus", el
//     identifier de mygo.json) para que la password guardada desde una
//     build de desarrollo (mygo dev usa "<identifier>.dev") sea la misma
//     que lee la app instalada. Es el mismo usuario y la misma máquina.
//
// Precedencia de la password: NEXUS_AUTH_PASSWORD del entorno (explícita al
// lanzar) > keyring > nexusd.env de la carpeta de datos (solo al iniciar el
// daemon desde acá, ver daemon.go) > sin password.

const (
	keyringService = "com.aceroraas.nexus"
	keyringKey     = "nexusd-basic-auth"

	defaultNexusURL  = "http://127.0.0.1:8080"
	defaultAuthUser  = "nexus"
	settingsFileName = "settings.json"
	settingsDirName  = "nexus-desktop"
)

// Settings are the persisted, non-secret desktop settings.
type Settings struct {
	URL                  string          `json:"url"`
	Username             string          `json:"username"`
	NexusdPath           string          `json:"nexusd_path,omitempty"` // empty = autodetect
	DataDir              string          `json:"data_dir,omitempty"`    // empty = standard install dir
	TrayEnabled          bool            `json:"tray_enabled"`
	NotificationsEnabled bool            `json:"notifications_enabled"`
	AutoStartDaemon      bool            `json:"auto_start_daemon"`
	WatchedProjects      map[string]bool `json:"watched_projects,omitempty"`
	// OpenAtLogin is not persisted here: the system (XDG autostart, Windows
	// Run entry, login item) is the source of truth via mygo.App.
}

// cloneWatchedProjects copies the per-project watcher opt-ins so callers can
// edit the map without mutating the live settings.
func cloneWatchedProjects(in map[string]bool) map[string]bool {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]bool, len(in))
	for id, on := range in {
		if on {
			out[id] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func defaultSettings() Settings {
	return Settings{
		URL:                  defaultNexusURL,
		Username:             defaultAuthUser,
		TrayEnabled:          true,
		NotificationsEnabled: true,
	}
}

// settingsStore persists Settings. Tests use a fake; the real one is a file.
type settingsStore interface {
	// Load returns the settings and whether a config file existed.
	Load() (Settings, bool, error)
	Save(Settings) error
	Path() string
}

type fileSettingsStore struct{ path string }

func newFileSettingsStore(path string) *fileSettingsStore { return &fileSettingsStore{path: path} }

func (s *fileSettingsStore) Path() string { return s.path }

// DefaultSettingsPath is where the real app keeps its non-secret settings.
func DefaultSettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, settingsDirName, settingsFileName), nil
}

func (s *fileSettingsStore) Load() (Settings, bool, error) {
	out := defaultSettings()
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	// Unmarshal over the defaults so an explicit false in the file wins
	// and fields added later keep their default.
	if err := json.Unmarshal(raw, &out); err != nil {
		return defaultSettings(), true, fmt.Errorf("ajustes ilegibles en %s: %w", s.path, err)
	}
	if strings.TrimSpace(out.URL) == "" {
		out.URL = defaultNexusURL
	}
	if strings.TrimSpace(out.Username) == "" {
		out.Username = defaultAuthUser
	}
	return out, true, nil
}

func (s *fileSettingsStore) Save(st Settings) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Atomic replace: a crash mid-write must not leave a half config.
	tmp, err := os.CreateTemp(dir, ".settings-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

// memorySettingsStore backs App.New (tests, no disk, no keyring) and is the
// fallback if the config path cannot be resolved.
type memorySettingsStore struct{ st Settings }

func (m *memorySettingsStore) Load() (Settings, bool, error) { return m.st, false, nil }
func (m *memorySettingsStore) Save(st Settings) error        { m.st = st; return nil }
func (m *memorySettingsStore) Path() string                  { return "(en memoria, sin archivo)" }

// keyring is the system credential store, replaced by a fake in tests.
type keyring interface {
	Get() (string, error) // ErrNoPassword when nothing is stored
	Set(password string) error
	Delete() error
}

var errNoPassword = errors.New("sin password guardada")

type mygoKeyring struct{}

func (mygoKeyring) Get() (string, error) {
	raw, err := mygo.Secrets.Service(keyringService).Get(keyringKey)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return "", errNoPassword
	}
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (mygoKeyring) Set(password string) error {
	return mygo.Secrets.Service(keyringService).Set(keyringKey, []byte(password))
}

func (mygoKeyring) Delete() error {
	return mygo.Secrets.Service(keyringService).Delete(keyringKey)
}

// passwordSource says where the effective password came from, for the
// diagnostic. It never carries the value.
type passwordSource string

const (
	passwordNone     passwordSource = "sin password"
	passwordEnv      passwordSource = "variable NEXUS_AUTH_PASSWORD"
	passwordKeyring  passwordSource = "keyring del sistema"
	passwordEnvFile  passwordSource = "nexusd.env de la carpeta de datos"
	passwordSession  passwordSource = "solo esta sesión (no se pudo guardar en el keyring)"
	passwordGenerate passwordSource = "generada y guardada en el keyring"
)

// resolvePassword applies env > keyring. A keyring failure other than
// "not found" is reported (keyringErr) but never blocks the env fallback.
func resolvePassword(envPassword string, kr keyring) (password string, source passwordSource, keyringErr error) {
	if envPassword != "" {
		return envPassword, passwordEnv, nil
	}
	if kr == nil {
		return "", passwordNone, nil
	}
	pw, err := kr.Get()
	switch {
	case err == nil && pw != "":
		return pw, passwordKeyring, nil
	case err == nil || errors.Is(err, errNoPassword):
		return "", passwordNone, nil
	default:
		return "", passwordNone, err
	}
}

// Bootstrap is everything main needs before opening the window: persisted
// settings with environment overrides applied, and the resolved password.
type Bootstrap struct {
	Settings       Settings
	Password       string
	PasswordSource passwordSource
	FirstRun       bool // no config file existed yet
	// Diagnostic collects non-fatal problems (corrupt config, keyring
	// unavailable) to show in Ajustes instead of dying at startup.
	Diagnostic string
}

// LoadBootstrap reads settings + keyring. Environment variables override
// the persisted values for this launch: NEXUS_URL, NEXUS_AUTH_USER,
// NEXUS_AUTH_PASSWORD, NEXUS_DATA_DIR and NEXUS_DESKTOP_NEXUSD_PATH.
// It touches no UI and is safe before mygo.App.Run (mygo.Secrets works
// before Run; it may ask the system to unlock the keyring).
func LoadBootstrap(store settingsStore, kr keyring, getenv func(string) string) Bootstrap {
	if getenv == nil {
		getenv = os.Getenv
	}
	st, existed, err := store.Load()
	var notes []string
	if err != nil {
		notes = append(notes, err.Error()+"; uso los valores por defecto y al guardar se reescribe el archivo")
	}
	if v := strings.TrimSpace(getenv("NEXUS_URL")); v != "" {
		st.URL = v
	}
	if v := strings.TrimSpace(getenv("NEXUS_AUTH_USER")); v != "" {
		st.Username = v
	}
	if v := strings.TrimSpace(getenv("NEXUS_DATA_DIR")); v != "" {
		st.DataDir = v
	}
	if v := strings.TrimSpace(getenv("NEXUS_DESKTOP_NEXUSD_PATH")); v != "" {
		st.NexusdPath = v
	}
	password, source, krErr := resolvePassword(getenv("NEXUS_AUTH_PASSWORD"), kr)
	if krErr != nil {
		notes = append(notes, keyringUnavailableNote(krErr))
	}
	return Bootstrap{
		Settings:       st,
		Password:       password,
		PasswordSource: source,
		FirstRun:       !existed,
		Diagnostic:     strings.Join(notes, "\n"),
	}
}

// NewRealBootstrap wires the file store and the system keyring for main.
// If the config directory cannot be resolved the app still runs with
// in-memory settings and says so in the diagnostic.
func NewRealBootstrap() (*App, Bootstrap) {
	var store settingsStore
	path, err := DefaultSettingsPath()
	var boot Bootstrap
	if err != nil {
		store = &memorySettingsStore{st: defaultSettings()}
		boot = LoadBootstrap(store, mygoKeyring{}, os.Getenv)
		boot.Diagnostic = strings.TrimSpace("no pude resolver la carpeta de configuración: " + err.Error() + "\n" + boot.Diagnostic)
	} else {
		store = newFileSettingsStore(path)
		boot = LoadBootstrap(store, mygoKeyring{}, os.Getenv)
	}
	client := nexusapi.New(boot.Settings.URL, boot.Settings.Username, boot.Password)
	return newConfiguredApp(client, store, mygoKeyring{}, boot), boot
}

func keyringUnavailableNote(err error) string {
	if errors.Is(err, errors.ErrUnsupported) {
		return "el keyring del sistema no está disponible en este equipo (en Linux hace falta libsecret y un Secret Service: GNOME Keyring, KWallet o KeePassXC); la password solo puede venir de NEXUS_AUTH_PASSWORD"
	}
	return "no pude leer el keyring del sistema: " + err.Error() + "; si hace falta, usá NEXUS_AUTH_PASSWORD"
}

// validateNexusURL checks the connection URL the user typed. Connecting to
// a non-loopback nexusd is allowed (it may already run elsewhere), but
// starting a local daemon only makes sense for loopback (see daemon.go).
func validateNexusURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", errors.New("la URL de nexusd no puede estar vacía")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("URL inválida: %q (ejemplo: http://127.0.0.1:8080)", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("la URL debe empezar con http:// o https://: %q", raw)
	}
	if u.User != nil {
		return "", errors.New("no pongas usuario ni password en la URL: van en sus campos y la password en el keyring")
	}
	return raw, nil
}

func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// daemonAddr is the NEXUS_ADDR for a daemon we start ourselves: the host
// and port of the configured URL, loopback only.
func daemonAddr(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("URL inválida: %q", raw)
	}
	if !isLoopbackURL(raw) {
		return "", fmt.Errorf("solo puedo iniciar un nexusd local si la URL es local (127.0.0.1 o localhost); %q apunta a otro equipo, ahí el daemon tiene que estar corriendo", raw)
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port), nil
}

// defaultDataDir is where the existing installers keep the daemon data, so
// a daemon started from the desktop opens the same database the service
// uses instead of a fresh ./data.
func defaultDataDir(goos string, getenv func(string) string) string {
	if goos == "windows" {
		if local := getenv("LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "NexusPlanner", "data")
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".nexus-planner", "data")
	}
	return ""
}

// effectiveDataDir resolves the settings value (empty = standard install).
func (st Settings) effectiveDataDir() string {
	if strings.TrimSpace(st.DataDir) != "" {
		return st.DataDir
	}
	return defaultDataDir(runtime.GOOS, os.Getenv)
}
