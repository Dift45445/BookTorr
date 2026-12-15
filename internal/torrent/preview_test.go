package torrent

import (
	"testing"
)

func pf(path string, size int64) TorrentFile {
	return TorrentFile{Path: path, Size: size}
}

func TestPreviewReplaceReplace(t *testing.T) {
	old := []TorrentFile{pf("root/a.fb2", 100), pf("root/b.fb2", 200)}
	new := []TorrentFile{pf("root/a.fb2", 100), pf("root/b.fb2", 200), pf("root/c.fb2", 50)}
	res := PreviewReplace(old, new, nil)
	if res.Recommendation != "replace" {
		t.Errorf("expected replace, got %q (oldCoverage=%v)", res.Recommendation, res.OldCoverage)
	}
	if res.OldCoverage < 50 {
		t.Errorf("expected oldCoverage>=50, got %v", res.OldCoverage)
	}
	if res.NewCoverage < 85 || res.NewCoverage > 86 {
		t.Errorf("expected ~85.7%% new coverage, got %v", res.NewCoverage)
	}
}

func TestPreviewReplaceAttach(t *testing.T) {
	old := []TorrentFile{pf("root/a.fb2", 1000)}
	new := []TorrentFile{pf("other/b.fb2", 500)}
	res := PreviewReplace(old, new, nil)
	if res.Recommendation != "attach" {
		t.Errorf("expected attach, got %q (oldCoverage=%v newCoverage=%v)", res.Recommendation, res.OldCoverage, res.NewCoverage)
	}
	if res.OldCoverage >= 10 || res.NewCoverage >= 30 {
		t.Errorf("expected oldCoverage<10 && newCoverage<30, got %v/%v", res.OldCoverage, res.NewCoverage)
	}
}

func TestPreviewReplaceAmbiguous(t *testing.T) {
	old := []TorrentFile{pf("root/a.fb2", 100), pf("root/b.fb2", 100), pf("root/c.fb2", 100)}
	new := []TorrentFile{pf("root/a.fb2", 100)}
	res := PreviewReplace(old, new, nil)
	if res.Recommendation != "ambiguous" {
		t.Errorf("expected ambiguous, got %q (oldCoverage=%v newCoverage=%v)", res.Recommendation, res.OldCoverage, res.NewCoverage)
	}
}

func TestPreviewReplaceRenamedRootFolder(t *testing.T) {
	// The root folder name differs, but the inner files match after stripping.
	old := []TorrentFile{pf("oldroot/a.fb2", 100), pf("oldroot/b.fb2", 200)}
	new := []TorrentFile{pf("newroot/a.fb2", 100), pf("newroot/b.fb2", 200)}
	res := PreviewReplace(old, new, nil)
	if res.Recommendation != "replace" {
		t.Errorf("expected replace after root rename, got %q (oldCoverage=%v)", res.Recommendation, res.OldCoverage)
	}
	if len(res.AddedFiles) != 0 {
		t.Errorf("expected no added files after root rename, got %v", res.AddedFiles)
	}
}

func TestPreviewReplaceAbsorptionBoundary(t *testing.T) {
	// Exactly 80% of the child volume is present in the new torrent: absorbed.
	// Files match only when path AND size are identical.
	child := []TorrentFile{pf("root/a.fb2", 80), pf("root/b.fb2", 20)}
	newFiles := []TorrentFile{pf("root/a.fb2", 80)}
	res := PreviewReplace(nil, newFiles, map[string][]TorrentFile{"child": child})
	if len(res.AbsorbedChildren) != 1 || res.AbsorbedChildren[0] != "child" {
		t.Errorf("expected child absorbed at exactly 80%%, got %v", res.AbsorbedChildren)
	}

	// 79% is not absorbed.
	child2 := []TorrentFile{pf("root/a.fb2", 79), pf("root/b.fb2", 21)}
	newFiles2 := []TorrentFile{pf("root/a.fb2", 79)}
	res2 := PreviewReplace(nil, newFiles2, map[string][]TorrentFile{"child": child2})
	if len(res2.AbsorbedChildren) != 0 {
		t.Errorf("expected child not absorbed below 80%%, got %v", res2.AbsorbedChildren)
	}
}

func TestPreviewReplaceSingleFileNoStrip(t *testing.T) {
	// Single-file torrents keep their file name (no root folder to strip).
	old := []TorrentFile{pf("book.fb2", 100)}
	new := []TorrentFile{pf("book.fb2", 100)}
	res := PreviewReplace(old, new, nil)
	if res.Recommendation != "replace" {
		t.Errorf("expected replace for single-file match, got %q", res.Recommendation)
	}
	if res.OldCoverage != 100 {
		t.Errorf("expected 100%% old coverage, got %v", res.OldCoverage)
	}
}

func TestPreviewCoverageAgainstRootAndChildren(t *testing.T) {
	// oldCoverage and newCoverage are computed against the root together with
	// all of its children, not just the root files.
	root := []TorrentFile{pf("root/a.fb2", 100), pf("root/b.fb2", 100)}
	child := []TorrentFile{pf("root/c.fb2", 300)}
	newFiles := []TorrentFile{pf("root/a.fb2", 100), pf("root/c.fb2", 300), pf("root/d.fb2", 100)}
	res := PreviewReplace(root, newFiles, map[string][]TorrentFile{"child": child})
	if res.OldCoverage < 50 {
		t.Errorf("expected oldCoverage>=50 (root+child), got %v", res.OldCoverage)
	}
	if res.NewCoverage < 79 || res.NewCoverage > 81 {
		t.Errorf("expected ~80%% new coverage against root+child, got %v", res.NewCoverage)
	}
}

func TestPreviewDuplicateChildDoesNotAttach(t *testing.T) {
	// A new torrent that only duplicates an existing child must not be
	// recommended as attach: oldCoverage is high (the child is part of the old
	// base), so the heuristic points at replace/ambiguous, not attach.
	root := []TorrentFile{pf("root/a.fb2", 100)}
	child := []TorrentFile{pf("root/b.fb2", 1000)}
	newFiles := []TorrentFile{pf("root/b.fb2", 1000)}
	res := PreviewReplace(root, newFiles, map[string][]TorrentFile{"child": child})
	if res.Recommendation == "attach" {
		t.Errorf("duplicate child must not be recommended attach, got %q (oldCoverage=%v newCoverage=%v)", res.Recommendation, res.OldCoverage, res.NewCoverage)
	}
	if res.OldCoverage < 50 {
		t.Errorf("expected oldCoverage>=50 when the new torrent matches a child, got %v", res.OldCoverage)
	}
}

func TestPreviewAbsorbedChildNotCountedAsAdded(t *testing.T) {
	// An absorbed child's files must not appear in added_files/added_bytes.
	root := []TorrentFile{pf("root/a.fb2", 100)}
	child := []TorrentFile{pf("root/b.fb2", 1000)}
	newFiles := []TorrentFile{pf("root/a.fb2", 100), pf("root/b.fb2", 1000), pf("root/c.fb2", 10)}
	res := PreviewReplace(root, newFiles, map[string][]TorrentFile{"child": child})
	if len(res.AbsorbedChildren) != 1 || res.AbsorbedChildren[0] != "child" {
		t.Errorf("expected child absorbed, got %v", res.AbsorbedChildren)
	}
	if len(res.AddedFiles) != 1 || res.AddedFiles[0].Path != "c.fb2" {
		t.Errorf("expected only c.fb2 as added, got %v", res.AddedFiles)
	}
	if res.AddedBytes != 10 {
		t.Errorf("expected added_bytes=10, got %v", res.AddedBytes)
	}
}
