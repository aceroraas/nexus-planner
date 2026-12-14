// Package version carries the suite version injected at build time.
package version

// Version is the Nexus suite version: daemon, embedded web UI and desktop
// release together under one tag. Builds set it with -ldflags:
//
//	-X nexus/internal/version.Version=$(cat VERSION)
var Version = "dev"
