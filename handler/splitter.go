package handler

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"time"

	"github.com/schollz/progressbar/v3"
)

const (
	// Folder configuration
	movFolderName        = "mov"
	rawFolderName        = "raw"
	orphanFolderName     = "orphan"
	duplicatesFolderName = "duplicates"
	dateFormatPattern    = "2006 - 0102 - 1504"
)

var (
	// Custom errors
	ErrNotDirectory = errors.New("path is not a directory")
	ErrInvalidDelta = errors.New("delta must be positive")
)

// Split is the main function that moves files to dated folders according to configuration
func Split(cfg *Config) error {
	// Validate configuration
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	// Handle execution modes
	switch cfg.Mode {
	case ModeValidate:
		// Fast validation without EXIF extraction
		report, err := Validate(cfg)
		if err != nil {
			return err
		}
		report.Print()
		if report.HasCriticalErrors() {
			return fmt.Errorf("validation found %d critical error(s)", report.CriticalErrorCount())
		}
		return nil

	case ModeDryRun, ModeRun:
		// Continue with split processing
		return splitInternal(cfg)

	default:
		return fmt.Errorf("unknown execution mode: %v", cfg.Mode)
	}
}

// nameLocations names the folder of each location: the folder of an earlier run within the
// radius, else its coordinates, followed by the place name with geocoding
func nameLocations(cfg *Config, clusters []LocationCluster) []string {
	existing := existingLocationFolders(cfg.BasePath)
	geocodingSvc := NewGeocodingService()
	var geocodingBar *progressbar.ProgressBar
	if cfg.GPSUseGeocoding && len(clusters) > 0 {
		geocodingBar = createProgressBar(len(clusters), "Geocoding locations", cfg.LogLevel, cfg.LogFormat)
	}

	names := make([]string, len(clusters))
	for i, cluster := range clusters {
		if name, found := nearestLocationFolder(existing, cluster.Centroid, cfg.GPSRadius); found {
			names[i] = name
		} else {
			names[i] = geocodingSvc.ReverseGeocode(cluster.Centroid.Lat, cluster.Centroid.Lon, cfg.GPSUseGeocoding)
		}
		if geocodingBar != nil {
			_ = geocodingBar.Add(1)
		}
	}

	if n := geocodingSvc.Unresolved(); n > 0 {
		slog.Warn("locations named by their coordinates only: the geocoding services did not answer", "count", n)
	}
	return names
}

// finalizeProcessing handles cleanup of empty directories and prints the processing summary.
// Used as a deferred call in both splitInternal and refreshOrphanRAW.
func finalizeProcessing(cfg *Config, stats *ProcessingStats, succeeded bool) {
	if cfg.CleanupEmptyDirs && cfg.Mode != ModeValidate && !succeeded {
		slog.Warn("empty directories not cleaned up: the run did not complete")
	} else if cfg.CleanupEmptyDirs && cfg.Mode != ModeValidate {
		slog.Info("cleaning up empty directories", "path", cfg.BasePath)
		result, err := CleanupEmptyDirs(cfg.BasePath, cfg.Mode, cfg.Force, cfg.CleanupIgnore)
		if err != nil {
			slog.Warn("cleanup failed", "error", err)
		} else {
			stats.EmptyDirsRemoved = result.RemovedDirs
			for path, cleanupErr := range result.FailedDirs {
				stats.EmptyDirsFailed[path] = cleanupErr.Error()
			}
		}
	}

	stats.EndTime = time.Now()
	stats.PrintSummary(cfg.Mode == ModeDryRun)
}

