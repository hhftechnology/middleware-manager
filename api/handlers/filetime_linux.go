//go:build linux

package handlers

import (
	"os"
	"syscall"
	"time"
)

// statusChangeTime is when the kernel last changed the file or its
// metadata. Unlike the modification time, no copy or archive tool can set
// it, so a file copied in with an old date still reads as changed now.
func statusChangeTime(info os.FileInfo) (time.Time, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(st.Ctim.Unix()), true
}
