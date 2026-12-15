package torrent

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/anacrolix/torrent/metainfo"
)

// PreviewReplace compares the files of an existing root (plus its child
// branches) with the files of a new .torrent and decides how the new torrent
// should be attached. It never touches the database or the network.
//
// The comparison is done in memory on (path-without-root-folder, file_size).
// The root folder is stripped only when the torrent contains more than one
// file. filepath.Dir is intentionally not used.
//
// Recommendation:
//   - oldCoverage >= 50            -> "replace"
//   - oldCoverage < 10 && newCoverage < 30 -> "attach"
//   - otherwise                    -> "ambiguous"
//
// A child branch is considered absorbed when at least 80% of its volume is
// present in the new torrent.
func PreviewReplace(oldFiles, newFiles []TorrentFile, childFiles map[string][]TorrentFile) PreviewResult {
	oldNorm := normaliseFiles(oldFiles)
	newNorm := normaliseFiles(newFiles)

	// The old base is the root together with all of its child branches, so
	// coverage is counted against the whole set, not just the root files.
	for _, files := range childFiles {
		for p, size := range normaliseFiles(files) {
			if _, ok := oldNorm[p]; !ok {
				oldNorm[p] = size
			}
		}
	}

	oldTotal := totalSize(oldNorm)
	newTotal := totalSize(newNorm)

	var matchedOldBytes int64
	for key, oldSize := range oldNorm {
		if newSize, ok := newNorm[key]; ok && newSize == oldSize {
			matchedOldBytes += oldSize
		}
	}

	var oldCoverage float64
	if oldTotal > 0 {
		oldCoverage = float64(matchedOldBytes) / float64(oldTotal) * 100
	}

	var matchedNewBytes int64
	for key, newSize := range newNorm {
		if oldSize, ok := oldNorm[key]; ok && oldSize == newSize {
			matchedNewBytes += newSize
		}
	}

	var newCoverage float64
	if newTotal > 0 {
		newCoverage = float64(matchedNewBytes) / float64(newTotal) * 100
	}

	var absorbed []string
	for childHash, files := range childFiles {
		childNorm := normaliseFiles(files)
		childTotal := totalSize(childNorm)
		if childTotal == 0 {
			continue
		}
		var matched int64
		for key, size := range childNorm {
			if newSize, ok := newNorm[key]; ok && newSize == size {
				matched += size
			}
		}
		if float64(matched)/float64(childTotal)*100 >= 80 {
			absorbed = append(absorbed, childHash)
		}
	}

	var recommendation string
	switch {
	case oldCoverage >= 50:
		recommendation = "replace"
	case oldCoverage < 10 && newCoverage < 30:
		recommendation = "attach"
	default:
		recommendation = "ambiguous"
	}

	var added []TorrentFile
	var addedBytes int64
	for key, size := range newNorm {
		if _, ok := oldNorm[key]; !ok {
			added = append(added, TorrentFile{Path: key, Size: size})
			addedBytes += size
		}
	}

	return PreviewResult{
		OldCoverage:      oldCoverage,
		NewCoverage:      newCoverage,
		AbsorbedChildren: absorbed,
		Recommendation:   recommendation,
		OldFiles:         denormaliseFiles(oldNorm),
		NewFiles:         denormaliseFiles(newNorm),
		AddedFiles:       added,
		AddedBytes:       addedBytes,
	}
}

func normaliseFiles(files []TorrentFile) map[string]int64 {
	out := make(map[string]int64, len(files))
	for _, f := range files {
		p := filepath.ToSlash(strings.TrimSpace(f.Path))
		if p == "" {
			continue
		}
		p = strings.TrimPrefix(p, "/")
		parts := strings.Split(p, "/")
		if len(parts) > 1 {
			// Strip the root folder only when the torrent has more than one file.
			p = strings.Join(parts[1:], "/")
		}
		out[p] = f.Size
	}
	return out
}

func totalSize(m map[string]int64) int64 {
	var total int64
	for _, size := range m {
		total += size
	}
	return total
}

func denormaliseFiles(m map[string]int64) []TorrentFile {
	out := make([]TorrentFile, 0, len(m))
	for p, size := range m {
		out = append(out, TorrentFile{Path: p, Size: size})
	}
	return out
}

// ParseTorrentFiles extracts the file list from a .torrent payload. The paths
// keep their root folder component (if any); PreviewReplace strips it when the
// torrent contains more than one file. Magnet links are rejected by the caller
// before this helper is used.
func ParseTorrentFiles(data []byte) ([]TorrentFile, error) {
	mi, err := metainfo.Load(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("load metainfo: %w", err)
	}
	info, err := mi.UnmarshalInfo()
	if err != nil {
		return nil, fmt.Errorf("unmarshal info: %w", err)
	}
	out := make([]TorrentFile, 0, len(info.Files)+1)
	if len(info.Files) == 0 {
		out = append(out, TorrentFile{Path: info.Name, Size: info.Length})
		return out, nil
	}
	for _, f := range info.Files {
		out = append(out, TorrentFile{Path: strings.Join(f.Path, "/"), Size: f.Length})
	}
	return out, nil
}
