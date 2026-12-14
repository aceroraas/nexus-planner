package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"nexus/desktop/internal/nexusapi"
)

// Arranque de nexusd desde el cliente (architecture.md, casos 1 y 2):
//
//   - Primero health. Si nexusd ya responde, no se inicia otro: dos
//     daemon sobre la misma SQLite es el error a evitar.
//   - Si responde 401, el daemon ESTÁ corriendo y el problema es de
//     credenciales: tampoco se inicia otro.
//   - Si responde otra cosa (otro servicio en el puerto), tampoco: el
//     puerto está ocupado por un proceso ajeno y no se lo mata.
//   - Solo si no responde nada se busca el binario (ruta configurada,
//     junto a la app/recursos, PATH, instalación estándar) y se lo
//     inicia como proceso hijo con NEXUS_ADDR/NEXUS_DATA_DIR/auth, más
//     los NEXUS_OPENCODE_* del nexusd.env existente si lo hay.
//   - Se espera health con timeout. Si el hijo muere antes o no responde
//     a tiempo, se detiene SOLO ese hijo nuestro y el error incluye el
//     final de su salida (con secretos redactados).
//   - Si arranca, queda corriendo aunque se cierre el desktop: los runs
//     siguen. Nunca se mata un proceso que no hayamos iniciado nosotros.

type probeResult int

const (
	probeOffline      probeResult = iota // nothing answers: safe to start
	probeHealthy                         // nexusd answers and auth works
	probeUnauthorized                    // nexusd answers, credentials wrong
	probeForeign                         // something else answers on that URL
)

// probeFunc classifies what answers at the configured URL.
type probeFunc func(ctx context.Context) (probeResult, string)

// daemonProcess is a nexusd we started. Tests use a fake.
type daemonProcess interface {
	Done() <-chan error // receives the exit error once
	Terminate() error   // ask for a graceful exit
	Kill() error
	OutputTail() string // last output lines, for diagnostics
}

// processStarter launches the daemon binary with a prepared environment.
type processStarter func(binary string, env []string, dir string) (daemonProcess, error)

type daemonManager struct {
	mu      sync.Mutex // serializes start attempts: never two children
	probe   probeFunc
	start   processStarter
	timeout time.Duration // health wait; tests shorten it
	poll    time.Duration
	child   daemonProcess // the daemon we started, if any
}

func newDaemonManager(probe probeFunc) *daemonManager {
	return &daemonManager{
		probe:   probe,
		start:   startRealDaemon,
		timeout: 20 * time.Second,
		poll:    300 * time.Millisecond,
	}
}

