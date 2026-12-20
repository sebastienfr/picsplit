package handler

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// Conflict resolution strategies
	conflictRename    = "rename"    // Keep both: add a suffix to the source file and its companions
	conflictSkip      = "skip"      // Leave the source file and its companions in place
	conflictOverwrite = "overwrite" // Overwrite target file
	conflictQuit      = "quit"      // Abort merge operation
)

// MergeConfig contains configuration for merge operation
//
//nolint:govet // Field alignment is less important than logical grouping
type MergeConfig struct {
	SourceFolders []string      // Source folders to merge (min 1)
	TargetFolder  string        // Destination folder
	Force         bool          // Do not ask on conflicts: keep both files, or a single copy when identical
	Mode          ExecutionMode // Execution mode: validate, dryrun, run (v2.8.0+)

	// Custom extensions (v2.5.0+)
	CustomPhotoExts []string // Additional photo extensions
	CustomVideoExts []string // Additional video extensions
	CustomRawExts   []string // Additional RAW extensions

	input io.Reader // Source of the answers to conflict prompts (default: os.Stdin)
}

// FileConflict represents a file conflict between source and target
type FileConflict struct {
	SourceInfo os.FileInfo
	TargetInfo os.FileInfo
	SourcePath string
	TargetPath string
}

// mergeStats tracks merge operation statistics
type mergeStats struct {
	filesProcessed   int
	filesMoved       int
	filesSkipped     int
	filesRenamed     int
	filesOverwritten int
	foldersDeleted   int
	conflicts        int
}

// isMediaFolderWithContext validates that a folder contains only media files and allowed subdirectories (mov/, raw/, orphan/)
// This prevents merging non-media folders (like GPS location folders or arbitrary directories)
func isMediaFolderWithContext(folderPath string, ctx *executionContext) error {
	entries, err := os.ReadDir(folderPath)
	if err != nil {
		return fmt.Errorf("failed to read folder %s: %w", folderPath, err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			// Only allow the subfolders that split creates
			dirName := strings.ToLower(entry.Name())
			if dirName != movFolderName && dirName != rawFolderName && dirName != orphanFolderName {
				return fmt.Errorf("folder %s contains non-media subdirectory: %s (only '%s', '%s' and '%s' subdirectories are allowed)", folderPath, entry.Name(), movFolderName, rawFolderName, orphanFolderName)
			}

			// Recursively validate subdirectories
			subPath := filepath.Join(folderPath, entry.Name())
			if err := isMediaFolderWithContext(subPath, ctx); err != nil {
				return err
			}
		} else {
			// Check if file is a media file using context; system files (.DS_Store…) stay behind
			if !ctx.isMediaFile(entry.Name()) && !isSidecar(entry.Name()) && !isSystemFile(entry.Name()) {
				return fmt.Errorf("folder %s contains non-media file: %s", folderPath, entry.Name())
			}
		}
	}

	return nil
}

// nearestExisting returns the closest existing ancestor of path (or path itself), with symlinks resolved
func nearestExisting(path string) (string, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("failed to resolve absolute path for %s: %w", path, err)
	}

	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return resolved, nil
		}
		parent := filepath.Dir(current)
		if !os.IsNotExist(err) || parent == current {
			return "", fmt.Errorf("failed to resolve %s: %w", path, err)
		}
		current = parent
	}
}

// isInside reports whether path is folder itself or lies below it. It compares
// file identities, because one folder can be spelled in several ways (case,
// Unicode normalization, symlinks).
func isInside(folder, path string) (bool, error) {
	folderInfo, err := os.Stat(folder)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cannot access folder %s: %w", folder, err)
	}

	current, err := nearestExisting(path)
	if err != nil {
		return false, err
	}

	for {
		info, err := os.Stat(current)
		if err != nil {
			return false, fmt.Errorf("cannot access folder %s: %w", current, err)
		}
		if os.SameFile(folderInfo, info) {
			return true, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return false, nil
		}
		current = parent
	}
}

