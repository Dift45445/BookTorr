package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaV3ParentIDMigration(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if schemaVersion != 8 {
		t.Fatalf("expected schemaVersion 8, got %d", schemaVersion)
	}

	// Simulate an old database that was created before the parent_id column:
	// drop the index and column, then let ensureTorrentColumns re-add them.
	if _, err := database.Exec(`DROP INDEX IF EXISTS idx_torrents_parent`); err != nil {
		t.Fatalf("drop index: %v", err)
	}
	if _, err := database.Exec(`ALTER TABLE torrents DROP COLUMN parent_id`); err != nil {
		t.Fatalf("drop parent_id: %v", err)
	}
	if err := database.ensureTorrentColumns(); err != nil {
		t.Fatalf("ensureTorrentColumns: %v", err)
	}

	if ok, err := database.columnExists("torrents", "parent_id"); err != nil || !ok {
		t.Fatalf("parent_id column missing after migration: ok=%v err=%v", ok, err)
	}
	var indexName string
	if err := database.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_torrents_parent'`).Scan(&indexName); err != nil {
		t.Fatalf("idx_torrents_parent missing after migration: %v", err)
	}

	// The re-added column must accept NULL for roots and enforce the FK.
	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "magnet:a", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	var parentID any
	if err := database.QueryRow(`SELECT parent_id FROM torrents WHERE id=?`, rootID).Scan(&parentID); err != nil || parentID != nil {
		t.Fatalf("root parent_id must be NULL, got %v (err=%v)", parentID, err)
	}
	if _, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "magnet:b", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}
	if _, err := database.InsertTorrent("cccccccccccccccccccccccccccccccccccccccc", "magnet:c", 99999); err == nil {
		t.Fatalf("inserting a child with a non-existent parent must fail")
	}
}

func TestTorrentRootChildCRUD(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	root, err := database.GetTorrentByHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if root.ParentID != 0 {
		t.Errorf("root ParentID=%d, want 0 (NULL)", root.ParentID)
	}

	childID, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "child.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child: %v", err)
	}
	child, err := database.GetTorrentByHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	if err != nil {
		t.Fatalf("get child: %v", err)
	}
	if child.ParentID != rootID {
		t.Errorf("child ParentID=%d, want root id %d", child.ParentID, rootID)
	}
	if child.ID != childID {
		t.Errorf("child ID=%d, want %d", child.ID, childID)
	}

	roots, err := database.ListTorrents()
	if err != nil {
		t.Fatalf("ListTorrents: %v", err)
	}
	if len(roots) != 1 || roots[0].ID != rootID {
		t.Errorf("ListTorrents expected only the root, got %v", roots)
	}

	children, err := database.ListTorrentChildren(rootID)
	if err != nil {
		t.Fatalf("ListTorrentChildren: %v", err)
	}
	if len(children) != 1 || children[0].ID != childID {
		t.Errorf("ListTorrentChildren=%v, want the child", children)
	}
	if n, err := database.CountTorrentChildren(rootID); err != nil || n != 1 {
		t.Errorf("CountTorrentChildren=%d err=%v, want 1", n, err)
	}
	if n, err := database.CountTorrentChildren(childID); err != nil || n != 0 {
		t.Errorf("CountTorrentChildren(child)=%d err=%v, want 0", n, err)
	}

	// Reattach the child to become a root.
	if err := database.UpdateTorrentParent(child.InfoHash, 0); err != nil {
		t.Fatalf("UpdateTorrentParent(0): %v", err)
	}
	if row, err := database.GetTorrentByHash(child.InfoHash); err != nil || row.ParentID != 0 {
		t.Errorf("child should now be a root: ParentID=%d err=%v", row.ParentID, err)
	}
	if roots, err := database.ListTorrents(); err != nil || len(roots) != 2 {
		t.Errorf("ListTorrents after reattach expected 2 roots, got %d", len(roots))
	}

	// Reattach back under the root.
	if err := database.UpdateTorrentParent(child.InfoHash, rootID); err != nil {
		t.Fatalf("UpdateTorrentParent(rootID): %v", err)
	}
	if row, err := database.GetTorrentByHash(child.InfoHash); err != nil || row.ParentID != rootID {
		t.Errorf("child should be reattached: ParentID=%d err=%v", row.ParentID, err)
	}
}

