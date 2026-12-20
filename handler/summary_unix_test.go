//go:build !windows

package handler

import (
	"os"
	"path/filepath"
	"testing"
)

// readOnly makes dir read-only for the test
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
}

func TestSplit_ReportsFailedMoves(t *testing.T) {
	t.Run("into a dated folder", func(t *testing.T) {
		dir := t.TempDir()
		createTestFileInDir(t, dir, "IMG_1.JPG", "photo")
		readOnly(t, dir)
		cfg := splitConfig(dir)
		cfg.MinGroupSize, cfg.ContinueOnError = 1, true
		logs := captureLogs(t)

		if err := Split(cfg); err == nil {
			t.Error("Split should fail")
		}
		assertLogs(t, logs, "type=Permission operation=move_file path="+filepath.Join(dir, "IMG_1.JPG"), "files_not_moved=1")
	})

	t.Run("to the top level, small group", func(t *testing.T) {
		dir := t.TempDir()
		createTestFileInDir(t, dir, "sub/IMG_1.JPG", "photo")
		readOnly(t, dir)
		logs := captureLogs(t)

		if err := Split(splitConfig(dir)); err == nil {
			t.Error("Split should fail")
		}
		assertLogs(t, logs, "critical errors encountered", "operation=move_file", "files_not_moved=1")
	})

	t.Run("orphan RAW refresh", func(t *testing.T) {
		dir := t.TempDir()
		folder := filepath.Join(dir, "2024 - 0115 - 1430")
		createTestFileInDir(t, folder, "raw/IMG_1.NEF", "raw")
		readOnly(t, folder)

		if err := Split(splitConfig(dir)); err == nil {
			t.Error("Split should fail when an orphan RAW cannot be moved")
		}
	})
}
