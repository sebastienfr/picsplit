package handler

import (
	"os"
	"syscall"
	"time"
)

// birthTime returns the creation time of a file
func birthTime(info os.FileInfo) (time.Time, bool) {
	attributes, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(0, attributes.CreationTime.Nanoseconds()), true
}
