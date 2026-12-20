package handler

import (
	"log/slog"
	"math"
	"os"
	"regexp"
	"strconv"
	"time"
)

const (
	noLocationFolderName = "NoLocation"
)

// LocationCluster represents a cluster of files grouped by location
type LocationCluster struct {
	Files []FileMetadata
	// Centroid is the position of the photo closest to the mean position: a cluster can chain
	// places along a road, and its mean can be a place nobody went to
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

// closestPosition returns the position of coords closest to target, the first one on a tie
func closestPosition(target GPSCoord, coords []GPSCoord) GPSCoord {
	closest, closestDistance := coords[0], math.Inf(1)
	for _, coord := range coords {
		if distance := CalculateDistance(target.Lat, target.Lon, coord.Lat, coord.Lon); distance < closestDistance {
			closest, closestDistance = coord, distance
		}
	}
	return closest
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

	// DBSCAN-like clustering
	clusters := []LocationCluster{}
	visited := make([]bool, len(filesWithGPS))
	// Files further apart in latitude alone than the radius cannot be neighbours
	maxLatDelta := radiusMeters / degreesToRadians(earthRadiusMeters)

	for i := range filesWithGPS {
		if visited[i] {
			continue
		}

		// Create a new cluster
		cluster := LocationCluster{
			Files: []FileMetadata{filesWithGPS[i]},
		}
		visited[i] = true

		// Find all files within radius
		queue := []int{i}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]

			for j := range filesWithGPS {
				if visited[j] || math.Abs(filesWithGPS[current].GPS.Lat-filesWithGPS[j].GPS.Lat) > maxLatDelta {
					continue
				}

				distance := CalculateDistance(
					filesWithGPS[current].GPS.Lat,
					filesWithGPS[current].GPS.Lon,
					filesWithGPS[j].GPS.Lat,
					filesWithGPS[j].GPS.Lon,
				)

				if distance <= radiusMeters {
					cluster.Files = append(cluster.Files, filesWithGPS[j])
					visited[j] = true
					queue = append(queue, j)
				}
			}
		}

		// Calculate cluster centroid
		coords := make([]GPSCoord, len(cluster.Files))
		for i, file := range cluster.Files {
			coords[i] = *file.GPS
		}
		cluster.Centroid = closestPosition(CalculateCentroid(coords), coords)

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
