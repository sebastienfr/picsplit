package handler

import (
	"bytes"
	"encoding/binary"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// box builds an MP4 box
func box(boxType string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, boxType...), body...)
}

func u32be(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// quickTimeVideo is the metadata of a test video
type quickTimeVideo struct {
	movieCreation time.Time // movie header creation time, written as is in seconds since 1904 UTC
	duration      time.Duration
	creationDate  string // com.apple.quicktime.creationdate, omitted when empty
	location      string // com.apple.quicktime.location.ISO6709, omitted when empty
	truncatedMdat bool   // media data announced larger than the file
}

// write creates a MOV laid out like an iPhone one: ftyp, wide, mdat, then moov
func (v quickTimeVideo) write(t *testing.T, path string, modTime time.Time) {
	t.Helper()
	const timescale = 600

	mvhd := []byte{0, 0, 0, 0}
	mvhd = append(mvhd, u32be(uint32(v.movieCreation.Unix()+2082844800))...)
	mvhd = append(mvhd, u32be(0)...)
	mvhd = append(mvhd, u32be(timescale)...)
	mvhd = append(mvhd, u32be(uint32(v.duration.Seconds()*timescale))...)
	mvhd = append(mvhd, make([]byte, 80)...)

	var keys, items [][]byte
	for _, kv := range [][2]string{{quickTimeCreationDateKey, v.creationDate}, {quickTimeLocationKey, v.location}} {
		if kv[1] == "" {
			continue
		}
		keys = append(keys, append(append(u32be(uint32(8+len(kv[0]))), "mdta"...), kv[0]...))
		index := uint32(len(keys))
		data := box("data", u32be(1), u32be(0), []byte(kv[1]))
		items = append(items, append(append(u32be(uint32(8+len(data))), u32be(index)...), data...))
	}
	keysBox := box("keys", u32be(0), u32be(uint32(len(keys))), bytes.Join(keys, nil))
	moov := box("moov", box("mvhd", mvhd), box("meta", keysBox, box("ilst", items...)))

	mdat := box("mdat", make([]byte, 64))
	file := bytes.Join([][]byte{box("ftyp", []byte("qt  "), u32be(0), []byte("qt  ")), box("wide"), mdat, moov}, nil)
	if v.truncatedMdat {
		mdat = append(u32be(1<<30), "mdat"...)
		file = bytes.Join([][]byte{box("ftyp", []byte("qt  "), u32be(0), []byte("qt  ")), moov, mdat, make([]byte, 64)}, nil)
	}

	if err := os.WriteFile(path, file, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

// inZone runs the test with a local time zone other than UTC, so that UTC mistakes show
func inZone(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("time zone %s not available: %v", name, err)
	}
	saved := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = saved })
	return zone
}

