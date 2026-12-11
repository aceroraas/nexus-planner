// Package webui embeds the built React bundle so a release is one binary.
// The Makefile copies web/dist here before `go build`; the .gitkeep keeps the
// embed directive valid for `go test` and development builds without a UI.
package webui

import "embed"

// FS is the embedded dist directory.
//
//go:embed all:dist
var FS embed.FS
