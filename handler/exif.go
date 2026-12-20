package handler

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/abema/go-mp4"
	"github.com/rwcarlsen/goexif/exif"
)

// DateSource indicates the origin of the extracted date
type DateSource int

const (
	// DateSourceModTime indicates the date comes from the file system
	DateSourceModTime DateSource = iota
	// DateSourceEXIF indicates the date comes from EXIF metadata
	DateSourceEXIF
	// DateSourceVideoMeta indicates the date comes from video metadata
	DateSourceVideoMeta
)

const (
	minValidYear  = 1990
	maxFutureDays = 1 // tolerance for clock skew

	// QuickTime metadata written by iPhones and most recent cameras
	quickTimeCreationDateKey = "com.apple.quicktime.creationdate"
	quickTimeLocationKey     = "com.apple.quicktime.location.ISO6709"
	quickTimeDateLayout      = "2006-01-02T15:04:05-0700"
	quickTimeDataHeaderSize  = 16 // size, "data", type and locale before the value

	// Some cameras store local time in the UTC movie header: tolerance when comparing it with the file time
	localAsUTCTolerance = 5 * time.Second

	// HEIC, AVIF and WebP keep their EXIF block near the start of the file
	maxEXIFSearchBytes  = 4 << 20
	jpegEXIFSearchBytes = 64 << 10 // the EXIF segment of a JPEG is within its first 64 KB
	maxIFDs             = 1000     // real files hold a handful of directories
	ifdEntrySize        = 12
)

// errIFDCycle rejects EXIF data that goexif would decode forever
var errIFDCycle = errors.New("EXIF directories form a loop")

var (
	// EXIF blocks start with "Exif\0\0" (JPEG, HEIC) or follow a RIFF "EXIF" chunk header (WebP)
	exifBlockPrefix = []byte("Exif\x00\x00")
	webpEXIFChunk   = []byte("EXIF")
	pngEXIFChunk    = []byte("eXIf")
	// Canon CR3 stores its EXIF directory (with the capture date) in a CMT2 box, IFD0 in CMT1
	cr3EXIFBox  = []byte("CMT2")
	cr3IFD0Box  = []byte("CMT1")
	tiffHeaders = [][]byte{[]byte("II*\x00"), []byte("MM\x00*")}

	// ISO 6709 in decimal degrees, as written by iPhones: +48.8566+002.3522+035.000/
	iso6709Pattern = regexp.MustCompile(`^([+-]\d+(?:\.\d+)?)([+-]\d+(?:\.\d+)?)`)

	// iPhone names the edited version of IMG_1234 as IMG_E1234
	iphoneNamePattern = regexp.MustCompile(`(?i)^(IMG_)(\d.*)$`)

	// Preferred companions of a RAW file when looking for its date
	preferredPhotoExtensions = []string{".jpg", ".jpeg", ".heic", ".heif"}
)

const (
	dateSourceModTimeStr   = "ModTime"
	dateSourceEXIFStr      = "EXIF"
	dateSourceVideoMetaStr = "VideoMeta"
)

// String returns a text representation of the date source
func (ds DateSource) String() string {
	switch ds {
	case DateSourceEXIF:
		return dateSourceEXIFStr
	case DateSourceVideoMeta:
		return dateSourceVideoMetaStr
	default:
		return dateSourceModTimeStr
	}
}

// GPSCoord represents GPS coordinates
type GPSCoord struct {
	Lat float64
	Lon float64
}

// FileMetadata contains all metadata extracted from a file
type FileMetadata struct {
	FileInfo os.FileInfo
	DateTime time.Time
	GPS      *GPSCoord
	Source   DateSource

	path           string // where the file is, see sourcePath
	existingFolder string // dated folder holding the file when it is already sorted
}

// sourcePath returns where the file is, by default directly in basePath
func (f FileMetadata) sourcePath(basePath string) string {
	if f.path != "" {
		return f.path
	}
	return filepath.Join(basePath, f.FileInfo.Name())
}

