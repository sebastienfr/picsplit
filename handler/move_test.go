package handler

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("cannot read %s: %v", path, err)
		return
	}
	if string(got) != want {
		t.Errorf("%s contains %q, want %q", path, got, want)
	}
}

// listFiles returns every file under root with its content, keyed by slash-separated relative path
func listFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func assertFiles(t *testing.T, root string, want map[string]string) {
	t.Helper()
	got := listFiles(t, root)
	for path, content := range want {
		if actual, found := got[path]; !found {
			t.Errorf("%s is missing", path)
		} else if actual != content {
			t.Errorf("%s contains %q, want %q", path, actual, content)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got files %v, want %v", got, want)
	}
}

func TestPhotoKey(t *testing.T) {
	tests := []struct {
		a, b string
		same bool
	}{
		{"IMG_5822.DNG", "IMG_E5822.JPG", true},
		{"IMG_5822.AAE", "IMG_O5822.AAE", true},
		{"IMG_5822_1.DNG", "IMG_E5822_1.JPG", true},
		{"IMG_3615.JPG", "IMG_A3615.DAT", true},
		{"IMG_6163 1.JPG", "IMG_O6163 1.AAE", true},
		{"IMG_6163.JPG", "IMG_6163 1.JPG", false},
		{"photo.jpg", "PHOTO.NEF", true},
		{"IMG_5822.DNG", "IMG_5823.JPG", false},
		{"IMG_5822.DNG", "IMG_5822_1.JPG", false},
		{"IMG_EVENING.JPG", "IMG_VENING.JPG", false},
	}
	for _, tt := range tests {
		if got := photoKey(tt.a) == photoKey(tt.b); got != tt.same {
			t.Errorf("same photo(%s, %s) = %v, want %v", tt.a, tt.b, got, tt.same)
		}
	}
}

func TestRenameNoReplace(t *testing.T) {
	dir := t.TempDir()
	src := createTestFileInDir(t, dir, "a.jpg", "new")
	dst := createTestFileInDir(t, dir, "sub/a.jpg", "old")

	if err := renameNoReplace(src, dst); !errors.Is(err, ErrDestinationExists) {
		t.Errorf("got error %v, want ErrDestinationExists", err)
	}
	assertFiles(t, dir, map[string]string{"a.jpg": "new", "sub/a.jpg": "old"})

	if err := renameNoReplace(src, src); err != nil {
		t.Errorf("moving a file onto itself failed: %v", err)
	}
	if err := renameNoReplace(src, filepath.Join(dir, "sub", "b.jpg")); err != nil {
		t.Errorf("moving to a free name failed: %v", err)
	}
	assertFiles(t, dir, map[string]string{"sub/b.jpg": "new", "sub/a.jpg": "old"})
}

func TestMovePlanner_SuffixAvoidsOtherFiles(t *testing.T) {
	dir := t.TempDir()
	src := createTestFileInDir(t, dir, "in/a.jpg", "new")
	other := createTestFileInDir(t, dir, "in/a_1.jpg", "other")
	createTestFileInDir(t, dir, "out/a.jpg", "old")
	out := filepath.Join(dir, "out")

	planned := newMovePlanner().plan([]fileMove{
		{src: src, dir: out, name: "a.jpg"},
		{src: other, dir: out, name: "a_1.jpg"},
	})
	if planned[0].name != "a_2.jpg" || planned[1].name != "a_1.jpg" {
		t.Errorf("got names %s and %s, want a_2.jpg and a_1.jpg", planned[0].name, planned[1].name)
	}
}

func TestMoveExecute_DryRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	src := createTestFileInDir(t, dir, "a.mov", "x")

	if err := (fileMove{src: src, dir: filepath.Join(dir, "mov"), name: "a.mov"}).execute(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mov")); !os.IsNotExist(err) {
		t.Error("a dry run must not create folders")
	}
	assertFiles(t, dir, map[string]string{"a.mov": "x"})
}

