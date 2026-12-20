# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [2.12.0] - 2026-12-20

### Added
- **More formats by default**: PNG, GIF, BMP, TIFF and JPEG XL photos; CR3 (Canon), PEF, SRW, RWL, RAW, 3FR, IIQ, X3F, GPR and SR2 RAW files; M4V, 3GP, MTS, M2TS, MKV, MPG and WMV videos
- **Dates of PNG and Canon CR3 files** are read from their EXIF
- **Files left in place because of their extension** are reported at the end of the run, counted by extension
- **iPhone edit files (`.AAE`, `.DAT`) left without their photo** are reported at the end of the run
- **Subfolders are sorted**, as the README already claimed: one run sorts `2025/`, `2026/` or `100APPLE/` into dated folders at the top level. Hidden folders, application libraries and folders already sorted are left alone. `--mode validate` counts the same files

### Changed
- **The summary no longer shows a throughput**: a move on one disk copies nothing, so the figure meant nothing. It now shows the size of the files sorted
- **Go 1.27** is required, and golangci-lint v2 replaces staticcheck in the CI
- **Dependencies updated**: go-mp4 1.8.0, urfave/cli 2.27.7, progressbar 3.19.1
- **Fallback date**: the earliest of the file creation and modification times, instead of the modification time alone. Import tools often reset one of them
- **`merge --force` no longer overwrites different files**: both are kept, the source one with a suffix. Identical files are still kept once
- **`merge` rejects misplaced options** (before `merge` or after the folders) instead of ignoring them or taking them for a folder
- **`merge` refuses a source that is a symlink**

### Fixed
- **Split and orphan refresh silently replaced a file of the same name** in `mov/`, `raw/`, `orphan/`, `duplicates/` and location folders. The new file now gets a suffix, shared with its RAW and video
- **Merge deleted files it had not moved** (skipped files, mistyped answers, symlinks, files added meanwhile). Only empty source folders are removed
- **Merge emptied the folder** when source and target were the same one under two spellings (case, accents, symlinks)
- **Merge dry run** now reports conflicts between source folders
- **Video dates were never read from iPhone MOV files** (`box info not found`). The QuickTime capture date is now preferred: the movie header of an edited video holds its export time
- **Videos were filed in UTC**, so folders could be 1-2 h early or on the previous day
- **The "local time stored as UTC" fix for some cameras** failed for clips longer than 5 s or crossing midnight
- **Video files were loaded in memory** to find their date: only the metadata boxes are read now
- **HEIC and WebP dates and GPS positions were never read**, nor those of a JPEG with an XMP block first
- **Video GPS positions were never read**: in `--gps` mode, iPhone videos went to `NoLocation/`
- **A RAW file took the date of another photo with the same number** instead of its own. With several companions, the choice was random
- **iPhone ProRAW files were sent to `orphan/`** when only their edited version (`IMG_E1234.JPG`) existed, and paired with an unrelated photo of the same number from another event. Dry run and real run could disagree
- **Empty GPS tags (0/0) created a `NaNN-NaNE` folder**
- **A damaged GPS block discarded a valid capture date**
- **A second run sorted nothing and reported success** when the folder already had dated subfolders: new or leftover files at the root were ignored. It now refreshes the orphan RAW files, then sorts the root
- **The rest of an interrupted event got a second folder**, and its RAW files went to `orphan/` when their JPEG was in the first one. Files within `--delta` of an event already sorted now join its folder
- **Small groups were split up**: their RAW files and videos went to `raw/` and `mov/` at the root. They now stay next to their photos
- **A Finder copy (`IMG_1 (1).JPG`, `IMG_1 2.JPG`) was kept as the original** with `--move-duplicates`, and the real original went to `duplicates/`
- **macOS `._` files were taken for photos**, and stopped the run on exFAT volumes
- **`--mode validate` failed on any folder with `.DS_Store`, PNG or other unknown files**, and suggested a flag that does not exist. Unknown files are now warnings, with the right flag; symbolic links are skipped as in a run
- **`picsplit` without a folder sorted the current directory at once**. A run now needs an explicit folder (`.` for the current one)
- **The Quick Start copied photos with `cp -r`**, which resets the dates used for files without metadata: it now uses `cp -Rp`
- **The questions (empty folder cleanup, `merge` conflicts) were hidden when the logs were redirected to a file**, and picsplit waited for an answer to a question it did not show. They now go to stderr
- **`--log-format json` did not give valid JSON**: the banner now goes to stderr, and only for text logs at the info level or below. The final error also goes to stderr, so it shows when the logs are redirected. `--log-level warn` and `error` hide the progress bar
- **Unknown or ineffective options were accepted silently**: an unknown `--log-level` or `--log-format`, `--gps-radius` or `--gps-geocoding` without `--gps`, and a `--delta` under one minute, whose sessions would share a folder, are now refused
- **`picsplit --version` showed the current time as build date**, and release binaries an unknown git hash
- **A tag published binaries without running the tests**, and `make install` wrote to `/bin` when `GOPATH` was not exported
- **`merge` refused folders holding a `.DS_Store` or an `orphan/` subfolder**: system files are now left behind and removed with their folder, and `orphan/` is merged like `mov/` and `raw/`. AppleDouble files (`._IMG_1.JPG`) are no longer moved apart from their file
- **`merge --mode validate` missed conflicts between names that differ only in case**
- **`merge` to another volume failed after its first file**: each file is now copied, written to disk, compared with the source, given its time, and only then removed from the source
- **The same place got a new location folder on every `--gps` run**: new photos now join the existing location folder within `--gps-radius`, without geocoding it again
- **Photos taken along a road chained into one location** much wider than `--gps-radius`, named after its mean position, which can be a place nobody went to, or near longitude 0 across the 180th meridian. A location is now the circle of `--gps-radius` around its most photographed place, and is named after it
- **The BigDataCloud fallback never answered after a Nominatim timeout**: each service now has its own time
- **Geocoding** now names communes reported as municipality, hamlet or county, asks both services for English names, sends positions rounded to about 1 km, and warns about the locations left unnamed
- **GPS clustering is faster**: about 3 times on 14,000 iPhone photos
- **Tests no longer call the geocoding services**
- **The summary was wrong**: a run that moved its duplicates ended with "some files skipped", the RAW count (paired, orphan) never showed, the disk usage counted files that were not moved, and an error in a small group was not listed. A failed move now names its file and its cause (`[Permission] move_file: …`)
- **Files dated by their file time are listed** in the summary, with their count per extension, and a warning when they are dated within the last 24 hours: the copy probably lost their date
- **The orphan RAW refresh exited with 0 after a failed move**
- **`--cleanup-empty-dirs` removed folders inside Photos and Lightroom libraries**, and ran even after a failed sort. Hidden folders and application libraries are now left alone, and nothing is removed after a failure. The cleanup also runs when there is nothing to sort, follows a link given as the folder, and its confirmation lists every folder it removes
- **Duplicates were handled group by group**: a group of copies left an empty dated folder, and copies counted towards `--min-group-size`. They are now set aside before grouping, with their edit files
- **A copy of a photo sorted in an earlier run was not detected**: files already sorted are now compared too
- **Empty files were taken for duplicates of each other**, even a photo and a video
- **A damaged EXIF block whose directories loop hung the run**
- **iPhone edit data (`.AAE`, `.DAT`) stayed at the root** while their photo was moved. They now follow their photo, and `merge` and `validate` accept them