// checkOverlap rejects sources and target that are the same folder or contain each other
func checkOverlap(sources []string, target string) error {
	targetInfo, targetErr := os.Stat(target)

	for _, source := range sources {
		sourceInfo, err := os.Stat(source)
		if err != nil {
			return fmt.Errorf("cannot access source folder %s: %w", source, err)
		}
		if targetErr == nil && os.SameFile(sourceInfo, targetInfo) {
			return fmt.Errorf("source and target are the same path: %s", source)
		}

		if inside, err := isInside(source, target); err != nil {
			return err
		} else if inside {
			return fmt.Errorf("target %s is inside source %s", target, source)
		}

		if inside, err := isInside(target, source); err != nil {
			return err
		} else if inside {
			return fmt.Errorf("source %s is inside target %s", source, target)
		}
	}

	for i, outer := range sources {
		for j, inner := range sources {
			if i == j {
				continue
			}
			if inside, err := isInside(outer, inner); err != nil {
				return err
			} else if inside {
				return fmt.Errorf("source folders overlap: %s contains %s", outer, inner)
			}
		}
	}

	return nil
}

// validateMergeFolders validates that folders can be merged
func validateMergeFolders(sources []string, target string, ctx *executionContext) error {
	// Check minimum arguments
	if len(sources) < 1 {
		return fmt.Errorf("merge requires at least 1 source folder")
	}

	// Check each source folder
	for _, source := range sources {
		// Check if folder exists
		info, err := os.Stat(source)
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("source folder does not exist: %s", source)
			}
			return fmt.Errorf("cannot access source folder %s: %w", source, err)
		}

		// Check if it's a directory
		if !info.IsDir() {
			return fmt.Errorf("source is not a directory: %s", source)
		}

		// Merging a symlink would leave the files where they are and only remove the link
		linkInfo, err := os.Lstat(filepath.Clean(source))
		if err != nil {
			return fmt.Errorf("cannot access source folder %s: %w", source, err)
		}
		if linkInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("source is a symlink, use the real folder instead: %s", source)
		}
	}

	if err := checkOverlap(sources, target); err != nil {
		return err
	}

	// Validate that folders contain only media files and allowed subdirectories
	for _, source := range sources {
		if err := isMediaFolderWithContext(source, ctx); err != nil {
			return fmt.Errorf("source folder is not a valid media folder: %w", err)
		}
	}

	// If target exists, verify it's a directory
	if info, err := os.Stat(target); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("target exists but is not a directory: %s", target)
		}
	}

	return nil
}

// collectFilesRecursive collects all files from a directory recursively, skipping symlinks and
// system files: .DS_Store belongs to its folder, and an AppleDouble file (._IMG_1.JPG) moves with its file
func collectFilesRecursive(rootDir string) ([]string, error) {
	var files []string

	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Skip symlinks (both file and directory symlinks)
		if d.Type()&os.ModeSymlink != 0 {
			slog.Warn("skipping symlink", "path", path)
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		// Skip directories, collect only files
		if !d.IsDir() && !isSystemFile(d.Name()) {
			files = append(files, path)
		}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to collect files from %s: %w", rootDir, err)
	}

	return files, nil
}

// findConflicts lists the files of a photo whose destination is already taken
func findConflicts(planner *movePlanner, photo []fileMove) ([]FileConflict, error) {
	var conflicts []FileConflict

	for _, move := range photo {
		holder, err := planner.occupant(move.src, move.dst())
		if err != nil {
			return nil, err
		}
		if holder == "" {
			continue
		}

		sourceInfo, err := os.Stat(move.src)
		if err != nil {
			return nil, fmt.Errorf("failed to stat source file %s: %w", move.src, err)
		}
		targetInfo, err := os.Lstat(holder)
		if err != nil {
			return nil, fmt.Errorf("cannot check target file %s: %w", holder, err)
		}
		conflicts = append(conflicts, FileConflict{
			SourcePath: move.src,
			SourceInfo: sourceInfo,
			TargetPath: holder,
			TargetInfo: targetInfo,
		})
	}

	return conflicts, nil
}

// sameContent reports whether every conflict is between two identical files
func sameContent(conflicts []FileConflict) bool {
	for _, c := range conflicts {
		if !c.SourceInfo.Mode().IsRegular() || !c.TargetInfo.Mode().IsRegular() || c.SourceInfo.Size() != c.TargetInfo.Size() {
			return false
		}
		sourceHash, err := sha256File(c.SourcePath)
		if err != nil {
			return false
		}
		targetHash, err := sha256File(c.TargetPath)
		if err != nil || sourceHash != targetHash {
			return false
		}
	}
	return true
}

