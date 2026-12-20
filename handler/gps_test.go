package handler

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestMain keeps the tests off the network: a geocoding request fails unless the test
// gives the service its own transport
func TestMain(m *testing.M) {
	http.DefaultTransport = offline
	os.Exit(m.Run())
}

var offline = &fakeTransport{respond: func(*http.Request) (*http.Response, error) {
	return nil, errors.New("tests do not use the network")
}}

// fakeTransport answers HTTP requests without the network and counts them
type fakeTransport struct {
	respond func(*http.Request) (*http.Response, error)
	calls   atomic.Int32
}

func (f *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return f.respond(req)
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

// geotaggedTIFF builds EXIF data holding a date and a GPS position
func geotaggedTIFF(date time.Time, lat, lon float64) []byte {
	le := binary.LittleEndian
	const (
		ifd0Offset   = 8
		gpsOffset    = ifd0Offset + 2 + 2*12 + 4
		latOffset    = gpsOffset + 2 + 4*12 + 4
		lonOffset    = latOffset + 24
		dateOffset   = lonOffset + 24
		typeASCII    = 2
		typeLong     = 4
		typeRational = 5
	)
	entry := func(b []byte, tag, typ uint16, count, value uint32) []byte {
		b = le.AppendUint16(b, tag)
		b = le.AppendUint16(b, typ)
		b = le.AppendUint32(b, count)
		return le.AppendUint32(b, value)
	}
	ref := func(positive bool, yes, no byte) uint32 {
		if positive {
			return uint32(yes)
		}
		return uint32(no)
	}
	rationals := func(b []byte, v float64) []byte {
		v = math.Abs(v)
		deg, minutes := math.Floor(v), math.Floor((v-math.Floor(v))*60)
		seconds := math.Round(((v-deg)*60 - minutes) * 60 * 10000)
		for _, r := range [][2]uint32{{uint32(deg), 1}, {uint32(minutes), 1}, {uint32(seconds), 10000}} {
			b = le.AppendUint32(b, r[0])
			b = le.AppendUint32(b, r[1])
		}
		return b
	}

	b := []byte("II*\x00")
	b = le.AppendUint32(b, ifd0Offset)
	b = le.AppendUint16(b, 2)
	b = entry(b, 0x8825, typeLong, 1, gpsOffset)
	b = entry(b, 0x9003, typeASCII, 20, dateOffset)
	b = le.AppendUint32(b, 0)
	b = le.AppendUint16(b, 4)
	b = entry(b, 0x0001, typeASCII, 2, ref(lat >= 0, 'N', 'S'))
	b = entry(b, 0x0002, typeRational, 3, latOffset)
	b = entry(b, 0x0003, typeASCII, 2, ref(lon >= 0, 'E', 'W'))
	b = entry(b, 0x0004, typeRational, 3, lonOffset)
	b = le.AppendUint32(b, 0)
	b = rationals(b, lat)
	b = rationals(b, lon)
	return append(b, date.Format("2006:01:02 15:04:05")+"\x00"...)
}

// createGeotaggedPhoto writes a JPEG taken at date and position
func createGeotaggedPhoto(t *testing.T, dir, name string, date time.Time, lat, lon float64) {
	t.Helper()
	tiff := append([]byte("Exif\x00\x00"), geotaggedTIFF(date, lat, lon)...)
	content := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, byte((len(tiff) + 2) >> 8), byte(len(tiff) + 2)}, tiff...)
	content = append(content, 0xFF, 0xD9)
	createTestFileInDir(t, dir, name, string(content))
}

func TestCreateGeotaggedPhoto(t *testing.T) {
	dir := t.TempDir()
	date := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	createGeotaggedPhoto(t, dir, "IMG_1.JPG", date, -33.8568, 151.2153)
	info, err := os.Stat(dir + "/IMG_1.JPG")
	if err != nil {
		t.Fatal(err)
	}

	md, err := ExtractMetadata(newDefaultExecutionContext(), dir+"/IMG_1.JPG", info)
	if err != nil {
		t.Fatal(err)
	}
	if !md.DateTime.Equal(date) || md.GPS == nil || math.Abs(md.GPS.Lat+33.8568) > 1e-6 || math.Abs(md.GPS.Lon-151.2153) > 1e-6 {
		t.Errorf("got %v at %+v", md.DateTime, md.GPS)
	}
}

// geocoder answers like Nominatim and BigDataCloud
func geocoder(nominatim, bigDataCloud func(*http.Request) (*http.Response, error)) *fakeTransport {
	return &fakeTransport{respond: func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "nominatim") {
			return nominatim(req)
		}
		return bigDataCloud(req)
	}}
}

// answer responds like a server, unless the request has run out of time
func answer(status int, body string) func(*http.Request) (*http.Response, error) {
	return func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return jsonResponse(status, body), nil
	}
}

func hang(req *http.Request) (*http.Response, error) {
	<-req.Context().Done()
	return nil, req.Context().Err()
}

func testGeocodingService(transport *fakeTransport) *GeocodingService {
	gs := NewGeocodingService()
	gs.client.Transport = transport
	gs.timeout, gs.rateLimit = 100*time.Millisecond, 0
	return gs
}