// ExtractMetadata extracts all metadata from a file (date and GPS if available)
// Uses execution context to respect custom extensions
func ExtractMetadata(ctx *executionContext, filePath string, info os.FileInfo) (*FileMetadata, error) {
	metadata := &FileMetadata{
		FileInfo: info,
		DateTime: fileTime(info),
		GPS:      nil,
		Source:   DateSourceModTime,
		path:     filePath,
	}

	// Determine file type using context
	if ctx.isPhoto(info.Name()) {
		dateTime, gps, err := extractEXIFAll(filePath)

		// goexif cannot decode every RAW format: use the photo of the same shot instead
		if ctx.isRaw(info.Name()) && (err != nil || !isValidDateTime(dateTime)) {
			for _, companion := range findCompanionPhotos(ctx, filePath) {
				companionDate, companionGPS, companionErr := extractEXIFAll(companion)
				if gps == nil {
					gps = companionGPS
				}
				if companionErr == nil && isValidDateTime(companionDate) {
					dateTime, err = companionDate, nil
					slog.Debug("using companion photo date for RAW file", "photo", companion, "raw", info.Name())
					break
				}
			}
		}

		if err == nil && isValidDateTime(dateTime) {
			metadata.DateTime = dateTime
			metadata.Source = DateSourceEXIF
			slog.Debug("extracted EXIF date", "file", info.Name(), "date", dateTime.Format(time.RFC3339))
		} else {
			slog.Debug("failed to extract EXIF date", "file", info.Name(), "error", err)
		}
		if gps != nil {
			metadata.GPS = gps
			slog.Debug("extracted GPS coordinates", "file", info.Name(), "lat", gps.Lat, "lon", gps.Lon)
		}
	} else if ctx.isMovie(info.Name()) && isoMediaExtensions[strings.ToLower(filepath.Ext(info.Name()))] {
		dateTime, gps, err := extractVideoMetadata(filePath)
		if err == nil && isValidDateTime(dateTime) {
			metadata.DateTime = dateTime
			metadata.Source = DateSourceVideoMeta
			slog.Debug("extracted video metadata", "file", info.Name(), "date", dateTime.Format(time.RFC3339))
		} else {
			slog.Debug("failed to extract video metadata", "file", info.Name(), "error", err)
		}
		if gps != nil {
			metadata.GPS = gps
			slog.Debug("extracted GPS coordinates", "file", info.Name(), "lat", gps.Lat, "lon", gps.Lon)
		}
	}

	return metadata, nil
}

// extractEXIFDate extracts the DateTimeOriginal from a photo
func extractEXIFDate(filePath string) (time.Time, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()

	x, err := exif.Decode(f)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to decode EXIF: %w", err)
	}

	// Search for DateTimeOriginal (preferred) or DateTime
	dateTime, err := x.DateTime()
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to get DateTime: %w", err)
	}

	return dateTime, nil
}

// videoMetadata holds what picsplit reads from an MP4/MOV file
type videoMetadata struct {
	creationDate   string    // QuickTime creationdate: capture time with its UTC offset
	location       string    // QuickTime ISO 6709 location
	movieCreation  time.Time // movie header creation time, UTC per the specification
	movieDuration  time.Duration
	hasMovieHeader bool
}

// readVideoMetadata reads the movie header and the QuickTime metadata keys.
// Only these few boxes are read: the media data is skipped, never loaded.
func readVideoMetadata(r io.ReadSeeker) (videoMetadata, error) {
	var md videoMetadata
	var keys []string

	_, err := mp4.ReadBoxStructure(r, func(h *mp4.ReadHandle) (any, error) {
		boxType := h.BoxInfo.Type
		depth := len(h.Path)

		switch {
		case boxType == mp4.BoxTypeMoov() && depth == 1,
			boxType == mp4.BoxTypeMeta() && depth == 2,
			boxType == mp4.BoxTypeIlst() && depth == 3:
			return h.Expand()

		case boxType == mp4.BoxTypeMvhd() && depth == 2:
			box, _, err := h.ReadPayload()
			if err != nil {
				return nil, err
			}
			mvhd := box.(*mp4.Mvhd)
			md.movieCreation = mp4Epoch.Add(time.Duration(mvhd.GetCreationTime()) * time.Second)
			if mvhd.Timescale > 0 {
				md.movieDuration = time.Duration(float64(mvhd.GetDuration()) / float64(mvhd.Timescale) * float64(time.Second))
			}
			md.hasMovieHeader = true

		case boxType == mp4.BoxTypeKeys() && depth == 3:
			box, _, err := h.ReadPayload()
			if err != nil {
				return nil, err
			}
			for _, entry := range box.(*mp4.Keys).Entries {
				keys = append(keys, string(entry.KeyValue))
			}

		case depth == 4 && h.Path[2] == mp4.BoxTypeIlst():
			// Items are numbered after their key: the first key is item 1
			index := int(binary.BigEndian.Uint32(boxType[:]))
			if index < 1 || index > len(keys) {
				return nil, nil
			}
			var data bytes.Buffer
			if _, err := h.ReadData(&data); err != nil {
				return nil, err
			}
			if data.Len() <= quickTimeDataHeaderSize {
				return nil, nil
			}
			value := string(data.Bytes()[quickTimeDataHeaderSize:])
			switch keys[index-1] {
			case quickTimeCreationDateKey:
				md.creationDate = value
			case quickTimeLocationKey:
				md.location = value
			}
		}

		return nil, nil
	})

	return md, err
}

var mp4Epoch = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)

