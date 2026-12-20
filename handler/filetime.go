package handler

import (
	"os"
	"time"
)

// fileTime is the date of a file without metadata: the earliest of its creation and
// modification times. Import tools and copies often keep one of them and reset the other.
func fileTime(info os.FileInfo) time.Time {
	modTime := info.ModTime()
	if created, ok := birthTime(info); ok && !created.IsZero() && created.Before(modTime) {
		return created
	}
	return modTime
}
