package handler

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

// captureLogs sends the logs of the test to the returned buffer
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })
	return &logs
}

func assertLogs(t *testing.T, logs *bytes.Buffer, want ...string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains(logs.String(), line) {
			t.Errorf("logs miss %q", line)
		}
	}
}

func TestSplit_SummaryCounts(t *testing.T) {
	day := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	files := map[string]string{"IMG_1.JPG": "photo", "IMG_1.NEF": "raw", "IMG_2.CR2": "orphan", "IMG_1 1.JPG": "photo"}

	for _, move := range []bool{false, true} {
		t.Run(fmt.Sprintf("move duplicates %v", move), func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range files {
				path := createTestFileInDir(t, dir, name, content)
				if err := os.Chtimes(path, day, day); err != nil {
					t.Fatal(err)
				}
			}
			cfg := splitConfig(dir)
			cfg.MinGroupSize = 1
			cfg.DetectDuplicates, cfg.MoveDuplicates, cfg.SkipDuplicates = true, move, !move
			logs := captureLogs(t)

			if err := Split(cfg); err != nil {
				t.Fatal(err)
			}
			assertLogs(t, logs, `msg="RAW organization" paired=1 orphan=1`, `total="14 bytes"`, "success_rate=100.0%",
				"✓ Operation completed successfully")
			if move {
				assertLogs(t, logs, `msg="duplicates moved to duplicates/" count=1`)
			} else {
				assertLogs(t, logs, `msg="duplicates skipped" count=1`)
			}
		})
	}
}

func TestSplit_SummaryListsFilesDatedByTheirFileTime(t *testing.T) {
	dir := t.TempDir()
	createTestFileInDir(t, dir, "IMG_1.PNG", "no metadata")
	old := time.Date(2020, 1, 1, 10, 0, 0, 0, time.Local)
	if err := os.Chtimes(createTestFileInDir(t, dir, "IMG_2.MOV", "no metadata"), old, old); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig(dir)
	cfg.MinGroupSize = 1
	logs := captureLogs(t)

	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}
	assertLogs(t, logs, `msg="files used ModTime fallback" count=2`, `by_extension="MOV=1, PNG=1"`, "IMG_1.PNG", "IMG_2.MOV",
		`the copy probably lost their original date" count=1`)
}

func TestAddError_KeepsTheTypeOfAWrappedError(t *testing.T) {
	stats := NewProcessingStats()
	stats.AddError(fmt.Errorf("context: %w", &PicsplitError{Type: ErrTypeEXIF, Op: "extract_exif", Path: "IMG_1.JPG"}))
	if got := stats.Errors[0]; got.Type != ErrTypeEXIF || got.Path != "IMG_1.JPG" {
		t.Errorf("got %v", got)
	}
}

func TestSuggestion_MissingFile(t *testing.T) {
	err := &PicsplitError{Type: ErrTypeIO, Op: opMoveFile, Path: "IMG_1.JPG", Err: fmt.Errorf("move: %w", fs.ErrNotExist)}
	if got := err.Suggestion(); got != "Check that source path exists" {
		t.Errorf("got %q", got)
	}
}

func TestFileMove_ErrorsAreStructured(t *testing.T) {
	err := fileMove{src: "IMG_1.JPG", dir: t.TempDir(), name: "IMG_1.JPG"}.execute(false)
	var perr *PicsplitError
	if !errors.As(err, &perr) || perr.Op != opMoveFile || perr.Path != "IMG_1.JPG" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("got %v", err)
	}
}
