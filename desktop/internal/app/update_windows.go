//go:build windows

package app

import (
	"os"
	"os/exec"
)

// stopSuiteDaemon stops the logon task the suite installer registers.
func stopSuiteDaemon() {
	_ = exec.Command("schtasks", "/End", "/TN", "NexusPlanner").Run()
}

// startSuiteDaemon starts the logon task; false when it is not registered.
func startSuiteDaemon() bool {
	return exec.Command("schtasks", "/Run", "/TN", "NexusPlanner").Run() == nil
}

func terminateProcess(p *os.Process) error { return p.Kill() }