// splitConfig sorts by modification time, so that tests do not need real metadata
func splitConfig(dir string) *Config {
	cfg := DefaultConfig(dir)
	cfg.UseEXIF = false
	return cfg
}

func TestSplit_NeverReplacesFiles(t *testing.T) {
	day := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)

	const event = "2024 - 0615 - 1000/"
	eventConfig := func(dir string) *Config {
		cfg := splitConfig(dir)
		cfg.MinGroupSize = 1
		return cfg
	}

	t.Run("second import with the same video name", func(t *testing.T) {
		dir := t.TempDir()
		for _, content := range []string{"phone A", "phone B"} {
			path := createTestFileInDir(t, dir, "IMG_0001.MOV", content)
			if err := os.Chtimes(path, day, day); err != nil {
				t.Fatal(err)
			}
			if err := Split(eventConfig(dir)); err != nil {
				t.Fatal(err)
			}
		}
		assertFiles(t, dir, map[string]string{event + "mov/IMG_0001.MOV": "phone A", event + "mov/IMG_0001_1.MOV": "phone B"})
	})

	t.Run("companions share the suffix", func(t *testing.T) {
		dir := t.TempDir()
		createTestFileInDir(t, dir, event+"mov/IMG_0001.MOV", "old")
		for _, name := range []string{"IMG_0001.MOV", "IMG_0001.JPG", "IMG_0001.DNG", "IMG_0001.AAE"} {
			path := createTestFileInDir(t, dir, name, "new "+name)
			if err := os.Chtimes(path, day, day); err != nil {
				t.Fatal(err)
			}
		}
		if err := Split(eventConfig(dir)); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{
			event + "mov/IMG_0001.MOV":   "old",
			event + "mov/IMG_0001_1.MOV": "new IMG_0001.MOV",
			event + "IMG_0001_1.JPG":     "new IMG_0001.JPG",
			event + "raw/IMG_0001_1.DNG": "new IMG_0001.DNG",
			event + "IMG_0001_1.AAE":     "new IMG_0001.AAE",
		})
	})

	t.Run("edit files follow their photo", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"IMG_1.JPG", "IMG_E1.JPG", "IMG_1.MOV", "a.jpg", "b.jpg"} {
			path := createTestFileInDir(t, dir, name, name)
			if err := os.Chtimes(path, day, day); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"IMG_1.AAE", "IMG_O1.AAE", "IMG_A1.DAT", "IMG_9.AAE"} {
			createTestFileInDir(t, dir, name, name)
		}

		if err := Split(splitConfig(dir)); err != nil {
			t.Fatal(err)
		}
		event := "2024 - 0615 - 1000/"
		assertFiles(t, dir, map[string]string{
			event + "IMG_1.JPG": "IMG_1.JPG", event + "IMG_E1.JPG": "IMG_E1.JPG", event + "mov/IMG_1.MOV": "IMG_1.MOV",
			event + "a.jpg": "a.jpg", event + "b.jpg": "b.jpg",
			event + "IMG_1.AAE": "IMG_1.AAE", event + "IMG_O1.AAE": "IMG_O1.AAE", event + "IMG_A1.DAT": "IMG_A1.DAT",
			"IMG_9.AAE": "IMG_9.AAE",
		})
	})

	t.Run("duplicates folder", func(t *testing.T) {
		dir := t.TempDir()
		createTestFileInDir(t, dir, "duplicates/b.jpg", "old")
		for _, name := range []string{"a.jpg", "b.jpg"} {
			path := createTestFileInDir(t, dir, name, "same")
			if err := os.Chtimes(path, day, day); err != nil {
				t.Fatal(err)
			}
		}
		cfg := splitConfig(dir)
		cfg.DetectDuplicates = true
		cfg.MoveDuplicates = true
		if err := Split(cfg); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{"a.jpg": "same", "duplicates/b.jpg": "old", "duplicates/b_1.jpg": "same"})
	})

	t.Run("orphan refresh", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "2024 - 0615 - 1000")
		createTestFileInDir(t, dir, "orphan/I.DNG", "old")
		createTestFileInDir(t, dir, "raw/I.DNG", "new")
		if err := Split(splitConfig(dir)); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, dir, map[string]string{"orphan/I.DNG": "old", "orphan/I_1.DNG": "new"})
	})
}

