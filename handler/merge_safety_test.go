package handler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
