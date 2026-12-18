//go:build !linux

package handlers

import (
	"os"
	"time"
)

// statusChangeTime is not read on this platform, so a static configuration's
// change time is not known and revocation is not confirmed.
func statusChangeTime(os.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}