// extractVideoMetadata extracts the capture date and GPS position of an MP4/MOV video.
// Dates are capture wall clock in the local time zone, like goexif gives for photos.
func extractVideoMetadata(filePath string) (time.Time, *GPSCoord, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("failed to open video: %w", err)
	}
	defer f.Close()

	fileInfo, err := f.Stat()
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("failed to stat video: %w", err)
	}

	// A damaged box after the useful ones must not discard what was already read
	md, walkErr := readVideoMetadata(f)
	gps := parseISO6709(md.location)

	// The movie header of an edited iPhone video holds the export time: prefer the capture date
	if captured, err := time.Parse(quickTimeDateLayout, strings.TrimSpace(md.creationDate)); err == nil {
		return wallClock(captured), gps, nil
	}

	if md.hasMovieHeader {
		return movieHeaderTime(md, fileInfo, filePath), gps, nil
	}

	if walkErr != nil {
		return time.Time{}, gps, fmt.Errorf("failed to parse MP4: %w", walkErr)
	}
	return time.Time{}, gps, fmt.Errorf("no creation time found in video metadata")
}

// movieHeaderTime interprets the movie header creation time, which should be UTC
// but is local time on some cameras (Nikon and others), and the export time of edited videos
func movieHeaderTime(md videoMetadata, info os.FileInfo, filePath string) time.Time {
	asUTC := md.movieCreation
	asLocal := wallClock(asUTC)
	modTime := info.ModTime()

	// The file is written while recording: its time lies between the start and the end of the clip
	fits := func(start time.Time) bool {
		elapsed := modTime.Sub(start)
		return elapsed >= -localAsUTCTolerance && elapsed <= md.movieDuration+localAsUTCTolerance
	}

	if fits(asLocal) && !fits(asUTC) {
		slog.Debug("MP4 timestamp appears to be local time (stored as UTC)",
			"file", filepath.Base(filePath), "corrected_time", asLocal)
		return asLocal
	}

	// A file cannot exist before its recording started: the header holds a later export time
	if created := fileTime(info); created.Before(asUTC.Add(-localAsUTCTolerance)) {
		slog.Debug("movie header later than the file, using the file time",
			"file", filepath.Base(filePath), "header_time", asUTC.Local(), "file_time", created)
		return created
	}
	return asUTC.Local()
}

// wallClock keeps the clock time of t but places it in the local time zone
func wallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.Local)
}

// parseISO6709 reads the position of a QuickTime location, or returns nil
func parseISO6709(location string) *GPSCoord {
	match := iso6709Pattern.FindStringSubmatch(location)
	if match == nil {
		return nil
	}
	lat, latErr := strconv.ParseFloat(match[1], 64)
	lon, lonErr := strconv.ParseFloat(match[2], 64)
	if latErr != nil || lonErr != nil || !isValidGPS(lat, lon) {
		return nil
	}
	return &GPSCoord{Lat: lat, Lon: lon}
}

// isValidGPS rejects missing positions: NaN (0/0 rationals), out of range, or 0,0
func isValidGPS(lat, lon float64) bool {
	if math.IsNaN(lat) || math.IsNaN(lon) || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return false
	}
	return !(lat == 0 && lon == 0)
}

// extractGPS extracts GPS coordinates from EXIF
func extractGPS(filePath string) (*GPSCoord, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()

	x, err := exif.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("failed to decode EXIF: %w", err)
	}

	lat, lon, err := x.LatLong()
	if err != nil {
		return nil, fmt.Errorf("failed to get GPS coordinates: %w", err)
	}

	// Verify coordinates are not null (default value)
	if lat == 0 && lon == 0 {
		return nil, fmt.Errorf("GPS coordinates are zero")
	}

	return &GPSCoord{
		Lat: lat,
		Lon: lon,
	}, nil
}

// extractEXIFAll extracts both DateTime and GPS from a single EXIF decode pass
func extractEXIFAll(filePath string) (time.Time, *GPSCoord, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer f.Close()

	x, err := decodeEXIF(f)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("failed to decode EXIF: %w", err)
	}

	dateTime, dateErr := x.DateTime()

	var gps *GPSCoord
	lat, lon, gpsErr := x.LatLong()
	if gpsErr == nil && isValidGPS(lat, lon) {
		gps = &GPSCoord{Lat: lat, Lon: lon}
	}

	if dateErr != nil {
		return time.Time{}, gps, fmt.Errorf("failed to get DateTime: %w", dateErr)
	}

	return dateTime, gps, nil
}

// isValidDateTime verifies the date is consistent
func isValidDateTime(t time.Time) bool {
	// Check minimum year
	if t.Year() < minValidYear {
		return false
	}

	// Verify it's not too far in the future
	maxFuture := time.Now().AddDate(0, 0, maxFutureDays)
	return !t.After(maxFuture)
}

