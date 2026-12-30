package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

// SchemaVersion is bumped whenever the on-disk structure changes.
const SchemaVersion = "2026.12.1"

// CoreSchemaDDL creates base tables (secondary indexes are created after bulk load).
func CoreSchemaDDL() string {
	return `
PRAGMA page_size = 8192;
PRAGMA journal_mode = OFF;
PRAGMA synchronous = OFF;
PRAGMA locking_mode = EXCLUSIVE;
PRAGMA temp_store = FILE;
PRAGMA cache_size = -524288;
PRAGMA mmap_size = 0;
PRAGMA foreign_keys = OFF;

CREATE TABLE meta_info (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE canons (
  code TEXT PRIMARY KEY,
  name_zh TEXT NOT NULL,
  short_zh TEXT NOT NULL,
  name_en TEXT,
  abbr TEXT,
  volumes_decl INTEGER DEFAULT 0,
  doc_count INTEGER DEFAULT 0,
  work_count INTEGER DEFAULT 0,
  char_count INTEGER DEFAULT 0
) WITHOUT ROWID;

CREATE TABLE works (
  work_id TEXT PRIMARY KEY,
  authority_id TEXT,
  title TEXT NOT NULL,
  byline TEXT,
  dynasty TEXT,
  time_from INTEGER DEFAULT 0,
  time_to INTEGER DEFAULT 0,
  juans INTEGER DEFAULT 0,
  cjk_chars INTEGER DEFAULT 0,
  category TEXT,
  orig_category TEXT,
  type TEXT,
  contributors TEXT,
  doc_count INTEGER DEFAULT 0,
  char_count INTEGER DEFAULT 0
) WITHOUT ROWID;

CREATE INDEX idx_work_category ON works(category);
CREATE INDEX idx_work_dynasty ON works(dynasty);

CREATE TABLE persons (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL
) WITHOUT ROWID;
CREATE INDEX idx_persons_name ON persons(name);

CREATE TABLE work_persons (
  work_id TEXT NOT NULL,
  person_id TEXT NOT NULL,
  PRIMARY KEY (work_id, person_id)
) WITHOUT ROWID;
CREATE INDEX idx_wp_person ON work_persons(person_id, work_id);

CREATE TABLE documents (
  id INTEGER PRIMARY KEY,
  file_id TEXT NOT NULL UNIQUE,
  work_id TEXT NOT NULL,
  canon TEXT NOT NULL,
  vol INTEGER NOT NULL,
  vol_code TEXT NOT NULL,
  no_text TEXT,
  title TEXT NOT NULL,
  work_title TEXT NOT NULL,
  byline TEXT,
  dynasty TEXT,
  time_from INTEGER DEFAULT 0,
  time_to INTEGER DEFAULT 0,
  category TEXT,
  orig_category TEXT,
  type TEXT,
  extent TEXT,
  juans_declared INTEGER DEFAULT 0,
  juan_min INTEGER DEFAULT 0,
  juan_max INTEGER DEFAULT 0,
  juan_count INTEGER DEFAULT 0,
  passage_count INTEGER DEFAULT 0,
  note_count INTEGER DEFAULT 0,
  char_count INTEGER DEFAULT 0,
  rel_path TEXT,
  file_size INTEGER DEFAULT 0,
  pub_date TEXT,
  source_bibl TEXT
);

CREATE TABLE categories (
  name TEXT PRIMARY KEY,
  doc_count INTEGER DEFAULT 0,
  char_count INTEGER DEFAULT 0
) WITHOUT ROWID;

CREATE TABLE doc_categories (
  category TEXT NOT NULL,
  doc_id INTEGER NOT NULL,
  PRIMARY KEY (category, doc_id)
) WITHOUT ROWID;
CREATE INDEX idx_dc_doc ON doc_categories(doc_id);

CREATE TABLE bulei_nodes (
  id INTEGER PRIMARY KEY,
  parent_id INTEGER NOT NULL,
  depth INTEGER NOT NULL,
  label TEXT NOT NULL,
  work_id TEXT,
  ord INTEGER NOT NULL,
  doc_count INTEGER DEFAULT 0
);
CREATE INDEX idx_bulei_parent ON bulei_nodes(parent_id, ord);

CREATE TABLE bulei_docs (
  node_id INTEGER NOT NULL,
  doc_id INTEGER NOT NULL,
  juan_no INTEGER DEFAULT 0,
  PRIMARY KEY (node_id, doc_id)
) WITHOUT ROWID;

CREATE TABLE passages (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  juan_no INTEGER NOT NULL,
  page TEXT,
  line TEXT,
  end_line TEXT,
  kind TEXT NOT NULL,
  level INTEGER DEFAULT 0,
  section TEXT,
  text TEXT NOT NULL,
  markers TEXT,
  spans TEXT
);

CREATE TABLE juan_index (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  juan_no INTEGER NOT NULL,
  label TEXT,
  start_id INTEGER NOT NULL,
  end_id INTEGER NOT NULL,
  passage_count INTEGER DEFAULT 0,
  char_count INTEGER DEFAULT 0,
  UNIQUE (doc_id, juan_no)
);

CREATE TABLE outlines (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  juan_no INTEGER,
  passage_id INTEGER,
  level INTEGER DEFAULT 1,
  title TEXT NOT NULL
);

CREATE TABLE notes (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL,
  key TEXT NOT NULL,
  n TEXT,
  type TEXT,
  target TEXT,
  text TEXT NOT NULL
);

CREATE TABLE gaiji (
  ref TEXT PRIMARY KEY,
  char TEXT,
  composition TEXT,
  pua TEXT
) WITHOUT ROWID;

CREATE VIRTUAL TABLE passage_fts USING fts5(
  t,
  content='',
  tokenize='trigram',
  detail=full
);

CREATE VIRTUAL TABLE doc_fts USING fts5(
  t,
  content='',
  tokenize='trigram',
  detail=full
);
`
}

