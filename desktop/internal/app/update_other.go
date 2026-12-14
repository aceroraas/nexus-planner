//go:build !linux && !windows

package app

import "os"

func stopSuiteDaemon()                     {}
func startSuiteDaemon() bool               { return false }
func terminateProcess(p *os.Process) error { return p.Kill() }
