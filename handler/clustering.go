package handler

import (
	"cmp"
	"log/slog"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"time"
)

const (
	noLocationFolderName = "NoLocation"
)

// LocationCluster represents a cluster of files grouped by location
type LocationCluster struct {
	Files []FileMetadata
	// Centroid is the position of the photo with the most photos within the radius: the center
	// of the location, and a place where a photo was taken
	Centroid GPSCoord
}

// locationFolderPattern matches the coordinates that start a location folder: 48.8566N-2.3522E
var locationFolderPattern = regexp.MustCompile(`^(\d+\.\d+)([NS])-(\d+\.\d+)([EW])`)

// locationFolder is a location folder already in the base path
type locationFolder struct {
	name     string
	position GPSCoord
}

// existingLocationFolders lists the location folders of basePath
func existingLocationFolders(basePath string) []locationFolder {
	entries, err := os.ReadDir(basePath)
	if err != nil {
		return nil
	}
	var folders []locationFolder
	for _, entry := range entries {
		m := locationFolderPattern.FindStringSubmatch(entry.Name())
		if !entry.IsDir() || m == nil {
			continue
		}
		lat, latErr := strconv.ParseFloat(m[1], 64)
		lon, lonErr := strconv.ParseFloat(m[3], 64)
		if latErr != nil || lonErr != nil {
			continue
		}
		if m[2] == "S" {
			lat = -lat
		}
		if m[4] == "W" {
			lon = -lon
		}
		folders = append(folders, locationFolder{name: entry.Name(), position: GPSCoord{Lat: lat, Lon: lon}})
	}
	return folders
}

// nearestLocationFolder returns the folder closest to position within radius, so that a place
// keeps its folder from one run to the next. Several clusters can share one.
func nearestLocationFolder(folders []locationFolder, position GPSCoord, radiusMeters float64) (string, bool) {
	best, bestDistance := "", math.Inf(1)
	for _, folder := range folders {
		distance := CalculateDistance(position.Lat, position.Lon, folder.position.Lat, folder.position.Lon)
		if distance <= radiusMeters && distance < bestDistance {
			best, bestDistance = folder.name, distance
		}
	}
	return best, best != ""
}

// ClusterByLocation groups files by geographic proximity (DBSCAN-like)
// Files without GPS are returned separately
func ClusterByLocation(files []FileMetadata, radiusMeters float64) ([]LocationCluster, []FileMetadata) {
	var filesWithGPS []FileMetadata
	var filesWithoutGPS []FileMetadata

	// Separate files with/without GPS
	for _, file := range files {
		if file.GPS != nil {
			filesWithGPS = append(filesWithGPS, file)
		} else {
			filesWithoutGPS = append(filesWithoutGPS, file)
		}
	}

	if len(filesWithGPS) == 0 {
		slog.Warn("GPS clustering disabled: no files with GPS coordinates",
			"total_files", len(files))
		return nil, filesWithoutGPS
	}

	// Each location is the circle of radiusMeters around its most photographed place, so that
	// photos taken along a road make several locations instead of one that never ends
	n := len(filesWithGPS)
	position := func(i int) *GPSCoord { return filesWithGPS[i].GPS }
	byLat := make([]int, n)
	for i := range byLat {
		byLat[i] = i
	}
	slices.SortStableFunc(byLat, func(a, b int) int { return cmp.Compare(position(a).Lat, position(b).Lat) })

	// Files further apart in latitude alone than the radius cannot be neighbours
	maxLatDelta := radiusMeters / degreesToRadians(earthRadiusMeters)
	neighbours := func(i int, visit func(j int, distance float64)) {
		p := position(i)
		start, _ := slices.BinarySearchFunc(byLat, p.Lat-maxLatDelta, func(j int, lat float64) int {
			return cmp.Compare(position(j).Lat, lat)
		})
		for _, j := range byLat[start:] {
			q := position(j)
			if q.Lat > p.Lat+maxLatDelta {
				break
			}
			if distance := CalculateDistance(p.Lat, p.Lon, q.Lat, q.Lon); distance <= radiusMeters {
				visit(j, distance)
			}
		}
	}

	// The most photographed place has the most neighbours; between equals, the closest ones
	density := make([]int, n)
	spread := make([]float64, n)
	for i := range n {
		neighbours(i, func(_ int, distance float64) {
			density[i]++
			spread[i] += distance
		})
	}
	centers := slices.Clone(byLat)
	slices.SortStableFunc(centers, func(a, b int) int {
		return cmp.Or(cmp.Compare(density[b], density[a]), cmp.Compare(spread[a], spread[b]), cmp.Compare(a, b))
	})

	clusters := []LocationCluster{}
	assigned := make([]bool, n)
	for _, center := range centers {
		if assigned[center] {
			continue
		}
		var members []int
		neighbours(center, func(j int, _ float64) {
			if !assigned[j] {
				assigned[j] = true
				members = append(members, j)
			}
		})
		slices.Sort(members)

		cluster := LocationCluster{Centroid: *position(center)}
		for _, j := range members {
			cluster.Files = append(cluster.Files, filesWithGPS[j])
		}
		clusters = append(clusters, cluster)
	}

	slog.Debug("location clusters created",
		"clusters", len(clusters),
		"files_with_gps", len(filesWithGPS))

	return clusters, filesWithoutGPS
}

// GroupLocationByTime groups files from a location cluster by time gaps.
// Reuses the same gap-based grouping algorithm as groupFilesByGaps.
func GroupLocationByTime(cluster LocationCluster, delta time.Duration) [][]FileMetadata {
	if len(cluster.Files) == 0 {
		return nil
	}

	// Sort by date/time, then group using shared algorithm
	sortFilesByDateTime(cluster.Files)
	fileGroups := groupFilesByGaps(cluster.Files, delta)

	// Extract file slices from fileGroup wrappers
	groups := make([][]FileMetadata, len(fileGroups))
	for i, fg := range fileGroups {
		groups[i] = fg.files
	}

	slog.Debug("location split into time-based groups",
		"location", FormatLocationName(cluster.Centroid),
		"groups", len(groups),
		"delta", delta)

	return groups
}

// GetNoLocationFolderName returns the folder name for files without GPS
func GetNoLocationFolderName() string {
	return noLocationFolderName
}