// LateIndexes are created after bulk insertion for maximum write throughput.
func LateIndexes() []string {
	return []string{
		`CREATE INDEX idx_doc_work ON documents(work_id, id)`,
		`CREATE INDEX idx_doc_canon_vol ON documents(canon, vol, id)`,
		`CREATE INDEX idx_doc_category ON documents(category)`,
		`CREATE INDEX idx_doc_dynasty ON documents(dynasty)`,
		`CREATE INDEX idx_doc_time ON documents(time_from, time_to)`,
		`CREATE INDEX idx_passage_doc_juan ON passages(doc_id, juan_no, id)`,
		`CREATE INDEX idx_passage_doc_line ON passages(doc_id, line)`,
		`CREATE INDEX idx_outlines_doc ON outlines(doc_id, id)`,
		`CREATE INDEX idx_notes_doc_key ON notes(doc_id, key)`,
		`CREATE INDEX idx_notes_doc_id ON notes(doc_id, id)`,
	}
}

// OpenSQLite opens a SQLite file with sensible pure-Go modernc settings.
func OpenSQLite(ctx context.Context, dsn string, maxOpen int) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if maxOpen > 0 {
		db.SetMaxOpenConns(maxOpen)
		db.SetMaxIdleConns(maxOpen)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// ReadOnlyDSN builds a safe read-only URI for the query service.
func ReadOnlyDSN(path string, cacheKB int) string {
	u := "file:" + strings.ReplaceAll(path, "\\", "/") + "?mode=ro"
	if !strings.Contains(path, "?") {
		u += "&_pragma=query_only(1)&_pragma=foreign_keys(1)&_pragma=busy_timeout(15000)"
	}
	if cacheKB > 0 {
		u += fmt.Sprintf("&_pragma=cache_size(-%d)", cacheKB)
	}
	return u
}

// SpacedIndexText encodes text for trigram substring search supporting 1-char queries.
// Document: " " + runes joined with " " + " "; whitespace inside text is omitted.
func SpacedIndexText(s string) string {
	n := len(s)
	buf := make([]byte, 0, n*2+4)
	buf = append(buf, ' ')
	for _, r := range s {
		if isSpaceRune(r) {
			continue
		}
		buf = utf8AppendRune(buf, r)
		buf = append(buf, ' ')
	}
	if len(buf) == 0 {
		return " "
	}
	return string(buf)
}

func isSpaceRune(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '　', '\u00a0':
		return true
	}
	return false
}

func utf8AppendRune(dst []byte, r rune) []byte {
	if r < 0x80 {
		return append(dst, byte(r))
	}
	if r < 0x800 {
		return append(dst, byte(0xC0|r>>6), byte(0x80|r&0x3F))
	}
	if r < 0x10000 {
		return append(dst, byte(0xE0|r>>12), byte(0x80|(r>>6)&0x3F), byte(0x80|r&0x3F))
	}
	return append(dst, byte(0xF0|r>>18), byte(0x80|(r>>12)&0x3F), byte(0x80|(r>>6)&0x3F), byte(0x80|r&0x3F))
}

// BuildFTSPhrase builds a quoted FTS5 phrase over our spaced index.
// For 1 rune it queries " X " (trigram); for >=2 runes it queries "X Y ..." (3-char trigrams).
func BuildFTSPhrase(term string) string {
	sp := SpacedIndexText(term) // already padded with leading and trailing space
	// Remove spaces to count non-space runes.
	cnt := 0
	for _, r := range term {
		if !isSpaceRune(r) {
			cnt++
		}
	}
	if cnt == 0 {
		return ""
	}
	if cnt == 1 {
		return `"` + sp + `"` // sp is " X "
	}
	// Strip one outer space from both ends -> "X Y Z"
	return `"` + sp[1:len(sp)-1] + `"`
}