// terminateChild stops the daemon this desktop started, first gracefully
// and then by force, without touching a daemon owned by a service.
func (m *daemonManager) terminateChild() {
	m.mu.Lock()
	child := m.child
	m.child = nil
	m.mu.Unlock()
	if child == nil {
		return
	}
	_ = child.Terminate()
	select {
	case <-child.Done():
	case <-time.After(5 * time.Second):
		_ = child.Kill()
		select {
		case <-child.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// startRequest is everything one start attempt needs, already resolved.
type startRequest struct {
	Settings Settings
	Username string
	Password string // may be empty: daemon without auth, loopback only
	// EnvFile values from <dataDir>/nexusd.env (allowlisted), may be nil.
	EnvFile map[string]string
	// Discover resolves the binary; injected for tests.
	Discover func(configured string) (string, error)
}

// startOutcome reports what happened, in words for the UI.
type startOutcome struct {
	AlreadyRunning bool
	Binary         string
	Notice         string
}

// ensureRunning probes first and only spawns when nothing answers.
func (m *daemonManager) ensureRunning(ctx context.Context, req startRequest) (startOutcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	addr, err := daemonAddr(req.Settings.URL)
	if err != nil {
		return startOutcome{}, err
	}
	result, detail := m.probe(ctx)
	switch result {
	case probeHealthy:
		return startOutcome{AlreadyRunning: true, Notice: "nexusd ya estaba corriendo; no inicié otro."}, nil
	case probeUnauthorized:
		return startOutcome{}, errors.New("nexusd ya está corriendo en " + req.Settings.URL + " pero rechazó la autenticación: no inicio otro daemon sobre la misma base; revisá usuario y password en Ajustes")
	case probeForeign:
		return startOutcome{}, fmt.Errorf("algo responde en %s pero no es nexusd (%s): el puerto está ocupado por otro proceso y no lo voy a matar; liberá el puerto o cambiá la URL en Ajustes", req.Settings.URL, detail)
	}

	discover := req.Discover
	if discover == nil {
		discover = func(configured string) (string, error) {
			return discoverNexusd(configured, defaultDiscovery())
		}
	}
	binary, err := discover(req.Settings.NexusdPath)
	if err != nil {
		return startOutcome{}, err
	}
	dataDir := req.Settings.effectiveDataDir()
	if dataDir == "" {
		return startOutcome{}, errors.New("no pude resolver la carpeta de datos de nexusd; elegila en Ajustes")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return startOutcome{}, fmt.Errorf("no pude crear la carpeta de datos %s: %w", dataDir, err)
	}

	env := daemonEnv(req, addr, dataDir)
	child, err := m.start(binary, env, dataDir)
	if err != nil {
		return startOutcome{}, fmt.Errorf("no pude iniciar nexusd (%s): %w", binary, err)
	}
	m.child = child

	deadline := time.Now().Add(m.timeout)
	for {
		select {
		case exitErr := <-child.Done():
			m.child = nil
			return startOutcome{}, fmt.Errorf("nexusd (%s) se cerró antes de responder health%s%s",
				binary, exitSuffix(exitErr), outputSuffix(child.OutputTail(), req))
		default:
		}
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		result, _ := m.probe(probeCtx)
		cancel()
		if result == probeHealthy {
			notice := "nexusd iniciado desde " + binary + " y respondiendo en " + req.Settings.URL + ". Queda corriendo aunque cierres Nexus Desktop."
			if req.Password == "" {
				notice += " Ojo: quedó sin password (solo escucha en esta máquina); guardá una en Ajustes para protegerlo."
			}
			return startOutcome{Binary: binary, Notice: notice}, nil
		}
		if result == probeUnauthorized {
			// Our child is up but rejects our credentials: it was started
			// with a different password than we probe with. Stop only our
			// child rather than leaving an unreachable daemon behind.
			_ = child.Kill()
			m.child = nil
			return startOutcome{}, errors.New("el nexusd que inicié responde pero rechaza la autenticación configurada; lo detuve para no dejar un daemon inaccesible. Revisá la password en Ajustes")
		}
		if time.Now().After(deadline) {
			_ = child.Kill()
			m.child = nil
			return startOutcome{}, fmt.Errorf("nexusd (%s) no respondió health en %s; detuve el proceso que había iniciado%s",
				binary, m.timeout.Round(time.Second), outputSuffix(child.OutputTail(), req))
		}
		select {
		case <-ctx.Done():
			_ = child.Kill()
			m.child = nil
			return startOutcome{}, ctx.Err()
		case <-time.After(m.poll):
		}
	}
}

func exitSuffix(err error) string {
	if err == nil {
		return " (salió sin error)"
	}
	return " (" + err.Error() + ")"
}

// outputSuffix appends the child's last lines with secrets redacted: the
// daemon should never log its password, but diagnostics must not become
// the place it leaks if it ever does.
func outputSuffix(tail string, req startRequest) string {
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return ""
	}
	for _, secret := range []string{req.Password, req.EnvFile["NEXUS_OPENCODE_PASSWORD"], req.EnvFile["NEXUS_AUTH_PASSWORD"]} {
		if secret != "" {
			tail = strings.ReplaceAll(tail, secret, "•••")
		}
	}
	return ". Última salida de nexusd:\n" + tail
}

// daemonEnv builds the child environment: our process env, the allowlisted
// values of an existing nexusd.env (opencode location above all, so a GUI
// launch without the shell PATH still finds opencode), and finally the
// desktop's own addr/data/auth, which always win.
func daemonEnv(req startRequest, addr, dataDir string) []string {
	merged := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			merged[k] = v
		}
	}
	for k, v := range req.EnvFile {
		merged[k] = v
	}
	merged["NEXUS_ADDR"] = addr
	merged["NEXUS_DATA_DIR"] = dataDir
	merged["NEXUS_AUTH_USER"] = req.Username
	merged["NEXUS_AUTH_PASSWORD"] = req.Password
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+merged[k])
	}
	return env
}

