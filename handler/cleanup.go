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

// List of system directories to protect
var protectedDirs = []string{
	".git",
	".svn",
	".hg",
	"node_modules",
}

// List of system files to ignore (don't count as "content")
var ignoredFiles = []string{
	".DS_Store",   // macOS
	"Thumbs.db",   // Windows
	"desktop.ini", // Windows
	"._.DS_Store", // macOS AppleDouble
}

// appleDoublePrefix starts the names of the files where macOS keeps the attributes of a file
// on volumes that cannot store them (exFAT, FAT, network shares)
const appleDoublePrefix = "._"

// isSystemFile reports files that are neither media nor user content
func isSystemFile(name string) bool {
	return strings.HasPrefix(name, appleDoublePrefix) || isIgnoredFile(name, ignoredFiles)
}

// CleanupResult contains the cleanup results
type CleanupResult struct {
	RemovedDirs []string
	FailedDirs  map[string]error
}

// CleanupEmptyDirs recursively removes empty directories
// using a bottom-up traversal (post-order traversal).
//
// Parameters:
//   - rootPath: The root path from which to search for empty directories
//   - mode: The execution mode (ModeValidate, ModeDryRun, ModeRun)
//   - force: If true, removes without confirmation. If false, asks for confirmation in Run mode
//   - customIgnoredFiles: List of additional files to ignore (in addition to default system files)
//
// Returns:
//   - CleanupResult containing the list of removed directories and errors
//   - error if a fatal error occurs
func CleanupEmptyDirs(rootPath string, mode ExecutionMode, force bool, customIgnoredFiles []string) (*CleanupResult, error) {
	result := &CleanupResult{
		RemovedDirs: []string{},
		FailedDirs:  make(map[string]error),
	}

	// Validate mode does not perform cleanup
	if mode == ModeValidate {
		slog.Debug("skipping cleanup in validate mode")
		return result, nil
	}

	// A link to the folder is cleaned like the folder: WalkDir does not follow its root
	if info, err := os.Lstat(rootPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(rootPath); err == nil {
			rootPath = resolved
		}
	}

	// Combine default ignored files with user's custom list
	allIgnoredFiles := append([]string{}, ignoredFiles...)
	allIgnoredFiles = append(allIgnoredFiles, customIgnoredFiles...)

	if len(customIgnoredFiles) > 0 {
		slog.Debug("using custom ignored files for cleanup", "files", customIgnoredFiles)
	}

	// Single-pass bottom-up approach: collect all directories depth-first,
	// then process in reverse order (deepest first). Removing a child before
	// checking the parent naturally makes parents eligible in the same pass.
	var allDirs []string

	err := filepath.WalkDir(rootPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			slog.Warn("failed to access path during cleanup", "path", path, "error", err)
			return nil
		}

		if !d.IsDir() {
			return nil
		}

		if path == rootPath {
			return nil
		}

		// Skip symlink directories to avoid following links outside the tree
		if d.Type()&os.ModeSymlink != 0 {
			slog.Warn("skipping symlink directory during cleanup", "path", path)
			return fs.SkipDir
		}

		if isProtectedDir(path) || strings.HasPrefix(d.Name(), ".") || libraryExtensions[strings.ToLower(filepath.Ext(d.Name()))] {
			slog.Debug("skipping protected directory", "path", path)
			return fs.SkipDir
		}

		allDirs = append(allDirs, path)
		return nil
	})

	if err != nil {
		return result, fmt.Errorf("failed to walk directory tree: %w", err)
	}

	// Plan every removal, deepest first: a folder that only holds folders planned for removal
	// is removed too, so the confirmation and the dry run list exactly what goes
	var emptyDirs []string
	planned := make(map[string]bool)
	for _, dir := range slices.Backward(allDirs) {
		empty, checkErr := isDirEmptyAfter(dir, allIgnoredFiles, planned)
		if checkErr != nil {
			slog.Warn("failed to check if directory is empty", "path", dir, "error", checkErr)
			result.FailedDirs[dir] = checkErr
			continue
		}
		if empty {
			planned[dir] = true
			emptyDirs = append(emptyDirs, dir)
		}
	}

	if len(emptyDirs) == 0 {
		return result, nil
	}

	// In Run mode without force, ask confirmation
	if mode == ModeRun && !force {
		if !askConfirmation(emptyDirs) {
			slog.Info("cleanup cancelled by user")
			return result, nil
		}
	}

	// Remove the planned directories, deepest first; a file added meanwhile keeps its folder
	for _, dir := range emptyDirs {
		if mode == ModeRun {
			if empty, checkErr := isDirEmptyWithIgnored(dir, allIgnoredFiles); checkErr != nil || !empty {
				continue
			}
		}

		if mode == ModeDryRun {
			slog.Info("would remove empty directory", "path", dir)
			result.RemovedDirs = append(result.RemovedDirs, dir)
		} else {
			if err := removeIgnoredFiles(dir, allIgnoredFiles); err != nil {
				slog.Warn("failed to remove ignored files", "path", dir, "error", err)
			}

			if err := os.Remove(dir); err != nil {
				slog.Warn("failed to remove empty directory", "path", dir, "error", err)
				result.FailedDirs[dir] = err
			} else {
				slog.Info("removed empty directory", "path", dir)
				result.RemovedDirs = append(result.RemovedDirs, dir)
			}
		}
	}

	return result, nil
}