func TestExtractVideoMetadata_QuickTime(t *testing.T) {
	paris := inZone(t, "Europe/Paris")
	capture := time.Date(2025, 7, 23, 20, 10, 16, 0, paris)

	tests := []struct {
		name    string
		video   quickTimeVideo
		modTime time.Time
		want    time.Time
		wantGPS *GPSCoord
	}{
		{
			name: "edited iPhone video: capture date wins over the export time",
			video: quickTimeVideo{movieCreation: capture.Add(10 * time.Hour), creationDate: "2025-07-23T20:10:16+0200",
				location: "+48.8566+002.3522+035.000/"},
			modTime: capture.Add(10 * time.Hour),
			want:    capture,
			wantGPS: &GPSCoord{Lat: 48.8566, Lon: 2.3522},
		},
		{
			name:    "filmed abroad: capture wall clock, like photos",
			video:   quickTimeVideo{movieCreation: capture, creationDate: "2025-07-23T10:05:00+0900"},
			modTime: capture,
			want:    time.Date(2025, 7, 23, 10, 5, 0, 0, paris),
		},
		{
			name:    "movie header in UTC",
			video:   quickTimeVideo{movieCreation: time.Date(2025, 7, 20, 22, 30, 0, 0, time.UTC), duration: 10 * time.Second},
			modTime: time.Date(2025, 7, 21, 0, 30, 10, 0, paris),
			want:    time.Date(2025, 7, 21, 0, 30, 0, 0, paris),
		},
		{
			name:    "one-minute clip with local time stored as UTC",
			video:   quickTimeVideo{movieCreation: time.Date(2025, 7, 20, 21, 45, 3, 0, time.UTC), duration: time.Minute},
			modTime: time.Date(2025, 7, 20, 21, 46, 3, 0, paris),
			want:    time.Date(2025, 7, 20, 21, 45, 3, 0, paris),
		},
		{
			name:    "local time stored as UTC across midnight",
			video:   quickTimeVideo{movieCreation: time.Date(2025, 7, 20, 23, 59, 58, 0, time.UTC), duration: 3 * time.Second},
			modTime: time.Date(2025, 7, 21, 0, 0, 1, 0, paris),
			want:    time.Date(2025, 7, 20, 23, 59, 58, 0, paris),
		},
		{
			name:    "movie header later than the file: export time",
			video:   quickTimeVideo{movieCreation: capture.Add(27 * time.Minute)},
			modTime: capture,
			want:    capture,
		},
		{
			name:    "damaged media data after the metadata",
			video:   quickTimeVideo{movieCreation: capture, creationDate: "2025-07-23T20:10:16+0200", truncatedMdat: true},
			modTime: capture,
			want:    capture,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "IMG_1.MOV")
			tt.video.write(t, path, tt.modTime)

			got, gps, err := extractVideoMetadata(path)
			if err != nil {
				t.Fatalf("extractVideoMetadata() error: %v", err)
			}
			if !got.Equal(tt.want) || got.Format(dateFormatPattern) != tt.want.Format(dateFormatPattern) {
				t.Errorf("got %v, folder %q; want %v, folder %q", got, got.Format(dateFormatPattern), tt.want, tt.want.Format(dateFormatPattern))
			}
			if (gps == nil) != (tt.wantGPS == nil) || gps != nil && *gps != *tt.wantGPS {
				t.Errorf("got GPS %v, want %v", gps, tt.wantGPS)
			}
		})
	}
}

func TestExtractMetadata_EXIFOutsideJPEG(t *testing.T) {
	date := time.Date(2023, 5, 6, 7, 8, 9, 0, time.Local)
	exifBlock := createMinimalEXIFData(date)
	tiff := exifBlock[len("Exif\x00\x00"):]

	tests := []struct {
		name    string
		file    string
		content []byte
	}{
		{"HEIC, with an item table entry named Exif first", "IMG_1.HEIC",
			bytes.Join([][]byte{box("ftyp", []byte("heic")), []byte("Exif\x00\x00infe"), box("mdat", exifBlock)}, nil)},
		{"WebP EXIF chunk", "IMG_1.WEBP",
			bytes.Join([][]byte{[]byte("RIFF\x00\x00\x00\x00WEBPVP8 \x04\x00\x00\x00abcdEXIF"), binary.LittleEndian.AppendUint32(nil, uint32(len(tiff))), tiff}, nil)},
		{"PNG eXIf chunk", "IMG_1.PNG",
			bytes.Join([][]byte{[]byte("\x89PNG\r\n\x1a\n"), u32be(uint32(len(tiff))), []byte("eXIf"), tiff}, nil)},
		{"Canon CR3: capture date of CMT2 wins over IFD0 in CMT1", "IMG_1.CR3",
			bytes.Join([][]byte{box("ftyp", []byte("crx ")),
				box("CMT1", createMinimalEXIFData(date.Add(time.Hour))[len("Exif\x00\x00"):]), box("CMT2", tiff)}, nil)},
		{"JPEG with XMP before EXIF", "IMG_1.JPG",
			bytes.Join([][]byte{{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x22}, []byte("http://ns.adobe.com/xap/1.0/\x00abc"),
				{0xFF, 0xE1, byte((len(exifBlock) + 2) >> 8), byte(len(exifBlock) + 2)}, exifBlock, {0xFF, 0xD9}}, nil)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tt.file)
			if err := os.WriteFile(path, tt.content, 0644); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			md, err := ExtractMetadata(newDefaultExecutionContext(), path, info)
			if err != nil || md.Source != DateSourceEXIF || !md.DateTime.Equal(date) {
				t.Errorf("got %v from %v (error %v), want %v from EXIF", md.DateTime, md.Source, err, date)
			}
		})
	}
}

