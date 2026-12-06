package main

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type blobKey struct {
	document, kind, name string
}

func openDatabase(data string) (*sql.DB, error) {
	file, err := filepath.Abs(filepath.Join(data, "doraread.db"))
	if err != nil {
		return nil, err
	}
	if _, statErr := os.Stat(file); os.IsNotExist(statErr) {
		if err := migrateLegacyDatabase(filepath.Join(data, "folio.db"), file); err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	databasePath := filepath.ToSlash(file)
	if !strings.HasPrefix(databasePath, "/") {
		databasePath = "/" + databasePath
	}
	u := url.URL{Scheme: "file", Path: databasePath}
	q := url.Values{}
	for _, pragma := range []string{"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)", "synchronous(FULL)"} {
		q.Add("_pragma", pragma)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) (*sql.DB, error) { _ = db.Close(); return nil, err }
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fail(err)
	}
	if version != 0 && version != 1 {
		return fail(fmt.Errorf("unsupported database schema: %d", version))
	}
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS library_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    metadata TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS documents (
    id TEXT PRIMARY KEY,
    metadata TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS document_versions (
    document_id TEXT NOT NULL REFERENCES documents(id),
    version TEXT NOT NULL,
    content BLOB NOT NULL,
    PRIMARY KEY (document_id, version)
);
CREATE TABLE IF NOT EXISTS document_assets (
    document_id TEXT NOT NULL REFERENCES documents(id),
    name TEXT NOT NULL,
    content BLOB NOT NULL,
    PRIMARY KEY (document_id, name)
);
CREATE TABLE IF NOT EXISTS ai_skills (
    id TEXT PRIMARY KEY,
    metadata TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ai_chat_turns (
    sequence INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    document_id TEXT NOT NULL REFERENCES documents(id),
    created_at INTEGER NOT NULL,
    metadata TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ai_chat_document ON ai_chat_turns(document_id, created_at, id);
CREATE INDEX IF NOT EXISTS ai_chat_updates ON ai_chat_turns(document_id, sequence);
PRAGMA user_version = 1;
`)
	if err != nil {
		return fail(err)
	}
	if err := migrateMCPConnections(db); err != nil {
		return fail(err)
	}
	if err := migrateTokenCounts(db); err != nil {
		return fail(err)
	}
	if err := migrateContextSummaries(db); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateChatSessions(db); err != nil {
		return fail(err)
	}
	return db, nil
}

// migrateLegacyDatabase checkpoints the old WAL before taking a private copy,
// so the rename cannot strand committed pages in a leftover -wal file.
func migrateLegacyDatabase(source, destination string) error {
	if _, err := os.Stat(source); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if _, err := os.Stat(destination); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	databasePath := filepath.ToSlash(source)
	if !strings.HasPrefix(databasePath, "/") {
		databasePath = "/" + databasePath
	}
	u := url.URL{Scheme: "file", Path: databasePath}
	query := url.Values{}
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "journal_mode(WAL)")
	u.RawQuery = query.Encode()
	legacy, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer legacy.Close()
	legacy.SetMaxOpenConns(1)
	if _, err = legacy.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return fmt.Errorf("checkpoint legacy database: %w", err)
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	temporary := destination + ".migrating"
	output, err := os.OpenFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = output.Close()
		_ = os.Remove(temporary)
	}
	if _, err = io.Copy(output, input); err == nil {
		err = output.Sync()
	}
	if closeErr := output.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		cleanup()
		return err
	}
	if err = os.Rename(temporary, destination); err != nil {
		cleanup()
		return err
	}
	return nil
}

// The manifest, all document states and new bodies commit in one transaction.
// Pending blobs are private to the serialized request and discarded on failure.
func (s *Server) saveLibrary(sequence int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, d := range s.library.Documents {
		metadata, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO documents(id, metadata) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET metadata=excluded.metadata", d.ID, string(metadata)); err != nil {
			return err
		}
	}
	for key, content := range s.pendingBlobs {
		var query string
		switch key.kind {
		case "content":
			if digest(content) != key.name {
				return errors.New("document content does not match its version")
			}
			query = "INSERT INTO document_versions(document_id, version, content) VALUES (?, ?, ?) ON CONFLICT(document_id, version) DO NOTHING"
		case "asset":
			query = "INSERT INTO document_assets(document_id, name, content) VALUES (?, ?, ?) ON CONFLICT(document_id, name) DO NOTHING"
		default:
			return errors.New("unsupported document blob")
		}
		if _, err = tx.Exec(query, key.document, key.name, content); err != nil {
			return err
		}
	}
	metadata := s.library
	metadata.Documents = nil // Document records and states have their own rows.
	metadata.Sequence = sequence
	b, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO library_state(id, metadata) VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET metadata=excluded.metadata", string(b)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.library.Sequence = sequence
	s.pendingBlobs = map[blobKey][]byte{}
	return nil
}

func (s *Server) persist() error { return s.saveLibrary(s.library.Sequence + 1) }

func (s *Server) stageBlob(document, kind, name string, content []byte) {
	s.pendingBlobs[blobKey{document, kind, name}] = content
}

func (s *Server) readBlob(document, kind, name string) ([]byte, error) {
	if content, ok := s.pendingBlobs[blobKey{document, kind, name}]; ok {
		return content, nil
	}
	var query string
	switch kind {
	case "content":
		query = "SELECT content FROM document_versions WHERE document_id=? AND version=?"
	case "asset":
		query = "SELECT content FROM document_assets WHERE document_id=? AND name=?"
	default:
		return nil, errors.New("unsupported document blob")
	}
	var content []byte
	if err := s.db.QueryRow(query, document, name).Scan(&content); err != nil {
		return nil, err
	}
	return content, nil
}

func (s *Server) loadLibrary() error {
	var metadata string
	err := s.db.QueryRow("SELECT metadata FROM library_state WHERE id=1").Scan(&metadata)
	if errors.Is(err, sql.ErrNoRows) {
		return s.migrateLegacyLibrary()
	}
	if err != nil {
		return err // An unreadable database must never fall back to stale JSON.
	}
	if err = json.Unmarshal([]byte(metadata), &s.library); err != nil {
		return err
	}
	s.library.Documents = map[string]*Document{}
	rows, err := s.db.Query("SELECT id, metadata FROM documents")
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, metadata string
		if err = rows.Scan(&id, &metadata); err != nil {
			break
		}
		var d Document
		if err = json.Unmarshal([]byte(metadata), &d); err != nil {
			break
		}
		if d.ID != id {
			err = errors.New("document identity mismatch")
			break
		}
		s.library.Documents[id] = &d
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return err
	}
	return s.validateLibrary()
}

func (s *Server) validateLibrary() error {
	if s.library.Version != 2 || s.library.Documents == nil || s.library.Prefs == nil {
		return errors.New("unsupported library")
	}
	if s.library.Sessions == nil {
		s.library.Sessions = map[string]Session{}
	}
	for id, d := range s.library.Documents {
		if d == nil || d.ID != id || !hexLength(id, 16) || !hexLength(d.Version, 32) {
			return errors.New("invalid document identity or version")
		}
		content, err := s.contents(d)
		if err != nil {
			return fmt.Errorf("read document %s: %w", id, err)
		}
		if digest(content) != d.Version {
			return fmt.Errorf("document %s content hash mismatch", id)
		}
		for _, file := range d.Assets {
			if _, err := s.readBlob(id, "asset", file); err != nil {
				return fmt.Errorf("read document %s asset: %w", id, err)
			}
		}
	}
	return nil
}

func hexLength(value string, size int) bool {
	b, err := hex.DecodeString(value)
	return err == nil && len(b) == size
}

// One-time migration preserves IDs, comments, sessions and every saved version.
// Keep the source files untouched until the operator has verified the migration.
func (s *Server) migrateLegacyLibrary() error {
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM documents").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return errors.New("database manifest is missing; refusing to replace stored documents")
	}
	file := filepath.Join(s.data, "library.json")
	if err := readJSON(file, &s.library); err != nil {
		if !os.IsNotExist(err) {
			if e := readJSON(file+".bak", &s.library); e != nil {
				return fmt.Errorf("library and backup unreadable: %w", err)
			}
		} else {
			s.library = Library{Version: 2, Documents: map[string]*Document{}, Prefs: defaultPrefs(), Recents: []Recent{}, Sessions: map[string]Session{}, DefaultSession: Session{Paths: []string{}}}
		}
	}
	for id, d := range s.library.Documents {
		if d == nil || d.ID != id || !hexLength(id, 16) || !hexLength(d.Version, 32) {
			return errors.New("invalid legacy document identity or version")
		}
		dir := filepath.Join(s.data, "documents", id)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			version := strings.TrimSuffix(entry.Name(), ".md")
			if entry.IsDir() || entry.Name() == version || !hexLength(version, 32) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				return err
			}
			if digest(b) != version {
				return fmt.Errorf("legacy document %s version %s hash mismatch", id, version)
			}
			s.stageBlob(id, "content", version, b)
		}
		if _, ok := s.pendingBlobs[blobKey{id, "content", d.Version}]; !ok {
			return fmt.Errorf("legacy document %s current version missing", id)
		}
		for _, name := range d.Assets {
			if name != filepath.Base(name) || name == "." || strings.ContainsAny(name, "/\\") {
				return errors.New("invalid legacy asset name")
			}
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return err
			}
			s.stageBlob(id, "asset", name, b)
		}
	}
	if err := s.validateLibrary(); err != nil {
		return err
	}
	return s.saveLibrary(s.library.Sequence)
}
