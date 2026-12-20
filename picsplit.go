package main

import (
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/sebastienfr/picsplit/handler"
	"github.com/urfave/cli/v2"
)

var (
	// version will be set via ldflags during build (-X main.version=X.Y.Z)
	// Default: "dev" for development builds without ldflags
	version = "dev"

	// buildTime will be set via ldflags during build (-X main.buildTime=...)
	// This is the actual build time, not the commit time
	buildTime = ""

	// path -path : the path to the folder containing the files to be processed
	path = "."

	// delta -delta : change the default (30min) delta time between 2 events to be split
	durationDelta = defaultDelta

	// movie -nomvmov : do not move the movie files in a separate subfolder called mov
	noMoveMovie = false

	// raw -nomvraw : do not move the raw files in a separate subfolder called raw
	noMoveRaw = false

	// mode -mode : execution mode (validate, dryrun, run)
	executionMode = "run"

	// useEXIF -use-exif : use EXIF metadata for dates (photos and videos)
	useEXIF = true

	// useGPS -gps : enable GPS location clustering
	useGPS = false

	// gpsRadius -gps-radius : GPS clustering radius in meters
	gpsRadius = 15000.0

	// gpsUseGeocoding -gps-geocoding : use reverse geocoding for GPS location names (v2.9.0+)
	gpsUseGeocoding = false

	// customPhotoExts -pext : additional photo extensions (v2.5.0+)
	customPhotoExts string

	// customVideoExts -vext : additional video extensions (v2.5.0+)
	customVideoExts string

	// customRawExts -rext : additional RAW extensions (v2.5.0+)
	customRawExts string

	// separateOrphanRaw -separate-orphan : separate unpaired RAW files to orphan/ folder (v2.6.0+)
	separateOrphanRaw = true

	// continueOnError -continue-on-error : continue processing even if errors occur (v2.8.0+)
	continueOnError = false

	// cleanupEmptyDirs -cleanup-empty-dirs : remove empty directories after processing (v2.8.0+)
	cleanupEmptyDirs = false

	// cleanupIgnore -cleanup-ignore : additional files to ignore during cleanup (v2.8.0+)
	cleanupIgnore string

	// force -force : skip confirmation prompts (v2.8.0+)
	force = false

	// detectDuplicates -detect-duplicates : detect duplicate files via SHA256 hash (v2.8.0+)
	detectDuplicates = false

	// skipDuplicates -skip-duplicates : skip duplicate files automatically (v2.8.0+)
	skipDuplicates = false

	// moveDuplicates -move-duplicates : move duplicates to duplicates/ folder (v2.8.0+)
	moveDuplicates = false

	// minGroupSize -min-group-size : minimum group size to create folder (v2.9.0+)
	minGroupSize = 5

	header, _ = base64.StdEncoding.DecodeString("ICAgICAgIC5fXyAgICAgICAgICAgICAgICAgICAgICAuX18gIC5fXyAgX18KX19f" +
		"X19fIHxfX3wgX19fXCAgIF9fX19fX19fX19fXyB8ICB8IHxfX3wvICB8XwpcX19fXyBcfCAgfC8gX19fXCAvICBfX18vXF9fX18gXHwgIHw" +
		"gfCAgXCAgIF9fXAp8ICB8Xz4gPiAgXCAgXF9fXyBcX19fIFwgfCAgfF8+ID4gIHxffCAgfHwgIHwKfCAgIF9fL3xfX3xcX19fICA+X19fXy" +
		"AgPnwgICBfXy98X19fXy9fX3x8X198CnxfX3wgICAgICAgICAgIFwvICAgICBcLyB8X198")
)

const (
	// Default configuration values
	defaultDelta     = 45 * time.Minute
	defaultLogLevel  = "info"
	defaultLogFormat = "text"

	// Application metadata
	appName        = "picsplit"
	appUsage       = "photo shooting event splitter and merger"
	authorName     = "Sébastien FRIESS"
	copyrightOwner = "sebastienfr"

	// Command names
	cmdMerge = "merge"

	// Flag names
	flagForce     = "force"
	flagLogLevel  = "log-level"
	flagLogFormat = "log-format"
	flagGPSRadius = "gps-radius"
)

