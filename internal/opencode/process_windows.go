//go:build windows

package opencode

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Command builds the process invocation used to start opencode. On Windows the
// npm shims are .cmd/.bat files, which CreateProcess cannot execute directly.
func Command(binary string, args ...string) *exec.Cmd {
	return commandWith(context.Background(), false, binary, args...)
}

// CommandContext is the cancellable variant used for short maintenance jobs.
func CommandContext(ctx context.Context, binary string, args ...string) *exec.Cmd {
	return commandWith(ctx, true, binary, args...)
}

func commandWith(ctx context.Context, withContext bool, binary string, args ...string) *exec.Cmd {
	ext := strings.ToLower(filepath.Ext(binary))
	switch ext {
	case ".cmd", ".bat":
		all := append([]string{"/c", binary}, args...)
		if withContext {
			return exec.CommandContext(ctx, "cmd.exe", all...)
		}
		return exec.Command("cmd.exe", all...)
	case ".ps1":
		all := append([]string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", binary}, args...)
		if withContext {
			return exec.CommandContext(ctx, "powershell.exe", all...)
		}
		return exec.Command("powershell.exe", all...)
	default:
		if withContext {
			return exec.CommandContext(ctx, binary, args...)
		}
		return exec.Command(binary, args...)
	}
}

func configureProcess(*exec.Cmd) {}

func stopProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	// The npm shim runs opencode through cmd.exe; kill the whole tree so the
	// real agent process does not survive Nexus.
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		_ = cmd.Process.Kill()
	}
	return nil
}