// envFileAllowlist is what we adopt from an existing nexusd.env. Addr, data
// dir and auth are deliberately excluded: the desktop settings decide
// those, and the auth password is handled separately (adopted into the
// session only when the desktop has none, see settings_view.go).
var envFileAllowlist = map[string]bool{
	"NEXUS_OPENCODE_URL":      true,
	"NEXUS_OPENCODE_PASSWORD": true,
	"NEXUS_OPENCODE_PORT":     true,
	"NEXUS_OPENCODE_BIN":      true,
	"NEXUS_DEFAULT_MODEL":     true,
	"NEXUS_STEP_TIMEOUT":      true,
	"NEXUS_LOG_LEVEL":         true,
	"PATH":                    true,
}

// readDaemonEnvFile parses <dataDir>/nexusd.env if it exists. A missing
// file is not an error: it just means no previous install config.
func readDaemonEnvFile(dataDir string) map[string]string {
	if dataDir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "nexusd.env"))
	if err != nil {
		return nil
	}
	return parseEnvFile(string(raw))
}

func parseEnvFile(raw string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		// Auth is read too (to adopt/compare), but daemonEnv only receives
		// the allowlisted subset; see envFileForChild.
		if envFileAllowlist[key] || key == "NEXUS_AUTH_PASSWORD" || key == "NEXUS_AUTH_USER" {
			out[key] = value
		}
	}
	return out
}

// envFileForChild is the allowlisted subset that reaches the child env.
func envFileForChild(parsed map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range parsed {
		if envFileAllowlist[k] {
			out[k] = v
		}
	}
	return out
}

// ---- binary discovery ----

type discoveryEnv struct {
	goos         string
	goarch       string
	exeDir       string
	resourcesDir string
	homeDir      string
	localAppData string
	lookPath     func(string) (string, error)
	isExecutable func(string) bool
}

func defaultDiscovery() discoveryEnv {
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	home, _ := os.UserHomeDir()
	return discoveryEnv{
		goos:         runtime.GOOS,
		goarch:       runtime.GOARCH,
		exeDir:       exeDir,
		resourcesDir: resourcesDirGuess(exeDir),
		homeDir:      home,
		localAppData: os.Getenv("LOCALAPPDATA"),
		lookPath:     exec.LookPath,
		isExecutable: isExecutableFile,
	}
}

// resourcesDirGuess mirrors where MyGo puts resources: beside the
// executable (Windows/Linux), Contents/Resources on macOS, and
// ./resources under `go run`/`go test` from the desktop folder. main also
// passes the real mygo PathResources through App.resourcesDir when known.
func resourcesDirGuess(exeDir string) string {
	if exeDir == "" {
		return "resources"
	}
	if filepath.Base(exeDir) == "MacOS" && filepath.Base(filepath.Dir(exeDir)) == "Contents" {
		return filepath.Join(filepath.Dir(exeDir), "Resources")
	}
	return exeDir
}

