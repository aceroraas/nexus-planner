//go:build windows

package app

import (
	"os/exec"
	"syscall"
)

// detachChild starts the daemon in its own process group so closing the
// desktop does not take nexusd down with it: runs keep going.
func detachChild(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