// askUserConflictResolution asks how to resolve the conflicts of one photo (the photo and its companions)
// Returns: (resolution, applyToAll, error)
func askUserConflictResolution(reader *bufio.Reader, conflicts []FileConflict) (string, bool, error) {
	fmt.Fprintln(promptOutput)
	for _, conflict := range conflicts {
		fmt.Fprintf(promptOutput, "⚠️  Conflict detected: %s\n", filepath.Base(conflict.SourcePath))
		fmt.Fprintf(promptOutput, "   Source: %s (%d bytes)\n", conflict.SourcePath, conflict.SourceInfo.Size())
		fmt.Fprintf(promptOutput, "   Target: %s (%d bytes)\n", conflict.TargetPath, conflict.TargetInfo.Size())
	}
	fmt.Fprintln(promptOutput)
	fmt.Fprintln(promptOutput, "Choose action (it also applies to the RAW, video or edited version of the same photo):")
	fmt.Fprintln(promptOutput, "  [r] Rename source file (keep both)")
	fmt.Fprintln(promptOutput, "  [s] Skip this file (leave it in the source folder)")
	fmt.Fprintln(promptOutput, "  [o] Overwrite (the target version is lost)")
	fmt.Fprintln(promptOutput, "  [a] Apply to all remaining conflicts")
	fmt.Fprintln(promptOutput, "  [q] Quit merge operation")

	for {
		choice, err := readAnswer(reader, "Choice: ")
		if err != nil {
			return "", false, err
		}

		switch choice {
		case "q":
			return conflictQuit, false, nil
		case "a":
			action, err := readAnswer(reader, "Apply which action to all? [r/s/o]: ")
			if err != nil {
				return "", false, err
			}
			if resolution, ok := resolutionFor(action); ok {
				return resolution, true, nil
			}
		default:
			if resolution, ok := resolutionFor(choice); ok {
				return resolution, false, nil
			}
		}
		fmt.Fprintln(promptOutput, "Invalid choice, please try again.")
	}
}

func readAnswer(reader *bufio.Reader, prompt string) (string, error) {
	fmt.Fprint(promptOutput, prompt)
	input, err := reader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("failed to read user input: %w", err)
	}
	return strings.ToLower(strings.TrimSpace(input)), nil
}

func resolutionFor(choice string) (string, bool) {
	switch choice {
	case "r":
		return conflictRename, true
	case "s":
		return conflictSkip, true
	case "o":
		return conflictOverwrite, true
	default:
		return "", false
	}
}

// removeEmptyFolders removes root and its subfolders, deepest first, but only those that are really empty.
// Returns the number of files and symlinks left behind.
func removeEmptyFolders(root string) (int, error) {
	var folders []string
	remaining := 0

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			folders = append(folders, path)
		} else if !isSystemFile(d.Name()) {
			remaining++
		}
		return nil
	})
	if err != nil {
		return remaining, fmt.Errorf("failed to scan %s: %w", root, err)
	}

	for _, folder := range slices.Backward(folders) {
		removeSystemFilesOfEmptyFolder(folder)
		// os.Remove refuses a folder that is not empty, which is the safety net here
		if err := os.Remove(folder); err != nil && remaining == 0 {
			return remaining, fmt.Errorf("failed to remove folder %s: %w", folder, err)
		}
	}

	return remaining, nil
}

// removeSystemFilesOfEmptyFolder removes the system files (.DS_Store…) of a folder that holds nothing else
func removeSystemFilesOfEmptyFolder(folder string) {
	entries, err := os.ReadDir(folder)
	if err != nil || slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.IsDir() || !isSystemFile(e.Name()) }) {
		return
	}
	for _, entry := range entries {
		if err := os.Remove(filepath.Join(folder, entry.Name())); err != nil {
			slog.Debug("failed to remove system file", "file", entry.Name(), "error", err)
		}
	}
}

// onSameVolume tells whether a source and the target are on the same volume
var onSameVolume = sameVolume

// copiedToTarget reports whether the files of source must be copied to the target, on another volume
func copiedToTarget(source, target string) (bool, error) {
	targetVolume, err := nearestExisting(target)
	if err != nil {
		return false, err
	}
	same, err := onSameVolume(source, targetVolume)
	if err != nil {
		return false, err
	}
	return !same, nil
}