// mergeSetup creates files under a temporary root and returns a config merging A (and B when present) into T
func mergeSetup(t *testing.T, files map[string]string, answers string) (string, *MergeConfig) {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		createTestFileInDir(t, root, name, content)
	}
	cfg := &MergeConfig{
		SourceFolders: []string{filepath.Join(root, "A")},
		TargetFolder:  filepath.Join(root, "T"),
		Mode:          ModeRun,
		input:         strings.NewReader(answers),
	}
	if _, err := os.Stat(filepath.Join(root, "B")); err == nil {
		cfg.SourceFolders = append(cfg.SourceFolders, filepath.Join(root, "B"))
	}
	return root, cfg
}

func TestMerge_ConflictAnswers(t *testing.T) {
	files := map[string]string{"A/1.JPG": "new1", "A/2.JPG": "new2", "A/3.JPG": "new3", "T/1.JPG": "old1", "T/2.JPG": "old2"}

	tests := []struct {
		name    string
		answers string
		want    map[string]string
		wantErr bool
	}{
		{"skip keeps the source files", "s\ns\n", map[string]string{
			"A/1.JPG": "new1", "A/2.JPG": "new2", "T/1.JPG": "old1", "T/2.JPG": "old2", "T/3.JPG": "new3"}, false},
		{"rename then overwrite", "r\no\n", map[string]string{
			"T/1.JPG": "old1", "T/1_1.JPG": "new1", "T/2.JPG": "new2", "T/3.JPG": "new3"}, false},
		{"invalid answers are asked again", "\nx\na\nrename\na\nr\n", map[string]string{
			"T/1.JPG": "old1", "T/1_1.JPG": "new1", "T/2.JPG": "old2", "T/2_1.JPG": "new2", "T/3.JPG": "new3"}, false},
		{"quit", "q\n", files, true},
		{"end of input", "", files, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, cfg := mergeSetup(t, files, tt.answers)
			if err := Merge(cfg); (err != nil) != tt.wantErr {
				t.Fatalf("Merge() error = %v, wantErr %v", err, tt.wantErr)
			}
			assertFiles(t, root, tt.want)
		})
	}
}

func TestMerge_CompanionsShareTheSameFate(t *testing.T) {
	files := map[string]string{
		"A/IMG_1.JPG": "new", "A/raw/IMG_1.DNG": "new raw", "A/mov/IMG_1.MOV": "new video", "A/IMG_E1.JPG": "new edit",
		"A/IMG_O1.AAE": "new edit data",
		"T/IMG_1.JPG":  "old",
	}

	t.Run("rename", func(t *testing.T) {
		root, cfg := mergeSetup(t, files, "r\n")
		if err := Merge(cfg); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, root, map[string]string{
			"T/IMG_1.JPG": "old", "T/IMG_1_1.JPG": "new", "T/raw/IMG_1_1.DNG": "new raw",
			"T/mov/IMG_1_1.MOV": "new video", "T/IMG_E1_1.JPG": "new edit", "T/IMG_O1_1.AAE": "new edit data",
		})
	})

	t.Run("skip", func(t *testing.T) {
		root, cfg := mergeSetup(t, files, "s\n")
		if err := Merge(cfg); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, root, files)
	})
}

func TestMerge_ForceKeepsDifferentFiles(t *testing.T) {
	files := map[string]string{
		"A/IMG_1.JPG": "phone A", "B/IMG_1.JPG": "phone B",
		"A/same.JPG": "same", "B/same.JPG": "same",
	}
	root, cfg := mergeSetup(t, files, "")
	cfg.Force = true

	cfg.Mode = ModeDryRun
	if err := Merge(cfg); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, root, files)

	cfg.Mode = ModeRun
	if err := Merge(cfg); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, root, map[string]string{
		"T/IMG_1.JPG": "phone A", "T/IMG_1_1.JPG": "phone B", "T/same.JPG": "same",
	})
	if _, err := os.Stat(filepath.Join(root, "A")); !os.IsNotExist(err) {
		t.Error("an emptied source folder should be removed")
	}
}

