package handler

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMerge_SystemFilesAndOrphanFolder(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "2024 - 0615 - 1000"), filepath.Join(root, "event")
	createTestFileInDir(t, source, "IMG_1.JPG", "photo")
	createTestFileInDir(t, source, "IMG_O1.AAE", "edit")
	createTestFileInDir(t, source, "orphan/IMG_2.NEF", "raw")
	createTestFileInDir(t, source, ".DS_Store", "finder")
	createTestFileInDir(t, source, "orphan/.DS_Store", "finder")
	createTestFileInDir(t, source, "._IMG_1.JPG", "attributes")

	logs := captureLogs(t)
	if err := Merge(&MergeConfig{SourceFolders: []string{source}, TargetFolder: target, Mode: ModeRun}); err != nil {
		t.Fatal(err)
	}
	assertLogs(t, logs, `msg="deleted source folder"`)
	assertFiles(t, target, map[string]string{"IMG_1.JPG": "photo", "IMG_O1.AAE": "edit", "orphan/IMG_2.NEF": "raw"})
	if exists(source) {
		t.Errorf("the source folder should be removed with its system files: %v", listFiles(t, source))
	}
}

func TestMerge_KeepsTheSystemFilesOfAFolderNotEmptied(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "a"), filepath.Join(root, "t")
	createTestFileInDir(t, source, "IMG_1.JPG", "new")
	createTestFileInDir(t, source, ".DS_Store", "finder")
	createTestFileInDir(t, target, "IMG_1.JPG", "old")

	cfg := &MergeConfig{SourceFolders: []string{source}, TargetFolder: target, Mode: ModeRun, input: strings.NewReader("s\n")}
	if err := Merge(cfg); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, source, map[string]string{"IMG_1.JPG": "new", ".DS_Store": "finder"})
}

func TestMerge_ConflictsBetweenSources(t *testing.T) {
	sources := func(t *testing.T) (string, string, string) {
		root := t.TempDir()
		a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
		createTestFileInDir(t, a, "IMG_1.JPG", "first")
		createTestFileInDir(t, b, "IMG_1.jpg", "second")
		return a, b, filepath.Join(root, "t")
	}

	t.Run("validate", func(t *testing.T) {
		a, b, target := sources(t)
		logs := captureLogs(t)
		if err := Merge(&MergeConfig{SourceFolders: []string{a, b}, TargetFolder: target, Mode: ModeValidate}); err != nil {
			t.Fatal(err)
		}
		assertLogs(t, logs, `msg="potential conflicts detected" count=1`)
	})

	t.Run("dry run", func(t *testing.T) {
		a, b, target := sources(t)
		logs := captureLogs(t)
		if err := Merge(&MergeConfig{SourceFolders: []string{a, b}, TargetFolder: target, Mode: ModeDryRun}); err != nil {
			t.Fatal(err)
		}
		assertLogs(t, logs, "[DRY RUN] conflict detected", "total=1")
		if exists(target) {
			t.Error("a dry run should not create the target")
		}
	})

	t.Run("dry run with force", func(t *testing.T) {
		a, b, target := sources(t)
		logs := captureLogs(t)
		if err := Merge(&MergeConfig{SourceFolders: []string{a, b}, TargetFolder: target, Mode: ModeDryRun, Force: true}); err != nil {
			t.Fatal(err)
		}
		assertLogs(t, logs, "dest="+filepath.Join(target, "IMG_1_1.jpg"))
	})
}

func TestSameVolume(t *testing.T) {
	dir := t.TempDir()
	if same, err := sameVolume(dir, filepath.Dir(dir)); err != nil || !same {
		t.Errorf("a folder and its parent: got %v, %v", same, err)
	}
	other := "/dev"
	if os.PathSeparator == '\\' {
		t.Skip("no second volume known on Windows")
	}
	if same, err := sameVolume(dir, other); err != nil || same {
		t.Errorf("%s: got %v, %v", other, same, err)
	}
}

