package handler

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func mkdirs(t *testing.T, base string, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(base, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestCleanupEmptyDirs_RemovesExactlyWhatItLists(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "a/b/c", "Photos Library.photoslibrary/resources/empty", ".hidden/empty", "kept")
	createTestFileInDir(t, dir, "kept/IMG_1.JPG", "photo")

	dry, err := CleanupEmptyDirs(dir, ModeDryRun, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "a/b/c"), filepath.Join(dir, "a/b"), filepath.Join(dir, "a")}
	if !slices.Equal(dry.RemovedDirs, want) {
		t.Errorf("dry run lists %v, want %v", dry.RemovedDirs, want)
	}

	run, err := CleanupEmptyDirs(dir, ModeRun, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(run.RemovedDirs, want) || exists(filepath.Join(dir, "a")) {
		t.Errorf("run removed %v, want %v", run.RemovedDirs, want)
	}
	for _, kept := range []string{"Photos Library.photoslibrary/resources/empty", ".hidden/empty", "kept"} {
		if !exists(filepath.Join(dir, kept)) {
			t.Errorf("%s should be kept", kept)
		}
	}
}

func TestCleanupEmptyDirs_FollowsALinkGivenAsRoot(t *testing.T) {
	target := t.TempDir()
	mkdirs(t, target, "empty")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	if _, err := CleanupEmptyDirs(link, ModeRun, true, nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(target, "empty")) {
		t.Error("the empty folder behind the link should be removed")
	}
}

func TestSplit_CleanupRules(t *testing.T) {
	t.Run("runs when there is nothing to sort", func(t *testing.T) {
		dir := t.TempDir()
		mkdirs(t, dir, "2025")
		cfg := splitConfig(dir)
		cfg.CleanupEmptyDirs, cfg.Force = true, true

		if err := Split(cfg); err != nil {
			t.Fatal(err)
		}
		if exists(filepath.Join(dir, "2025")) {
			t.Error("the empty folder should be removed")
		}
	})

	t.Run("skipped after a failed run", func(t *testing.T) {
		dir := t.TempDir()
		mkdirs(t, dir, "empty")
		cfg := splitConfig(dir)
		cfg.CleanupEmptyDirs, cfg.Force = true, true

		finalizeProcessing(cfg, NewProcessingStats(), false)
		if !exists(filepath.Join(dir, "empty")) {
			t.Error("nothing should be removed after a failed run")
		}
	})
}

func TestSplit_DuplicatesAreSetAsideBeforeGrouping(t *testing.T) {
	day := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	duplicatesConfig := func(dir string, minGroupSize int) *Config {
		cfg := splitConfig(dir)
		cfg.MinGroupSize = minGroupSize
		cfg.DetectDuplicates, cfg.MoveDuplicates = true, true
		return cfg
	}
	createAt := func(t *testing.T, dir, name, content string, date time.Time) {
		t.Helper()
		path := createTestFileInDir(t, dir, name, content)
		if err := os.Chtimes(path, date, date); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a group of copies leaves no empty folder", func(t *testing.T) {
		dir := t.TempDir()
		createAt(t, dir, "IMG_1.JPG", "photo", day)
		createAt(t, dir, "IMG_2.JPG", "photo", day.Add(5*time.Hour))

		if err := Split(duplicatesConfig(dir, 1)); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{"2024 - 0615 - 1000/IMG_1.JPG": "photo", "duplicates/IMG_2.JPG": "photo"})
		if exists(filepath.Join(dir, "2024 - 0615 - 1500")) {
			t.Error("no folder should be created for a group of copies")
		}
	})

	t.Run("copies do not count towards the group size", func(t *testing.T) {
		dir := t.TempDir()
		for i, name := range []string{"IMG_1.JPG", "IMG_2.JPG", "IMG_3.JPG"} {
			createAt(t, dir, name, name, day.Add(time.Duration(i)*time.Minute))
		}
		createAt(t, dir, "IMG_1 (1).JPG", "IMG_1.JPG", day)
		createAt(t, dir, "IMG_1 2.JPG", "IMG_1.JPG", day)

		if err := Split(duplicatesConfig(dir, 5)); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{"IMG_1.JPG": "IMG_1.JPG", "IMG_2.JPG": "IMG_2.JPG", "IMG_3.JPG": "IMG_3.JPG",
			"duplicates/IMG_1 (1).JPG": "IMG_1.JPG", "duplicates/IMG_1 2.JPG": "IMG_1.JPG"})
	})

	t.Run("a copy of a photo already sorted is caught on a later run", func(t *testing.T) {
		dir := t.TempDir()
		createAt(t, dir, "2024 - 0615 - 1000/IMG_1.JPG", "photo", day)
		createAt(t, dir, "IMG_9.JPG", "photo", day.Add(24*time.Hour))

		if err := Split(duplicatesConfig(dir, 1)); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{"2024 - 0615 - 1000/IMG_1.JPG": "photo", "duplicates/IMG_9.JPG": "photo"})
	})

	t.Run("the edit file of a copy goes with it", func(t *testing.T) {
		dir := t.TempDir()
		createAt(t, dir, "IMG_1.PNG", "screenshot", day)
		createAt(t, dir, "copy/IMG_1 1.PNG", "screenshot", day)
		createAt(t, dir, "copy/IMG_1 1.AAE", "edit", day)

		if err := Split(duplicatesConfig(dir, 1)); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{"2024 - 0615 - 1000/IMG_1.PNG": "screenshot",
			"duplicates/IMG_1 1.PNG": "screenshot", "duplicates/IMG_1 1.AAE": "edit"})
	})

	t.Run("empty files are not copies of each other", func(t *testing.T) {
		dir := t.TempDir()
		createAt(t, dir, "IMG_1.JPG", "", day)
		createAt(t, dir, "IMG_2.MOV", "", day)

		if err := Split(duplicatesConfig(dir, 1)); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{"2024 - 0615 - 1000/IMG_1.JPG": "", "2024 - 0615 - 1000/mov/IMG_2.MOV": ""})
	})
}

