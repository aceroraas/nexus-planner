//go:build !windows

package opencode

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// Command builds the process invocation used to start opencode.
func Command(binary string, args ...string) *exec.Cmd {
	return exec.Command(binary, args...)
}

// CommandContext is the cancellable variant used for short maintenance jobs.
func CommandContext(ctx context.Context, binary string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, binary, args...)
}

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func stopProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return nil
}