func TestMoveAcrossVolumes(t *testing.T) {
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.Local)
	setup := func(t *testing.T) (string, string, string) {
		t.Helper()
		src, target := t.TempDir(), t.TempDir()
		path := createTestFileInDir(t, src, "IMG_1.JPG", "photo")
		if err := os.Chmod(path, 0640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
		return path, target, filepath.Join(target, "IMG_1.JPG")
	}

	t.Run("copies, keeps time and permissions, removes the source", func(t *testing.T) {
		src, target, dst := setup(t)
		if err := moveAcrossVolumes(src, dst, false); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, target, map[string]string{"IMG_1.JPG": "photo"})
		info, err := os.Stat(dst)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(old) || (os.PathSeparator == '/' && info.Mode().Perm() != 0640) {
			t.Errorf("got time %v and mode %v", info.ModTime(), info.Mode())
		}
		if exists(src) {
			t.Error("the source should be removed")
		}
	})

	t.Run("never replaces a file", func(t *testing.T) {
		src, target, dst := setup(t)
		createTestFileInDir(t, target, "IMG_1.JPG", "other")
		if err := moveAcrossVolumes(src, dst, false); !errors.Is(err, ErrDestinationExists) {
			t.Errorf("got %v", err)
		}
		assertFiles(t, target, map[string]string{"IMG_1.JPG": "other"})
		if !exists(src) {
			t.Error("the source should stay")
		}
	})

	t.Run("replaces on request", func(t *testing.T) {
		src, target, dst := setup(t)
		createTestFileInDir(t, target, "IMG_1.JPG", "other")
		if err := moveAcrossVolumes(src, dst, true); err != nil {
			t.Fatal(err)
		}
		assertFiles(t, target, map[string]string{"IMG_1.JPG": "photo"})
	})

	t.Run("a failed copy leaves the source and no temporary file", func(t *testing.T) {
		src, target, dst := setup(t)
		createTestFileInDir(t, target, "IMG_1.JPG/keep", "a folder holds the name")
		if err := moveAcrossVolumes(src, dst, true); err == nil {
			t.Error("putting the copy over a folder should fail")
		}
		if !exists(src) {
			t.Error("the source should stay")
		}
		assertFiles(t, target, map[string]string{"IMG_1.JPG/keep": "a folder holds the name"})
	})
}

func TestMerge_ToAnotherVolume(t *testing.T) {
	saved := onSameVolume
	onSameVolume = func(string, string) (bool, error) { return false, nil }
	t.Cleanup(func() { onSameVolume = saved })

	root := t.TempDir()
	source, target := filepath.Join(root, "a"), filepath.Join(root, "t")
	createTestFileInDir(t, source, "IMG_1.JPG", "new")
	createTestFileInDir(t, source, "IMG_O1.AAE", "edit")
	createTestFileInDir(t, source, "mov/IMG_2.MOV", "video")
	createTestFileInDir(t, target, "IMG_1.JPG", "old")
	logs := captureLogs(t)
	identities := make(map[string]os.FileInfo)
	for _, name := range []string{"IMG_1.JPG", "mov/IMG_2.MOV"} {
		info, err := os.Stat(filepath.Join(source, name))
		if err != nil {
			t.Fatal(err)
		}
		identities[name] = info
	}

	if err := Merge(&MergeConfig{SourceFolders: []string{source}, TargetFolder: target, Mode: ModeValidate}); err != nil {
		t.Fatal(err)
	}
	assertLogs(t, logs, "Target on another volume")

	cfg := &MergeConfig{SourceFolders: []string{source}, TargetFolder: target, Mode: ModeRun, input: strings.NewReader("o\n")}
	if err := Merge(cfg); err != nil {
		t.Fatal(err)
	}
	assertLogs(t, logs, "each file is copied, checked")
	assertFiles(t, target, map[string]string{"IMG_1.JPG": "new", "IMG_O1.AAE": "edit", "mov/IMG_2.MOV": "video"})
	for name, before := range identities {
		// A rename keeps the file itself, a copy makes a new one
		if after, err := os.Stat(filepath.Join(target, name)); err != nil || os.SameFile(before, after) {
			t.Errorf("%s should be a copy", name)
		}
	}
	if exists(source) {
		t.Error("the source should be removed")
	}
}

// capturePrompts sends the questions of the test to the returned buffer
func capturePrompts(t *testing.T) *bytes.Buffer {
	t.Helper()
	var prompts bytes.Buffer
	saved := promptOutput
	promptOutput = &prompts
	t.Cleanup(func() { promptOutput = saved })
	return &prompts
}

func TestPrompts_LeaveTheLogs(t *testing.T) {
	t.Run("merge conflict", func(t *testing.T) {
		root := t.TempDir()
		source, target := filepath.Join(root, "a"), filepath.Join(root, "t")
		createTestFileInDir(t, source, "IMG_1.JPG", "new")
		createTestFileInDir(t, target, "IMG_1.JPG", "old")
		prompts, logs := capturePrompts(t), captureLogs(t)

		cfg := &MergeConfig{SourceFolders: []string{source}, TargetFolder: target, Mode: ModeRun, input: strings.NewReader("s\n")}
		if err := Merge(cfg); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompts.String(), "Conflict detected") || strings.Contains(logs.String(), "Choose action") {
			t.Errorf("the question should go to the prompts only: %q", prompts.String())
		}
	})

	t.Run("cleanup confirmation", func(t *testing.T) {
		prompts := capturePrompts(t)
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		saved := os.Stdin
		os.Stdin = r
		t.Cleanup(func() { os.Stdin = saved })
		_, _ = w.WriteString("y\n")
		_ = w.Close()

		if !askConfirmation([]string{"/photos/2025"}) {
			t.Error("y should confirm")
		}
		if !strings.Contains(prompts.String(), "Do you want to remove these empty directories?") || !strings.Contains(prompts.String(), "/photos/2025") {
			t.Errorf("got prompts %q", prompts.String())
		}
	})
}
