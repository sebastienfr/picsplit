package handler

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// handleDuplicate checks if a file is a duplicate and handles it according to config.
// Returns true if the file should be skipped (was a duplicate that was handled).
func handleDuplicate(cfg *Config, ctx *executionContext, detector *DuplicateDetector, stats *ProcessingStats, planner *movePlanner, filePath string, fileName string, fileSize int64) (skip bool, err error) {
	if !cfg.DetectDuplicates {
		return false, nil
	}

	isDup, original, checkErr := detector.Check(filePath, fileSize)
	if checkErr != nil {
		slog.Warn("failed to check duplicate", "file", fileName, "error", checkErr)
		return false, nil
	}

	if !isDup {
		return false, nil
	}

	stats.DuplicatesDetected[filePath] = original

	if cfg.SkipDuplicates {
		slog.Info("skipping duplicate", "file", fileName, "original", filepath.Base(original))
		stats.DuplicatesSkipped++
		delete(planner.sidecars, filePath) // its edit files stay with it
		return true, nil
	}

	if cfg.MoveDuplicates {
		// Its edit files go along with it
		duplicatesDir := filepath.Join(cfg.BasePath, duplicatesFolderName)
		toDuplicates := attachSidecars(ctx, []fileMove{{src: filePath, dir: duplicatesDir, name: fileName}}, planner.sidecars, duplicatesDir)
		for _, move := range planner.plan(toDuplicates) {
			if mvErr := move.execute(cfg.Mode == ModeDryRun); mvErr != nil {
				slog.Error("failed to move duplicate", "file", move.src, "error", mvErr)
				if cfg.ContinueOnError {
					stats.AddError(fmt.Errorf("failed to move duplicate %s: %w", move.src, mvErr))
					return true, nil
				}
				return false, mvErr
			}
		}
		if cfg.Mode == ModeDryRun {
			slog.Info("would move duplicate", "file", fileName, "to", duplicatesFolderName+"/", "original", filepath.Base(original))
		} else {
			slog.Info("moved duplicate", "file", fileName, "to", duplicatesFolderName+"/", "original", filepath.Base(original))
		}
		stats.DuplicatesMoved++
		return true, nil
	}

	slog.Warn("duplicate detected (processing anyway)", "file", fileName, "original", filepath.Base(original))
	return false, nil
}

// processGroup processes all files in a group. Its folder is created by the first move into it.
func processGroup(cfg *Config, ctx *executionContext, group fileGroup, stats *ProcessingStats, planner *movePlanner) error {
	return processFiles(cfg, ctx, group, true, stats, planner)
}

// setAsideDuplicates handles the duplicates before grouping, so that they neither count towards
// --min-group-size nor leave an empty dated folder. Files are checked in date order, so that
// an original comes before its copies. Returns the files to sort.
func setAsideDuplicates(cfg *Config, ctx *executionContext, detector *DuplicateDetector, stats *ProcessingStats, planner *movePlanner, files []FileMetadata) ([]FileMetadata, error) {
	ordered := slices.Clone(files)
	sortFilesByDateTime(ordered)

	kept := make([]FileMetadata, 0, len(ordered))
	for _, file := range ordered {
		skip, err := handleDuplicate(cfg, ctx, detector, stats, planner, file.sourcePath(cfg.BasePath), file.FileInfo.Name(), file.FileInfo.Size())
		if err != nil {
			return nil, err
		}
		if !skip {
			kept = append(kept, file)
		}
	}
	return kept, nil
}

// processFiles moves the files of group into its folder, relative to the base path ("" for the
// base path itself). Without subfolders, RAW files and videos stay next to their photos
// instead of going to raw/ and mov/.
func processFiles(cfg *Config, ctx *executionContext, group fileGroup, subfolders bool, stats *ProcessingStats, planner *movePlanner) error {
	files, folder := group.files, group.folderName

	// A RAW file is paired when a photo of the same shot is in the same group or its folder
	companions := make(map[string]bool)
	for _, file := range slices.Concat(files, group.existing) {
		if name := file.FileInfo.Name(); ctx.isPhoto(name) && !ctx.isRaw(name) {
			companions[photoKey(name)] = true
		}
	}

	// Choose every destination before moving anything, so that dry run and real run agree
	destinations := make([]string, len(files))
	for i, file := range files {
		destinations[i] = filepath.Join(cfg.BasePath, folder)
		if subfolders {
			destinations[i] = destinationFolder(cfg, ctx, file.FileInfo.Name(), folder, companions)
		}
	}

	moves := make([]fileMove, 0, len(files))
	sizes := make(map[string]int64, len(files))
	for i, file := range files {
		fileName := file.FileInfo.Name()
		filePath := file.sourcePath(cfg.BasePath)
		if ctx.isPhoto(fileName) || ctx.isMovie(fileName) {
			moves = append(moves, fileMove{src: filePath, dir: destinations[i], name: fileName})
			sizes[filePath] = file.FileInfo.Size()
		}
	}

	moves = attachSidecars(ctx, moves, planner.sidecars, filepath.Join(cfg.BasePath, folder))

	for _, move := range planner.plan(moves) {
		if err := move.execute(cfg.Mode == ModeDryRun); err != nil {
			if cfg.ContinueOnError {
				stats.AddError(err)
				slog.Error("failed to process file, continuing", "file", move.src, "error", err)
				continue
			}
			return err
		}
		if isSidecar(move.src) {
			continue
		}
		stats.ProcessedFiles++
		stats.TotalBytes += sizes[move.src]
		switch filepath.Base(move.dir) {
		case rawFolderName:
			stats.PairedRaw++
		case orphanFolderName:
			stats.OrphanRaw++
		}
	}

	return nil
}

