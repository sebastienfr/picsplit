package handler

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// opMoveFile is the operation of the errors of a move
const opMoveFile = "move_file"

// ErrDestinationExists is returned instead of replacing a file that is already at the destination
var ErrDestinationExists = errors.New("destination already exists")

// iPhone exports an edited photo as IMG_E1234 and its edit data as IMG_O1234.AAE and IMG_A1234.DAT,
// next to IMG_1234. Finder copies add " 1", and picsplit renames add "_1".
var iphoneVariantPattern = regexp.MustCompile(`^img_[aeo](\d+(?:[ _]\d+)?)$`)

// fileMove is a planned move of one file
type fileMove struct {
	src  string // current path
	dir  string // destination folder
	name string // file name at the destination
	err  error  // set when no destination name could be chosen
}

func (m fileMove) dst() string {
	return filepath.Join(m.dir, m.name)
}

// movePlanner chooses destination names that never replace another file.
// claimed maps each planned destination to its source, so that a dry run
// sees the same collisions as a real run.
type movePlanner struct {
	claimed  map[string]string
	sidecars map[string][]string // media file path → its edit files not yet moved, see assignSidecars
}

func newMovePlanner() *movePlanner {
	return &movePlanner{claimed: make(map[string]string)}
}

func claimKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func (p *movePlanner) claim(m fileMove) {
	p.claimed[claimKey(m.dst())] = m.src
}

// occupant returns the path of the other file that holds dst, or "" when src can be moved there
func (p *movePlanner) occupant(src, dst string) (string, error) {
	dstInfo, err := os.Lstat(dst)
	if os.IsNotExist(err) {
		holder := p.claimed[claimKey(dst)]
		if _, err := os.Lstat(holder); err != nil {
			return "", nil // already moved: the check above is the truth
		}
		return holder, nil
	}
	if err != nil {
		return "", fmt.Errorf("cannot check destination %s: %w", dst, err)
	}

	srcInfo, err := os.Lstat(src)
	if err != nil {
		return "", fmt.Errorf("cannot check source %s: %w", src, err)
	}
	if os.SameFile(srcInfo, dstInfo) {
		return "", nil
	}
	return dst, nil
}

// plan returns the moves with their final names. When one file of a photo
// needs a suffix, all its companions (JPEG, RAW, video) get the same one.
func (p *movePlanner) plan(moves []fileMove) []fileMove {
	planned := append([]fileMove(nil), moves...)

	for _, photo := range groupByPhoto(planned) {
		suffix, err := p.freeSuffix(planned, photo)
		for _, i := range photo {
			if err != nil {
				planned[i].err = err
				continue
			}
			planned[i].name = nameWithSuffix(planned[i].name, suffix)
		}
		if err != nil {
			continue
		}
		for _, i := range photo {
			p.claim(planned[i])
		}
	}

	return planned
}

func (p *movePlanner) freeSuffix(moves []fileMove, photo []int) (int, error) {
	for suffix := 0; ; suffix++ {
		free, err := p.isSuffixFree(moves, photo, suffix)
		if err != nil {
			return 0, err
		}
		if free {
			return suffix, nil
		}
	}
}

func (p *movePlanner) isSuffixFree(moves []fileMove, photo []int, suffix int) (bool, error) {
	for _, i := range photo {
		name := nameWithSuffix(moves[i].name, suffix)
		holder, err := p.occupant(moves[i].src, filepath.Join(moves[i].dir, name))
		if err != nil {
			return false, err
		}
		if holder != "" {
			return false, nil
		}

		// Do not take the name of another file that still has to be moved
		if suffix > 0 {
			if _, err := os.Lstat(filepath.Join(filepath.Dir(moves[i].src), name)); err == nil {
				return false, nil
			}
		}
	}
	return true, nil
}

// groupByPhoto returns the indexes of the moves that belong to the same photo, in order of appearance
func groupByPhoto(moves []fileMove) [][]int {
	var groups [][]int
	position := make(map[string]int)

	for i, m := range moves {
		key := sameShotKey(m.src, m.name)
		at, found := position[key]
		if !found {
			at = len(groups)
			position[key] = at
			groups = append(groups, nil)
		}
		groups[at] = append(groups[at], i)
	}

	return groups
}

// sameShotKey identifies the files of one shot: same photo key, in the same source folder,
// its mov/, raw/ and orphan/ subfolders included. Two folders can hold photos with the same
// number from different devices.
func sameShotKey(src, name string) string {
	dir := filepath.Dir(src)
	if isSpecialFolder(filepath.Base(dir)) {
		dir = filepath.Dir(dir)
	}
	return filepath.Join(dir, photoKey(name))
}

// photoKey identifies the photo a file belongs to, whatever its extension
func photoKey(fileName string) string {
	stem := strings.ToLower(strings.TrimSuffix(fileName, filepath.Ext(fileName)))
	return iphoneVariantPattern.ReplaceAllString(stem, "img_$1")
}

// nameWithSuffix turns photo.jpg into photo_1.jpg; a zero suffix leaves the name unchanged
func nameWithSuffix(fileName string, suffix int) string {
	if suffix == 0 {
		return fileName
	}
	ext := filepath.Ext(fileName)
	return fmt.Sprintf("%s_%d%s", strings.TrimSuffix(fileName, ext), suffix, ext)
}

// execute performs a planned move, or only logs it in dry-run mode
func (m fileMove) execute(dryRun bool) error {
	if err := m.run(dryRun); err != nil {
		errType := ErrTypeIO
		if errors.Is(err, fs.ErrPermission) {
			errType = ErrTypePermission
		}
		return &PicsplitError{Type: errType, Op: opMoveFile, Path: m.src, Err: err}
	}
	return nil
}

func (m fileMove) run(dryRun bool) error {
	if m.err != nil {
		return m.err
	}

	if m.name != filepath.Base(m.src) {
		slog.Warn("name already taken at destination, renaming", "file", m.src, "new_name", m.name)
	}

	if m.src == m.dst() {
		return nil // already in place
	}

	if dryRun {
		slog.Info("[DRY RUN] would move file", "source", m.src, "dest", m.dst())
		return nil
	}

	slog.Info("moving file", "source", m.src, "dest", m.dst())

	if err := os.MkdirAll(m.dir, permDirectory); err != nil {
		return fmt.Errorf("failed to create folder %s: %w", m.dir, err)
	}
	return renameNoReplace(m.src, m.dst())
}

// renameNoReplace moves a file but refuses to replace another one, which os.Rename does silently
func renameNoReplace(src, dst string) error {
	if src == dst {
		return nil
	}

	srcInfo, err := os.Lstat(src)
	if err != nil {
		return fmt.Errorf("failed to move %s: %w", src, err)
	}

	dstInfo, err := os.Lstat(dst)
	switch {
	case err == nil && !os.SameFile(srcInfo, dstInfo):
		return fmt.Errorf("failed to move %s to %s: %w", src, dst, ErrDestinationExists)
	case err != nil && !os.IsNotExist(err):
		return fmt.Errorf("failed to check destination %s: %w", dst, err)
	}

	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("failed to move %s to %s: %w", src, dst, err)
	}
	return nil
}