// parseExtensions parses comma-separated extension string into slice
// Returns error if any extension is invalid
func parseExtensions(extString string) ([]string, error) {
	if extString == "" {
		return nil, nil
	}

	parts := strings.Split(extString, ",")
	result := make([]string, 0, len(parts))

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		// Validate extension
		if err := handler.ValidateExtension(part); err != nil {
			return nil, err
		}

		result = append(result, part)
	}

	return result, nil
}

// checkMergeFlagPlacement rejects options that urfave/cli would silently ignore or
// take for a folder, such as a --mode dryrun placed before "merge" or after the folders
func checkMergeFlagPlacement(c *cli.Context) error {
	for _, arg := range c.Args().Slice() {
		if strings.HasPrefix(arg, "-") {
			return fmt.Errorf("option %q must come before the folders (for a folder with this name, use ./%s)", arg, arg)
		}
	}

	lineage := c.Lineage()
	if len(lineage) < 2 {
		return nil
	}
	for _, flag := range c.Command.Flags {
		if name := flag.Names()[0]; lineage[1].IsSet(name) {
			return fmt.Errorf("option --%s must come after %q", name, cmdMerge)
		}
	}
	return nil
}

// setupLogger initializes the slog logger with the specified level and format
func setupLogger(logLevel, logFormat string) error {
	var level slog.Level
	switch strings.ToLower(logLevel) {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		return fmt.Errorf("unknown log level %q: use debug, info, warn or error", logLevel)
	}

	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	switch strings.ToLower(logFormat) {
	case "json":
		handler = slog.NewJSONHandler(os.Stdout, opts)
	case "text":
		handler = slog.NewTextHandler(os.Stdout, opts)
	default:
		return fmt.Errorf("unknown log format %q: use text or json", logFormat)
	}

	logger := slog.New(handler)
	slog.SetDefault(logger)
	return nil
}

// printHeader shows the banner on stderr, so that it never mixes with the logs, and only
// to a person reading text logs at the info level or below
func printHeader(logLevel, logFormat string) {
	level := strings.ToLower(logLevel)
	if strings.ToLower(logFormat) == "text" && (level == "debug" || level == "info") {
		fmt.Fprintln(os.Stderr, string(header))
	}
}

// getBuildInfo returns version information from build metadata
// Version is injected via ldflags, VCS info comes from runtime/debug (Go 1.18+)
func getBuildInfo() (string, string, string, string) {
	localBuildTime := buildTime // From ldflags
	commitTime := ""
	gitHash := "unknown"

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return version, localBuildTime, commitTime, gitHash
	}

	// Extract VCS information (commit hash, commit time, dirty flag)
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			if len(setting.Value) > 7 {
				gitHash = setting.Value[:7] // Short hash
			} else {
				gitHash = setting.Value
			}
		case "vcs.time":
			commitTime = setting.Value
		case "vcs.modified":
			if setting.Value == "true" {
				gitHash += "-dirty"
			}
		}
	}

	return version, localBuildTime, commitTime, gitHash
}

