//go:build linux

package app

import (
	"os"
	"os/exec"
	"syscall"
)

// stopSuiteDaemon stops the per-user service the suite installer
// registers. It is a no-op when the service does not exist.
func stopSuiteDaemon() {
	_ = exec.Command("systemctl", "--user", "stop", "nexusd").Run()
}

// startSuiteDaemon starts the user service; false when systemd or the unit
// is not available, so the caller falls back to its own daemon discovery.
func startSuiteDaemon() bool {
	return exec.Command("systemctl", "--user", "start", "nexusd").Run() == nil
}

func terminateProcess(p *os.Process) error { return p.Signal(syscall.SIGTERM) }