func TestDeleteTorrentByIDCascade(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	childA, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "a.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child A: %v", err)
	}
	_ = childA
	childB, err := database.InsertTorrent("cccccccccccccccccccccccccccccccccccccccc", "b.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child B: %v", err)
	}
	_ = childB

	// Deleting the root cascades to the children (FK ON DELETE CASCADE).
	if err := database.DeleteTorrentByID(rootID); err != nil {
		t.Fatalf("DeleteTorrentByID(root): %v", err)
	}
	for _, hash := range []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccccccccccc"} {
		if _, err := database.GetTorrentByHash(hash); err == nil {
			t.Errorf("torrent %s still exists after root delete", hash)
		}
	}

	// Second delete is a no-op (row already gone).
	if err := database.DeleteTorrentByID(rootID); err != nil {
		t.Errorf("DeleteTorrentByID on missing row: %v", err)
	}

	// Rebuild: deleting one child must not remove the root or the sibling.
	newRootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("reinsert root: %v", err)
	}
	newChildA, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "a.torrent", newRootID)
	if err != nil {
		t.Fatalf("reinsert child A: %v", err)
	}
	newChildB, err := database.InsertTorrent("cccccccccccccccccccccccccccccccccccccccc", "b.torrent", newRootID)
	if err != nil {
		t.Fatalf("reinsert child B: %v", err)
	}
	if err := database.DeleteTorrentByID(newChildA); err != nil {
		t.Fatalf("DeleteTorrentByID(child): %v", err)
	}
	if _, err := database.GetTorrentByHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); err == nil {
		t.Errorf("child A still exists after its own delete")
	}
	if _, err := database.GetTorrentByHash("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Errorf("root disappeared after deleting a child: %v", err)
	}
	if _, err := database.GetTorrentByHash("cccccccccccccccccccccccccccccccccccccccc"); err != nil {
		t.Errorf("child B disappeared after deleting sibling A: %v", err)
	}
	_ = newChildB
}