// replaceFile moves a file over the one already at its destination
func replaceFile(move fileMove) error {
	if err := os.MkdirAll(move.dir, permDirectory); err != nil {
		return fmt.Errorf("failed to create folder %s: %w", move.dir, err)
	}
	if move.copy {
		return moveAcrossVolumes(move.src, move.dst(), true)
	}
	if err := os.Rename(move.src, move.dst()); err != nil {
		return fmt.Errorf("failed to move %s to %s: %w", move.src, move.dst(), err)
	}
	return nil
}

// Merge merges multiple source folders into a target folder.
// It supports three execution modes:
//   - ModeValidate: Fast validation (checks folders, counts files, detects conflicts)
//   - ModeDryRun: Full simulation (shows what would be done without moving files)
//   - ModeRun: Real execution (default - actually moves files and deletes the emptied source folders)
//
//nolint:gocyclo // Complex conflict handling logic, acceptable for this use case
func Merge(cfg *MergeConfig) error {
	// Handle execution mode
	switch cfg.Mode {
	case ModeValidate:
		// Fast validation: check folders, count files, detect potential conflicts
		return validateMerge(cfg)

	case ModeDryRun:
		// Full simulation: process files but don't actually move them
		return mergeInternal(cfg)

	case ModeRun:
		// Real execution: move files and delete source folders
		return mergeInternal(cfg)

	default:
		return fmt.Errorf("invalid execution mode: %s", cfg.Mode)
	}
}

// MergeValidationReport holds the results of a fast merge validation
type MergeValidationReport struct {
	SourceFolders   []string
	TargetFolder    string
	TotalFiles      int
	TotalBytes      int64
	Conflicts       int
	SourceBreakdown map[string]int // Files per source folder
	Errors          []error
	Warnings        []string
}

// Print displays the merge validation report
func (r *MergeValidationReport) Print() {
	slog.Info("")
	slog.Info("=== Merge Validation Summary ===")

	// Sources
	slog.Info("source folders to merge", "count", len(r.SourceFolders))
	for i, src := range r.SourceFolders {
		fileCount := r.SourceBreakdown[src]
		slog.Info("source", "index", i+1, "path", src, "files", fileCount)
	}

	// Target
	slog.Info("target folder", "path", r.TargetFolder)

	// Files to merge
	slog.Info("total files to merge", "count", r.TotalFiles)
	slog.Info("estimated disk space", "size", FormatBytes(r.TotalBytes))

	// Conflicts
	if r.Conflicts > 0 {
		slog.Info("")
		slog.Warn("potential conflicts detected", "count", r.Conflicts)
		slog.Warn("→ Use --force to keep both files without asking, or resolve manually during merge")
	}

	// Errors
	if len(r.Errors) > 0 {
		slog.Info("")
		slog.Error("critical issues detected", "count", len(r.Errors))
		for _, err := range r.Errors {
			slog.Error(err.Error())
		}
	}

	// Warnings
	if len(r.Warnings) > 0 {
		slog.Info("")
		slog.Warn("warnings detected", "count", len(r.Warnings))
		for _, warning := range r.Warnings {
			slog.Warn(warning)
		}
	}

	// Final recommendation
	slog.Info("")
	if len(r.Errors) > 0 {
		slog.Warn("→ Fix critical issues before proceeding")
	} else {
		slog.Info("✓ No critical issues detected")
	}
	slog.Info("→ Run with --mode dryrun to simulate, or --mode run to execute")
}

