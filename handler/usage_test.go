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

func TestSplit_JoinsAnExistingEvent(t *testing.T) {
	june := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	const event = "2024 - 0615 - 1000/"

	// sortedEvent creates an event folder whose photos carry their capture date
	sortedEvent := func(t *testing.T) string {
		dir := t.TempDir()
		for name, date := range map[string]time.Time{"IMG_1.JPG": june, "IMG_2.JPG": june.Add(20 * time.Minute)} {
			createTestFileInDir(t, dir, event+name, string(createMinimalEXIFData(date)))
		}
		return dir
	}

	t.Run("the rest of an interrupted event joins its folder", func(t *testing.T) {
		dir := sortedEvent(t)
		createFilesAt(t, dir, june.Add(40*time.Minute), "IMG_3.JPG")
		createFilesAt(t, dir, june.Add(20*time.Minute), "IMG_2.DNG")
		createFilesAt(t, dir, june.Add(-10*time.Minute), "IMG_0.JPG")

		if err := Split(splitConfig(dir)); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{event + "IMG_0.JPG", event + "IMG_3.JPG", event + "raw/IMG_2.DNG"} {
			if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
				t.Errorf("%s: %v", path, err)
			}
		}
	})

	t.Run("a later event gets its own folder", func(t *testing.T) {
		dir := sortedEvent(t)
		createFilesAt(t, dir, june.Add(3*time.Hour), "IMG_3.JPG")
		cfg := splitConfig(dir)
		cfg.MinGroupSize = 1

		if err := Split(cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "2024 - 0615 - 1300", "IMG_3.JPG")); err != nil {
			t.Error(err)
		}
	})

	t.Run("files without a metadata date do not stretch an event", func(t *testing.T) {
		dir := t.TempDir()
		createFilesAt(t, dir, june.Add(30*time.Minute), event+"IMG_1.PNG", "IMG_3.JPG")
		cfg := splitConfig(dir)
		cfg.MinGroupSize = 1

		if err := Split(cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "2024 - 0615 - 1030", "IMG_3.JPG")); err != nil {
			t.Error(err)
		}
	})
}

func TestSplit_SortsSubfolders(t *testing.T) {
	day := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	const event = "2024 - 0615 - 1000/"
	dir := t.TempDir()

	// Two exports of different phones, with the same photo numbers
	for _, name := range []string{"2025/IMG_1.JPG", "2025/IMG_1.AAE", "2025/IMG_1.DNG", "phone B/IMG_1.JPG", "phone B/IMG_1.AAE"} {
		createFilesAt(t, dir, day, name)
	}
	createFilesAt(t, dir, day.Add(5*24*time.Hour), "2025/lonely/IMG_9.JPG")

	// Folders that must not be taken apart
	untouched := []string{".hidden/IMG_2.JPG", "Photos.photoslibrary/IMG_3.JPG", "duplicates/IMG_4.JPG",
		"sorted before/2024 - 0101 - 1000/IMG_5.JPG", "sorted before/IMG_6.JPG"}
	createFilesAt(t, dir, day, untouched...)

	cfg := splitConfig(dir)
	cfg.MinGroupSize = 2

	report, err := Validate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if report.PhotoCount != 3 || report.RawCount != 1 {
		t.Errorf("validate counted %d photos and %d RAW files, want 3 and 1", report.PhotoCount, report.RawCount)
	}

	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		event + "IMG_1.JPG":     "2025/IMG_1.JPG",
		event + "IMG_1.AAE":     "2025/IMG_1.AAE",
		event + "raw/IMG_1.DNG": "2025/IMG_1.DNG",
		event + "IMG_1_1.JPG":   "phone B/IMG_1.JPG",
		event + "IMG_1_1.AAE":   "phone B/IMG_1.AAE",
		"IMG_9.JPG":             "2025/lonely/IMG_9.JPG", // small group: at the root
	}
	for _, name := range untouched {
		want[name] = name
	}
	assertFiles(t, dir, want)
}
