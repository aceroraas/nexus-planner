//go:build !windows

package permissions

import (
	"os"
	"syscall"
)

func hardlinked(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}