// validateMerge performs fast validation of merge operation without processing files
func validateMerge(cfg *MergeConfig) error {
	// Create execution context with custom extensions
	tempCfg := &Config{
		CustomPhotoExts: cfg.CustomPhotoExts,
		CustomVideoExts: cfg.CustomVideoExts,
		CustomRawExts:   cfg.CustomRawExts,
	}

	ctx, err := newExecutionContext(tempCfg)
	if err != nil {
		return fmt.Errorf("failed to initialize extension context: %w", err)
	}

	// Validate configuration
	if err := validateMergeFolders(cfg.SourceFolders, cfg.TargetFolder, ctx); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	// Build validation report
	report := &MergeValidationReport{
		SourceFolders:   cfg.SourceFolders,
		TargetFolder:    cfg.TargetFolder,
		SourceBreakdown: make(map[string]int),
		Errors:          []error{},
		Warnings:        []string{},
	}

	// Collect files from all sources and detect conflicts. Names are compared without case,
	// like the default file systems of macOS and Windows do
	targetFiles := make(map[string]bool) // Track files already in target

	// Check if target exists and collect existing files
	if info, err := os.Stat(cfg.TargetFolder); err == nil && info.IsDir() {
		report.Warnings = append(report.Warnings,
			fmt.Sprintf("Target folder already exists: %s", cfg.TargetFolder))

		// Collect existing files in target
		existingFiles, err := collectFilesRecursive(cfg.TargetFolder)
		if err != nil {
			report.Errors = append(report.Errors,
				fmt.Errorf("failed to scan existing target folder: %w", err))
		} else {
			for _, file := range existingFiles {
				relPath, _ := filepath.Rel(cfg.TargetFolder, file)
				targetFiles[strings.ToLower(relPath)] = true
			}
		}
	}

	// Process each source folder
	for _, sourceFolder := range cfg.SourceFolders {
		if copied, err := copiedToTarget(sourceFolder, cfg.TargetFolder); err != nil {
			report.Errors = append(report.Errors, err)
		} else if copied {
			report.Warnings = append(report.Warnings, fmt.Sprintf(
				"Target on another volume than %s: each file will be copied, checked, then removed from the source (slower than a move)", sourceFolder))
		}

		files, err := collectFilesRecursive(sourceFolder)
		if err != nil {
			report.Errors = append(report.Errors,
				fmt.Errorf("failed to scan source folder %s: %w", sourceFolder, err))
			continue
		}

		report.SourceBreakdown[sourceFolder] = len(files)
		report.TotalFiles += len(files)

		// Calculate size and detect conflicts
		for _, file := range files {
			// Get file size
			if info, err := os.Stat(file); err == nil {
				report.TotalBytes += info.Size()
			}

			// Check for conflicts
			relPath, err := filepath.Rel(sourceFolder, file)
			if err != nil {
				continue
			}

			if key := strings.ToLower(relPath); targetFiles[key] {
				report.Conflicts++
			} else {
				targetFiles[key] = true
			}
		}
	}

	// Print report
	report.Print()

	// Return error if critical issues found
	if len(report.Errors) > 0 {
		return fmt.Errorf("validation found %d critical issue(s)", len(report.Errors))
	}

	return nil
}

