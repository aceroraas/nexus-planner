//go:build !windows

package app

import (
	"os/exec"
	"syscall"
)

// detachChild puts the daemon in its own session so closing the desktop
// (or its terminal) does not take nexusd down with it: runs keep going.
func detachChild(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
