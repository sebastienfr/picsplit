package handler

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// createFilesAt creates files with the given contents, all dated at date
func createFilesAt(t *testing.T, dir string, date time.Time, names ...string) {
	t.Helper()
	for _, name := range names {
		path := createTestFileInDir(t, dir, name, name)
		if err := os.Chtimes(path, date, date); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSplit_SmallGroupStaysTogether(t *testing.T) {
	dir := t.TempDir()
	createFilesAt(t, dir, time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local), "IMG_1.JPG", "IMG_2.JPG", "IMG_1.NEF", "IMG_2.MOV")

	if err := Split(splitConfig(dir)); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, dir, map[string]string{"IMG_1.JPG": "IMG_1.JPG", "IMG_2.JPG": "IMG_2.JPG", "IMG_1.NEF": "IMG_1.NEF", "IMG_2.MOV": "IMG_2.MOV"})
}

func TestSplit_RerunSortsNewFiles(t *testing.T) {
	dir := t.TempDir()
	june := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	july := time.Date(2024, 7, 14, 18, 0, 0, 0, time.Local)
	cfg := splitConfig(dir)
	cfg.MinGroupSize = 1

	createFilesAt(t, dir, june, "IMG_1.JPG", "IMG_2.JPG", "IMG_2.NEF")
	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}

	// New photos arrive, and the JPEG of IMG_2 was deleted while culling: IMG_2.NEF becomes an orphan
	if err := os.Remove(filepath.Join(dir, "2024 - 0615 - 1000", "IMG_2.JPG")); err != nil {
		t.Fatal(err)
	}
	createFilesAt(t, dir, july, "IMG_3.JPG", "IMG_3.MOV")
	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}

	assertFiles(t, dir, map[string]string{
		"2024 - 0615 - 1000/IMG_1.JPG":        "IMG_1.JPG",
		"2024 - 0615 - 1000/orphan/IMG_2.NEF": "IMG_2.NEF",
		"2024 - 0714 - 1800/IMG_3.JPG":        "IMG_3.JPG",
		"2024 - 0714 - 1800/mov/IMG_3.MOV":    "IMG_3.MOV",
	})
}

func TestSplit_InsideAnEventFolderOnlyRefreshesOrphans(t *testing.T) {
	event := filepath.Join(t.TempDir(), "2024 - 0615 - 1000")
	createFilesAt(t, event, time.Date(2024, 8, 1, 9, 0, 0, 0, time.Local), "IMG_1.JPG", "raw/IMG_2.NEF")
	cfg := splitConfig(event)
	cfg.MinGroupSize = 1

	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, event, map[string]string{"IMG_1.JPG": "IMG_1.JPG", "orphan/IMG_2.NEF": "raw/IMG_2.NEF"})
}

func TestSplit_KeepsTheOriginalOfACopy(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	for _, name := range []string{"IMG_1 (1).JPG", "IMG_1 2.JPG", "IMG_1.JPG"} {
		path := createTestFileInDir(t, dir, name, "same photo")
		if err := os.Chtimes(path, day, day); err != nil {
			t.Fatal(err)
		}
	}
	createFilesAt(t, dir, day, "IMG_1.NEF")

	cfg := splitConfig(dir)
	cfg.MinGroupSize = 1
	cfg.DetectDuplicates = true
	cfg.MoveDuplicates = true
	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, dir, map[string]string{
		"2024 - 0615 - 1000/IMG_1.JPG":     "same photo",
		"2024 - 0615 - 1000/raw/IMG_1.NEF": "IMG_1.NEF",
		"duplicates/IMG_1 (1).JPG":         "same photo",
		"duplicates/IMG_1 2.JPG":           "same photo",
	})
}

func TestSplit_IgnoresAppleDoubleFiles(t *testing.T) {
	dir := t.TempDir()
	createFilesAt(t, dir, time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local), "IMG_1.JPG", "._IMG_1.JPG", ".DS_Store")
	cfg := splitConfig(dir)
	cfg.MinGroupSize = 1

	report, err := Validate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if report.PhotoCount != 1 || len(report.Errors) != 0 || len(report.Warnings) != 0 {
		t.Errorf("validate: got %d photos, errors %v, warnings %v; want 1 photo and nothing else",
			report.PhotoCount, report.Errors, report.Warnings)
	}

	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, dir, map[string]string{"2024 - 0615 - 1000/IMG_1.JPG": "IMG_1.JPG", "._IMG_1.JPG": "._IMG_1.JPG", ".DS_Store": ".DS_Store"})
}

func TestValidate_SkipsSymlinksLikeTheRun(t *testing.T) {
	dir := t.TempDir()
	createTestFileInDir(t, dir, "IMG_1.JPG", "photo")
	if err := os.Symlink(filepath.Join(dir, "IMG_1.JPG"), filepath.Join(dir, "link.JPG")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing.JPG"), filepath.Join(dir, "broken.JPG")); err != nil {
		t.Fatal(err)
	}

	report, err := Validate(splitConfig(dir))
	if err != nil {
		t.Fatal(err)
	}
	if report.PhotoCount != 1 || len(report.Errors) != 0 {
		t.Errorf("got %d photos and errors %v, want 1 photo and no error", report.PhotoCount, report.Errors)
	}
}
