package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func legacyFixture(t *testing.T) (string, Library, map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	if err := makeAccount(dir, "reader", "a-long-test-password-for-doraread"); err != nil {
		t.Fatal(err)
	}
	id := "00112233445566778899aabbccddeeff"
	old, current, image := []byte("# Historical\n\nOld body."), []byte("# Current\n\n正文与评论。"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	versions := map[string][]byte{digest(old) + ".md": old, digest(current) + ".md": current, digest(image) + ".svg": image}
	d := &Document{ID: id, Name: "资料.md", Title: "Current", Version: digest(current), Modified: 123, SourceKey: "local:fixture", Assets: map[string]string{"images/logo.svg": digest(image) + ".svg"}, State: state(thread("one", "保留评论")), Revision: 9}
	lib := Library{Version: 2, Sequence: 41, Documents: map[string]*Document{id: d}, Prefs: defaultPrefs(), Recents: []Recent{{Path: "cloud:" + id, Name: d.Name, Title: d.Title, Opened: 123, Pinned: true}}, Sessions: map[string]Session{"mac": {Paths: []string{"cloud:" + id}, Active: "cloud:" + id}}, DefaultSession: Session{Paths: []string{"cloud:" + id}, Active: "cloud:" + id}}
	if err := atomicJSON(filepath.Join(dir, "library.json"), lib); err != nil {
		t.Fatal(err)
	}
	docDir := filepath.Join(dir, "documents", id)
	if err := os.MkdirAll(docDir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range versions {
		if err := os.WriteFile(filepath.Join(docDir, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, lib, versions
}

func TestMigrateAllVersionsAndStateThenUseDatabaseOnly(t *testing.T) {
	dir, expected, files := legacyFixture(t)
	manifestBefore, _ := os.ReadFile(filepath.Join(dir, "library.json"))
	s, err := loadServer(dir, t.TempDir(), "http://localhost")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.db.Close() })
	if !reflect.DeepEqual(s.library, expected) {
		t.Fatal("migration changed IDs, annotations, recents, preferences or sessions")
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM document_versions").Scan(&count); err != nil || count != 2 {
		t.Fatalf("historical versions lost: %d %v", count, err)
	}
	for id, d := range expected.Documents {
		for name, want := range files {
			kind, key := "asset", name
			if filepath.Ext(name) == ".md" {
				kind, key = "content", name[:len(name)-3]
			}
			got, err := s.readBlob(id, kind, key)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("blob was not preserved: %s: %v", name, err)
			}
		}
		current, err := s.contents(s.library.Documents[id])
		if err != nil || digest(current) != d.Version {
			t.Fatal("current body changed", err)
		}
	}
	manifestAfter, _ := os.ReadFile(filepath.Join(dir, "library.json"))
	if !bytes.Equal(manifestBefore, manifestAfter) {
		t.Fatal("migration modified its recovery source")
	}
	_ = s.db.Close()
	// Removing legacy bodies and leaving stale JSON must not affect a restart.
	if err := os.RemoveAll(filepath.Join(dir, "documents")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "library.json"), []byte(`{"version":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	restarted, err := loadServer(dir, s.static, s.origin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.db.Close() })
	if !reflect.DeepEqual(restarted.library, expected) {
		t.Fatal("restart read stale JSON or repeated migration")
	}
	if err := restarted.validateLibrary(); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyDatabaseMigratesWithoutLosingCommittedData(t *testing.T) {
	dir := t.TempDir()
	legacy, err := openDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.Exec("INSERT INTO library_state(id, metadata) VALUES (1, ?)", `{"version":2}`); err != nil {
		t.Fatal(err)
	}
	if err = legacy.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(dir, "doraread.db"), filepath.Join(dir, "folio.db")); err != nil {
		t.Fatal(err)
	}
	db, err := openDatabase(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var metadata string
	if err = db.QueryRow("SELECT metadata FROM library_state WHERE id=1").Scan(&metadata); err != nil || metadata != `{"version":2}` {
		t.Fatalf("legacy rows were not migrated: %q %v", metadata, err)
	}
	if _, err = os.Stat(filepath.Join(dir, "doraread.db")); err != nil {
		t.Fatal("new database was not created", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "folio.db")); err != nil {
		t.Fatal("legacy database must remain as a rollback source", err)
	}
}

func TestFailedMigrationCanRetryWithoutPartialRows(t *testing.T) {
	for _, mode := range []string{"missing", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			dir, lib, files := legacyFixture(t)
			var d *Document
			for _, value := range lib.Documents {
				d = value
			}
			file := filepath.Join(dir, "documents", d.ID, d.Version+".md")
			if mode == "missing" {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(file, []byte("damaged"), 0600); err != nil {
				t.Fatal(err)
			}
			if s, err := loadServer(dir, t.TempDir(), "http://localhost"); err == nil {
				_ = s.db.Close()
				t.Fatal("incomplete migration was accepted")
			}
			db, err := openDatabase(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, table := range []string{"library_state", "documents", "document_versions", "document_assets"} {
				var count int
				if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&count); err != nil || count != 0 {
					t.Fatalf("partial migration persisted in %s: %d %v", table, count, err)
				}
			}
			_ = db.Close()
			if err := os.WriteFile(file, files[d.Version+".md"], 0600); err != nil {
				t.Fatal(err)
			}
			s, err := loadServer(dir, t.TempDir(), "http://localhost")
			if err != nil {
				t.Fatal("repaired source could not retry migration", err)
			}
			t.Cleanup(func() { _ = s.db.Close() })
			if !reflect.DeepEqual(s.library, lib) {
				t.Fatal("retry changed legacy data")
			}
		})
	}
}

func TestDatabaseWriteFailureRollsBackBodyAndManifest(t *testing.T) {
	s := testServer(t)
	w := call(t, s, "POST", "/api/documents/import", Object{"name": "atomic.md", "content": "original"}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var doc Object
	_ = json.Unmarshal(w.Body.Bytes(), &doc)
	id := doc["path"].(string)[6:]
	before := clone(s.library)
	_, err := s.db.Exec(`CREATE TRIGGER reject_write BEFORE UPDATE ON library_state BEGIN SELECT RAISE(ABORT, 'injected write failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	w = call(t, s, "PUT", "/api/documents/"+id, Object{"content": "uncommitted", "version": doc["version"]}, true)
	if w.Code != 500 || !reflect.DeepEqual(s.library, before) || len(s.pendingBlobs) != 0 {
		t.Fatal("failed write changed live state", w.Code)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM document_versions WHERE document_id=?", id).Scan(&count); err != nil || count != 1 {
		t.Fatal("uncommitted body escaped the transaction", count, err)
	}
	var stored Document
	var metadata string
	if err := s.db.QueryRow("SELECT metadata FROM documents WHERE id=?", id).Scan(&metadata); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(metadata), &stored)
	if stored.Version != doc["version"] {
		t.Fatal("document metadata escaped the transaction")
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_write"); err != nil {
		t.Fatal(err)
	}
	w = call(t, s, "PUT", "/api/documents/"+id, Object{"content": "committed", "version": doc["version"]}, true)
	if w.Code != 200 {
		t.Fatal("retry after rollback failed", w.Body.String())
	}
}

func TestAssetsCopiesAndBackupUseDatabase(t *testing.T) {
	s := testServer(t)
	image := []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	w := call(t, s, "POST", "/api/documents/import", Object{"name": "image.md", "content": "# With image", "state": state(thread("saved", "comment")), "assets": []Object{{"path": "images/a.svg", "data": base64.StdEncoding.EncodeToString(image)}}}, true)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var doc Object
	_ = json.Unmarshal(w.Body.Bytes(), &doc)
	id := doc["path"].(string)[6:]
	if _, err := os.Stat(filepath.Join(s.data, "documents")); !os.IsNotExist(err) {
		t.Fatal("document filesystem storage was created", err)
	}
	w = call(t, s, "GET", "/api/assets/"+id+"/images/a.svg", nil, true)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), image) {
		t.Fatal("database asset cannot be read", w.Code)
	}
	w = call(t, s, "POST", "/api/documents/"+id+"/copy", Object{"content": "# Copy"}, true)
	if w.Code != 200 {
		t.Fatal("database copy failed", w.Body.String())
	}
	w = call(t, s, "GET", "/api/backup", nil, true)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		entries[f.Name], err = io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(entries) != 5 || !bytes.Equal(entries["documents/"+id+"/"+doc["version"].(string)+".md"], []byte("# With image")) || !bytes.Equal(entries["documents/"+id+"/"+digest(image)+".svg"], image) {
		t.Fatal("backup does not contain both documents and their assets")
	}
}
