//go:build !darwin && !windows

package handler

import (
	"os"
	"time"
)

// birthTime is not available through os.FileInfo on this system
func birthTime(os.FileInfo) (time.Time, bool) {
	return time.Time{}, false
}
