package handler

import (
	"fmt"
	"path/filepath"
	"strings"
)

// sameVolume reports whether two existing paths are on the same volume
func sameVolume(a, b string) (bool, error) {
	aAbs, err := filepath.Abs(a)
	if err != nil {
		return false, fmt.Errorf("cannot resolve %s: %w", a, err)
	}
	bAbs, err := filepath.Abs(b)
	if err != nil {
		return false, fmt.Errorf("cannot resolve %s: %w", b, err)
	}
	return strings.EqualFold(filepath.VolumeName(aAbs), filepath.VolumeName(bAbs)), nil
}
