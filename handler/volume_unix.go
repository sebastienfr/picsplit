//go:build !windows

package handler

import (
	"fmt"
	"os"
	"syscall"
)

// sameVolume reports whether two existing paths are on the same volume
func sameVolume(a, b string) (bool, error) {
	aInfo, err := os.Stat(a)
	if err != nil {
		return false, fmt.Errorf("cannot access %s: %w", a, err)
	}
	bInfo, err := os.Stat(b)
	if err != nil {
		return false, fmt.Errorf("cannot access %s: %w", b, err)
	}
	aStat, aOK := aInfo.Sys().(*syscall.Stat_t)
	bStat, bOK := bInfo.Sys().(*syscall.Stat_t)
	if !aOK || !bOK {
		return true, nil // unknown: the move reports a failure itself
	}
	return aStat.Dev == bStat.Dev, nil
}