---

## [2.11.0] - 2026-03-07

### Refactored
- **Split splitter.go into focused files** ([#23](https://github.com/sebastienfr/picsplit/issues/23))
  - `splitter.go` reduced from ~1115 to ~390 lines (orchestration only)
  - New `grouping.go`: file collection, sorting, time-based grouping
  - New `organized.go`: organized folder detection, orphan RAW refresh
  - New `processing.go`: file processing, moves, duplicate handling
  - Extracted `finalizeProcessing()` to eliminate duplicate defer cleanup blocks
  - Extracted `isDateFormattedName()` and `isSpecialFolder()` helpers
  - Collapsed duplicate no-GPS group processing loop
  - Deduplicated `GroupLocationByTime` to reuse `groupFilesByGaps`
- **Encapsulated geocoding into GeocodingService struct** ([#24](https://github.com/sebastienfr/picsplit/issues/24))
  - Replaced global mutable state (package-level vars + mutexes) with `GeocodingService` struct
  - `NewGeocodingService()` constructor with shared `http.Client`
- **Moved `permDirectory` constant** from `merger.go` to `config.go` (shared across package)
- **Replaced magic numbers** with named constants (`dateFormatLength`, `organizedFolderThreshold`)

### Security
- **Bounded HTTP response bodies** on both Nominatim and BigDataCloud with `io.LimitReader` (64KB cap)
- **User-Agent header** added to BigDataCloud requests (was missing, already present on Nominatim)
- **Enhanced `sanitizeFolderName`** — filters null bytes, control characters, and enforces max length with UTF-8-safe rune-boundary truncation
- **Symlink protection** added to `collectMediaFilesWithMetadata`

### Performance
- **HTTP client reuse** in `tryBigDataCloud` — uses `gs.client` instead of per-call allocation
- **`strings.NewReplacer` hoisted** to package-level `folderNameReplacer`
- **`findOrCreateFolder` simplified** — `os.MkdirAll` replaces redundant Stat+Mkdir+Stat pattern
- **Slice pre-allocation** for `mediaFiles` in `collectMediaFilesWithMetadata`

### Fixed
- **Consistent error handling** — `stats.AddError()` used everywhere instead of direct slice append
- **Consistent dry-run logging** for orphan RAW moves in `organized.go`

## [2.10.0] - 2026-03-07

### Security
- **Path traversal protection in merge command** ([#22](https://github.com/sebastienfr/picsplit/issues/22))
  - Added overlap detection between source and target folders
  - Added `isSafeToRemoveAll()` guard before `os.RemoveAll`
  - New functions: `resolvePath()`, `isSubPath()`, `isSafeToRemoveAll()`
- **Symlink handling in file operations** ([#28](https://github.com/sebastienfr/picsplit/issues/28))
  - Skip symlinks in merge file collection and empty directory cleanup
  - Prevents following links outside the working tree

### Performance
- **Single EXIF decode pass** ([#19](https://github.com/sebastienfr/picsplit/issues/19))
  - New `extractEXIFAll()` extracts DateTime and GPS from a single file open/decode
  - Eliminates redundant file I/O for photos with GPS data
- **Removed redundant os.Stat** ([#26](https://github.com/sebastienfr/picsplit/issues/26))
  - `ExtractMetadata()` now accepts `os.FileInfo` from caller instead of re-stat'ing
- **SHA256 partial hash optimization** ([#27](https://github.com/sebastienfr/picsplit/issues/27))
  - First 64KB partial hash eliminates non-duplicates without full file read
  - Full hash only computed on partial hash collision
  - New tests for large files and partial hash collisions
- **Single-pass empty directory cleanup** ([#25](https://github.com/sebastienfr/picsplit/issues/25))
  - Replaced multi-pass walk (up to 100 iterations) with single bottom-up traversal
  - Collect all directories depth-first, process in reverse order

### Fixed
- **Custom extensions ignored in RAW pairing** ([#21](https://github.com/sebastienfr/picsplit/issues/21))
  - `isRawPaired()` and `findAssociatedJPEG()` now use `executionContext` to respect custom photo extensions
- **Nil map panic in ProcessingStats** ([#36](https://github.com/sebastienfr/picsplit/issues/36))
  - Added `NewProcessingStats()` constructor to properly initialize maps
- **Hardcoded version in geocoding user-agent** ([#37](https://github.com/sebastienfr/picsplit/issues/37))
  - User-agent now uses dynamic `handler.Version` set from ldflags

### Changed
- **Merged process functions** ([#30](https://github.com/sebastienfr/picsplit/issues/30))
  - `processPicture()` and `processMovie()` unified into `processMediaFile()`
  - Removed `processPictureAtRoot()` and `processMovieAtRoot()` (logic merged)
- **Extracted duplicate handling** ([#20](https://github.com/sebastienfr/picsplit/issues/20))
  - New `handleDuplicate()` replaces two copy-pasted blocks in splitter.go
- **Added ExecutionMode validation** ([#29](https://github.com/sebastienfr/picsplit/issues/29))
  - New `ExecutionMode.IsValid()` and `ParseExecutionMode()` functions
  - Removed duplicated mode validation in `picsplit.go`
- **Deduplicated folder name constants** ([#32](https://github.com/sebastienfr/picsplit/issues/32))
  - Removed duplicate `allowedSubdirMov`/`allowedSubdirRaw` in merger.go
- **Removed unused constant** ([#33](https://github.com/sebastienfr/picsplit/issues/33))
  - Removed `conflictAsk` constant in merger.go
- **Standardized logging** ([#34](https://github.com/sebastienfr/picsplit/issues/34))
  - Replaced `fmt.Println()` spacers with `slog.Info("")` in stats, validator, and merger
- **Translated French comments** ([#31](https://github.com/sebastienfr/picsplit/issues/31))

### Tests
- Renamed `TestIsPicture` to `TestIsPhoto` ([#38](https://github.com/sebastienfr/picsplit/issues/38))
- Fixed `geo_test.go` helpers and assertions ([#39](https://github.com/sebastienfr/picsplit/issues/39))
- Added tests: partial hash, overlap detection, symlink skip, processMediaFile

### Known Issues (Deferred)
- [#23](https://github.com/sebastienfr/picsplit/issues/23): splitter.go should be split into focused files
- [#24](https://github.com/sebastienfr/picsplit/issues/24): Geocoding should be encapsulated in a service struct
- [#35](https://github.com/sebastienfr/picsplit/issues/35): Config struct fields could be grouped into sub-structs

---

## [2.9.0] - 2026-01-05

### Added
- **GPS Reverse Geocoding** (Closes [#18](https://github.com/sebastienfr/picsplit/issues/18) - Enhancement)
  - New `--gps-geocoding` / `--gpsg` flag to add human-readable location names to GPS folders
  - **Two-tier API approach** with automatic fallback:
    1. **Nominatim (OpenStreetMap)** - Primary, free, rate-limited to 1 req/s
    2. **BigDataCloud** - Fallback API when Nominatim fails or times out
  - **Folder naming**: `48.8566N-2.3522E - France - Paris/` (with geocoding) vs `48.8566N-2.3522E/` (without)
  - **Thread-safe geocoding cache** to avoid repeated API calls for same location
  - **Rate limiting** compliance for Nominatim API (1 request/second)
  - **Graceful fallback** to GPS coordinates if APIs fail or timeout (3s per request)
  - **Sanitized folder names** (removes invalid characters like `/`, `\`, `:`, etc.)
  - New file: `handler/geo.go` with geocoding functions
  - New tests: `handler/geo_test.go` with comprehensive geocoding test coverage
- **Minimum group size threshold** (Closes [#17](https://github.com/sebastienfr/picsplit/issues/17))
  - New `--min-group-size` / `--mgs` flag to set minimum files required to create folder
  - **Default value: 5** (breaking change from v2.8.0 where all groups created folders)
  - Groups below threshold stay at parent root instead of creating folder
  - **Time-based mode**: Small groups stay at basePath root
  - **GPS mode**: Small groups stay at location root (e.g., `Paris/photo.jpg` instead of `Paris/2024-0615-1200/photo.jpg`)
  - New stats: `SmallGroupsCount` and `RootFilesCount` in processing summary
  - Supports all modes: validate, dryrun, run
  - Works with duplicates detection, RAW separation, cleanup, etc.
- **Improved Progress Bars**
  - Progress bars now **always displayed** (removed TTY requirement)
  - **Written to stderr** instead of stdout to avoid conflicts with piped output
  - **Two separate progress bars**:
    1. Geocoding progress: Shows reverse geocoding progress for location clusters (when `--gpsg` enabled)
    2. Processing progress: Shows combined progress for ALL groups (large + small)
  - **Better user feedback** for long-running geocoding operations
  - New file: `handler/progress_test.go` with 100% coverage on progress bar logic
- New functions: `processPictureAtRoot()` and `processMovieAtRoot()` for small group handling
- Comprehensive tests: 8 test scenarios covering default/custom thresholds, GPS mode, dry-run, validation

### Fixed
- **Bug**: Small groups in GPS mode failed with "no such file or directory" error
  - **Root cause**: Location folders weren't created before moving files for groups below MinGroupSize
  - **Impact**: Files in small GPS groups couldn't be moved (error during processing)
  - **Solution**: Added `os.MkdirAll()` for location folders in `processPictureAtRoot()` and `processMovieAtRoot()`
  - Files affected: `handler/splitter.go` (lines ~1013 and ~1060)
- **GPS clustering now works with mixed file sets** (Closes [#18](https://github.com/sebastienfr/picsplit/issues/18) - Part 1)
  - **Root cause**: Strict EXIF fallback mode deleted ALL GPS coordinates when even 1 file lacked EXIF
  - **Impact**: GPS clustering was unusable for iPhone backups (screenshots/videos without EXIF → all GPS lost)
  - GPS coordinates now preserved even when some files use ModTime fallback
  - Each file uses its own extracted metadata independently (selective fallback)
  - **Breaking change** but represents correct behavior (bugfix, not feature)
  - Example: iPhone backup with 70% GPS photos + 30% screenshots → GPS clustering now activates
  - Modified: `handler/splitter.go` (lines 155-165) - removed global metadata reset loop
  - Modified: `handler/clustering.go` - improved GPS disabled warning message

### Changed
- **BREAKING: Default values updated for better real-world usage**
  - **Delta**: 30 minutes → **45 minutes** (groups events with longer breaks like lunch)
  - **GPS Radius**: 2km (2000m) → **15km (15000m)** (better for road trips and countryside)
  - Files affected: `picsplit.go`, `handler/config.go`, `handler/splitter_test.go`
  - **Migration**: Use `--delta 30m` or `--gps-radius 2000` to restore old behavior
  - **Rationale**: 45min delta prevents session splits during lunch breaks; 15km radius suits road trips (use `--gps-radius 2000` for city trips)
- **EXIF fallback behavior improved** ([#18](https://github.com/sebastienfr/picsplit/issues/18))
  - **Old behavior**: If 1+ files lack EXIF → **all files** fall back to ModTime (GPS lost)
  - **New behavior**: Each file uses its own extracted metadata independently (GPS preserved)
  - DateTime falls back to ModTime only for files without valid EXIF
  - GPS coordinates preserved regardless of DateTime source
  - No longer suppresses GPS clustering when mixed file types present
- **Progress bar improvements**
  - No longer requires TTY environment (works in all terminals)
  - Output written to stderr instead of stdout (avoids pipe conflicts)
  - Combined progress for large and small groups (e.g., 172 + 664 = 836 total)
  - Logs changed from `Info` to `Debug` when progress bar is active (cleaner output)

### Documentation
- **GPS coverage analysis logging** ([#18](https://github.com/sebastienfr/picsplit/issues/18))
  - New log message shows GPS availability statistics when `--gps` flag used
  - Format: `GPS coverage analysis: files_with_gps=X total_files=Y coverage_pct=Z%`
  - Helps diagnose why GPS clustering may be disabled (0% coverage)
- **Enhanced GPS documentation**
  - README section: "GPS with Mixed Files" explains behavior with screenshots/videos
  - README section: "GPS Reverse Geocoding" with API details and examples
  - Example: iPhone backup organization (photos + screenshots)
  - Key behaviors documented: selective fallback, GPS preservation, geocoding cache
  - CLI reference updated with `--gps-geocoding` / `--gpsg` flag
  - Table updated with new default values (delta: 45m, GPS radius: 15000m)

### Technical Details
- **New config field**: `Config.GPSUseGeocoding` (default: `false`)
- **New constants**: Geocoding API user agent, rate limit (1s), timeout (3s)
- **Geocoding cache**: Thread-safe map with `sync.RWMutex` (key: "lat,lon", value: location name)
- **API functions**: `tryNominatim()` and `tryBigDataCloud()` with context support
- **Folder name sanitization**: Removes `/`, `\`, `:`, `*`, `?`, `"`, `<`, `>`, `|` characters
- Removed strict all-or-nothing EXIF fallback (lines 161-165 of `handler/splitter.go`)
- Files now retain individually extracted `DateTime` and `GPS` fields
- Warning message changed: `"files used ModTime fallback"` (count shown)
- GPS clustering activates if **any** files have coordinates (not all-or-nothing)
- **Test coverage**: Maintained at 78.5% (progress.go at 100%, geo.go at 81.8%)

### Migration Notes

**Breaking Change 1: Default Values**

This is a **breaking change** from v2.8.0 default values:
- **Delta**: 30 minutes → **45 minutes**
- **GPS Radius**: 2km (2000m) → **15km (15000m)**

**Impact**:
- **Delta 45min**: Events with lunch breaks (30-45min gaps) won't be split into separate folders
- **GPS 15km**: Road trips and countryside locations will be clustered together (better for travel photos)
- May create different folder structures than v2.8.0 for same source files

**Migration options**:
1. **Keep new behavior** (recommended): Better for most real-world use cases
2. **Restore old behavior**: Use `--delta 30m --gps-radius 2000` flags
3. **Custom values**: Adjust to your specific use case (e.g., `--gps-radius 5000` for suburban areas)

**Example**:
```bash
# v2.9.0 default (45min delta, 15km GPS radius)
picsplit --gps ./photos

# Restore v2.8.0 behavior
picsplit --gps --delta 30m --gps-radius 2000 ./photos

# City trips (tighter clustering)
picsplit --gps --gps-radius 2000 ./photos
```

**Breaking Change 2: GPS EXIF Fallback**

This is a **breaking change** from v2.8.0 strict EXIF behavior:
- **v2.8.0**: Mixed EXIF/ModTime files → all forced to ModTime (GPS lost)
- **v2.9.0**: Mixed files → each keeps individual metadata (GPS preserved)

If you relied on strict all-or-nothing fallback, this change improves real-world
usability (iPhone backups, mixed media libraries) but may change folder structure
for files that previously had GPS suppressed.

**Recommendation**: Re-run picsplit on backups that failed GPS clustering in v2.8.0.

**Breaking Change 3: MinGroupSize Default**

This is a **breaking change** from v2.8.0 folder creation behavior:
- **v2.8.0**: All groups create folders (MinGroupSize = 0 implicitly)
- **v2.9.0**: Groups with < 5 files stay at root (MinGroupSize = 5 default)

**Impact**:
- Cleaner folder structure (fewer folders for screenshots, random photos)
- Small photo sets easier to find (at root, no deep folder diving)
- May change existing workflows that expect every group to have a folder

**Migration options**:
1. **Keep new behavior** (recommended): Enjoy cleaner structure, small groups at root
2. **Restore old behavior**: Use `--min-group-size 0` to create folders for all groups
3. **Custom threshold**: Use `--min-group-size 10` or any value that fits your use case

**Example**:
```bash
# v2.8.0 behavior (100 groups → 100 folders, even for 1-file groups)
picsplit ./photos

# v2.9.0 default (groups >= 5 files → folders, others at root)
picsplit ./photos

# Restore v2.8.0 behavior (all groups create folders)
picsplit --min-group-size 0 ./photos
```

---

## [2.8.0] - 2026-01-04

### Added
- **Move duplicates to dedicated folder** ([#16](https://github.com/sebastienfr/picsplit/issues/16)): New `--move-duplicates` flag to move duplicate files to `duplicates/` folder
  - Requires `--detect-duplicates` flag (validation enforced)
  - Mutually exclusive with `--skip-duplicates` 
  - Creates `duplicates/` folder automatically at basePath root
  - Moves detected duplicates to isolated folder for easy cleanup
  - Eliminates magic strings with `duplicatesFolderName` constant
  - Works in all modes (validate, dryrun, run)
  - Compatible with `--continue-on-error` flag
  - Flags: `--move-duplicates` / `--md`
  - New tests: `TestSplit_MoveDuplicates` with 3 comprehensive subtests
  - New tests: `TestConfig_Validate_MoveDuplicates` for flag validation
- **Empty directory cleanup** ([#14](https://github.com/sebastienfr/picsplit/issues/14)): New `--cleanup-empty-dirs` flag to remove empty directories after processing
  - Multi-pass bottom-up traversal to remove nested empty directories
  - Smart file ignoring: directories with only `.DS_Store`, `Thumbs.db`, etc. are considered empty
  - Custom ignored files via `--cleanup-ignore` (comma-separated list, e.g., `.picasa.ini,.nomedia`)
  - Ignored files are automatically deleted before directory removal
  - Interactive confirmation before deletion (unless `--force` is used)
  - Accepts multiple confirmation inputs: `y`, `yes`, `o`, `oui` (case insensitive)
  - Protects system directories (`.git`, `.svn`, `node_modules`, etc.)
  - Skip in validate mode, simulate in dryrun mode, execute in run mode
  - **Limitation**: In dryrun mode, shows only currently empty directories (not future state after moves)
  - Displays cleanup statistics in processing summary
  - New file: `handler/cleanup.go` with `CleanupEmptyDirs()` function
- **Force flag**: New `--force` / `-f` flag to skip confirmation prompts (cleanup, merge conflicts, etc.)
- **Duplicate detection** ([#15](https://github.com/sebastienfr/picsplit/issues/15)): New `--detect-duplicates` flag to detect duplicate files via SHA256 hash
  - Two modes: detection-only (warning) or auto-skip with `--skip-duplicates`
  - Size-based pre-filtering optimization (10x faster: only hash files with matching sizes)
  - Displays duplicate statistics in processing summary
  - Shows duplicate pairs (duplicate → original) in logs
  - Validation: `--skip-duplicates` requires `--detect-duplicates`
  - New file: `handler/duplicates.go` with `DuplicateDetector` and SHA256 hashing
  - Flags: `--detect-duplicates` / `--dd` and `--skip-duplicates` / `--sd`
- **Fast validation mode** ([#13](https://github.com/sebastienfr/picsplit/issues/13)): New `--mode validate` for ultra-fast pre-checks (5s vs 2min)
  - Validates file extensions, permissions, and disk space without EXIF extraction
  - Returns detailed `ValidationReport` with file counts, critical errors, and warnings
  - New file: `handler/validator.go` with `Validate()` function
  - Works for both `split` and `merge` commands
- **Execution modes system**: `--mode validate|dryrun|run` for split and merge operations
  - `validate`: Fast validation without EXIF extraction (~5s for 1000+ files)
  - `dryrun`: Full simulation with EXIF extraction but no file moves
  - `run`: Real execution (default)
- **Merge validation**: New `validateMerge()` function for merge pre-checks
  - Detects conflicts between source folders
  - Estimates disk space requirements
  - Reports `MergeValidationReport` with detailed statistics
- **Makefile improvements**:
  - New `clean-all` target: Deep clean including build cache (for debugging)
  - Modified `clean`: Faster clean (keeps build cache, 4x faster rebuilds: 1.3s vs 5.7s)
  - New `uninstall` target: Remove installed binary from GOPATH/bin
- **Build versioning**: Enhanced version display with build time + commit time
  - Shows actual build timestamp (not just commit time)
  - Format: `2.6.0-dev, built on 2026-01-04 18:41:54 +0000 UTC, git hash 8195207-dirty (commit: 2026-01-01 22:47:04)`

### Changed
- **BREAKING**: Removed `--dryrun` flag → use `--mode dryrun` instead
- **Version flag**: Changed from `--print-version` / `-V` to `--version` / `-v` (more conventional)
- **Test coverage**: Maintained at 79.0% in handler package (excellent coverage on new features)
  - New file: `handler/validator_test.go` (15 test scenarios)
  - New file: `handler/cleanup_test.go` (20 test scenarios for cleanup - comprehensive coverage)
  - New file: `handler/duplicates_test.go` (11 test scenarios - 100% coverage on duplicates.go)
  - Enhanced `handler/merger_test.go` (+9 tests for `validateMerge()`)
  - Enhanced `handler/splitter_test.go` (+15 tests for modes and orphan RAW)
  - Total: ~70 new tests added
  - Cleanup module: 84.8% coverage (CleanupEmptyDirs), 100% for helpers
  - Duplicates module: 100% coverage (all functions)

### Fixed
- **Bug**: `isOrganizedFolder()` incorrectly checked `len(name) == 19` instead of `18`
  - Impact: Date-formatted subfolders were never detected as organized
  - Files affected: `handler/splitter.go:87`
- **Bug**: `Split()` missing mode handling - validate mode executed full split anyway
  - Impact: `--mode validate` moved files instead of just validating
  - Solution: Added `switch cfg.Mode` and extracted `splitInternal()`
  - Files affected: `handler/splitter.go:404`
- **Bug**: `refreshOrphanRAW()` incorrect statistics when processing from within date folder
  - Symptoms: `total=0`, `success_rate=0.0%`, `skipped=-XX` (negative)
  - Impact: Misleading summary in orphan RAW refresh mode
  - Solution: Fix stats initialization in both code paths
  - Files affected: `handler/splitter.go:286-291, 326-330`

### Documentation
- Updated README: Added `--move-duplicates` documentation with examples
- Updated README: Corrected all `merge` command examples (flags before arguments)
- Updated README: Added execution modes documentation with examples
- Updated README: Roadmap section (v2.8.0 completed)
- New CHANGELOG entry for v2.8.0 release

### Improvements
- **Code quality**: Translated all French comments to English (100% English codebase)
  - Improved code maintainability and international collaboration
  - ~40 comments translated across 13 files
  - No French words remaining in production code

### Technical
- New config field: `Config.MoveDuplicates` (default: `false`)
- New constant: `duplicatesFolderName = "duplicates"`
- Enhanced `processGroup()` in `handler/splitter.go` with duplicate move logic
- Enhanced `Config.Validate()` with MoveDuplicates validation rules
- New file: `handler/config_test.go` with validation tests
- Enhanced `handler/splitter_test.go` with move-duplicates scenarios
- Test coverage maintained at 79.8%

---

## [2.7.0] - 2026-01-04

### Added
- **Structured logging** ([#7](https://github.com/sebastienfr/picsplit/issues/7)): Migration to `log/slog` (Go stdlib)
  - Typed, structured logs with key-value pairs
  - Better performance than previous logging library
  - Consistent logging format across the application

- **Configurable log levels** ([#8](https://github.com/sebastienfr/picsplit/issues/8)): New logging configuration
  - `--log-level debug|info|warn|error` flag
  - `--log-format text|json` flag
  - JSON format for log parsing and monitoring tools

- **Real-time progress bar** ([#9](https://github.com/sebastienfr/picsplit/issues/9)): Visual feedback during processing
  - Shows completion percentage in real-time
  - Automatic TTY detection (only in terminals)
  - Disabled in CI/CD environments and with JSON logging

- **Enhanced summary with metrics** ([#10](https://github.com/sebastienfr/picsplit/issues/10)): Detailed processing statistics
  - Duration and throughput (MB/s)
  - File breakdown by type (photos, videos, RAW)
  - Disk usage statistics
  - Separate critical errors and warnings sections

- **Typed errors with context** ([#11](https://github.com/sebastienfr/picsplit/issues/11)): Better error handling
  - Structured error types (Permission, IO, Validation, EXIF, etc.)
  - Automatic suggestions for common issues
  - Context-rich error messages with file paths and operations

- **Continue-on-error mode** ([#12](https://github.com/sebastienfr/picsplit/issues/12)): Process all files despite errors
  - `--continue-on-error` / `--coe` flag
  - Collects all errors instead of stopping at first failure
  - Shows all errors in final summary
  - Useful for large libraries with mixed quality sources

- **Fast validation mode** ([#13](https://github.com/sebastienfr/picsplit/issues/13)): Ultra-fast pre-checks (5s vs 2min)
  - `--mode validate|dryrun|run` execution modes
  - Validates extensions, permissions, disk space without EXIF extraction
  - New file: `handler/validator.go`
  - Breaking change: Removed `--dryrun` flag (use `--mode dryrun`)

- **Empty directory cleanup** ([#14](https://github.com/sebastienfr/picsplit/issues/14)): Automatic cleanup after processing
  - `--cleanup-empty-dirs` / `--ced` flag
  - Multi-pass bottom-up removal of nested empty directories
  - Smart file ignoring (`.DS_Store`, `Thumbs.db`, etc.)
  - Custom ignored files via `--cleanup-ignore`
  - Interactive confirmation (unless `--force`)
  - Protected directories (`.git`, `.svn`, `node_modules`)
  - New file: `handler/cleanup.go`

- **Duplicate detection** ([#15](https://github.com/sebastienfr/picsplit/issues/15)): Identify duplicate files via SHA256 hash
  - `--detect-duplicates` / `--dd` flag for detection
  - `--skip-duplicates` / `--sd` flag to skip duplicates
  - Size-based pre-filtering optimization (10x faster)
  - Shows duplicate statistics in summary
  - New file: `handler/duplicates.go`

- **Force flag**: `--force` / `-f` to skip confirmation prompts
- **Enhanced version display**: Shows build time + commit time

### Changed
- **BREAKING**: Removed `--dryrun` flag → use `--mode dryrun` instead
- **Version flag**: Changed from `--print-version` / `-V` to `--version` / `-v`
- Test coverage maintained at 79.0% in handler package
  - 70+ new tests added across all new features

### Fixed
- **Bug**: `isOrganizedFolder()` incorrectly checked `len(name) == 19` instead of `18`
- **Bug**: `Split()` missing mode handling - validate mode executed full split
- **Bug**: `refreshOrphanRAW()` incorrect statistics when processing from within date folder

### Documentation
- Updated README with all new features and examples
- Updated CLI reference with new flags
- Added comprehensive CHANGELOG entries

---

## [2.6.0] - 2024-12-31

### Added
- **Orphan RAW separation**: New `orphan/` folder for unpaired RAW files (RAW without corresponding JPEG/HEIC)
  - Enabled by default (`--separate-orphan` / `-so` flag)
  - Helps photographers identify RAW files without JPEG after culling workflow
  - Supports JPEG (`.jpg`, `.jpeg`) and HEIC (`.heic`) pairing for iPhone ProRAW
  - Smart pairing detection: checks both source directory and destination folder (handles JPEG processed before RAW)
- CLI flag: `--separate-orphan` / `-so` (default: `true`)
- New test suite: `TestIsRawPaired` and `TestSplit_OrphanRawSeparation` (10 test cases)
  - Covers both processing orders (JPEG before RAW, RAW before JPEG)

### Changed
- Improved `findAssociatedJPEG()` to support HEIC format (iPhone ProRAW+HEIC workflow)
- Updated folder organization: `raw/` for paired RAW, `orphan/` for unpaired RAW

### Technical
- New config field: `Config.SeparateOrphanRaw` (default: `true`)
- New constant: `orphanFolderName = "orphan"`
- New function: `isRawPaired(rawPath, basePath) bool` in `handler/splitter.go`
- Updated `processPicture()` to route RAW files to `raw/` or `orphan/` based on pairing status
- Enhanced `findAssociatedJPEG()` with HEIC support (`.heic`, `.HEIC` extensions)

### Documentation
- New use case: "Photographer workflow: Culling RAW files" in README
- Updated "Smart Organization" feature description with orphan folder mention
- CLI Reference updated with `--separate-orphan` flag

### Example
```bash
# Default behavior (orphan separation enabled)
picsplit /photos

# Disable orphan separation (old behavior)
picsplit /photos --separate-orphan=false

# Result structure:
# photos/
# └── 2024 - 1220 - 1400/
#     ├── PHOTO_01.JPG
#     ├── raw/              # Paired RAW
#     │   └── PHOTO_01.NEF
#     └── orphan/           # Unpaired RAW
#         └── PHOTO_02.NEF
```

---

## [2.5.2] - 2024-12-31

### Added
- Automatic version detection using Git tags
- `make version` command to display detected version
- Documentation for version management system in README

### Changed
- Simplified build system (removed hardcoded version variables)
- Build flags now inject version via ldflags automatically
- Improved consistency between local and CI builds
- Enhanced README with new Building section

### Technical
- Refactored `getBuildInfo()` to use ldflags-injected version
- Added `fetch-depth: 0` in all CI workflow jobs for tag availability
- Updated GoReleaser config with automatic version injection via `{{.Version}}`
- Makefile now uses `git describe` for automatic version detection

---

## [2.5.1] - 2024-12-31

### Changed
- Modernized build configuration for Go 1.25
- Removed obsolete ldflags from GoReleaser (version info now via runtime/debug)
- Cleaned up Makefile (removed hardcoded VERSION variable)

### Technical
- Version info now handled by `runtime/debug.ReadBuildInfo`
- Simplified build flags to only use `-s -w` for binary size optimization
- Fixed typo in golangci-lint configuration comment

---

## [2.5.0] - 2024-12-20

### Added
- **Custom file extension support** via CLI flags
  - `--photo-ext` / `-pext`: Add custom photo extensions
  - `--video-ext` / `-vext`: Add custom video extensions
  - `--raw-ext` / `-rext`: Add custom RAW extensions
- Runtime extension configuration without recompiling
- Support for comma-separated extension lists (e.g., `--photo-ext png,bmp`)
- Extension validation (max 8 characters, alphanumeric only)
- Case-insensitive extension matching

### Improved
- **Smarter NoLocation handling in GPS mode**
  - `NoLocation/` folder only created when location clusters exist AND some files lack GPS
  - When ALL files lack GPS: time-based folders created at root (no unnecessary NoLocation segregation)
  - More intuitive folder structure for photos without GPS data

### Technical
- New `handler/extensions.go` (~180 lines) with extension management
- New `handler/extensions_test.go` (~320 lines, 18 test cases, 100% coverage)
- New `executionContext` struct for runtime extension maps
- Updated `Config` and `MergeConfig` with custom extension fields
- Refactored handlers to use `executionContext` for extension checks
- CLI flag implementation with `parseExtensions()` function

### Notes
- Custom extensions are **additive** (extend defaults, never remove them)
- ⚠️ Flag order matters: flags must come BEFORE paths (urfave/cli limitation)
- Extensions validated on startup with clear error messages

**Closes**: Issue #3

---

## [2.4.0] - 2024-12-20

### Added
- **Merge command** to combine time-based folders
- Interactive conflict resolution with 5 options:
  - Rename: Generate unique filename
  - Skip: Keep target version
  - Overwrite: Replace with source file
  - Apply to all: Use same action for remaining conflicts
  - Quit: Abort merge operation
- `--force` flag for automatic conflict overwrite (no prompts)
- `--dryrun` flag for merge preview
- Media folder validation (only folders with media files can be merged)
- Automatic source folder cleanup after successful merge
- Structure preservation for `mov/` and `raw/` subdirectories

### Technical
- New `handler/merger.go` (~430 lines) with merge orchestration
- New `handler/merger_test.go` (~680 lines, 15+ test cases)
- New `MergeConfig` struct
- Validation functions: `isMediaFile()`, `isMediaFolder()`, `validateMergeFolders()`
- Conflict handling: `detectConflict()`, `askUserConflictResolution()`, `generateUniqueName()`
- Test coverage: 77.6%

### Limitations
- GPS location folders (e.g., `48.8566N-2.3522E/`) cannot be merged (contains nested time folders)
- Only time-based folders (e.g., `2025 - 0616 - 0945/`) are mergeable

**Closes**: Issue #4

---

## [2.3.0] - 2024-12-20

### Added
- **GPS location clustering** mode
  - Groups photos by geographic location first, then by time within each location
  - DBSCAN-like spatial clustering algorithm
  - Configurable clustering radius (default: 2km)
- New CLI flags:
  - `--gps` / `-g`: Enable GPS location clustering (opt-in, default: false)
  - `--gps-radius` / `-gr`: Set clustering radius in meters (default: 2000)
- `NoLocation/` folder for files without GPS coordinates
- Haversine distance calculation for accurate geographic distances
- Folder naming: `<Lat>N/S-<Lon>E/W` (e.g., `48.8566N-2.3522E`)

### Technical
- New `handler/geo.go` with geographic calculations:
  - Haversine distance formula
  - Centroid calculation
  - Coordinate formatting
- New `handler/clustering.go` with spatial clustering logic
- New `GPSCoord` and `LocationCluster` structs
- Updated `Config` with `UseGPS` and `GPSRadius` fields
- Test coverage: 100% for GPS modules (30 test cases)

### Algorithm
- **Spatial clustering**: Files within radius belong to same location cluster
- **Temporal grouping**: Within each location, files grouped by time gaps
- **NoLocation handling**: Files without GPS placed in separate folder (only when location clusters exist)

---

## [2.2.0] - 2024-12-20

### Added
- **EXIF metadata support** for photos
  - Dates extracted from EXIF `DateTimeOriginal` field
  - More accurate than file modification times
- **Video metadata support** for MP4/MOV files
  - Extraction from `creation_time` metadata
- **RAW+JPEG pairing**
  - RAW files automatically share EXIF data from associated JPEG
  - Example: `PHOTO_01.NEF` uses EXIF from `PHOTO_01.JPG`
- GPS coordinate extraction from EXIF (preparation for v2.3.0)
- CLI flag: `--use-exif` (default: true) to enable/disable EXIF extraction
- Date validation: dates must be between 1990 and now+1 day

### Changed
- **Strict fallback mode**: If ANY file lacks valid EXIF, ALL files use ModTime
- Internal refactoring to use `FileMetadata` struct instead of raw `os.FileInfo`

### Technical
- New `handler/exif.go` with EXIF/video metadata extraction
- New `FileMetadata` struct with date source tracking
- New dependencies:
  - `github.com/rwcarlsen/goexif` for EXIF parsing
  - `github.com/abema/go-mp4` for video metadata

### Metadata Priority
1. Photos: EXIF DateTimeOriginal
2. RAW files: EXIF from paired JPEG
3. Videos: MP4/MOV creation_time
4. Fallback: File modification time

---

## [2.1.0] - 2024-12-19

### Improved
- **Gap-based event detection algorithm**
  - Files grouped by temporal gaps instead of rounded timestamps
  - Folder names use exact timestamp of first file (no more rounding)
  - Better handling of continuous sessions across hour boundaries
  - More natural event detection based on shooting patterns

### Changed
- Refactored `Split()` function with new grouping algorithm
- New functions: `collectMediaFiles()`, `sortFilesByModTime()`, `groupFilesByGaps()`, `processGroup()`
- Removed obsolete functions: `listDirectories()`, `findOrCreateDatedFolder()`, `processFiles()`

### Migration Note
Running v2.1.0 on v2.0.0-organized folders will create new folders.  
**Best practice**: Reorganize from original source files.

### Example
**Before (v2.0.0)**: Files rounded to nearest delta interval  
**After (v2.1.0)**: Files grouped when gap exceeds delta

---

## [2.0.0] - 2024-12-19

### Breaking Changes
- Migrated from `urfave/cli` v1 to v2
- Go version requirement: 1.25+
- `handler.Split()` signature changed (now uses `Config` struct)

### Added
- Support for modern image formats:
  - HEIC, HEIF (Apple)
  - WebP (Google)
  - AVIF (AV1)
- Support for additional RAW formats:
  - DNG (Adobe)
  - ARW (Sony)
  - ORF (Olympus)
  - RAF (Fujifilm)
- Comprehensive test suite (80%+ code coverage)
- New `handler.Config` struct for better configuration management
- Improved error handling with error wrapping (`fmt.Errorf` with `%w`)
- Better dry-run mode with `[DRY RUN]` prefix in logs

### Changed
- Updated dependencies:
  - `github.com/sirupsen/logrus`: v1.3.0 → v1.9.3
  - `github.com/urfave/cli`: v1.20.0 → v2.27.5
- Replaced deprecated `file.Readdir()` with modern `os.ReadDir()`
- Refactored code to use named constants instead of magic strings
- Changed file move logs from `Warn` to `Info` level
- Split monolithic functions into smaller, testable functions
- Improved Makefile with coverage targets

### Removed
- `etc/mktest.sh` (replaced by Go test fixtures using `t.TempDir()`)

### Technical
- CI/CD pipeline with GitHub Actions
- Automated releases with GoReleaser (multi-platform binaries)
- Security scanning with CodeQL
- Test coverage reporting

---

## [1.0.0] - 2019-01-09

### Added
- Initial public release
- Configurable delta for time gap detection
- Move movies to separate `mov/` folder
- Move RAW files to separate `raw/` folder
- Dry-run mode for safe previewing
- Basic DCIM folder organization

---

## [0.0.1] - 2015-04-17

### Added
- Project start
- Migration from shell script to Go
- Basic file organization functionality

---

[Unreleased]: https://github.com/sebastienfr/picsplit/compare/v2.12.0...HEAD
[2.12.0]: https://github.com/sebastienfr/picsplit/compare/v2.11.0...v2.12.0
[2.11.0]: https://github.com/sebastienfr/picsplit/compare/v2.10.0...v2.11.0
[2.10.0]: https://github.com/sebastienfr/picsplit/compare/v2.9.0...v2.10.0
[2.9.0]: https://github.com/sebastienfr/picsplit/compare/v2.8.0...v2.9.0
[2.8.0]: https://github.com/sebastienfr/picsplit/compare/v2.7.0...v2.8.0
[2.7.0]: https://github.com/sebastienfr/picsplit/compare/v2.6.0...v2.7.0
[2.6.0]: https://github.com/sebastienfr/picsplit/compare/v2.5.2...v2.6.0
[2.5.2]: https://github.com/sebastienfr/picsplit/compare/v2.5.1...v2.5.2
[2.5.1]: https://github.com/sebastienfr/picsplit/compare/v2.5.0...v2.5.1
[2.5.0]: https://github.com/sebastienfr/picsplit/compare/v2.4.0...v2.5.0
[2.4.0]: https://github.com/sebastienfr/picsplit/compare/v2.3.0...v2.4.0
[2.3.0]: https://github.com/sebastienfr/picsplit/compare/v2.2.0...v2.3.0
[2.2.0]: https://github.com/sebastienfr/picsplit/compare/v2.1.0...v2.2.0
[2.1.0]: https://github.com/sebastienfr/picsplit/compare/v2.0.0...v2.1.0
[2.0.0]: https://github.com/sebastienfr/picsplit/compare/v1.0.0...v2.0.0
[1.0.0]: https://github.com/sebastienfr/picsplit/releases/tag/v1.0.0
[0.0.1]: https://github.com/sebastienfr/picsplit/commit/first