// assignSidecars gives each edit file to the media file of the same photo, in the same folder,
// that is closest in time, because photos from another device can share its number. It looks
// in basePath and in every folder that holds one of mediaFiles. Returns the edit files by
// media file path, and the edit files without a media file, relative to basePath.
func assignSidecars(basePath string, mediaFiles []FileMetadata) (map[string][]string, []string, error) {
	dirs := []string{basePath}
	byShot := make(map[string][]FileMetadata)
	for _, mf := range mediaFiles {
		src := mf.sourcePath(basePath)
		if dir := filepath.Dir(src); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
		key := sameShotKey(src, mf.FileInfo.Name())
		byShot[key] = append(byShot[key], mf)
	}

	owners := make(map[string][]string)
	var unowned []string
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read directory: %w", err)
		}

		for _, entry := range entries {
			if !entry.Type().IsRegular() || !isSidecar(entry.Name()) {
				continue
			}
			sidecar := filepath.Join(dir, entry.Name())
			candidates := byShot[sameShotKey(sidecar, entry.Name())]
			info, err := entry.Info()
			if len(candidates) == 0 || err != nil {
				unowned = append(unowned, relativeTo(basePath, sidecar))
				continue
			}

			edited := fileTime(info)
			owner := candidates[0]
			for _, candidate := range candidates[1:] {
				if absDuration(candidate.DateTime.Sub(edited)) < absDuration(owner.DateTime.Sub(edited)) {
					owner = candidate
				}
			}
			ownerPath := owner.sourcePath(basePath)
			owners[ownerPath] = append(owners[ownerPath], sidecar)
		}
	}
	return owners, unowned, nil
}

// relativeTo shortens path for messages, keeping it whole when it is not under basePath
func relativeTo(basePath, path string) string {
	if rel, err := filepath.Rel(basePath, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

// reportSidecarsLeft warns about edit files that stay in place because their photo
// is missing or was not moved
func reportSidecarsLeft(basePath string, unowned []string, notAttached map[string][]string) {
	left := slices.Clone(unowned)
	for _, sidecars := range notAttached {
		for _, sidecar := range sidecars {
			left = append(left, relativeTo(basePath, sidecar))
		}
	}
	if len(left) == 0 {
		return
	}

	slices.Sort(left)
	shown := left[:min(len(left), maxListedFiles)]
	slog.Warn("edit files left in place, their photo is missing or was not moved",
		"count", len(left),
		"files", strings.Join(shown, ", "))
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// attachSidecars adds the edit files of the moved media files. They go next to the photo,
// or into the event folder for a video, rather than into mov/ or raw/.
func attachSidecars(ctx *executionContext, moves []fileMove, sidecars map[string][]string, eventDir string) []fileMove {
	if len(sidecars) == 0 {
		return moves
	}

	photoDirs := make(map[string]string)
	for _, move := range moves {
		if ctx.isPhoto(move.name) && !ctx.isRaw(move.name) {
			photoDirs[sameShotKey(move.src, move.name)] = move.dir
		}
	}

	for _, move := range moves {
		owner := move.src
		dir, found := photoDirs[sameShotKey(move.src, move.name)]
		if !found {
			dir = eventDir
		}
		for _, sidecar := range sidecars[owner] {
			moves = append(moves, fileMove{src: sidecar, dir: dir, name: filepath.Base(sidecar)})
		}
		delete(sidecars, owner)
	}

	return moves
}

// destinationFolder returns the folder a file goes to, including its mov/, raw/ or orphan/ subfolder
func destinationFolder(cfg *Config, ctx *executionContext, fileName, folder string, companions map[string]bool) string {
	baseDir := filepath.Join(cfg.BasePath, folder)

	subfolderName, moveToSubfolder := mediaSubfolder(cfg, ctx, fileName)
	if !moveToSubfolder {
		return baseDir
	}

	if subfolderName == rawFolderName && cfg.SeparateOrphanRaw {
		if !companions[photoKey(fileName)] {
			subfolderName = orphanFolderName
			slog.Debug("orphan RAW file (no JPEG/HEIC)", "file", fileName, "dest", orphanFolderName)
		}
	}

	return filepath.Join(baseDir, subfolderName)
}

func mediaSubfolder(cfg *Config, ctx *executionContext, fileName string) (string, bool) {
	if ctx.isRaw(fileName) && !cfg.NoMoveRaw {
		return rawFolderName, true
	}
	if ctx.isMovie(fileName) && !cfg.NoMoveMovie {
		return movFolderName, true
	}
	return "", false
}

// hasCompanionIn checks if dir holds a JPEG or HEIC of the same shot as a RAW file,
// including the edited version of an iPhone photo (IMG_E1234.JPG for IMG_1234.DNG)
func hasCompanionIn(ctx *executionContext, rawName string, dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}

	key := photoKey(rawName)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && ctx.isPhoto(name) && !ctx.isRaw(name) && photoKey(name) == key {
			return true
		}
	}
	return false
}