func main() {
	// customize version flag
	cli.VersionFlag = &cli.BoolFlag{
		Name:    "version",
		Aliases: []string{"v"},
	}

	// Get build information
	version, localBuildTime, commitTime, gitHash := getBuildInfo()

	// Share version with handler package for user-agent strings
	handler.Version = version

	// Parse build time (prefer local build time); a build without one does not know it
	builtOn := "unknown"
	buildTimeObj, err := time.Parse(time.RFC3339, localBuildTime)
	if err != nil {
		// Try parsing as simple format from Makefile
		buildTimeObj, err = time.Parse("2006-01-02 15:04:05 MST", localBuildTime)
	}
	if err == nil {
		builtOn = buildTimeObj.Format("2006-01-02 15:04:05 -0700 MST")
	}

	// Format version string with build info
	versionStr := version + ", built on " + builtOn + ", git hash " + gitHash
	if commitTime != "" {
		commitTimeObj, err := time.Parse(time.RFC3339, commitTime)
		if err == nil {
			versionStr += " (commit: " + commitTimeObj.Format("2006-01-02 15:04:05") + ")"
		}
	}

	app := &cli.App{
		Name:    appName,
		Usage:   appUsage,
		Version: versionStr,
		Authors: []*cli.Author{
			{Name: authorName},
		},
		Copyright: copyrightOwner + " " + strconv.Itoa(time.Now().Year()),
		Commands: []*cli.Command{
			{
				Name:      cmdMerge,
				Usage:     "Merge multiple time-based folders into one",
				ArgsUsage: "SOURCE1 [SOURCE2 ...] TARGET",
				Description: `Merge multiple time-based folders into a single target folder.
   Files are moved (not copied) to save disk space.
   Source folders are deleted once they are empty; skipped files stay in place.
   
   IMPORTANT: GPS location folders (e.g., "48.8566N-2.3522E") cannot be merged.
   Only time-based folders (e.g., "2025 - 0616 - 0945") are supported.
   
   Execution modes (--mode):
   - validate: Fast check (validates folders, counts files, detects conflicts)
   - dryrun:   Simulation (shows what would be done without moving files)
   - run:      Real execution (default - moves files and deletes emptied sources)
   
   Conflict handling:
   - By default, asks user how to resolve each conflict (rename/skip/overwrite)
   - Use --force to never ask: different files are both kept (the new one gets a
     suffix, like its RAW and video), identical files are kept once
   
   Examples:
      picsplit merge "2025 - 0616 - 0945" "2025 - 0616 - 1430" "2025 - 0616 - merged"
      picsplit merge --force folder1 folder2 folder3 target
      picsplit merge --mode validate folder1 folder2 target
      picsplit merge --mode dryrun folder1 folder2 target

   Options must come before the folders.`,
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:    flagForce,
						Aliases: []string{"f"},
						Usage:   "Do not ask on conflict: keep both files, or one copy when identical",
					},
					&cli.StringFlag{
						Name:    "mode",
						Aliases: []string{"m"},
						Value:   "run",
						Usage:   "Execution mode: validate (fast check), dryrun (simulate), run (execute)",
					},
					&cli.StringFlag{
						Name:    flagLogLevel,
						Aliases: []string{"l"},
						Value:   defaultLogLevel,
						Usage:   "Set log level (debug, info, warn, error)",
					},
					&cli.StringFlag{
						Name:    flagLogFormat,
						Aliases: []string{"lf"},
						Value:   defaultLogFormat,
						Usage:   "Set log format (text, json)",
					},
					&cli.StringFlag{
						Name:    "photo-ext",
						Aliases: []string{"pext"},
						Usage:   "Additional photo extensions (comma-separated, e.g., 'png,gif,bmp'). Max 8 chars, alphanumeric only",
					},
					&cli.StringFlag{
						Name:    "video-ext",
						Aliases: []string{"vext"},
						Usage:   "Additional video extensions (comma-separated, e.g., 'mkv,mpeg,wmv'). Max 8 chars, alphanumeric only",
					},
					&cli.StringFlag{
						Name:    "raw-ext",
						Aliases: []string{"rext"},
						Usage:   "Additional RAW extensions (comma-separated, e.g., 'rwx,srw,3fr'). Max 8 chars, alphanumeric only",
					},
				},
				Action: func(c *cli.Context) error {
					if err := setupLogger(c.String(flagLogLevel), c.String(flagLogFormat)); err != nil {
						return err
					}
					printHeader(c.String(flagLogLevel), c.String(flagLogFormat))

					// Validate arguments
					if err := checkMergeFlagPlacement(c); err != nil {
						return err
					}
					if c.NArg() < 2 {
						return fmt.Errorf("merge requires at least 2 arguments (SOURCE... TARGET)")
					}

					// Parse arguments
					args := c.Args().Slice()
					targetFolder := args[len(args)-1]
					sourceFolders := args[:len(args)-1]

					// Parse custom extensions from command flags
					photoExts, err := parseExtensions(c.String("photo-ext"))
					if err != nil {
						return fmt.Errorf("invalid photo extensions: %w", err)
					}

					videoExts, err := parseExtensions(c.String("video-ext"))
					if err != nil {
						return fmt.Errorf("invalid video extensions: %w", err)
					}

					rawExts, err := parseExtensions(c.String("raw-ext"))
					if err != nil {
						return fmt.Errorf("invalid RAW extensions: %w", err)
					}

					// Handle execution mode
					mode, err := handler.ParseExecutionMode(c.String("mode"))
					if err != nil {
						return err
					}

					// Debug info
					slog.Debug("merge configuration",
						"sources", sourceFolders,
						"target", targetFolder,
						"force", c.Bool(flagForce),
						"mode", mode)
					if len(photoExts) > 0 {
						slog.Debug("custom photo extensions", "extensions", strings.Join(photoExts, ", "))
					}
					if len(videoExts) > 0 {
						slog.Debug("custom video extensions", "extensions", strings.Join(videoExts, ", "))
					}
					if len(rawExts) > 0 {
						slog.Debug("custom raw extensions", "extensions", strings.Join(rawExts, ", "))
					}

					// Execute merge
					cfg := &handler.MergeConfig{
						SourceFolders:   sourceFolders,
						TargetFolder:    targetFolder,
						Force:           c.Bool(flagForce),
						Mode:            mode,
						CustomPhotoExts: photoExts,
						CustomVideoExts: videoExts,
						CustomRawExts:   rawExts,
					}

					return handler.Merge(cfg)
				},
			},
		},
	}

	// command line flags
	app.Flags = []cli.Flag{
		&cli.DurationFlag{
			Name:        "delta",
			Aliases:     []string{"d"},
			Value:       defaultDelta,
			Destination: &durationDelta,
			Usage:       "The duration between two files to split",
		},
		&cli.BoolFlag{
			Name:        "nomvmov",
			Aliases:     []string{"nmm"},
			Destination: &noMoveMovie,
			Usage:       "Do not move movies in a separate mov folder",
		},
		&cli.BoolFlag{
			Name:        "nomvraw",
			Aliases:     []string{"nmr"},
			Destination: &noMoveRaw,
			Usage:       "Do not move raw files in a separate raw folder",
		},
		&cli.StringFlag{
			Name:        "mode",
			Aliases:     []string{"m"},
			Value:       "run",
			Destination: &executionMode,
			Usage:       "Execution mode: validate (fast check), dryrun (simulate), run (execute)",
		},
		&cli.StringFlag{
			Name:    flagLogLevel,
			Aliases: []string{"l"},
			Value:   defaultLogLevel,
			Usage:   "Set log level (debug, info, warn, error)",
		},
		&cli.StringFlag{
			Name:    flagLogFormat,
			Aliases: []string{"lf"},
			Value:   defaultLogFormat,
			Usage:   "Set log format (text, json)",
		},
		&cli.BoolFlag{
			Name:        "use-exif",
			Aliases:     []string{"ue"},
			Value:       true,
			Destination: &useEXIF,
			Usage:       "Use EXIF metadata for dates (photos and videos)",
		},
		&cli.BoolFlag{
			Name:        "gps",
			Aliases:     []string{"g"},
			Destination: &useGPS,
			Usage:       "Enable GPS location clustering (group by location then time)",
		},
		&cli.Float64Flag{
			Name:        flagGPSRadius,
			Aliases:     []string{"gr"},
			Value:       15000.0,
			Destination: &gpsRadius,
			Usage:       "GPS clustering radius in meters (default: 15000m = 15km)",
		},
		&cli.BoolFlag{
			Name:        "gps-geocoding",
			Aliases:     []string{"gpsg"},
			Destination: &gpsUseGeocoding,
			Usage:       "Use reverse geocoding for GPS location names (requires internet, slower due to API rate limits)",
		},
		&cli.StringFlag{
			Name:        "photo-ext",
			Aliases:     []string{"pext"},
			Destination: &customPhotoExts,
			Usage:       "Additional photo extensions (comma-separated, e.g., 'png,gif,bmp'). Max 8 chars, alphanumeric only",
		},
		&cli.StringFlag{
			Name:        "video-ext",
			Aliases:     []string{"vext"},
			Destination: &customVideoExts,
			Usage:       "Additional video extensions (comma-separated, e.g., 'mkv,mpeg,wmv'). Max 8 chars, alphanumeric only",
		},
		&cli.StringFlag{
			Name:        "raw-ext",
			Aliases:     []string{"rext"},
			Destination: &customRawExts,
			Usage:       "Additional RAW extensions (comma-separated, e.g., 'rwx,srw,3fr'). Max 8 chars, alphanumeric only",
		},
		&cli.BoolFlag{
			Name:        "separate-orphan",
			Aliases:     []string{"so"},
			Value:       true,
			Destination: &separateOrphanRaw,
			Usage:       "Separate unpaired RAW files to orphan/ folder (default: true)",
		},
		&cli.BoolFlag{
			Name:        "continue-on-error",
			Aliases:     []string{"coe"},
			Destination: &continueOnError,
			Usage:       "Continue processing even if errors occur (collect all errors instead of stopping at first failure)",
		},
		&cli.BoolFlag{
			Name:        "cleanup-empty-dirs",
			Aliases:     []string{"ced"},
			Destination: &cleanupEmptyDirs,
			Usage:       "Remove empty directories after processing (default: false)",
		},
		&cli.StringFlag{
			Name:        "cleanup-ignore",
			Aliases:     []string{"ci"},
			Destination: &cleanupIgnore,
			Usage:       "Additional files to ignore when checking if directory is empty (comma-separated, e.g., '.picasa.ini,.nomedia')",
		},
		&cli.BoolFlag{
			Name:        "detect-duplicates",
			Aliases:     []string{"dd"},
			Destination: &detectDuplicates,
			Usage:       "Detect duplicate files via SHA256 hash (default: false)",
		},
		&cli.BoolFlag{
			Name:        "skip-duplicates",
			Aliases:     []string{"sd"},
			Destination: &skipDuplicates,
			Usage:       "Skip duplicate files automatically (requires --detect-duplicates)",
		},
		&cli.BoolFlag{
			Name:        "move-duplicates",
			Aliases:     []string{"md"},
			Destination: &moveDuplicates,
			Usage:       "Move duplicates to duplicates/ folder (requires --detect-duplicates, mutually exclusive with --skip-duplicates)",
		},
		&cli.IntFlag{
			Name:        "min-group-size",
			Aliases:     []string{"mgs"},
			Value:       5,
			Destination: &minGroupSize,
			Usage:       "Minimum group size to create folder (default: 5). Groups below threshold stay at parent root",
		},
		&cli.BoolFlag{
			Name:        flagForce,
			Aliases:     []string{"f"},
			Destination: &force,
			Usage:       "Skip confirmation prompts (cleanup, etc.)",
		},
	}

	// main action
	// sub action are also possible
	app.Action = func(c *cli.Context) error {
		if err := setupLogger(c.String(flagLogLevel), c.String(flagLogFormat)); err != nil {
			return err
		}
		printHeader(c.String(flagLogLevel), c.String(flagLogFormat))

		// An option of GPS mode does nothing without it, and the files would already be sorted
		if c.IsSet(flagGPSRadius) && !useGPS {
			return fmt.Errorf("--%s requires --gps", flagGPSRadius)
		}

		if c.NArg() == 1 {
			path = c.Args().Get(0)
		} else if c.NArg() > 1 {
			return fmt.Errorf("wrong count of argument %d, a unique path is required", c.NArg())
		}

		// Parse custom extensions
		photoExts, err := parseExtensions(customPhotoExts)
		if err != nil {
			return fmt.Errorf("invalid photo extensions: %w", err)
		}

		videoExts, err := parseExtensions(customVideoExts)
		if err != nil {
			return fmt.Errorf("invalid video extensions: %w", err)
		}

		rawExts, err := parseExtensions(customRawExts)
		if err != nil {
			return fmt.Errorf("invalid RAW extensions: %w", err)
		}

		// Parse cleanup ignore files
		cleanupIgnoreFiles := []string{}
		if cleanupIgnore != "" {
			cleanupIgnoreFiles = strings.Split(cleanupIgnore, ",")
			for i, file := range cleanupIgnoreFiles {
				cleanupIgnoreFiles[i] = strings.TrimSpace(file)
			}
		}

		slog.Debug("configuration",
			"path", path,
			"delta_minutes", durationDelta.Minutes(),
			"mode", executionMode,
			"no_move_movies", noMoveMovie,
			"no_move_raw", noMoveRaw,
			"use_exif", useEXIF,
			"use_gps", useGPS,
			"gps_radius_meters", gpsRadius,
			"separate_orphan_raw", separateOrphanRaw)
		if len(photoExts) > 0 {
			slog.Debug("custom photo extensions", "extensions", strings.Join(photoExts, ", "))
		}
		if len(videoExts) > 0 {
			slog.Debug("custom video extensions", "extensions", strings.Join(videoExts, ", "))
		}
		if len(rawExts) > 0 {
			slog.Debug("custom raw extensions", "extensions", strings.Join(rawExts, ", "))
		}

		// check path exists
		fi, err := os.Stat(path)
		if err != nil {
			return err
		}

		if !fi.IsDir() {
			return fmt.Errorf("provided path %s is not a directory", path)
		}

		// Handle execution mode
		mode, err := handler.ParseExecutionMode(executionMode)
		if err != nil {
			return err
		}

		// Moving files needs an explicit folder: a bare `picsplit` must not sort the current one
		if mode == handler.ModeRun && c.NArg() == 0 {
			_ = cli.ShowAppHelp(c)
			return fmt.Errorf("a folder is required: picsplit <folder> (use . for the current folder)")
		}

		cfg := &handler.Config{
			BasePath:          path,
			Delta:             durationDelta,
			NoMoveMovie:       noMoveMovie,
			NoMoveRaw:         noMoveRaw,
			UseEXIF:           useEXIF,
			UseGPS:            useGPS,
			GPSRadius:         gpsRadius,
			GPSUseGeocoding:   gpsUseGeocoding,
			CustomPhotoExts:   photoExts,
			CustomVideoExts:   videoExts,
			CustomRawExts:     rawExts,
			SeparateOrphanRaw: separateOrphanRaw,
			ContinueOnError:   continueOnError,
			Mode:              mode,
			CleanupEmptyDirs:  cleanupEmptyDirs,
			CleanupIgnore:     cleanupIgnoreFiles,
			Force:             force,
			DetectDuplicates:  detectDuplicates,
			SkipDuplicates:    skipDuplicates,
			MoveDuplicates:    moveDuplicates,
			MinGroupSize:      minGroupSize,
			LogLevel:          c.String(flagLogLevel),
			LogFormat:         c.String(flagLogFormat),
		}
		return handler.Split(cfg)
	}

	// run the app
	err = app.Run(os.Args)
	if err != nil {
		// On stderr, so that it shows even when the logs are redirected to a file
		fmt.Fprintf(os.Stderr, "picsplit: %v\n", err)
		os.Exit(1)
	}

	os.Exit(0)
}
