package db_test

import (
	"testing"

	"booktorr/internal/db"
)

func insertSelectSource(t *testing.T, database *db.DB, bookID, torrentID, archiveID int64, fileName, ext string, size int64) {
	t.Helper()
	var archive any
	if archiveID != 0 {
		archive = archiveID
	}
	if _, err := database.Exec(`
		INSERT INTO book_sources(book_id,torrent_id,archive_id,file_name,ext,file_size,lib_id,lib_rate,date_added)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		bookID, torrentID, archive, fileName, ext, size, "LIB-"+ext, 7, "2024-01-02"); err != nil {
		t.Fatalf("insert source %s: %v", fileName, err)
	}
}

func TestBookSelectUsesSingleSource(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	first, err := database.InsertTorrent("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "first.torrent", 0)
	if err != nil {
		t.Fatalf("first torrent: %v", err)
	}
	second, err := database.InsertTorrent("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "second.torrent", 0)
	if err != nil {
		t.Fatalf("second torrent: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title) VALUES (1,'single-source','Single Source')`); err != nil {
		t.Fatalf("book: %v", err)
	}
	insertSelectSource(t, database, 1, first, 0, "wrong.mobi", "mobi", 111)
	insertSelectSource(t, database, 1, second, 0, "right.fb2", "fb2", 222)

	book, err := database.GetBook(1)
	if err != nil {
		t.Fatalf("GetBook: %v", err)
	}
	if book.Ext != "fb2" || book.TorrentID != second || book.FileName != "right.fb2" || book.FileSize != 222 {
		t.Fatalf("card fields do not come from the fb2 source: ext=%q torrent=%d file=%q size=%d",
			book.Ext, book.TorrentID, book.FileName, book.FileSize)
	}
	if book.LibID != "LIB-fb2" || book.Date != "2024-01-02" {
		t.Fatalf("library fields do not come from the fb2 source: lib_id=%q date=%q", book.LibID, book.Date)
	}
}

func TestBookSelectAzw3BeforeMobi(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	torrentID, err := database.InsertTorrent("cccccccccccccccccccccccccccccccccccccccc", "azw3.torrent", 0)
	if err != nil {
		t.Fatalf("torrent: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title) VALUES (2,'azw3-book','Azw3 Book')`); err != nil {
		t.Fatalf("book: %v", err)
	}
	insertSelectSource(t, database, 2, torrentID, 0, "book.mobi", "mobi", 333)
	insertSelectSource(t, database, 2, torrentID, 0, "book.azw3", "azw3", 444)

	book, err := database.GetBook(2)
	if err != nil {
		t.Fatalf("GetBook: %v", err)
	}
	if book.Ext != "azw3" || book.FileName != "book.azw3" || book.FileSize != 444 {
		t.Fatalf("azw3 must win over mobi: ext=%q file=%q size=%d", book.Ext, book.FileName, book.FileSize)
	}
}

func TestBookSelectHybridDefaultsToText(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	textTorrent, err := database.InsertTorrent("dddddddddddddddddddddddddddddddddddddddd", "text.torrent", 0)
	if err != nil {
		t.Fatalf("text torrent: %v", err)
	}
	audioTorrent, err := database.InsertTorrent("eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", "audio.torrent", 0)
	if err != nil {
		t.Fatalf("audio torrent: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title) VALUES (3,'hybrid-book','Hybrid Book')`); err != nil {
		t.Fatalf("book: %v", err)
	}
	insertSelectSource(t, database, 3, audioTorrent, 0, "chapter.mp3", "mp3", 1000)
	insertSelectSource(t, database, 3, textTorrent, 0, "book.fb2", "fb2", 200)

	book, err := database.GetBook(3)
	if err != nil {
		t.Fatalf("GetBook: %v", err)
	}
	if book.Ext != "fb2" || book.TorrentID != textTorrent || book.FileName != "book.fb2" || book.FileSize != 200 {
		t.Fatalf("hybrid card must be textual: ext=%q torrent=%d file=%q size=%d",
			book.Ext, book.TorrentID, book.FileName, book.FileSize)
	}
	tracks, err := database.GetBookAudioTracks(3)
	if err != nil {
		t.Fatalf("GetBookAudioTracks: %v", err)
	}
	if len(tracks) != 1 || tracks[0].FileName != "chapter.mp3" {
		t.Fatalf("hybrid playlist lost: %+v", tracks)
	}
}

func TestBookSelectAudioOnlyCardSumsTracks(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	torrentID, err := database.InsertTorrent("ffffffffffffffffffffffffffffffffffffffff", "audio.torrent", 0)
	if err != nil {
		t.Fatalf("torrent: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title) VALUES (4,'audio-book','Audio Book')`); err != nil {
		t.Fatalf("book: %v", err)
	}
	insertSelectSource(t, database, 4, torrentID, 0, "01.mp3", "mp3", 100)
	insertSelectSource(t, database, 4, torrentID, 0, "02.mp3", "mp3", 200)

	book, err := database.GetBook(4)
	if err != nil {
		t.Fatalf("GetBook: %v", err)
	}
	if book.Ext != "audio" || book.FileSize != 300 {
		t.Fatalf("audio card: ext=%q size=%d, want audio/300", book.Ext, book.FileSize)
	}
}

func TestAddToShelfPreservesCoverState(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if _, err := database.Exec(`INSERT INTO books(id,dedup_hash,title) VALUES (5,'shelf-cover','Shelf Cover')`); err != nil {
		t.Fatalf("book: %v", err)
	}
	cover := []byte{0xFF, 0xD8, 0xFF, 0xD9}
	if err := database.AddToShelf(5, "first.fb2", cover, ""); err != nil {
		t.Fatalf("AddToShelf with cover: %v", err)
	}
	item, err := database.GetShelfItemByBookID(5)
	if err != nil {
		t.Fatalf("GetShelfItemByBookID: %v", err)
	}
	if item.CoverState != "has" {
		t.Fatalf("initial cover state = %q, want has", item.CoverState)
	}

	if err := database.AddToShelf(5, "second.fb2", nil, ""); err != nil {
		t.Fatalf("AddToShelf without cover: %v", err)
	}
	item, err = database.GetShelfItemByBookID(5)
	if err != nil {
		t.Fatalf("GetShelfItemByBookID after re-add: %v", err)
	}
	if item.CoverState != "has" {
		t.Fatalf("re-add without cover changed state to %q, want has", item.CoverState)
	}
	data, err := database.ShelfCover(item.ID)
	if err != nil {
		t.Fatalf("ShelfCover: %v", err)
	}
	if string(data) != string(cover) {
		t.Fatalf("re-add without cover changed cover_data: %v", data)
	}

	if err := database.SetShelfCoverState(item.ID, "none"); err != nil {
		t.Fatalf("SetShelfCoverState: %v", err)
	}
	if err := database.AddToShelf(5, "third.fb2", nil, ""); err != nil {
		t.Fatalf("AddToShelf without cover after none: %v", err)
	}
	item, err = database.GetShelfItemByBookID(5)
	if err != nil {
		t.Fatalf("GetShelfItemByBookID after none: %v", err)
	}
	if item.CoverState != "none" {
		t.Fatalf("re-add without cover changed none to %q", item.CoverState)
	}
}
