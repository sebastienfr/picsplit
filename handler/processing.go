package handler

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// handleDuplicate checks if a file is a duplicate and handles it according to config.
// Returns true if the file should be skipped (was a duplicate that was handled).
func handleDuplicate(cfg *Config, detector *DuplicateDetector, stats *ProcessingStats, planner *movePlanner, filePath string, fileName string, fileSize int64) (skip bool, err error) {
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
		return true, nil
	}

	if cfg.MoveDuplicates {
		toDuplicates := []fileMove{{src: filePath, dir: filepath.Join(cfg.BasePath, duplicatesFolderName), name: fileName}}
		if mvErr := planner.plan(toDuplicates)[0].execute(cfg.Mode == ModeDryRun); mvErr != nil {
			slog.Error("failed to move duplicate", "file", fileName, "error", mvErr)
			if cfg.ContinueOnError {
				stats.AddError(fmt.Errorf("failed to move duplicate %s: %w", fileName, mvErr))
				return true, nil
			}
			return false, mvErr
		}
		if cfg.Mode == ModeDryRun {
			slog.Info("would move duplicate", "file", fileName, "to", duplicatesFolderName+"/", "original", filepath.Base(original))
		} else {
			slog.Info("moved duplicate", "file", fileName, "to", duplicatesFolderName+"/", "original", filepath.Base(original))
		}
		stats.DuplicatesSkipped++
		return true, nil
	}

	slog.Warn("duplicate detected (processing anyway)", "file", fileName, "original", filepath.Base(original))
	return false, nil
}

// processGroup processes all files in a group
func processGroup(cfg *Config, ctx *executionContext, group fileGroup, stats *ProcessingStats, detector *DuplicateDetector, planner *movePlanner) error {
	// Create main folder (unless dry-run)
	if cfg.Mode != ModeDryRun {
		groupDir := filepath.Join(cfg.BasePath, group.folderName)
		if err := os.MkdirAll(groupDir, permDirectory); err != nil {
			return fmt.Errorf("failed to create folder %s: %w", groupDir, err)
		}
	}

	return processFiles(cfg, ctx, group.files, group.folderName, stats, detector, planner)
}

// processFiles moves files into folder, relative to the base path ("" for the base path itself)
func processFiles(cfg *Config, ctx *executionContext, files []FileMetadata, folder string, stats *ProcessingStats, detector *DuplicateDetector, planner *movePlanner) error {
	// Choose every destination before moving anything: pairing a RAW needs its companions still in place
	destinations := make([]string, len(files))
	for i, file := range files {
		destinations[i] = destinationFolder(cfg, ctx, file.FileInfo.Name(), folder)
	}

	moves := make([]fileMove, 0, len(files))
	for i, file := range files {
		fileName := file.FileInfo.Name()
		filePath := filepath.Join(cfg.BasePath, fileName)

		skip, err := handleDuplicate(cfg, detector, stats, planner, filePath, fileName, file.FileInfo.Size())
		if err != nil {
			return err
		}
		if skip {
			continue
		}

		if ctx.isPhoto(fileName) || ctx.isMovie(fileName) {
			moves = append(moves, fileMove{src: filePath, dir: destinations[i], name: fileName})
		}
	}

	moves = attachSidecars(ctx, moves, planner.sidecars)

	for _, move := range planner.plan(moves) {
		if err := move.execute(cfg.Mode == ModeDryRun); err != nil {
			if cfg.ContinueOnError {
				stats.AddError(err)
				slog.Error("failed to process file, continuing", "file", move.src, "error", err)
				continue
			}
			return err
		}
		if !isSidecar(move.src) {
			stats.ProcessedFiles++
		}
	}

	return nil
}

// collectSidecars lists the edit files of a folder by the photo they belong to
func collectSidecars(dir string) (map[string][]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory: %w", err)
	}

	sidecars := make(map[string][]string)
	for _, entry := range entries {
		if entry.Type().IsRegular() && isSidecar(entry.Name()) {
			key := photoKey(entry.Name())
			sidecars[key] = append(sidecars[key], filepath.Join(dir, entry.Name()))
		}
	}
	return sidecars, nil
}

// attachSidecars adds the edit files of the moved photos, to go next to the photo itself
// rather than into mov/ or raw/. Edit files whose photo is not moved stay where they are.
func attachSidecars(ctx *executionContext, moves []fileMove, sidecars map[string][]string) []fileMove {
	if len(sidecars) == 0 {
		return moves
	}

	photoDirs := make(map[string]string)
	for _, move := range moves {
		key := photoKey(move.name)
		if _, found := photoDirs[key]; !found || (ctx.isPhoto(move.name) && !ctx.isRaw(move.name)) {
			photoDirs[key] = move.dir
		}
	}

	for _, indexes := range groupByPhoto(moves) {
		key := photoKey(moves[indexes[0]].name)
		for _, sidecar := range sidecars[key] {
			moves = append(moves, fileMove{src: sidecar, dir: photoDirs[key], name: filepath.Base(sidecar)})
		}
		delete(sidecars, key)
	}

	return moves
}

// destinationFolder returns the folder a file goes to, including its mov/, raw/ or orphan/ subfolder
func destinationFolder(cfg *Config, ctx *executionContext, fileName, folder string) string {
	baseDir := filepath.Join(cfg.BasePath, folder)

	subfolderName, moveToSubfolder := mediaSubfolder(cfg, ctx, fileName)
	if !moveToSubfolder {
		return baseDir
	}

	if subfolderName == rawFolderName && cfg.SeparateOrphanRaw {
		if !isRawPaired(ctx, filepath.Join(cfg.BasePath, fileName), cfg.BasePath, baseDir) {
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

// isRawPaired checks if a RAW file has an associated JPEG or HEIC
// Searches in the source directory and optionally in the destination folder
// (since JPEG may have already been moved during processing)
func isRawPaired(ctx *executionContext, rawPath string, basePath string, destFolder string) bool {
	baseName := strings.TrimSuffix(filepath.Base(rawPath), filepath.Ext(rawPath))

	photoExtensions := ctx.photoSearchExtensions()

	// 1. Search in source folder (basePath)
	for _, ext := range photoExtensions {
		photoPath := filepath.Join(basePath, baseName+ext)
		if _, err := os.Stat(photoPath); err == nil {
			slog.Debug("found paired photo in source", "photo", photoPath, "raw", filepath.Base(rawPath))
			return true
		}
	}

	// 2. Search in destination folder (JPEG already moved)
	if destFolder != "" {
		for _, ext := range photoExtensions {
			photoPath := filepath.Join(destFolder, baseName+ext)
			if _, err := os.Stat(photoPath); err == nil {
				slog.Debug("found paired photo in destination", "photo", photoPath, "raw", filepath.Base(rawPath))
				return true
			}
		}
	}

	return false // Orphan
}