// mergeInternal is the internal implementation of Merge
func mergeInternal(cfg *MergeConfig) error {
	// Create execution context with custom extensions
	tempCfg := &Config{
		CustomPhotoExts: cfg.CustomPhotoExts,
		CustomVideoExts: cfg.CustomVideoExts,
		CustomRawExts:   cfg.CustomRawExts,
	}

	ctx, err := newExecutionContext(tempCfg)
	if err != nil {
		return fmt.Errorf("failed to initialize extension context: %w", err)
	}

	// Validate configuration
	if err := validateMergeFolders(cfg.SourceFolders, cfg.TargetFolder, ctx); err != nil {
		return fmt.Errorf("validation failed: %w", err)
	}

	stats := &mergeStats{}
	planner := newMovePlanner()
	input := cfg.input
	if input == nil {
		input = os.Stdin
	}
	reader := bufio.NewReader(input)

	// Global conflict resolution mode (when "apply to all" is chosen)
	var globalResolution string
	applyToAll := false

	slog.Info("starting merge operation",
		"sources", cfg.SourceFolders,
		"target", cfg.TargetFolder)
	if cfg.Force {
		slog.Info("merge mode: FORCE", "keep_both", true)
	}
	if cfg.Mode == ModeDryRun {
		slog.Info("merge mode: DRY RUN", "simulation", true)
	}

	// Create target folder if it doesn't exist
	if cfg.Mode != ModeDryRun {
		if err := os.MkdirAll(cfg.TargetFolder, permDirectory); err != nil {
			return fmt.Errorf("failed to create target folder: %w", err)
		}
	} else {
		slog.Info("[DRY RUN] would create target folder", "folder", cfg.TargetFolder)
	}

	// Process each source folder
	for _, sourceFolder := range cfg.SourceFolders {
		slog.Info("processing source folder", "folder", sourceFolder)

		// Collect all files from source
		files, err := collectFilesRecursive(sourceFolder)
		if err != nil {
			return err
		}

		slog.Debug("files found in source", "count", len(files), "folder", sourceFolder)

		copied, err := copiedToTarget(sourceFolder, cfg.TargetFolder)
		if err != nil {
			return err
		}
		if copied {
			slog.Info("target on another volume: each file is copied, checked, then removed from the source", "source", sourceFolder)
		}

		moves := make([]fileMove, 0, len(files))
		for _, file := range files {
			relPath, err := filepath.Rel(sourceFolder, file)
			if err != nil {
				return fmt.Errorf("failed to calculate relative path: %w", err)
			}
			moves = append(moves, fileMove{
				src:  file,
				dir:  filepath.Join(cfg.TargetFolder, filepath.Dir(relPath)),
				name: filepath.Base(relPath),
				copy: copied,
			})
		}

		// Process photo by photo, so that a photo and its companions share the same fate
		for _, indexes := range groupByPhoto(moves) {
			photo := make([]fileMove, 0, len(indexes))
			for _, i := range indexes {
				photo = append(photo, moves[i])
			}
			stats.filesProcessed += len(photo)

			conflicts, err := findConflicts(planner, photo)
			if err != nil {
				return err
			}

			overwrite := false
			if len(conflicts) > 0 {
				stats.conflicts += len(conflicts)

				// Determine resolution strategy
				var resolution string
				switch {
				case cfg.Force && sameContent(conflicts):
					resolution = conflictOverwrite
				case cfg.Force:
					resolution = conflictRename
				case applyToAll:
					resolution = globalResolution
				case cfg.Mode == ModeDryRun:
					slog.Warn("[DRY RUN] conflict detected (would ask user)", "file", filepath.Base(conflicts[0].SourcePath))
					resolution = conflictSkip
				default:
					resolution, applyToAll, err = askUserConflictResolution(reader, conflicts)
					if err != nil {
						return err
					}
					if applyToAll {
						globalResolution = resolution
						slog.Info("applying resolution to all remaining conflicts", "resolution", resolution)
					}
				}

				switch resolution {
				case conflictQuit:
					return fmt.Errorf("merge canceled by user")
				case conflictSkip:
					stats.filesSkipped += len(photo)
					slog.Info("skipping file (left in source folder)", "file", conflicts[0].SourcePath, "files", len(photo))
					continue
				case conflictRename:
					photo = planner.plan(photo)
					stats.filesRenamed += len(photo)
				case conflictOverwrite:
					overwrite = true
					stats.filesOverwritten += len(conflicts)
				}
			}

			for _, move := range photo {
				planner.claim(move)
				if overwrite && cfg.Mode != ModeDryRun {
					slog.Info("overwriting target", "file", move.dst())
					err = replaceFile(move)
				} else {
					err = move.execute(cfg.Mode == ModeDryRun)
				}
				if err != nil {
					return err
				}
				if cfg.Mode != ModeDryRun {
					stats.filesMoved++
				}
			}
		}

		// Cleanup source folder after processing all files
		if cfg.Mode == ModeDryRun {
			slog.Info("[DRY RUN] would delete source folder if nothing is left in it", "folder", sourceFolder)
		} else {
			// Files that were skipped, or that appeared meanwhile, must survive
			remaining, err := removeEmptyFolders(sourceFolder)
			switch {
			case err != nil:
				slog.Warn("failed to remove source folder", "folder", sourceFolder, "error", err)
			case remaining > 0:
				slog.Warn("source folder kept, it still contains files", "folder", sourceFolder, "files", remaining)
			default:
				stats.foldersDeleted++
				slog.Info("deleted source folder", "folder", sourceFolder)
			}
		}
	}

	// Print summary
	slog.Info("")
	slog.Info("=== Merge Summary ===")
	slog.Info("merge statistics",
		"files_processed", stats.filesProcessed,
		"files_moved", stats.filesMoved)
	if stats.conflicts > 0 {
		slog.Info("conflicts detected",
			"total", stats.conflicts,
			"renamed", stats.filesRenamed,
			"skipped", stats.filesSkipped,
			"overwritten", stats.filesOverwritten)
	}
	slog.Info("cleanup completed",
		"folders_deleted", stats.foldersDeleted,
		"target_folder", cfg.TargetFolder)

	if cfg.Mode == ModeDryRun {
		slog.Info("DRY RUN completed - no files were actually moved")
	}

	return nil
}
