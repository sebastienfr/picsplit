package handler

import (
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// existingEventLookBack bounds how long before the oldest new file a dated folder may start
// and still be joined: an event rarely lasts longer without a gap of more than delta
const existingEventLookBack = 48 * time.Hour

// existingEventFiles returns the files of the dated folders that new files could join, each
// marked with its folder. Only files dated from their metadata are kept: a file date could
// stretch an event far beyond its real span.
func existingEventFiles(cfg *Config, ctx *executionContext, newFiles []FileMetadata) []FileMetadata {
	if len(newFiles) == 0 {
		return nil
	}
	oldest, newest := newFiles[0].DateTime, newFiles[0].DateTime
	for _, f := range newFiles {
		oldest = minTime(oldest, f.DateTime)
		newest = maxTime(newest, f.DateTime)
	}

	entries, err := os.ReadDir(cfg.BasePath)
	if err != nil {
		slog.Warn("failed to read sorted folders", "path", cfg.BasePath, "error", err)
		return nil
	}

	var existing []FileMetadata
	for _, entry := range entries {
		if !entry.IsDir() || !isDateFormattedName(entry.Name()) {
			continue
		}
		start, err := time.ParseInLocation(dateFormatPattern, entry.Name(), time.Local)
		if err != nil || start.Before(oldest.Add(-existingEventLookBack)) || start.After(newest.Add(cfg.Delta)) {
			continue
		}

		folder := filepath.Join(cfg.BasePath, entry.Name())
		for _, dir := range []string{folder, filepath.Join(folder, movFolderName), filepath.Join(folder, rawFolderName), filepath.Join(folder, orphanFolderName)} {
			existing = append(existing, datedMediaFiles(ctx, dir, entry.Name())...)
		}
	}
	return existing
}

// datedMediaFiles returns the media files of dir that have a metadata date, marked with folder
func datedMediaFiles(ctx *executionContext, dir, folder string) []FileMetadata {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var files []FileMetadata
	for _, entry := range entries {
		if !entry.Type().IsRegular() || isSystemFile(entry.Name()) || !ctx.isMediaFile(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		md, err := ExtractMetadata(ctx, filepath.Join(dir, entry.Name()), info)
		if err != nil || md.Source == DateSourceModTime {
			continue
		}
		md.existingFolder = folder
		files = append(files, *md)
	}
	return files
}

// joinExistingEvents sends each group that contains files of a dated folder to that folder,
// keeping those files apart as fixed points: they are not moved
func joinExistingEvents(groups []fileGroup) []fileGroup {
	joined := make([]fileGroup, 0, len(groups))
	for _, group := range groups {
		var toSort, existing []FileMetadata
		for _, f := range group.files {
			if f.existingFolder != "" {
				existing = append(existing, f)
			} else {
				toSort = append(toSort, f)
			}
		}
		if len(toSort) == 0 {
			continue
		}

		group.files, group.existing = toSort, existing
		if len(existing) > 0 {
			// Files are sorted by date: the first one belongs to the earliest folder
			group.folderName = existing[0].existingFolder
			slog.Info("joining an existing event", "folder", group.folderName, "files", len(toSort))
		}
		joined = append(joined, group)
	}
	return joined
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