func TestReverseGeocode(t *testing.T) {
	const bigDataCloudParis = `{"city":"Paris","countryName":"France"}`
	failed := answer(http.StatusServiceUnavailable, "")
	tests := []struct {
		name                    string
		nominatim, bigDataCloud func(*http.Request) (*http.Response, error)
		want                    string
		unresolved              int
	}{
		{"city", answer(200, `{"address":{"city":"Paris","town":"T","country":"France"}}`), failed, "48.8566N-2.3522E - France - Paris", 0},
		{"town", answer(200, `{"address":{"town":"Sceaux","village":"V","country":"France"}}`), failed, "48.8566N-2.3522E - France - Sceaux", 0},
		{"village", answer(200, `{"address":{"village":"Barbizon","country":"France"}}`), failed, "48.8566N-2.3522E - France - Barbizon", 0},
		{"municipality", answer(200, `{"address":{"municipality":"Labaroche","county":"C","country":"France"}}`), failed, "48.8566N-2.3522E - France - Labaroche", 0},
		{"hamlet", answer(200, `{"address":{"hamlet":"Le Bois","county":"C","country":"France"}}`), failed, "48.8566N-2.3522E - France - Le Bois", 0},
		{"county", answer(200, `{"address":{"county":"Haut-Rhin","country":"France"}}`), failed, "48.8566N-2.3522E - France - Haut-Rhin", 0},
		{"country only", answer(200, `{"address":{"country":"France"}}`), failed, "48.8566N-2.3522E - France", 0},
		{"Nominatim error", failed, answer(200, bigDataCloudParis), "48.8566N-2.3522E - France - Paris", 0},
		{"Nominatim timeout", hang, answer(200, bigDataCloudParis), "48.8566N-2.3522E - France - Paris", 0},
		{"both fail", hang, failed, "48.8566N-2.3522E", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gs := testGeocodingService(geocoder(tt.nominatim, tt.bigDataCloud))
			if got := gs.ReverseGeocode(48.8566, 2.3522, true); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if got := gs.Unresolved(); got != tt.unresolved {
				t.Errorf("unresolved = %d, want %d", got, tt.unresolved)
			}
		})
	}
}

func TestReverseGeocode_SendsRoundedPositionsInEnglishOnce(t *testing.T) {
	var queries []string
	record := func(body string) func(*http.Request) (*http.Response, error) {
		return func(req *http.Request) (*http.Response, error) {
			queries = append(queries, req.URL.RawQuery)
			return jsonResponse(http.StatusOK, body), nil
		}
	}
	transport := geocoder(record(`{}`), record(`{"city":"Paris","countryName":"France"}`))
	gs := testGeocodingService(transport)

	first := gs.ReverseGeocode(48.8566, 2.3522, true)
	second := gs.ReverseGeocode(48.8571, 2.3519, true)

	if first != "48.8566N-2.3522E - France - Paris" || second != "48.8571N-2.3519E - France - Paris" {
		t.Errorf("got %q and %q", first, second)
	}
	if transport.calls.Load() != 2 {
		t.Errorf("got %d requests, want one to each service", transport.calls.Load())
	}
	for _, want := range []string{"lat=48.86&lon=2.35", "accept-language=en", "latitude=48.86&longitude=2.35", "localityLanguage=en"} {
		if !strings.Contains(strings.Join(queries, " "), want) {
			t.Errorf("requests %v miss %q", queries, want)
		}
	}
}

func TestClusterByLocation_BoundedLocations(t *testing.T) {
	// A road with a photo every 10 km, and a village on it where many photos were taken
	const radius = 15000
	var files []FileMetadata
	for k := range 11 {
		files = append(files, FileMetadata{GPS: &GPSCoord{Lat: 45, Lon: float64(k) * 0.13}})
	}
	for range 3 {
		files = append(files, FileMetadata{GPS: &GPSCoord{Lat: 45, Lon: 0.65}})
	}
	clusters, _ := ClusterByLocation(files, radius)

	if len(clusters) < 3 {
		t.Fatalf("a road should make several locations, got %d", len(clusters))
	}
	if clusters[0].Centroid != (GPSCoord{Lat: 45, Lon: 0.65}) || len(clusters[0].Files) != 6 {
		t.Errorf("the village should come first with its neighbours, got %v with %d files", clusters[0].Centroid, len(clusters[0].Files))
	}
	total := 0
	for _, cluster := range clusters {
		total += len(cluster.Files)
		for _, file := range cluster.Files {
			if d := CalculateDistance(cluster.Centroid.Lat, cluster.Centroid.Lon, file.GPS.Lat, file.GPS.Lon); d > radius {
				t.Errorf("a file of %v is %.0f m away", cluster.Centroid, d)
			}
		}
	}
	if total != len(files) {
		t.Errorf("got %d files in locations, want %d", total, len(files))
	}
}

