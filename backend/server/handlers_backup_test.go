// Tests for GET /api/backup/export: headers, format negotiation, and the
// streamed archive end to end against the real mux.
package server_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/server"
	"simplelibrary/services"
)

// withChdir redirects the process working directory (go.mod is 1.23: no
// t.Chdir) — the backup service reads the covers / shelf-photos directories
// relative to it.
func withChdir(t *testing.T) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { os.Chdir(orig) })
}

func TestExportBackupHandler(t *testing.T) {
	withChdir(t)

	// Image content in the working-directory-relative locations.
	if err := os.MkdirAll("covers", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("covers", "9780000000001-L.jpg"), []byte("fake-cover"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("shelf-photos", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("shelf-photos", "A-White-Bekant.png"), []byte("fake-photo"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := newTestStore(t)
	if err := store.CreateBook(context.Background(), &models.Book{
		BookUUID: "44444444-4444-4444-4444-444444444441",
		ISBN13:   "9780000000001",
		Title:    "Handler Test Book",
	}); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	// The backup service resolves the covers dir from this config; the store
	// itself is the test's own temp-database store.
	cfg := &simplelib.Config{
		AppEnv:     simplelib.AppEnvDevelopment,
		CoverCache: simplelib.CoverCacheConfig{Path: "covers"},
	}

	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	// --- zip (the default) ---
	res, err := http.Get(ts.URL + "/api/backup/export")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("status = %d, body: %s", res.StatusCode, body)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := res.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".zip") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if got, _ := services.DetectBackupFormat(body[:4]); got != services.BackupFormatZip {
		t.Fatalf("magic = %v, want zip", got)
	}

	unpackDir := t.TempDir()
	f, _ := os.Create(filepath.Join(t.TempDir(), "b.zip"))
	f.Write(body)
	f.Close()
	svc := services.NewBackupService(store, services.NewCSVService(store), "covers", services.ShelfPhotosDir)
	if _, err := svc.Verify(f.Name(), "", unpackDir); err != nil {
		t.Errorf("Verify of the downloaded archive: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(unpackDir, "covers", "9780000000001-L.jpg")); !bytes.Equal(got, []byte("fake-cover")) {
		t.Errorf("cover bytes differ: %q", got)
	}

	// --- tar.gz ---
	res2, err := http.Get(ts.URL + "/api/backup/export?format=targz")
	if err != nil {
		t.Fatal(err)
	}
	body2, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if res2.StatusCode != 200 {
		t.Fatalf("targz status = %d", res2.StatusCode)
	}
	if ct := res2.Header.Get("Content-Type"); ct != "application/gzip" {
		t.Errorf("targz Content-Type = %q", ct)
	}
	if cd := res2.Header.Get("Content-Disposition"); !strings.Contains(cd, ".tar.gz") {
		t.Errorf("targz Content-Disposition = %q", cd)
	}
	if got, _ := services.DetectBackupFormat(body2[:4]); got != services.BackupFormatTarGz {
		t.Fatalf("targz magic = %v", got)
	}

	// --- unknown format ---
	res3, err := http.Get(ts.URL + "/api/backup/export?format=bogus")
	if err != nil {
		t.Fatal(err)
	}
	res3.Body.Close()
	if res3.StatusCode != http.StatusBadRequest {
		t.Errorf("bogus format status = %d, want 400", res3.StatusCode)
	}
}

// tusUpload drives the resumable-upload protocol against the mounted tus
// endpoint with raw HTTP: create, then PATCH the body in two chunks, then
// HEAD. It returns the upload ID (the final path segment of the Location
// header) — the same value the browser client hands to the restore endpoint.
func tusUpload(t *testing.T, base string, body []byte) string {
	t.Helper()

	req, err := http.NewRequest(http.MethodPost, base+"/api/backup/upload/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Tus-Resumable", "1.0.0")
	req.Header.Set("Upload-Length", strconv.Itoa(len(body)))
	req.Header.Set("Upload-Metadata", "filename "+base64.StdEncoding.EncodeToString([]byte("backup.zip")))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("tus create status = %d, want 201", res.StatusCode)
	}
	loc := res.Header.Get("Location")
	if loc == "" {
		t.Fatal("tus create returned no Location header")
	}
	// The handler issues a path-relative Location (the browser resolves it
	// against its own origin, so proxied dev deployments stay same-origin);
	// this raw-HTTP test resolves it against the test server.
	if strings.HasPrefix(loc, "/") {
		loc = base + loc
	}

	// Two chunks: an interrupted-then-resumed transfer.
	half := len(body) / 2
	for _, chunk := range []struct {
		offset int
		data   []byte
	}{
		{0, body[:half]},
		{half, body[half:]},
	} {
		req, err := http.NewRequest(http.MethodPatch, loc, bytes.NewReader(chunk.data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Upload-Offset", strconv.Itoa(chunk.offset))
		req.Header.Set("Content-Type", "application/offset+octet-stream")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			t.Fatalf("tus patch @%d status = %d, want 204", chunk.offset, res.StatusCode)
		}
		if off := res.Header.Get("Upload-Offset"); off != strconv.Itoa(chunk.offset+len(chunk.data)) {
			t.Fatalf("tus patch @%d reported offset %q", chunk.offset, off)
		}
	}

	head, err := http.NewRequest(http.MethodHead, loc, nil)
	if err != nil {
		t.Fatal(err)
	}
	head.Header.Set("Tus-Resumable", "1.0.0")
	res, err = http.DefaultClient.Do(head)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if off := res.Header.Get("Upload-Offset"); off != strconv.Itoa(len(body)) {
		t.Fatalf("completed upload offset = %q, want %d", off, len(body))
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("tus HEAD status = %d, want 200", res.StatusCode)
	}

	id := loc[strings.LastIndex(loc, "/")+1:]
	if id == "" {
		t.Fatalf("no upload id in Location %q", loc)
	}
	return id
}

// TestRestoreBackupHandler drives the whole interactive path over the real
// mux: export a populated library, upload the archive through the tus
// endpoint (in two resumable chunks), then run the prepare/commit session
// pair — including the wrong-checksum, bogus-upload-id, missing-upload-id,
// and bad-session-id rejections, and the session being consumed by its
// commit.
func TestRestoreBackupHandler(t *testing.T) {
	withChdir(t)
	if err := os.MkdirAll("covers", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("covers", "9780000000001-L.jpg"), []byte("fake-cover"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := newTestStore(t)
	if err := store.CreateBook(context.Background(), &models.Book{
		BookUUID: "44444444-4444-4444-4444-444444444441",
		ISBN13:   "9780000000001",
		Title:    "Handler Restore Book",
	}); err != nil {
		t.Fatalf("CreateBook: %v", err)
	}

	cfg := &simplelib.Config{
		AppEnv:     simplelib.AppEnvDevelopment,
		CoverCache: simplelib.CoverCacheConfig{Path: "covers"},
	}
	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	defer ts.Close()

	// Export the archive.
	res, err := http.Get(ts.URL + "/api/backup/export")
	if err != nil {
		t.Fatal(err)
	}
	archive, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || len(archive) == 0 {
		t.Fatalf("export: %v (len %d)", err, len(archive))
	}

	// Upload it through tus (two resumable chunks).
	uploadID := tusUpload(t, ts.URL, archive)

	sum := sha256.Sum256(archive)
	want := hex.EncodeToString(sum[:])

	post := func(path string, payload []byte) (int, []byte) {
		t.Helper()
		res, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, body
	}
	var apiResp struct {
		Success bool `json:"success"`
		Data    struct {
			SessionID     string        `json:"session_id"`
			TargetShelves int           `json:"target_shelves"`
			Plan          []interface{} `json:"plan"`
			Books         []interface{} `json:"books"`
			OrphanPhotos  []interface{} `json:"orphan_photos"`
			BooksImport   struct {
				Imported int `json:"imported"`
			} `json:"books_import"`
			CoverFilesCopied int `json:"cover_files_copied"`
		} `json:"data"`
	}

	// --- prepare: returns the session id + reconciliation plan, writes nothing ---
	payload, _ := json.Marshal(map[string]interface{}{"sha256": want, "upload_id": uploadID})
	status, body := post("/api/backup/restore", payload)
	if status != http.StatusOK {
		t.Fatalf("prepare status = %d, body: %s", status, body)
	}
	if err := json.Unmarshal(body, &apiResp); err != nil {
		t.Fatalf("decode prepare response: %v (%s)", err, body)
	}
	if !apiResp.Success {
		t.Fatalf("prepare not successful: %s", body)
	}
	if !sessionIDPattern.MatchString(apiResp.Data.SessionID) {
		t.Fatalf("session_id = %q, want 32 hex chars", apiResp.Data.SessionID)
	}
	sessionID := apiResp.Data.SessionID
	if apiResp.Data.TargetShelves != 0 || len(apiResp.Data.Plan) != 0 || len(apiResp.Data.Books) != 1 || len(apiResp.Data.OrphanPhotos) != 0 {
		t.Errorf("prepare = target_shelves %d / %d plan / %d book rows / %d orphan photos, want 0/0/1/0 (single known book + its cover, no shelves)", apiResp.Data.TargetShelves, len(apiResp.Data.Plan), len(apiResp.Data.Books), len(apiResp.Data.OrphanPhotos))
	}
	books, _ := store.ListBooks(context.Background(), database.BookFilter{})
	if len(books) != 1 {
		t.Errorf("library changed by prepare: %d books, want 1", len(books))
	}
	if got, _ := os.ReadFile(filepath.Join("covers", "9780000000001-L.jpg")); !bytes.Equal(got, []byte("fake-cover")) {
		t.Errorf("cover bytes changed by prepare: %q", got)
	}

	// A wrong whole-file hash must be rejected before any import.
	badPayload, _ := json.Marshal(map[string]interface{}{"sha256": strings.Repeat("0", 64), "upload_id": uploadID})
	status, body = post("/api/backup/restore", badPayload)
	if status != http.StatusBadRequest {
		t.Errorf("prepare with wrong hash status = %d, want 400 (%s)", status, body)
	}

	// A bogus upload id must be rejected.
	bogusPayload, _ := json.Marshal(map[string]interface{}{"sha256": want, "upload_id": "../etc/passwd"})
	status, body = post("/api/backup/restore", bogusPayload)
	if status != http.StatusBadRequest {
		t.Errorf("prepare with traversal id status = %d, want 400 (%s)", status, body)
	}

	// A missing upload id must be rejected.
	status, body = post("/api/backup/restore", []byte(`{"sha256":"`+want+`"}`))
	if status != http.StatusBadRequest {
		t.Errorf("prepare without upload_id status = %d, want 400 (%s)", status, body)
	}

	// --- commit: a malformed session id is a 400 ---
	badSession, _ := json.Marshal(map[string]interface{}{"session_id": "../etc/passwd"})
	status, body = post("/api/backup/restore/commit", badSession)
	if status != http.StatusBadRequest {
		t.Errorf("commit with traversal session id status = %d, want 400 (%s)", status, body)
	}

	// --- commit: an unknown (well-formed) session id is a 404 ---
	unknown, _ := json.Marshal(map[string]interface{}{"session_id": strings.Repeat("f", 32)})
	status, body = post("/api/backup/restore/commit", unknown)
	if status != http.StatusNotFound {
		t.Errorf("commit with unknown session id status = %d, want 404 (%s)", status, body)
	}

	// --- commit: applies the (empty) decisions and merges ---
	commitPayload, _ := json.Marshal(map[string]interface{}{"session_id": sessionID})
	status, body = post("/api/backup/restore/commit", commitPayload)
	if status != http.StatusOK {
		t.Fatalf("commit status = %d, body: %s", status, body)
	}
	var commitResp struct {
		Success bool `json:"success"`
		Data    struct {
			BooksImport struct {
				Imported int `json:"imported"`
			} `json:"books_import"`
			CoverFilesCopied int           `json:"cover_files_copied"`
			BooksIgnored     int           `json:"books_ignored"`
			OrphanBooks      []interface{} `json:"orphan_books"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &commitResp); err != nil {
		t.Fatalf("decode commit response: %v (%s)", err, body)
	}
	if !commitResp.Success {
		t.Fatalf("commit not successful: %s", body)
	}
	if commitResp.Data.BooksImport.Imported != 1 {
		t.Errorf("books imported = %d, want 1", commitResp.Data.BooksImport.Imported)
	}
	if commitResp.Data.CoverFilesCopied != 1 {
		t.Errorf("cover files copied = %d, want 1", commitResp.Data.CoverFilesCopied)
	}
	if len(commitResp.Data.OrphanBooks) != 1 {
		t.Errorf("orphan books = %d, want 1 (the unlocated source book)", len(commitResp.Data.OrphanBooks))
	}
	if got, _ := os.ReadFile(filepath.Join("covers", "9780000000001-L.jpg")); !bytes.Equal(got, []byte("fake-cover")) {
		t.Errorf("cover bytes differ after commit: %q", got)
	}

	// The commit consumed the session: committing it again is a 404.
	status, body = post("/api/backup/restore/commit", commitPayload)
	if status != http.StatusNotFound {
		t.Errorf("second commit of a consumed session status = %d, want 404 (%s)", status, body)
	}

	// --- a second cycle with a book decision: the ignored book skips the
	// import, and the decision lists flow through the JSON contract.
	res, err = http.Get(ts.URL + "/api/backup/export")
	if err != nil {
		t.Fatal(err)
	}
	archive2, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatalf("second export: %v", err)
	}
	uploadID2 := tusUpload(t, ts.URL, archive2)

	// The manifest carries a fresh created_at, so the second archive's
	// checksum differs from the first export's.
	sum2 := sha256.Sum256(archive2)
	prepPayload, _ := json.Marshal(map[string]interface{}{"sha256": hex.EncodeToString(sum2[:]), "upload_id": uploadID2})
	status, body = post("/api/backup/restore", prepPayload)
	if status != http.StatusOK {
		t.Fatalf("second prepare status = %d, body: %s", status, body)
	}
	var prep2 struct {
		Data struct {
			SessionID string `json:"session_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &prep2); err != nil {
		t.Fatalf("decode second prepare: %v (%s)", err, body)
	}

	decidedPayload, _ := json.Marshal(map[string]interface{}{
		"session_id":         prep2.Data.SessionID,
		"ignored_book_uuids": []string{"44444444-4444-4444-4444-444444444441"},
	})
	status, body = post("/api/backup/restore/commit", decidedPayload)
	if status != http.StatusOK {
		t.Fatalf("decided commit status = %d, body: %s", status, body)
	}
	var decidedResp struct {
		Success bool `json:"success"`
		Data    struct {
			BooksImport struct {
				Imported int `json:"imported"`
			} `json:"books_import"`
			BooksIgnored int `json:"books_ignored"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &decidedResp); err != nil {
		t.Fatalf("decode decided commit: %v (%s)", err, body)
	}
	if decidedResp.Data.BooksImport.Imported != 0 {
		t.Errorf("decided commit imported %d books, want 0 (the only one was ignored)", decidedResp.Data.BooksImport.Imported)
	}
	if decidedResp.Data.BooksIgnored != 1 {
		t.Errorf("books_ignored = %d, want 1", decidedResp.Data.BooksIgnored)
	}
}

// sessionIDPattern mirrors the server's session-id shape (32 hex chars).
var sessionIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