func TestCatalogRootFilterIncludesChildren(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	childID, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "child.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child: %v", err)
	}

	// Books + sources for both the root and its branch.
	if _, err := database.Exec(`INSERT INTO books(id, title, dedup_hash) VALUES (1,'Root Book','root'), (2,'Child Book','child')`); err != nil {
		t.Fatalf("insert books: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(book_id, torrent_id, file_name, ext, file_size) VALUES (1,?, 'root.fb2', 'fb2', 100), (2,?, 'child.fb2', 'fb2', 100)`, rootID, childID); err != nil {
		t.Fatalf("insert sources: %v", err)
	}

	// The shared condition helper must expand to root + children.
	cond, args := torrentHashCondition("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if !strings.Contains(cond, "parent_id") {
		t.Errorf("torrentHashCondition missing parent_id expansion: %s", cond)
	}
	if len(args) != 2 || args[0] != args[1] {
		t.Errorf("torrentHashCondition args=%v, want [hash, hash]", args)
	}

	books, _, err := database.SearchBooksAdvanced(SearchParams{TorrentHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	if err != nil {
		t.Fatalf("SearchBooksAdvanced(root): %v", err)
	}
	if len(books) != 2 {
		t.Errorf("root filter expected root+children books (2), got %d", len(books))
	}

	books, _, err = database.SearchBooksAdvanced(SearchParams{TorrentHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"})
	if err != nil {
		t.Fatalf("SearchBooksAdvanced(child): %v", err)
	}
	if len(books) != 1 {
		t.Errorf("child filter expected only its own books (1), got %d", len(books))
	}

	// TorrentID filter must also expand to branches.
	books, _, err = database.SearchBooksAdvanced(SearchParams{TorrentID: rootID})
	if err != nil {
		t.Fatalf("SearchBooksAdvanced(TorrentID): %v", err)
	}
	if len(books) != 2 {
		t.Errorf("TorrentID filter expected root+children books (2), got %d", len(books))
	}

	// Catalog subquery uses the same expansion.
	sql, args := catalogBookIDSubquery("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if !strings.Contains(sql, "parent_id") {
		t.Errorf("catalogBookIDSubquery missing parent_id expansion: %s", sql)
	}
	if len(args) != 2 {
		t.Errorf("catalogBookIDSubquery args=%v, want 2", args)
	}
}

func TestTorrentBranchesWithTempDB(t *testing.T) {
	// The migration must also run for file-backed databases (not just :memory:).
	dir := t.TempDir()
	path := filepath.Join(dir, "booktorr.db")
	database, err := Open(path)
	if err != nil {
		t.Fatalf("Open(file): %v", err)
	}

	if ok, err := database.columnExists("torrents", "parent_id"); err != nil || !ok {
		t.Fatalf("file DB missing parent_id column: ok=%v err=%v", ok, err)
	}

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	if _, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "child.torrent", rootID); err != nil {
		t.Fatalf("insert child: %v", err)
	}

	// Reopening the same file keeps the branch rows intact.
	if err := database.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	database2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer database2.Close()

	roots, err := database2.ListTorrents()
	if err != nil {
		t.Fatalf("ListTorrents after reopen: %v", err)
	}
	if len(roots) != 1 || roots[0].ID != rootID {
		t.Errorf("after reopen expected 1 root, got %v", roots)
	}
	children, err := database2.ListTorrentChildren(rootID)
	if err != nil {
		t.Fatalf("ListTorrentChildren after reopen: %v", err)
	}
	if len(children) != 1 {
		t.Errorf("after reopen expected 1 child, got %d", len(children))
	}

	// FK ON must be active on the writer pool: a child whose parent row is
	// removed by id must disappear with it.
	if err := database2.DeleteTorrentByID(rootID); err != nil {
		t.Fatalf("DeleteTorrentByID: %v", err)
	}
	if _, err := database2.GetTorrentByHash("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); err == nil {
		t.Errorf("child survived root deletion (FK cascade not active)")
	}

	// Cleanup orphans must not fail on an empty catalog.
	if err := database2.CleanupOrphansContext(context.Background()); err != nil {
		t.Errorf("CleanupOrphansContext: %v", err)
	}
}

func TestCleanupOrphansLastSourceDeletesBookAndFTS(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','Книга','Автор','ru')`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books_fts(rowid,title,authors,series) VALUES(1,'Книга','Автор','')`); err != nil {
		t.Fatalf("insert fts: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO torrents(id,info_hash,source,status) VALUES(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','root.torrent','INDEXED')`); err != nil {
		t.Fatalf("insert torrent: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,1,'a.fb2','fb2',100)`); err != nil {
		t.Fatalf("insert source: %v", err)
	}

	// Removing the last source leaves the book unsourced.
	if _, err := database.Exec(`DELETE FROM book_sources`); err != nil {
		t.Fatalf("delete sources: %v", err)
	}
	if err := database.CleanupOrphansContext(context.Background()); err != nil {
		t.Fatalf("CleanupOrphansContext: %v", err)
	}
	var bookCount, ftsCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&bookCount); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books_fts`).Scan(&ftsCount); err != nil {
		t.Fatalf("fts count: %v", err)
	}
	if bookCount != 0 {
		t.Fatalf("unsourced book must be deleted, books=%d", bookCount)
	}
	if ftsCount != 0 {
		t.Fatalf("FTS row must be removed with the book, fts=%d", ftsCount)
	}
}

func TestCleanupOrphansShelfBookNeverDeleted(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','Книга','Автор','ru')`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO my_shelf(id,book_id,local_path) VALUES(1,1,'C:\shelf\book.fb2')`); err != nil {
		t.Fatalf("insert shelf: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO torrents(id,info_hash,source,status) VALUES(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','root.torrent','INDEXED')`); err != nil {
		t.Fatalf("insert torrent: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,1,'a.fb2','fb2',100)`); err != nil {
		t.Fatalf("insert source: %v", err)
	}
	if _, err := database.Exec(`DELETE FROM book_sources`); err != nil {
		t.Fatalf("delete sources: %v", err)
	}
	if err := database.CleanupOrphansContext(context.Background()); err != nil {
		t.Fatalf("CleanupOrphansContext: %v", err)
	}
	var bookCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&bookCount); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if bookCount != 1 {
		t.Fatalf("shelf book must never be deleted, books=%d", bookCount)
	}
}

func TestCleanupOrphansBookWithRemainingSourceSurvives(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','Книга','Автор','ru')`); err != nil {
		t.Fatalf("insert book: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO torrents(id,info_hash,source,status) VALUES(1,'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','root.torrent','INDEXED'),(2,'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','child.torrent','INDEXED')`); err != nil {
		t.Fatalf("insert torrents: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,1,'a.fb2','fb2',100),(2,1,2,'b.fb2','fb2',200)`); err != nil {
		t.Fatalf("insert sources: %v", err)
	}

	// Deleting only the root torrent's sources (FK cascade) leaves the child source.
	if _, err := database.Exec(`DELETE FROM torrents WHERE id=1`); err != nil {
		t.Fatalf("delete root torrent: %v", err)
	}
	if err := database.CleanupOrphansContext(context.Background()); err != nil {
		t.Fatalf("CleanupOrphansContext: %v", err)
	}
	var bookCount, sourceCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&bookCount); err != nil {
		t.Fatalf("books count: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM book_sources`).Scan(&sourceCount); err != nil {
		t.Fatalf("sources count: %v", err)
	}
	if bookCount != 1 {
		t.Fatalf("book with a remaining source must survive, books=%d", bookCount)
	}
	if sourceCount != 1 {
		t.Fatalf("remaining source must survive, sources=%d", sourceCount)
	}
}

func TestReplaceRootReattachOrphanSemantics(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	rootID, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "root.torrent", 0)
	if err != nil {
		t.Fatalf("insert root: %v", err)
	}
	childID, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "child.torrent", rootID)
	if err != nil {
		t.Fatalf("insert child: %v", err)
	}
	newRootID, err := database.InsertTorrent("cccccccccccccccccccccccccccccccccccccccc", "newroot.torrent", 0)
	if err != nil {
		t.Fatalf("insert new root: %v", err)
	}

	// Book A: sources in the old root AND the child -> survives the root swap.
	// Book B: source only in the old root -> becomes an orphan and is removed.
	// Book C: source only in the old root but kept on the shelf -> survives.
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title,authors,lang) VALUES(1,'h1','A','Автор','ru'),(2,'h2','B','Автор','ru'),(3,'h3','C','Автор','ru')`); err != nil {
		t.Fatalf("insert books: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO book_sources(id,book_id,torrent_id,file_name,ext,file_size) VALUES(1,1,?,'a.fb2','fb2',100),(2,1,?,'a2.fb2','fb2',100),(3,2,?,'b.fb2','fb2',100),(4,3,?,'c.fb2','fb2',100)`, rootID, childID, rootID, rootID); err != nil {
		t.Fatalf("insert sources: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO my_shelf(id,book_id,local_path) VALUES(1,3,'C:\shelf\c.fb2')`); err != nil {
		t.Fatalf("insert shelf: %v", err)
	}
	for _, id := range []int64{1, 2, 3} {
		if _, err := database.Exec(`INSERT INTO books_fts(rowid,title,authors,series) VALUES(?,?,'Автор','')`, id, map[int64]string{1: "A", 2: "B", 3: "C"}[id]); err != nil {
			t.Fatalf("insert fts: %v", err)
		}
	}

	if err := database.ReplaceRootReattach(rootID, newRootID, nil); err != nil {
		t.Fatalf("ReplaceRootReattach: %v", err)
	}
	if err := database.CleanupOrphansContext(context.Background()); err != nil {
		t.Fatalf("CleanupOrphansContext: %v", err)
	}

	var aCount, bCount, cCount int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=1`).Scan(&aCount); err != nil {
		t.Fatalf("book A: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=2`).Scan(&bCount); err != nil {
		t.Fatalf("book B: %v", err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM books WHERE id=3`).Scan(&cCount); err != nil {
		t.Fatalf("book C: %v", err)
	}
	if aCount != 1 {
		t.Fatalf("book A (child source remains) must survive, got %d", aCount)
	}
	if bCount != 0 {
		t.Fatalf("book B (last source in old root) must be deleted, got %d", bCount)
	}
	if cCount != 1 {
		t.Fatalf("book C (on shelf) must never be deleted, got %d", cCount)
	}
	var ftsB int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books_fts WHERE rowid=2`).Scan(&ftsB); err != nil {
		t.Fatalf("fts B: %v", err)
	}
	if ftsB != 0 {
		t.Fatalf("FTS row for deleted book B must be removed, got %d", ftsB)
	}
}
