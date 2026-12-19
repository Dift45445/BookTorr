package db

// schemaVersion is the current catalog schema version.
const schemaVersion = 8

const schema = `
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS torrents (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    info_hash   TEXT    NOT NULL UNIQUE,
    source      TEXT    NOT NULL, -- magnet: or .torrent filename
    status      TEXT    NOT NULL DEFAULT 'PENDING',
    -- PENDING | GETTING_INFO | INDEXING | INDEXED | NEEDS_EXTERNAL_INPX | ERROR
    book_count  INTEGER NOT NULL DEFAULT 0,
    priority    INTEGER NOT NULL DEFAULT 1,
    added_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    indexed_at  DATETIME,
    parent_id   INTEGER NULL REFERENCES torrents(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_torrents_parent ON torrents(parent_id);

-- One row per unique work. Source-specific data lives in book_sources.
CREATE TABLE IF NOT EXISTS books (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    dedup_hash  TEXT    NOT NULL UNIQUE,
    title       TEXT    NOT NULL,
    authors     TEXT    NOT NULL DEFAULT '',
    series      TEXT,
    lang        TEXT,
    year        INTEGER,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Physical copies of a book in torrents.
CREATE TABLE IF NOT EXISTS book_sources (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id     INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    torrent_id  INTEGER NOT NULL REFERENCES torrents(id) ON DELETE CASCADE,
    archive_id  INTEGER REFERENCES archives(id) ON DELETE CASCADE,
    file_name   TEXT    NOT NULL,
    ext         TEXT    NOT NULL,
    file_size   INTEGER NOT NULL DEFAULT 0,
    lib_id      TEXT    NOT NULL DEFAULT '',
    lib_rate    INTEGER NOT NULL DEFAULT 0,
    date_added  TEXT    NOT NULL DEFAULT '',
    edition_id  INTEGER REFERENCES editions(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS archives (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    torrent_id  INTEGER NOT NULL REFERENCES torrents(id) ON DELETE CASCADE,
    name        TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS series_dict (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS book_series (
    book_id     INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    series_id   INTEGER NOT NULL REFERENCES series_dict(id) ON DELETE CASCADE,
    ser_no      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (book_id, series_id)
);

-- One edition = one work in one language / translator / publisher series.
-- Sources are grouped under an edition; the work row above stays the stable
-- cross-torrent identity.
CREATE TABLE IF NOT EXISTS editions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id     INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    series_id   INTEGER REFERENCES series_dict(id) ON DELETE SET NULL,
    ser_no      INTEGER NOT NULL DEFAULT 0,
    lang        TEXT    NOT NULL DEFAULT '',
    title       TEXT    NOT NULL DEFAULT '',
    edition_key TEXT    NOT NULL UNIQUE,
    legacy      INTEGER NOT NULL DEFAULT 0,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS genres_dict (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    code        TEXT    NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS book_genres (
    book_id     INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    genre_id    INTEGER NOT NULL REFERENCES genres_dict(id) ON DELETE CASCADE,
    PRIMARY KEY (book_id, genre_id)
);

CREATE INDEX IF NOT EXISTS idx_books_title_nocase ON books(title COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_books_lang ON books(lang);
CREATE UNIQUE INDEX IF NOT EXISTS idx_archives_torrent_name ON archives(torrent_id, name);
CREATE INDEX IF NOT EXISTS idx_sources_book ON book_sources(book_id);
CREATE INDEX IF NOT EXISTS idx_sources_torrent ON book_sources(torrent_id);
CREATE INDEX IF NOT EXISTS idx_sources_archive ON book_sources(archive_id);
CREATE INDEX IF NOT EXISTS idx_book_sources_torrent_book ON book_sources(torrent_id, book_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_sources_unique
    ON book_sources(book_id, torrent_id, COALESCE(archive_id, 0), file_name, ext);
CREATE INDEX IF NOT EXISTS idx_book_series_series ON book_series(series_id);
CREATE INDEX IF NOT EXISTS idx_book_genres_genre ON book_genres(genre_id);
CREATE INDEX IF NOT EXISTS idx_editions_book ON editions(book_id);
CREATE INDEX IF NOT EXISTS idx_editions_series ON editions(series_id);

CREATE VIRTUAL TABLE IF NOT EXISTS books_fts USING fts5(
    title,
    authors,
    series,
    tokenize='unicode61 remove_diacritics 2',
    content='',
    contentless_delete=1,
    detail=column
);

CREATE TRIGGER IF NOT EXISTS books_fts_insert AFTER INSERT ON books
BEGIN
    INSERT INTO books_fts(rowid, title, authors, series)
    VALUES (
        new.id,
        replace(replace(new.title, 'ё', 'е'), 'Ё', 'Е'),
        replace(replace(new.authors, 'ё', 'е'), 'Ё', 'Е'),
        replace(replace(COALESCE(new.series, ''), 'ё', 'е'), 'Ё', 'Е')
    );
END;

CREATE TRIGGER IF NOT EXISTS books_fts_delete AFTER DELETE ON books BEGIN
    DELETE FROM books_fts WHERE rowid = old.id;
END;

CREATE TRIGGER IF NOT EXISTS books_fts_update AFTER UPDATE ON books BEGIN
    DELETE FROM books_fts WHERE rowid = old.id;
    INSERT INTO books_fts(rowid, title, authors, series)
    VALUES (
        new.id,
        replace(replace(new.title, 'ё', 'е'), 'Ё', 'Е'),
        replace(replace(new.authors, 'ё', 'е'), 'Ё', 'Е'),
        replace(replace(COALESCE(new.series, ''), 'ё', 'е'), 'Ё', 'Е')
    );
END;

CREATE TABLE IF NOT EXISTS catalog_cache (
    scope_key  TEXT PRIMARY KEY,
    payload    BLOB NOT NULL,
    updated_at INTEGER NOT NULL
);

-- Small key/value store for server preferences.
CREATE TABLE IF NOT EXISTS settings (
    key    TEXT PRIMARY KEY,
    value  TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS my_shelf (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    book_id      INTEGER NOT NULL UNIQUE REFERENCES books(id) ON DELETE CASCADE,
    local_path   TEXT    NOT NULL,
    cover_data   BLOB,
    cover_state  TEXT    NOT NULL DEFAULT 'unknown',
    -- unknown | has | none; unknown is the starting state for shelf entries
    -- that have not gone through an explicit cover extraction step yet.
    annotation   TEXT,
    publisher    TEXT NOT NULL DEFAULT '',
    city         TEXT NOT NULL DEFAULT '',
    pub_year     TEXT NOT NULL DEFAULT '',
    isbn         TEXT NOT NULL DEFAULT '',
    translators  TEXT NOT NULL DEFAULT '',
    sort_order   INTEGER NOT NULL DEFAULT 0,
    added_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS shelf_collections (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL,
    kind        TEXT    NOT NULL DEFAULT 'static',
    rules       TEXT    NOT NULL DEFAULT '{}',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS shelf_collection_items (
    collection_id INTEGER NOT NULL REFERENCES shelf_collections(id) ON DELETE CASCADE,
    book_id       INTEGER NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    position      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (collection_id, book_id)
);

CREATE INDEX IF NOT EXISTS idx_shelf_collection_items_collection
    ON shelf_collection_items(collection_id, position);

CREATE TABLE IF NOT EXISTS search_presets (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE,
    query       TEXT    NOT NULL DEFAULT '',
    filters     TEXT    NOT NULL DEFAULT '{}',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS user_book_meta (
    dedup_hash       TEXT    PRIMARY KEY,
    is_favorite      INTEGER NOT NULL DEFAULT 0,
    user_rating      INTEGER NOT NULL DEFAULT 0,
    reading_progress INTEGER NOT NULL DEFAULT 0,
    review           TEXT    NOT NULL DEFAULT '',
    custom_tags      TEXT    NOT NULL DEFAULT '',
    updated_at       DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS favorite_authors (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    author_name     TEXT    NOT NULL UNIQUE,
    last_checked_at DATETIME
);
`