func TestExtractMetadata_RAWDate(t *testing.T) {
	own := time.Date(2025, 8, 9, 23, 17, 29, 0, time.Local)
	other := time.Date(2025, 1, 1, 0, 9, 20, 0, time.Local)
	tiffOf := func(d time.Time) []byte { return createMinimalEXIFData(d)[len("Exif\x00\x00"):] }

	tests := []struct {
		name  string
		files map[string][]byte
		want  time.Time
	}{
		{"own EXIF wins over a same-number photo from another device",
			map[string][]byte{"IMG_5822.DNG": tiffOf(own), "IMG_5822.JPG": tiffOf(other)}, own},
		{"undecodable RAW uses the edited iPhone version",
			map[string][]byte{"IMG_5822.DNG": []byte("raw"), "IMG_E5822.JPG": tiffOf(own)}, own},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), content, 0644); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "IMG_5822.DNG")
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			md, _ := ExtractMetadata(newDefaultExecutionContext(), path, info)
			if !md.DateTime.Equal(tt.want) {
				t.Errorf("got %v from %v, want %v", md.DateTime, md.Source, tt.want)
			}
		})
	}
}

func TestIsValidGPS(t *testing.T) {
	nan := 0.0
	nan /= nan
	tests := []struct {
		lat, lon float64
		want     bool
	}{
		{48.8566, 2.3522, true},
		{0, 0, false},
		{nan, nan, false},
		{91, 2, false},
		{48, 181, false},
	}
	for _, tt := range tests {
		if got := isValidGPS(tt.lat, tt.lon); got != tt.want {
			t.Errorf("isValidGPS(%v, %v) = %v, want %v", tt.lat, tt.lon, got, tt.want)
		}
	}
	if parseISO6709("+4852+00221/") != nil {
		t.Error("degrees and minutes notation should be rejected, not read as degrees")
	}
}

func TestFileTime_UsesEarliestDate(t *testing.T) {
	path := createTestFileInDir(t, t.TempDir(), "IMG_1.PNG", "screenshot")
	later := time.Now().Add(48 * time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := birthTime(info); !ok {
		t.Skip("creation time not available on this system")
	}
	if !fileTime(info).Before(later) {
		t.Errorf("fileTime() = %v, want the creation time, before the modification time %v", fileTime(info), later)
	}
}

func TestSplit_EditFilesGoToTheClosestPhoto(t *testing.T) {
	january := time.Date(2025, 1, 1, 0, 9, 0, 0, time.Local)
	august := time.Date(2025, 8, 9, 23, 17, 0, 0, time.Local)
	dir := t.TempDir()
	for name, date := range map[string]time.Time{
		"IMG_7.JPG": january, "IMG_E7.JPG": august, "IMG_7.AAE": august,
		"IMG_8.MOV": august, "IMG_8.AAE": august,
	} {
		path := createTestFileInDir(t, dir, name, name)
		if err := os.Chtimes(path, date, date); err != nil {
			t.Fatal(err)
		}
	}

	cfg := splitConfig(dir)
	cfg.MinGroupSize = 1
	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, dir, map[string]string{
		"2025 - 0101 - 0009/IMG_7.JPG":     "IMG_7.JPG",
		"2025 - 0809 - 2317/IMG_E7.JPG":    "IMG_E7.JPG",
		"2025 - 0809 - 2317/IMG_7.AAE":     "IMG_7.AAE",
		"2025 - 0809 - 2317/mov/IMG_8.MOV": "IMG_8.MOV",
		"2025 - 0809 - 2317/IMG_8.AAE":     "IMG_8.AAE",
	})
}