func nexusdBinaryName(goos string) string {
	if goos == "windows" {
		return "nexusd.exe"
	}
	return "nexusd"
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

// discoverNexusd implements the architecture.md search order: configured
// path, beside the app / in resources, PATH, previous standard install.
func discoverNexusd(configured string, env discoveryEnv) (string, error) {
	name := nexusdBinaryName(env.goos)
	if strings.TrimSpace(configured) != "" {
		if env.isExecutable(configured) {
			return configured, nil
		}
		return "", fmt.Errorf("el binario de nexusd configurado no existe o no es ejecutable: %s. Elegí otra ruta en Ajustes o dejala vacía para autodetectar", configured)
	}
	var candidates []string
	if env.resourcesDir != "" {
		candidates = append(candidates,
			filepath.Join(env.resourcesDir, name),
			filepath.Join(env.resourcesDir, env.goos+"-"+env.goarch, name),
		)
	}
	if env.exeDir != "" && env.exeDir != env.resourcesDir {
		candidates = append(candidates, filepath.Join(env.exeDir, name))
	}
	for _, candidate := range candidates {
		if env.isExecutable(candidate) {
			return candidate, nil
		}
	}
	if env.lookPath != nil {
		if found, err := env.lookPath(name); err == nil && found != "" {
			return found, nil
		}
	}
	var standard []string
	if env.goos == "windows" && env.localAppData != "" {
		standard = append(standard, filepath.Join(env.localAppData, "NexusPlanner", "bin", name))
	}
	if env.homeDir != "" {
		standard = append(standard, filepath.Join(env.homeDir, ".local", "bin", name))
	}
	for _, candidate := range standard {
		if env.isExecutable(candidate) {
			return candidate, nil
		}
	}
	return "", errors.New("no encontré el binario nexusd: ni junto a Nexus Desktop, ni en PATH, ni en la instalación estándar. Elegí su ruta en Ajustes (por ejemplo el nexusd de tu instalación o el compilado del repo)")
}

// ---- real child process ----

// The daemon's output goes to <dataDir>/nexusd.log, not a pipe: a pipe
// would tie nexusd (and the opencode it spawns) to the desktop process
// and break its logging when the desktop closes. The file also gives the
// diagnostic its tail. It is truncated at start when it grows past 1 MiB;
// there is no rotation beyond that.
type realDaemonProcess struct {
	cmd     *exec.Cmd
	done    chan error
	logPath string
}

func (p *realDaemonProcess) Done() <-chan error { return p.done }
func (p *realDaemonProcess) Terminate() error {
	if p.cmd.Process == nil {
		return nil
	}
	return terminateProcess(p.cmd.Process)
}
func (p *realDaemonProcess) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}
func (p *realDaemonProcess) OutputTail() string {
	f, err := os.Open(p.logPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	const maxTail = 32 << 10
	start := info.Size() - maxTail
	if start < 0 {
		start = 0
	}
	buf := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && len(buf) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(buf), "\n"), "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	return strings.Join(lines, "\n")
}

func startRealDaemon(binary string, env []string, dir string) (daemonProcess, error) {
	logPath := filepath.Join(dir, "nexusd.log")
	if info, err := os.Stat(logPath); err == nil && info.Size() > 1<<20 {
		_ = os.Truncate(logPath, 0)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("no pude abrir el log %s: %w", logPath, err)
	}
	defer logFile.Close()
	cmd := exec.Command(binary)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	detachChild(cmd)
	proc := &realDaemonProcess{cmd: cmd, done: make(chan error, 1), logPath: logPath}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { proc.done <- cmd.Wait() }()
	return proc, nil
}

// probeClient classifies the daemon at the client's URL via /api/health.
func probeClient(client *nexusapi.Client) probeFunc {
	return func(ctx context.Context) (probeResult, string) {
		health, err := client.Health(ctx)
		if err == nil {
			if health.Service != "" && health.Service != "nexusd" {
				return probeForeign, "health responde service=" + health.Service
			}
			return probeHealthy, ""
		}
		var apiErr *nexusapi.APIError
		if errors.As(err, &apiErr) {
			if apiErr.Status == 401 {
				return probeUnauthorized, ""
			}
			return probeForeign, fmt.Sprintf("HTTP %d", apiErr.Status)
		}
		return probeOffline, err.Error()
	}
}
