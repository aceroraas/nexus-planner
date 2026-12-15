//go:build windows

package permissions

import "os"

// Windows no expone nlink en FileInfo de forma portable; el residual de
// hardlinks es una precondición fuerte y no se preserva por git.
func hardlinked(os.FileInfo) bool { return false }