// tiffWithEmptyGPS builds a little-endian TIFF with a capture date and GPS rationals of 0/0,
// as written by devices without a fix
func tiffWithEmptyGPS(date time.Time) []byte {
	le := binary.LittleEndian
	entry := func(tag, kind uint16, count, value uint32) []byte {
		b := le.AppendUint16(nil, tag)
		b = le.AppendUint16(b, kind)
		b = le.AppendUint32(b, count)
		return le.AppendUint32(b, value)
	}
	const (
		ifd0At     = 8
		exifIFDAt  = ifd0At + 2 + 2*12 + 4
		gpsIFDAt   = exifIFDAt + 2 + 12 + 4
		dateAt     = gpsIFDAt + 2 + 4*12 + 4
		rationalAt = dateAt + 20
	)
	b := []byte("II*\x00")
	b = le.AppendUint32(b, ifd0At)
	b = le.AppendUint16(b, 2)
	b = append(b, entry(0x8769, 4, 1, exifIFDAt)...)
	b = append(b, entry(0x8825, 4, 1, gpsIFDAt)...)
	b = le.AppendUint32(b, 0)
	b = le.AppendUint16(b, 1)
	b = append(b, entry(0x9003, 2, 20, dateAt)...)
	b = le.AppendUint32(b, 0)
	b = le.AppendUint16(b, 4)
	b = append(b, entry(1, 2, 2, 'N')...)
	b = append(b, entry(2, 5, 3, rationalAt)...)
	b = append(b, entry(3, 2, 2, 'E')...)
	b = append(b, entry(4, 5, 3, rationalAt)...)
	b = le.AppendUint32(b, 0)
	b = append(b, date.Format("2006:01:02 15:04:05")+"\x00"...)
	return append(b, make([]byte, 24)...) // three rationals of 0/0
}

func TestExtractMetadata_EmptyGPSIsIgnored(t *testing.T) {
	date := time.Date(2023, 5, 6, 7, 8, 9, 0, time.Local)
	path := filepath.Join(t.TempDir(), "IMG_1.DNG")
	if err := os.WriteFile(path, tiffWithEmptyGPS(date), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	md, _ := ExtractMetadata(newDefaultExecutionContext(), path, info)
	if !md.DateTime.Equal(date) {
		t.Errorf("got date %v, want %v", md.DateTime, date)
	}
	if md.GPS != nil {
		t.Errorf("got GPS %v, want none", *md.GPS)
	}
}

// Only ISO media files (MOV, MP4…) are parsed for boxes: other formats use the file time
func TestExtractMetadata_VideoWithoutReadableMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clip.MTS")
	fileDate := time.Date(2025, 7, 23, 20, 10, 16, 0, time.Local)
	quickTimeVideo{movieCreation: fileDate.AddDate(-3, 0, 0), creationDate: "2022-07-23T20:10:16+0200"}.write(t, path, fileDate)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	md, err := ExtractMetadata(newDefaultExecutionContext(), path, info)
	if err != nil || md.Source != DateSourceModTime || !md.DateTime.Equal(fileTime(info)) {
		t.Errorf("got %v from %v (error %v), want the file time", md.DateTime, md.Source, err)
	}
}

func TestCollectMediaFiles_ReportsSkippedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"IMG_1.JPG", "IMG_1.AAE", ".DS_Store", "notes.txt", "list.TXT", "drawing.svg", "README"} {
		createTestFileInDir(t, dir, name, name)
	}

	var logs bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })

	files, err := collectMediaFilesWithMetadata(splitConfig(dir), newDefaultExecutionContext())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Errorf("got %d media files, want 1", len(files))
	}
	for _, want := range []string{"count=4", `extensions="(none): 1, .svg: 1, .txt: 2"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log %q does not contain %s", logs.String(), want)
		}
	}
}

func TestSplit_ReportsEditFilesLeftInPlace(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"IMG_1.JPG", "IMG_1.AAE", "IMG_9.AAE", "IMG_A8.DAT"} {
		createTestFileInDir(t, dir, name, name)
	}

	var logs bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })

	cfg := splitConfig(dir)
	cfg.MinGroupSize = 1
	if err := Split(cfg); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"edit files left in place", "count=2", `files="IMG_9.AAE, IMG_A8.DAT"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log does not contain %s:\n%s", want, logs.String())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "IMG_9.AAE")); err != nil {
		t.Errorf("IMG_9.AAE should stay at the root: %v", err)
	}
}