// decodeEXIF decodes the EXIF of a photo. goexif reads JPEG and TIFF-based files;
// for HEIC, AVIF, WebP, or a JPEG with another block first, the EXIF block is searched in the file.
func decodeEXIF(f *os.File) (*exif.Exif, error) {
	// goexif decodes forever a directory chain that loops: look at the TIFF data first,
	// the file itself (TIFF, DNG…) or the EXIF segment of a JPEG, within its first segments
	start, err := io.ReadAll(io.LimitReader(f, jpegEXIFSearchBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to read file: %w", err)
	}
	isCyclic := func(block []byte) bool { return hasIFDCycle(bytes.NewReader(block)) }
	err = errIFDCycle
	if !hasIFDCycle(f) && !slices.ContainsFunc(exifBlocks(start), isCyclic) {
		if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
			return nil, seekErr
		}
		var x *exif.Exif
		if x, err = exif.Decode(f); isUsableEXIF(x, err) {
			return x, nil
		}
	}

	if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
		return nil, err
	}
	head, readErr := io.ReadAll(io.LimitReader(f, maxEXIFSearchBytes))
	if readErr != nil {
		return nil, err
	}

	for _, block := range exifBlocks(head) {
		if isCyclic(block) {
			continue
		}
		if x, blockErr := exif.Decode(bytes.NewReader(block)); isUsableEXIF(x, blockErr) {
			return x, nil
		}
	}
	return nil, err
}

// hasIFDCycle reports TIFF data whose chain of directories loops or never ends
func hasIFDCycle(r io.ReaderAt) bool {
	header := make([]byte, 8)
	if _, err := r.ReadAt(header, 0); err != nil || !hasTIFFHeader(header) {
		return false
	}
	var order binary.ByteOrder = binary.BigEndian
	if header[0] == 'I' {
		order = binary.LittleEndian
	}

	visited := make(map[uint32]bool)
	field := make([]byte, 4)
	for offset := order.Uint32(header[4:]); offset != 0; offset = order.Uint32(field) {
		if visited[offset] || len(visited) >= maxIFDs {
			return true
		}
		visited[offset] = true

		if _, err := r.ReadAt(field[:2], int64(offset)); err != nil {
			return false // truncated: goexif stops with an error
		}
		entries := int64(order.Uint16(field[:2]))
		if _, err := r.ReadAt(field, int64(offset)+2+entries*ifdEntrySize); err != nil {
			return false
		}
	}
	return false
}

// exifBlocks returns the candidate EXIF blocks of a file, each starting with a TIFF header
func exifBlocks(head []byte) [][]byte {
	var blocks [][]byte
	markers := []struct {
		marker []byte
		skip   int // bytes between the marker and the TIFF header
	}{
		{exifBlockPrefix, len(exifBlockPrefix)},
		{webpEXIFChunk, len(webpEXIFChunk) + 4}, // followed by the chunk size
		{pngEXIFChunk, len(pngEXIFChunk)},
		{cr3EXIFBox, len(cr3EXIFBox)},
		{cr3IFD0Box, len(cr3IFD0Box)},
	}

	for _, m := range markers {
		for offset := 0; ; {
			found := bytes.Index(head[offset:], m.marker)
			if found < 0 {
				break
			}
			start := offset + found + m.skip
			offset += found + len(m.marker)
			if start < len(head) && hasTIFFHeader(head[start:]) {
				blocks = append(blocks, head[start:])
			}
		}
	}
	return blocks
}

// isUsableEXIF accepts EXIF decoded with a non-critical error, such as a damaged GPS block
func isUsableEXIF(x *exif.Exif, err error) bool {
	return x != nil && (err == nil || !exif.IsCriticalError(err))
}

func hasTIFFHeader(b []byte) bool {
	for _, header := range tiffHeaders {
		if bytes.HasPrefix(b, header) {
			return true
		}
	}
	return false
}

// findCompanionPhotos lists the photos of the same shot as a RAW file, most likely first:
// PHOTO_01.NEF → PHOTO_01.jpg, PHOTO_01.HEIC… and for iPhone IMG_1234.DNG → IMG_E1234.JPG
func findCompanionPhotos(ctx *executionContext, rawPath string) []string {
	dir := filepath.Dir(rawPath)
	stem := strings.TrimSuffix(filepath.Base(rawPath), filepath.Ext(rawPath))

	stems := []string{stem}
	if match := iphoneNamePattern.FindStringSubmatch(stem); match != nil {
		stems = append(stems, match[1]+"E"+match[2])
	}

	var companions []string
	for _, candidateStem := range stems {
		for _, ext := range ctx.photoSearchExtensions() {
			candidate := filepath.Join(dir, candidateStem+ext)
			if _, err := os.Stat(candidate); err == nil {
				companions = append(companions, candidate)
			}
		}
	}
	return companions
}
