package db

import "testing"

// TestDedupMergeV3SkipsNewerMarker prevents the startup regression where a
// database already marked "5" re-ran migrateDedupV3 on every launch: v3 only
// compared the marker with its own "4" and re-hashed the whole catalog.
func TestDedupMergeV3SkipsNewerMarker(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Exec(`INSERT INTO settings(key,value) VALUES (?, '5')
		ON CONFLICT(key) DO UPDATE SET value='5'`, dedupMergeVersionKey); err != nil {
		t.Fatal(err)
	}
	dedupSeedV4(t, database)
	if err := database.migrateDedupV3(); err != nil {
		t.Fatalf("migrateDedupV3: %v", err)
	}
	var cards int
	if err := database.QueryRow(`SELECT COUNT(*) FROM books`).Scan(&cards); err != nil {
		t.Fatal(err)
	}
	if cards != 2 {
		t.Fatalf("migrateDedupV3 ran despite marker 5: cards=%d, want 2", cards)
	}
}