func TestNearestLocationFolder(t *testing.T) {
	folders := []locationFolder{
		{"48.8566N-2.3522E - France - Paris", GPSCoord{Lat: 48.8566, Lon: 2.3522}},
		{"48.8600N-2.3600E", GPSCoord{Lat: 48.86, Lon: 2.36}},
	}
	if got, _ := nearestLocationFolder(folders, GPSCoord{Lat: 48.8567, Lon: 2.3523}, 15000); got != folders[0].name {
		t.Errorf("got %q", got)
	}
	if got, found := nearestLocationFolder(folders, GPSCoord{Lat: 45.764, Lon: 4.8357}, 15000); found {
		t.Errorf("Lyon should not join %q", got)
	}
}

func TestSplit_GPS(t *testing.T) {
	day := time.Date(2024, 6, 15, 10, 0, 0, 0, time.Local)
	gpsConfig := func(dir string, minGroupSize int) *Config {
		cfg := DefaultConfig(dir)
		cfg.UseGPS, cfg.MinGroupSize = true, minGroupSize
		return cfg
	}
	split := func(t *testing.T, cfg *Config) {
		t.Helper()
		if err := Split(cfg); err != nil {
			t.Fatal(err)
		}
	}
	tree := func(t *testing.T, dir string) []string {
		t.Helper()
		var names []string
		for name := range listFiles(t, dir) {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}

	t.Run("locations, files without GPS, second run and later import", func(t *testing.T) {
		dir := t.TempDir()
		for i, lon := range []float64{2.3522, 2.3523, 2.3534} {
			createGeotaggedPhoto(t, dir, fmt.Sprintf("IMG_%d.JPG", i+1), day.Add(time.Duration(i)*time.Minute), 48.8566+float64(i)*0.0001, lon)
		}
		createGeotaggedPhoto(t, dir, "IMG_4.JPG", day.Add(5*time.Hour), 45.764, 4.8357)
		createAtTime(t, dir, "IMG_5.JPG", day.Add(10*time.Hour))

		split(t, gpsConfig(dir, 1))
		want := []string{
			"45.7640N-4.8357E/2024 - 0615 - 1500/IMG_4.JPG",
			"48.8567N-2.3523E/2024 - 0615 - 1000/IMG_1.JPG",
			"48.8567N-2.3523E/2024 - 0615 - 1000/IMG_2.JPG",
			"48.8567N-2.3523E/2024 - 0615 - 1000/IMG_3.JPG",
			"NoLocation/2024 - 0615 - 2000/IMG_5.JPG",
		}
		if got := tree(t, dir); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}

		split(t, gpsConfig(dir, 1))
		if got := tree(t, dir); !slices.Equal(got, want) {
			t.Fatalf("second run moved files: %v", got)
		}

		// A place named by geocoding keeps its folder, without asking the services again
		if err := os.Rename(filepath.Join(dir, "48.8567N-2.3523E"), filepath.Join(dir, "48.8567N-2.3523E - France - Paris")); err != nil {
			t.Fatal(err)
		}
		createGeotaggedPhoto(t, dir, "IMG_6.JPG", day.Add(48*time.Hour), 48.8600, 2.3600)
		cfg := gpsConfig(dir, 1)
		cfg.GPSUseGeocoding = true
		requests := offline.calls.Load()
		split(t, cfg)
		if !exists(filepath.Join(dir, "48.8567N-2.3523E - France - Paris/2024 - 0617 - 1000/IMG_6.JPG")) {
			t.Errorf("the new photo should join the Paris folder: %v", tree(t, dir))
		}
		if offline.calls.Load() != requests {
			t.Error("a known place should not be geocoded")
		}
	})

	t.Run("small groups stay in their location folder", func(t *testing.T) {
		dir := t.TempDir()
		createGeotaggedPhoto(t, dir, "IMG_1.JPG", day, 48.8566, 2.3522)
		createAtTime(t, dir, "IMG_2.JPG", day)

		split(t, gpsConfig(dir, 3))
		want := []string{"48.8566N-2.3522E/IMG_1.JPG", "NoLocation/IMG_2.JPG"}
		if got := tree(t, dir); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		split(t, gpsConfig(dir, 3))
		if got := tree(t, dir); !slices.Equal(got, want) {
			t.Errorf("second run moved files: %v", got)
		}
	})
}

// createAtTime writes a file without metadata, dated by its file time
func createAtTime(t *testing.T, dir, name string, date time.Time) {
	t.Helper()
	path := createTestFileInDir(t, dir, name, name)
	if err := os.Chtimes(path, date, date); err != nil {
		t.Fatal(err)
	}
}

func TestExistingLocationFolders(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "33.8568S-151.2153E - Australia - Sydney", "40.7128N-74.0060W", "NoLocation", "2024 - 0615 - 1000")
	createTestFileInDir(t, dir, "48.8566N-2.3522E.JPG", "a file")

	want := []locationFolder{
		{"33.8568S-151.2153E - Australia - Sydney", GPSCoord{Lat: -33.8568, Lon: 151.2153}},
		{"40.7128N-74.0060W", GPSCoord{Lat: 40.7128, Lon: -74.006}},
	}
	if got := existingLocationFolders(dir); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