func TestMerge_KeepsSymlinksLeftInSource(t *testing.T) {
	root, cfg := mergeSetup(t, map[string]string{"A/1.JPG": "one", "elsewhere/2.JPG": "two"}, "")
	link := filepath.Join(root, "A", "2.JPG")
	if err := os.Symlink(filepath.Join(root, "elsewhere", "2.JPG"), link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := Merge(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the skipped symlink was deleted: %v", err)
	}
	assertContent(t, filepath.Join(root, "T", "1.JPG"), "one")
}

func TestMerge_RejectsSameFolderUnderAnotherName(t *testing.T) {
	newRoot := func(t *testing.T) string {
		root := t.TempDir()
		createTestFileInDir(t, root, "Trip/1.JPG", "one")
		return root
	}
	check := func(t *testing.T, root, source, target string) {
		t.Helper()
		err := Merge(&MergeConfig{SourceFolders: []string{source}, TargetFolder: target, Force: true, Mode: ModeRun})
		if err == nil {
			t.Error("Merge() should refuse overlapping folders")
		}
		assertFiles(t, filepath.Join(root, "Trip"), map[string]string{"1.JPG": "one"})
	}

	t.Run("case variant", func(t *testing.T) {
		root := newRoot(t)
		if _, err := os.Stat(filepath.Join(root, "trip")); err != nil {
			t.Skip("case-sensitive file system")
		}
		check(t, root, filepath.Join(root, "Trip"), filepath.Join(root, "trip"))
		check(t, root, filepath.Join(root, "Trip"), filepath.Join(root, "trip", "merged"))
	})

	t.Run("symlinked ancestor with a target two levels deep", func(t *testing.T) {
		root := newRoot(t)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(root, link); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		check(t, root, filepath.Join(root, "Trip"), filepath.Join(link, "Trip", "new", "merged"))
	})

	t.Run("symlinked source", func(t *testing.T) {
		root := newRoot(t)
		link := filepath.Join(root, "link")
		if err := os.Symlink(filepath.Join(root, "Trip"), link); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		check(t, root, link, filepath.Join(root, "T"))
		if runtime.GOOS != "windows" {
			check(t, root, link+"/", filepath.Join(root, "T"))
		}
		if _, err := os.Lstat(link); err != nil {
			t.Errorf("the link was deleted: %v", err)
		}
	})
}

func TestRemoveEmptyFolders_KeepsLateFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "A")
	if err := os.MkdirAll(filepath.Join(root, "mov"), 0755); err != nil {
		t.Fatal(err)
	}
	createTestFileInDir(t, root, "raw/late.DNG", "late")

	remaining, err := removeEmptyFolders(root)
	if err != nil || remaining != 1 {
		t.Errorf("got remaining=%d err=%v, want 1 and no error", remaining, err)
	}
	assertFiles(t, root, map[string]string{"raw/late.DNG": "late"})
	if _, err := os.Stat(filepath.Join(root, "mov")); !os.IsNotExist(err) {
		t.Error("the empty subfolder should be removed")
	}
}

func TestValidate_AcceptsEditFiles(t *testing.T) {
	dir := t.TempDir()
	createTestFileInDir(t, dir, "IMG_1.JPG", "photo")
	createTestFileInDir(t, dir, "IMG_1.AAE", "edit")
	createTestFileInDir(t, dir, "IMG_A1.DAT", "edit")

	cfg := DefaultConfig(dir)
	cfg.Mode = ModeValidate
	if err := Split(cfg); err != nil {
		t.Errorf("edit files should not be reported as errors: %v", err)
	}
}
