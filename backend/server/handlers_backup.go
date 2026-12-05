// HTTP handlers for the universal library backup / restore.
package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tusdfilestore "github.com/tus/tusd/pkg/filestore"
	tusdhandler "github.com/tus/tusd/pkg/handler"
	tusdmemorylocker "github.com/tus/tusd/pkg/memorylocker"

	"simplelibrary/services"
)

// handleExportBackup streams a universal library backup archive —
// manifest + config CSV + books CSV + the whole cover cache + the shelf
// reference photos — as a single download.
//
// GET /api/backup/export?format=zip|targz
func (s *HTTPServer) handleExportBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	format := services.BackupFormatZip
	if v := r.URL.Query().Get("format"); v != "" {
		parsed, ok := services.ParseBackupFormat(v)
		if !ok {
			jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: "unsupported format (use zip or targz)"})
			return
		}
		format = parsed
	}

	// The archive streams for a long time (large image caches), well past
	// the server-wide write deadline sized for API round-trips — clear it.
	// The deadline re-arms for the next request on the keep-alive connection.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
		log.Printf("backup export: could not clear the write deadline: %v", err)
	}

	filename := s.backupSvc.SuggestedFilename(format)
	if format == services.BackupFormatTarGz {
		w.Header().Set("Content-Type", "application/gzip")
	} else {
		w.Header().Set("Content-Type", "application/zip")
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")

	if _, err := s.backupSvc.Export(r.Context(), w, format); err != nil {
		// The headers are already sent; the client sees a truncated file.
		log.Printf("backup export failed: %v", err)
	}
}

// --- Restore (upload + merge) ---

// backupUploadBase is the URL path the resumable-upload endpoint is mounted
// at (the browser uploads here; the restore endpoint then consumes the
// completed file server-side).
const backupUploadBase = "/api/backup/upload"

// backupUploadMaxSize bounds a single uploaded archive. The over-engineered
// target is a 1 GB class whole-library backup; the 2 GiB cap leaves headroom
// without inviting unbounded disk use of the staging directory.
const backupUploadMaxSize = 2 * 1024 * 1024 * 1024

// newTusUploadHandler builds the resumable-upload (tus) endpoint the browser
// uses for universal backup archives: chunks land in uploadDir (an OS temp
// directory) and the completed file is read by the restore endpoint. The
// download route is disabled (the archive is processed server-side, never
// re-served) and CORS is off — the app is same-origin.
func newTusUploadHandler(uploadDir string) (http.Handler, error) {
	composer := tusdhandler.NewStoreComposer()
	tusdfilestore.New(uploadDir).UseIn(composer)
	composer.UseLocker(tusdmemorylocker.New())
	config := tusdhandler.Config{
		StoreComposer:   composer,
		BasePath:        backupUploadBase + "/",
		MaxSize:         backupUploadMaxSize,
		DisableDownload: true,
		DisableCors:     true, //nolint:staticcheck // third-party tusd API; Cors.Disable not yet available in our pinned version
	}
	tusHandler, err := tusdhandler.NewHandler(config)
	if err != nil {
		return nil, err
	}
	return relativeLocationHandler(tusHandler), nil
}

// relativeLocationHandler rewrites the absolute Location header the tus
// handler sets when an upload is created into a path relative to the
// request origin. The tus client resolves that against its own origin, so
// the upload keeps working when the Go server sits behind a proxy that
// forwards a different Host header (the Vite dev proxy on :3001 → :8081):
// the absolute URL would point at the server's internal address and the
// browser would block the cross-origin transfer. Behind a same-origin
// deployment (the production UI served by the Go server) both forms
// behave identically; a Location for a genuinely different public origin
// (reverse-proxy hostname) is left untouched.
func relativeLocationHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&locationRewritingResponseWriter{ResponseWriter: w, host: r.Host}, r)
	})
}

// locationRewritingResponseWriter applies the Location rewrite at the moment
// the headers are about to flush (an explicit WriteHeader, or the implicit
// flush on the first Write) — by the time the inner handler returns, the
// headers may already be on the wire, where they could no longer be changed.
type locationRewritingResponseWriter struct {
	http.ResponseWriter
	host    string
	flushed bool
}

func (w *locationRewritingResponseWriter) WriteHeader(code int) {
	w.rewriteLocation()
	w.flushed = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *locationRewritingResponseWriter) Write(b []byte) (int, error) {
	w.rewriteLocation()
	w.flushed = true
	return w.ResponseWriter.Write(b)
}

func (w *locationRewritingResponseWriter) rewriteLocation() {
	if w.flushed {
		return
	}
	loc := w.Header().Get("Location")
	if loc == "" {
		return // only the create response carries one
	}
	u, err := url.Parse(loc)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return // already relative (or unparseable) — leave as-is
	}
	if u.Host != w.host {
		return // a different public origin — the absolute URL is intentional
	}
	w.Header().Set("Location", u.RequestURI())
}