// cyclicTIFF builds a TIFF whose two directories point to each other
func cyclicTIFF() []byte {
	le := binary.LittleEndian
	b := []byte("II*\x00")
	b = le.AppendUint32(b, 8)
	b = le.AppendUint16(b, 0)  // IFD0 at 8: no entry
	b = le.AppendUint32(b, 14) // next: IFD1
	b = le.AppendUint16(b, 0)  // IFD1 at 14: no entry
	return le.AppendUint32(b, 8)
}

func TestExtractMetadata_IFDCycleDoesNotHang(t *testing.T) {
	for _, name := range []string{"IMG_1.DNG", "IMG_1.JPG"} {
		t.Run(name, func(t *testing.T) {
			content := cyclicTIFF()
			if name == "IMG_1.JPG" {
				content = append(append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0x00, byte(len(content) + 8)}, "Exif\x00\x00"...), content...)
			}
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, content, 0644); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}

			done := make(chan *FileMetadata, 1)
			go func() {
				md, _ := ExtractMetadata(newDefaultExecutionContext(), path, info)
				done <- md
			}()
			select {
			case md := <-done:
				if md.Source != DateSourceModTime {
					t.Errorf("got source %v, want the file time", md.Source)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("metadata extraction hangs on a directory loop")
			}
		})
	}
}

func TestValidate_RejectsIneffectiveOptions(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name   string
		change func(*Config)
		want   string
	}{
		{"delta under a minute", func(c *Config) { c.Delta = 30 * time.Second }, "at least 1 minute"},
		{"geocoding without GPS", func(c *Config) { c.GPSUseGeocoding = true }, "--gps-geocoding requires --gps"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := DefaultConfig(dir)
			tt.change(cfg)
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
	cfg := DefaultConfig(dir)
	cfg.Delta = time.Minute
	if err := cfg.Validate(); err != nil {
		t.Errorf("a one minute delta should be valid: %v", err)
	}
}

func TestCreateProgressBar_HiddenForQuietLevels(t *testing.T) {
	for _, level := range []string{"warn", "warning", "error", "debug"} {
		if createProgressBar(10, "test", level, "text") != nil {
			t.Errorf("no progress bar expected at level %s", level)
		}
	}
	if createProgressBar(10, "test", "info", "text") == nil {
		t.Error("a progress bar is expected at level info")
	}
}