// isDirEmpty checks if a directory is empty
// Ignores default system files (.DS_Store, Thumbs.db, etc.)
func isDirEmpty(path string) (bool, error) {
	return isDirEmptyWithIgnored(path, ignoredFiles)
}

// isDirEmptyWithIgnored checks if a directory is empty ignoring certain files
func isDirEmptyWithIgnored(path string, ignoredFilesList []string) (bool, error) {
	return isDirEmptyAfter(path, ignoredFilesList, nil)
}

// isDirEmptyAfter checks if a directory only holds ignored files and directories in removed
func isDirEmptyAfter(path string, ignoredFilesList []string, removed map[string]bool) (bool, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, fmt.Errorf("failed to read directory: %w", err)
	}

	// Count only non-ignored files/directories
	realCount := 0
	for _, entry := range entries {
		// Ignore specified files
		if !entry.IsDir() && isIgnoredFile(entry.Name(), ignoredFilesList) {
			continue
		}
		if entry.IsDir() && removed[filepath.Join(path, entry.Name())] {
			continue
		}
		realCount++
	}

	return realCount == 0, nil
}

// isIgnoredFile checks if a file should be ignored
func isIgnoredFile(name string, ignoredFilesList []string) bool {
	return slices.Contains(ignoredFilesList, name)
}

// removeIgnoredFiles removes all ignored files from a directory
func removeIgnoredFiles(dirPath string, ignoredFilesList []string) error {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return fmt.Errorf("failed to read directory: %w", err)
	}

	for _, entry := range entries {
		// Skip directories
		if entry.IsDir() {
			continue
		}

		// Check if file should be removed (is ignored)
		if isIgnoredFile(entry.Name(), ignoredFilesList) {
			filePath := filepath.Join(dirPath, entry.Name())
			if err := os.Remove(filePath); err != nil {
				slog.Debug("failed to remove ignored file", "path", filePath, "error", err)
				// Continue anyway, not critical
			} else {
				slog.Debug("removed ignored file", "path", filePath)
			}
		}
	}

	return nil
}

// isProtectedDir checks if the path contains a protected directory
func isProtectedDir(path string) bool {
	for _, protected := range protectedDirs {
		if strings.Contains(path, string(filepath.Separator)+protected) ||
			strings.HasSuffix(path, string(filepath.Separator)+protected) {
			return true
		}
	}
	return false
}

// promptOutput receives the questions asked to the user: stderr, so that they still show
// when the logs on stdout are redirected to a file
var promptOutput io.Writer = os.Stderr

// askConfirmation asks user confirmation to remove empty directories
// Returns true if user confirms, false otherwise
func askConfirmation(emptyDirs []string) bool {
	if len(emptyDirs) == 0 {
		return false
	}

	fmt.Fprintln(promptOutput)
	slog.Warn("found empty directories",
		"count", len(emptyDirs),
		"action", "will be removed if confirmed")

	// Display directories (max 10)
	displayCount := min(len(emptyDirs), 10)

	fmt.Fprintln(promptOutput, "\nEmpty directories to remove:")
	for i := range displayCount {
		fmt.Fprintf(promptOutput, "  - %s\n", emptyDirs[i])
	}
	if len(emptyDirs) > 10 {
		fmt.Fprintf(promptOutput, "  ... and %d more\n", len(emptyDirs)-10)
	}

	fmt.Fprint(promptOutput, "\nDo you want to remove these empty directories? [y/o/N]: ")
	reader := bufio.NewReader(os.Stdin)
	response, err := reader.ReadString('\n')
	if err != nil {
		slog.Warn("failed to read confirmation", "error", err)
		return false
	}

	response = strings.ToLower(strings.TrimSpace(response))
	// Accept: y, yes, o, oui (case insensitive)
	// Reject: n, no, non, or anything else
	return response == "y" || response == "yes" || response == "o" || response == "oui"
}