// splitInternal is the internal implementation of Split
func splitInternal(cfg *Config) (err error) {
	// Create execution context with custom extensions
	ctx, err := newExecutionContext(cfg)
	if err != nil {
		return fmt.Errorf("failed to initialize extension context: %w", err)
	}

	// 1. Collect media files with metadata
	mediaFiles, skipped, err := collectMediaFilesWithMetadata(cfg, ctx)
	if err != nil {
		return fmt.Errorf("failed to collect media files: %w", err)
	}

	// An already sorted folder: refresh the orphan RAW files of its dated folders,
	// then sort the files added since, if any
	if cfg.SeparateOrphanRaw && isOrganizedFolder(cfg.BasePath) {
		absPath, _ := filepath.Abs(cfg.BasePath)
		if len(mediaFiles) == 0 || isDateFormattedName(filepath.Base(absPath)) {
			slog.Info("detected organized folder - running orphan refresh mode")
			return refreshOrphanRAW(cfg, ctx)
		}
		slog.Info("detected organized folder - refreshing orphan RAW files, then sorting the files at the root",
			"files_at_root", len(mediaFiles))
		if err := refreshOrganizedFolders(cfg, ctx, NewProcessingStats()); err != nil {
			return err
		}
	}

	// Files left in place are reported after the summary, where they are seen
	planner := newMovePlanner()
	var unownedSidecars []string
	defer func() {
		reportSkippedFiles(skipped)
		reportSidecarsLeft(cfg.BasePath, unownedSidecars, planner.sidecars)
	}()

	// Statistics first: the summary and the cleanup also follow a run with nothing to sort
	stats := NewProcessingStats()
	stats.TotalFiles = len(mediaFiles)
	defer func() { finalizeProcessing(cfg, stats, err == nil) }()

	if len(mediaFiles) == 0 {
		slog.Info("no media files found")
		return nil
	}

	slog.Info("media files collected", "count", len(mediaFiles))

	// Create duplicate detector if enabled
	detector := NewDuplicateDetector(cfg.DetectDuplicates)

	// Count file types and ModTime fallback
	// AND pre-fill duplicate detector by size
	for _, mf := range mediaFiles {
		fileName := mf.FileInfo.Name()
		if ctx.isPhoto(fileName) {
			if ctx.isRaw(fileName) {
				stats.RawCount++
			} else {
				stats.PhotoCount++
			}
		} else if ctx.isMovie(fileName) {
			stats.VideoCount++
		}

		// Track ModTime fallback, unless EXIF is turned off
		if cfg.UseEXIF && mf.Source == DateSourceModTime {
			stats.ModTimeFallbackCount++
			stats.ModTimeFallbackFiles = append(stats.ModTimeFallbackFiles, relativeTo(cfg.BasePath, mf.sourcePath(cfg.BasePath)))
			if mf.DateTime.After(stats.StartTime.Add(-recentCopyWindow)) {
				stats.ModTimeRecentCount++
			}
		}

		// Add to size pre-filtering (duplicates optimization)
		if cfg.DetectDuplicates {
			detector.AddFile(mf.sourcePath(cfg.BasePath), mf.FileInfo.Size())
		}
	}

	// Edit files are assigned first, so that they also follow a duplicate set aside
	if planner.sidecars, unownedSidecars, err = assignSidecars(cfg.BasePath, mediaFiles); err != nil {
		return err
	}

	if cfg.DetectDuplicates {
		registerSortedFiles(cfg, ctx, detector, mediaFiles)
		if mediaFiles, err = setAsideDuplicates(cfg, ctx, detector, stats, planner, mediaFiles); err != nil {
			return err
		}
	}

	var groups []fileGroup

	// 2. GPS clustering mode or classic time-based mode
	if cfg.UseGPS {
		// Log GPS coverage analysis
		var filesWithGPSCount int
		for _, mf := range mediaFiles {
			if mf.GPS != nil {
				filesWithGPSCount++
			}
		}

		gpsPercentage := 0.0
		if len(mediaFiles) > 0 {
			gpsPercentage = float64(filesWithGPSCount) / float64(len(mediaFiles)) * 100
		}

		slog.Info("GPS coverage analysis",
			"files_with_gps", filesWithGPSCount,
			"total_files", len(mediaFiles),
			"coverage_pct", fmt.Sprintf("%.1f%%", gpsPercentage))

		// GPS clustering: location FIRST, then time within each location
		locationClusters, filesWithoutGPS := ClusterByLocation(mediaFiles, cfg.GPSRadius)

		slog.Info("GPS clustering completed",
			"location_clusters", len(locationClusters),
			"files_without_gps", len(filesWithoutGPS))

		locationNames := nameLocations(cfg, locationClusters)

		for i, cluster := range locationClusters {
			locationName := locationNames[i]

			slog.Debug("processing location cluster", "location", locationName, "files", len(cluster.Files))

			// Group by time within this location
			timeGroups := GroupLocationByTime(cluster, cfg.Delta)
			slog.Debug("location split into time groups", "location", locationName, "time_groups", len(timeGroups))

			// Create fileGroup for each time group
			for _, timeGroup := range timeGroups {
				if len(timeGroup) == 0 {
					continue
				}

				folderName := filepath.Join(locationName, timeGroup[0].DateTime.Format(dateFormatPattern))
				groups = append(groups, fileGroup{
					folderName: folderName,
					firstFile:  timeGroup[0],
					files:      timeGroup,
				})
			}
		}

		// Process files without GPS
		if len(filesWithoutGPS) > 0 {
			// Sort and group by time
			sortFilesByDateTime(filesWithoutGPS)
			noGPSGroups := groupFilesByGaps(filesWithoutGPS, cfg.Delta)

			// If location clusters exist, create "NoLocation" subfolder
			// Otherwise, put directly at root (no need for segregation)
			prefix := ""
			if len(locationClusters) > 0 {
				prefix = GetNoLocationFolderName()
				slog.Info("processing files without GPS in folder",
					"count", len(filesWithoutGPS),
					"folder", prefix)
			} else {
				slog.Info("processing files without GPS at root (no location clusters)",
					"count", len(filesWithoutGPS))
			}

			for _, noGPSGroup := range noGPSGroups {
				folderName := noGPSGroup.folderName
				if prefix != "" {
					folderName = filepath.Join(prefix, folderName)
				}
				groups = append(groups, fileGroup{
					folderName: folderName,
					firstFile:  noGPSGroup.firstFile,
					files:      noGPSGroup.files,
				})
			}
		}
	} else {
		// Classic time-based mode: files of an event already sorted join its folder
		existing := existingEventFiles(cfg, ctx, mediaFiles)
		timeline := append(slices.Clone(mediaFiles), existing...)
		sortFilesByDateTime(timeline)
		groups = joinExistingEvents(groupFilesByGaps(timeline, cfg.Delta))
	}

	slog.Info("event groups detected",
		"count", len(groups),
		"delta", cfg.Delta)

	// 3. Filter groups by MinGroupSize (v2.9.0+)
	// Groups below threshold will have files left at root instead of creating folder
	largeGroups := make([]fileGroup, 0, len(groups))
	smallGroups := make([]fileGroup, 0)

	for _, group := range groups {
		if len(group.files) >= cfg.MinGroupSize || len(group.existing) > 0 {
			largeGroups = append(largeGroups, group)
		} else {
			smallGroups = append(smallGroups, group)
			stats.SmallGroupsCount++
			stats.RootFilesCount += len(group.files)
		}
	}

	if stats.SmallGroupsCount > 0 {
		slog.Info("filtered small groups",
			"small_groups", stats.SmallGroupsCount,
			"files_at_root", stats.RootFilesCount,
			"threshold", cfg.MinGroupSize)
	}

	// Track groups created (only large groups create folders)
	stats.GroupsCreated = len(largeGroups)

	// 4. Process ALL groups (large + small) with combined progress bar
	totalGroups := len(largeGroups) + len(smallGroups)
	bar := createProgressBar(totalGroups, "Processing groups", cfg.LogLevel, cfg.LogFormat)

	// Process large groups (create folders)
	for i, group := range largeGroups {
		// Use Debug level when progress bar is active to avoid visual interference
		if bar != nil {
			slog.Debug("processing group",
				"current", i+1,
				"total", totalGroups,
				"folder", group.folderName,
				"files", len(group.files))
		} else {
			slog.Info("processing group",
				"current", i+1,
				"total", totalGroups,
				"folder", group.folderName,
				"files", len(group.files))
		}

		if err := processGroup(cfg, ctx, group, stats, planner); err != nil {
			stats.AddError(err)

			if !cfg.ContinueOnError {
				slog.Error("failed to process group, stopping", "folder", group.folderName, "error", err)
				return err
			}

			slog.Error("failed to process group, continuing", "folder", group.folderName, "error", err)
		}

		if bar != nil {
			_ = bar.Add(1)
		}
	}

	// 5. Process small groups (leave files at root)
	if len(smallGroups) > 0 {
		if bar == nil {
			slog.Info("processing small groups at root",
				"count", len(smallGroups),
				"total_files", stats.RootFilesCount)
		}

		for i, group := range smallGroups {
			// Extract destination root from folder name
			// For GPS mode: "Paris/2024-0615-1200" → root = "Paris"
			// For time mode: "2024-0615-1200" → root = "" (basePath root)
			destinationRoot := ""
			if cfg.UseGPS && filepath.Dir(group.folderName) != "." {
				destinationRoot = filepath.Dir(group.folderName)
			}

			if bar != nil {
				slog.Debug("processing small group at root",
					"current", len(largeGroups)+i+1,
					"total", totalGroups,
					"files", len(group.files))
			}

			if err := processFiles(cfg, ctx, fileGroup{folderName: destinationRoot, files: group.files}, false, stats, planner); err != nil {
				stats.AddError(err)
				slog.Error("failed to process files, stopping", "error", err)
				return err
			}

			// Update progress bar after processing each small group
			if bar != nil {
				_ = bar.Add(1)
			}
		}
	}

	return stats.result()
}
