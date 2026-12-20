package handler

import (
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// fileGroup represents a group of files detected as an event
type fileGroup struct {
	folderName string
	firstFile  FileMetadata
	files      []FileMetadata
	existing   []FileMetadata // files already sorted in folderName, which are not moved
}

// libraryExtensions mark folders that applications manage as a whole: never sorted
var libraryExtensions = map[string]bool{
	".photoslibrary": true, // Photos
	".photolibrary":  true, // iPhoto
	".aplibrary":     true, // Aperture
	".lrdata":        true, // Lightroom previews
	".lrlibrary":     true, // Lightroom
	".app":           true,
	".bundle":        true,
}

// sourceFile is a file of one of the folders to sort
type sourceFile struct {
	dir   string
	entry os.DirEntry
}

// sourceFiles lists the files of basePath and of its subfolders to sort, without system files
// and symbolic links, see isSourceFolder
func sourceFiles(basePath string) ([]sourceFile, error) {
	var files []sourceFile
	folders := []string{basePath}
	for i := 0; i < len(folders); i++ {
		entries, err := os.ReadDir(folders[i])
		if err != nil {
			if i == 0 {
				return nil, fmt.Errorf("failed to read directory: %w", err)
			}
			slog.Warn("failed to read folder, its files are not sorted", "folder", folders[i], "error", err)
			continue
		}

		for _, entry := range entries {
			path := filepath.Join(folders[i], entry.Name())
			switch {
			case entry.IsDir():
				if isSourceFolder(path) {
					folders = append(folders, path)
				}
			case entry.Type()&os.ModeSymlink == 0 && !isSystemFile(entry.Name()):
				files = append(files, sourceFile{dir: folders[i], entry: entry})
			}
		}
	}
	return files, nil
}

// isSourceFolder reports whether the files of a subfolder are sorted. Left out: hidden folders,
// application libraries, and what picsplit creates: dated folders, mov/, raw/, orphan/,
// duplicates/, and the location folders of --gps, which hold dated folders.
func isSourceFolder(path string) bool {
	name := filepath.Base(path)
	if strings.HasPrefix(name, ".") || isDateFormattedName(name) || isSpecialFolder(name) ||
		name == duplicatesFolderName || name == noLocationFolderName || libraryExtensions[strings.ToLower(filepath.Ext(name))] {
		return false
	}

	entries, err := os.ReadDir(path)
	if err != nil {
		return true // reported when its files are listed
	}
	for _, entry := range entries {
		if entry.IsDir() && isDateFormattedName(entry.Name()) {
			slog.Info("skipping a folder already sorted", "folder", path)
			return false
		}
	}
	return true
}

// collectMediaFilesWithMetadata retrieves all media files with their EXIF/video metadata,
// from the base path and its subfolders, and counts by extension the files left in place
func collectMediaFilesWithMetadata(cfg *Config, ctx *executionContext) ([]FileMetadata, map[string]int, error) {
	files, err := sourceFiles(cfg.BasePath)
	if err != nil {
		return nil, nil, err
	}

	mediaFiles := make([]FileMetadata, 0, len(files))
	var exifFailCount int
	skipped := make(map[string]int) // extension → files left in place

	for _, file := range files {
		entry := file.entry

		info, err := entry.Info()
		if err != nil {
			slog.Warn("failed to get file info", "file", entry.Name(), "error", err)
			continue
		}

		if !ctx.isPhoto(info.Name()) && !ctx.isMovie(info.Name()) {
			slog.Debug("skipping file with unknown extension", "file", info.Name())
			if !isSidecar(info.Name()) {
				skipped[strings.ToLower(filepath.Ext(info.Name()))]++
			}
			continue
		}

		filePath := filepath.Join(file.dir, info.Name())
		if info.Size() == 0 {
			slog.Warn("empty file, probably an incomplete copy", "file", filePath)
		}

		// Extract metadata (EXIF/video)
		var metadata *FileMetadata
		if cfg.UseEXIF {
			metadata, err = ExtractMetadata(ctx, filePath, info)
			if err != nil || metadata.Source == DateSourceModTime {
				slog.Debug("failed to extract metadata, using ModTime", "file", info.Name())
				exifFailCount++
			}
		} else {
			// Mode without EXIF: use ModTime directly
			metadata = &FileMetadata{
				FileInfo: info,
				DateTime: fileTime(info),
				GPS:      nil,
				Source:   DateSourceModTime,
				path:     filePath,
			}
		}

		if metadata != nil {
			mediaFiles = append(mediaFiles, *metadata)
		}
	}

	// Selective fallback: files without EXIF use ModTime, others keep their extracted metadata
	// GPS coordinates are preserved even when DateTime falls back to ModTime
	if cfg.UseEXIF && exifFailCount > 0 {
		slog.Warn("files used ModTime fallback",
			"count", exifFailCount,
			"reason", "EXIF metadata unavailable or corrupted")
		// Each file keeps its individually extracted metadata (DateTime and GPS)
		// No global reset - this allows GPS clustering to work with mixed file sets
	}

	return mediaFiles, skipped, nil
}

// maxListedFiles bounds the file names listed in a warning
const maxListedFiles = 10

// reportSkippedFiles warns about files left in place because of their extension
func reportSkippedFiles(skipped map[string]int) {
	if len(skipped) == 0 {
		return
	}
	extensions := slices.Sorted(maps.Keys(skipped))
	counts := make([]string, 0, len(extensions))
	total := 0
	for _, ext := range extensions {
		name := ext
		if name == "" {
			name = "(none)"
		}
		counts = append(counts, fmt.Sprintf("%s: %d", name, skipped[ext]))
		total += skipped[ext]
	}
	slog.Warn("files left in place, their extension is not a known photo or video",
		"count", total,
		"extensions", strings.Join(counts, ", "),
		"hint", "add an extension with --photo-ext, --video-ext or --raw-ext")
}

// sortFilesByDateTime sorts files by ascending date/time (EXIF or ModTime)
func sortFilesByDateTime(files []FileMetadata) {
	sort.Slice(files, func(i, j int) bool {
		// Same date: the original comes before its copies ("IMG_1.JPG" before "IMG_1 (1).JPG"
		// or "IMG_1 2.JPG"), so that duplicate detection keeps the original
		if files[i].DateTime.Equal(files[j].DateTime) {
			nameI, nameJ := files[i].FileInfo.Name(), files[j].FileInfo.Name()
			stemI := strings.TrimSuffix(nameI, filepath.Ext(nameI))
			stemJ := strings.TrimSuffix(nameJ, filepath.Ext(nameJ))
			if stemI != stemJ {
				return stemI < stemJ
			}
			return nameI < nameJ
		}
		return files[i].DateTime.Before(files[j].DateTime)
	})
}

// groupFilesByGaps groups files by time gaps
// A new group starts when gap > delta
func groupFilesByGaps(files []FileMetadata, delta time.Duration) []fileGroup {
	if len(files) == 0 {
		return nil
	}

	var groups []fileGroup

	currentGroup := fileGroup{
		files:     []FileMetadata{files[0]},
		firstFile: files[0],
	}

	for i := 1; i < len(files); i++ {
		gap := files[i].DateTime.Sub(files[i-1].DateTime)

		if gap <= delta {
			// Acceptable gap, continue the group
			currentGroup.files = append(currentGroup.files, files[i])
		} else {
			// Gap too large, finalize current group
			slog.Debug("gap exceeds delta, creating new group",
				"prev_file", files[i-1].FileInfo.Name(),
				"prev_time", files[i-1].DateTime,
				"curr_file", files[i].FileInfo.Name(),
				"curr_time", files[i].DateTime,
				"gap", gap,
				"delta", delta)
			currentGroup.folderName = currentGroup.firstFile.DateTime.Format(dateFormatPattern)
			groups = append(groups, currentGroup)

			// Start new group
			currentGroup = fileGroup{
				files:     []FileMetadata{files[i]},
				firstFile: files[i],
			}
		}
	}

	// Add last group
	currentGroup.folderName = currentGroup.firstFile.DateTime.Format(dateFormatPattern)
	groups = append(groups, currentGroup)

	return groups
}