// gcBackupUploads reclaims staged uploads abandoned by the client: anything
// whose metadata has been untouched for over a day is removed (the data file
// and its sidecar). Completed uploads the user hasn't restored yet ride the
// same age cap — re-uploading is always possible, the archive is on the
// user's machine.
func (s *HTTPServer) gcBackupUploads() {
	if s.backupUploadDir == "" {
		return
	}
	entries, err := os.ReadDir(s.backupUploadDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".info") {
			continue
		}
		fi, err := e.Info()
		if err != nil || fi.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(s.backupUploadDir, strings.TrimSuffix(e.Name(), ".info")))
		_ = os.Remove(filepath.Join(s.backupUploadDir, e.Name()))
	}
}

func (s *HTTPServer) startBackupUploadGC() {
	go func() {
		s.gcBackupUploads()
		s.gcRestoreSessions()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.gcBackupUploads()
				s.gcRestoreSessions()
			case <-s.backupGCStop:
				return
			}
		}
	}()
}

// uploadIDPattern admits the hex upload IDs the tus server mints and rejects
// anything that could steer a path outside the staging directory.
var uploadIDPattern = regexp.MustCompile(`^[0-9a-f]{8,128}$`)

// resolveBackupUpload maps a client-supplied upload ID to the on-disk path of
// a COMPLETED upload (offset reached the declared size). It refuses missing,
// incomplete, and malformed references.
func (s *HTTPServer) resolveBackupUpload(uploadID string) (string, error) {
	if s.backupUploadDir == "" {
		return "", fmt.Errorf("backup upload service unavailable")
	}
	if !uploadIDPattern.MatchString(uploadID) {
		return "", fmt.Errorf("invalid upload id")
	}
	dataPath := filepath.Join(s.backupUploadDir, uploadID)
	raw, err := os.ReadFile(dataPath + ".info")
	if err != nil {
		return "", fmt.Errorf("upload not found or not complete")
	}
	var info struct {
		Size   int64 `json:"Size"`
		Offset int64 `json:"Offset"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return "", fmt.Errorf("upload metadata unreadable")
	}
	// The file store keeps the declared size in the sidecar but never rewrites
	// it after each chunk — the binary file's size IS the upload's current
	// offset. Completed = on-disk size reached the declared size.
	if info.Size <= 0 {
		return "", fmt.Errorf("upload is empty")
	}
	st, err := os.Stat(dataPath)
	if err != nil {
		return "", fmt.Errorf("upload file missing")
	}
	if st.Size() != info.Size {
		return "", fmt.Errorf("upload is not complete (%d of %d bytes)", st.Size(), info.Size)
	}
	return dataPath, nil
}

// restoreSessionRecord is one prepared restore awaiting its commit.
type restoreSessionRecord struct {
	sessionID   string
	sess        *services.RestoreSession
	createdAt   time.Time
	lastTouched time.Time
}

// restoreSessionTTL is how long a prepared restore may idle (without its
// commit arriving) before the server reclaims its unpacked working directory.
// A user who closes the tab mid-reconciliation is not charged for the disk
// space; the archive is on their machine, re-uploading always works.
const restoreSessionTTL = 30 * time.Minute

var restoreSessionIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// newRestoreSessionID mints a random session id.
func newRestoreSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// trackRestoreSession registers a prepared restore and returns its id.
func (s *HTTPServer) trackRestoreSession(sess *services.RestoreSession) (string, error) {
	id, err := newRestoreSessionID()
	if err != nil {
		return "", err
	}
	now := time.Now()
	s.restoreSessionsMu.Lock()
	if s.restoreSessions == nil {
		s.restoreSessions = make(map[string]*restoreSessionRecord)
	}
	s.gcRestoreSessionsLocked()
	s.restoreSessions[id] = &restoreSessionRecord{sessionID: id, sess: sess, createdAt: now, lastTouched: now}
	s.restoreSessionsMu.Unlock()
	return id, nil
}

// lookupRestoreSession fetches and removes a session (the commit consumes
// it: its working directory is reclaimed whether or not the merge succeeds).
func (s *HTTPServer) lookupRestoreSession(id string) *services.RestoreSession {
	s.restoreSessionsMu.Lock()
	defer s.restoreSessionsMu.Unlock()
	rec, ok := s.restoreSessions[id]
	if !ok {
		return nil
	}
	delete(s.restoreSessions, id)
	return rec.sess
}

// gcRestoreSessions reclaims idle sessions (TTL expired): their unpacked
// working directories are removed. Callers hold the lock.
func (s *HTTPServer) gcRestoreSessionsLocked() {
	cutoff := time.Now().Add(-restoreSessionTTL)
	for id, rec := range s.restoreSessions {
		if rec.lastTouched.Before(cutoff) {
			rec.sess.Cleanup()
			delete(s.restoreSessions, id)
		}
	}
}

// gcRestoreSessions is the unlocked entry point for the periodic GC.
func (s *HTTPServer) gcRestoreSessions() {
	s.restoreSessionsMu.Lock()
	s.gcRestoreSessionsLocked()
	s.restoreSessionsMu.Unlock()
}

// cleanupAllRestoreSessions reclaims every session (server shutdown): an
// uncommitted restore leaves the library untouched, so nothing is lost.
func (s *HTTPServer) cleanupAllRestoreSessions() {
	s.restoreSessionsMu.Lock()
	defer s.restoreSessionsMu.Unlock()
	for id, rec := range s.restoreSessions {
		rec.sess.Cleanup()
		delete(s.restoreSessions, id)
	}
}

type restoreBackupRequest struct {
	SHA256   string `json:"sha256"`    // client-computed whole-file checksum ("" = skip)
	UploadID string `json:"upload_id"` // the completed tus upload to prepare
}

// handleRestoreBackup verifies and unpacks a completed backup upload and
// returns the reconciliation plan — the prepare half of an interactive
// restore. Nothing is written to the library; the unpacked archive is held
// in a server-side session (returned as session_id) until the commit.
//
// POST /api/backup/restore
func (s *HTTPServer) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req restoreBackupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: "invalid restore request: " + err.Error()})
		return
	}
	if req.UploadID == "" {
		jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: "missing upload_id (finish the backup upload first)"})
		return
	}

	path, err := s.resolveBackupUpload(req.UploadID)
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: err.Error()})
		return
	}

	sess, err := s.backupSvc.Prepare(r.Context(), path, req.SHA256)
	if err != nil {
		// Verification failures (checksum mismatch, tampered part, bad
		// archive) — nothing was unpacked or imported.
		jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: err.Error()})
		return
	}

	id, err := s.trackRestoreSession(sess)
	if err != nil {
		sess.Cleanup()
		jsonResponse(w, http.StatusInternalServerError, APIResponse{Success: false, Error: "could not hold the restore session: " + err.Error()})
		return
	}

	jsonResponse(w, http.StatusOK, APIResponse{Success: true, Data: struct {
		SessionID string `json:"session_id"`
		*services.RestorePrep
	}{
		SessionID:   id,
		RestorePrep: sess.Prep(),
	}})
}

type commitBackupRequest struct {
	SessionID         string   `json:"session_id"`
	IgnoredShelfUUIDs []string `json:"ignored_shelf_uuids"`
	IgnoredBookUUIDs  []string `json:"ignored_book_uuids"`
	IgnoredImagePaths []string `json:"ignored_image_paths"`
}

// handleCommitRestore applies the user's reconciliation decisions to a
// prepared restore and merges the backup into the library.
//
// POST /api/backup/restore/commit
func (s *HTTPServer) handleCommitRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req commitBackupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: "invalid commit request: " + err.Error()})
		return
	}
	if !restoreSessionIDPattern.MatchString(req.SessionID) {
		jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: "invalid session id (finish the restore prepare first)"})
		return
	}

	// The merge can run for minutes on a large library; the final JSON
	// response is small, but the server-wide write deadline is armed for the
	// whole request, so clear it (it re-arms per keep-alive request).
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
		log.Printf("backup restore commit: could not clear the write deadline: %v", err)
	}

	sess := s.lookupRestoreSession(req.SessionID)
	if sess == nil {
		jsonResponse(w, http.StatusNotFound, APIResponse{Success: false, Error: "restore session not found or expired — start the restore again"})
		return
	}

	result, err := s.backupSvc.Commit(r.Context(), sess, services.RestoreRequest{
		IgnoredShelfUUIDs: req.IgnoredShelfUUIDs,
		IgnoredBookUUIDs:  req.IgnoredBookUUIDs,
		IgnoredImagePaths: req.IgnoredImagePaths,
	})
	if err != nil {
		jsonResponse(w, http.StatusBadRequest, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// A restored configuration can carry the same span / tab-order
	// inconsistencies a hand-edited CSV would: run the same idempotent
	// self-heal passes the section import handler runs.
	if n, err := s.containerSvc.HealSpanConsistency(r.Context()); err != nil {
		log.Printf("Post-restore span consistency heal: %v", err)
		result.Errors = append(result.Errors, "span consistency heal: "+err.Error())
	} else if n > 0 {
		log.Printf("Post-restore span consistency: healed %d container(s)", n)
	}
	if n, err := s.shelfSvc.NormalizeTabOrder(r.Context()); err != nil {
		log.Printf("Post-restore tab order normalize: %v", err)
		result.Errors = append(result.Errors, "tab order normalize: "+err.Error())
	} else if n > 0 {
		log.Printf("Post-restore tab order: re-canonicalized %d shelf(s)", n)
	}

	jsonResponse(w, http.StatusOK, APIResponse{Success: true, Data: result})
}
