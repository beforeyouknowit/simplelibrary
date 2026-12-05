// Package server provides the HTTP REST API and static file serving.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/internal/version"
	simplelibmdns "simplelibrary/mdns"
	"simplelibrary/models"
	"simplelibrary/services"
	"simplelibrary/wled"
)

//go:embed webui
var webUIFiles embed.FS

// HTTPServer handles REST API routes and static file serving.
type HTTPServer struct {
	server     *http.Server
	mux        *http.ServeMux
	cfg        *simplelib.Config
	store      database.Store
	wled       *wled.Manager
	wsServer   *WebSocketServer
	coverCache *services.CoverCacheService
	csvSvc     *services.CSVService
	backupSvc  *services.BackupService
	// backupUploadDir is the staging directory for in-flight universal backup
	// uploads (an OS temp dir; the container's /tmp in Docker). It is empty
	// when the tus handler could not be created (the restore endpoint then
	// reports the upload service unavailable).
	backupUploadDir string
	backupGCStop    chan struct{}
	// restoreSessions holds prepared (verified, unpacked) restores awaiting
	// the user's reconciliation decisions before the commit; each retains its
	// unpacked working directory until committed or reclaimed (30-minute
	// inactivity, then the directory is removed).
	restoreSessions   map[string]*restoreSessionRecord
	restoreSessionsMu sync.Mutex
	// destroyJob is the single-writer state of an in-flight staged database
	// destroy (progress for the wizard's / Settings progress bar). It is nil
	// until the first staged request.
	destroyJobMu sync.Mutex
	destroyJob   *destroyJob
	setupSvc     *services.SetupService
	bookSvc      *services.BookService
	shelfSvc     *services.ShelfService
	fitSvc       *services.FitService
	containerSvc *services.ContainerService
	demoSvc      *services.DemoDataService
	discoverer   *simplelibmdns.Discoverer
}

// NewHTTPServer creates a new HTTP server with all routes registered.
func NewHTTPServer(cfg *simplelib.Config, store database.Store, wledMgr *wled.Manager, haClient any) *HTTPServer {
	mux := http.NewServeMux()

	coverCache := services.NewCoverCacheService(cfg.CoverCache)
	csvSvc := services.NewCSVService(store)

	srv := &HTTPServer{
		mux:          mux,
		cfg:          cfg,
		store:        store,
		wled:         wledMgr,
		coverCache:   coverCache,
		csvSvc:       csvSvc,
		backupSvc:    services.NewBackupService(store, csvSvc, cfg.CoverCache.Path, services.ShelfPhotosDir),
		setupSvc:     services.NewSetupService(store),
		bookSvc:      services.NewBookService(store),
		shelfSvc:     services.NewShelfService(store),
		fitSvc:       services.NewFitService(store),
		containerSvc: services.NewContainerService(store),
		demoSvc:      services.NewDemoDataService(store, coverCache),
	}

	// Universal backup uploads stage in an OS temp directory — scratch space,
	// never the library's own data directories. The restore endpoint reads a
	// completed upload from here and the periodic GC reclaims abandoned ones.
	if uploadDir, err := os.MkdirTemp("", "simplelibrary-backup-upload-*"); err != nil {
		log.Printf("Warning: could not create backup upload directory: %v", err)
	} else {
		srv.backupUploadDir = uploadDir
		if tusH, err := newTusUploadHandler(uploadDir); err != nil {
			log.Printf("Warning: backup upload handler unavailable: %v", err)
			_ = os.Remove(uploadDir)
			srv.backupUploadDir = ""
		} else {
			// The tus router matches the path RELATIVE to its base, so the
			// base path must be stripped first (both with and without the
			// trailing slash — clients spell the endpoint either way).
			mux.Handle(backupUploadBase+"/", http.StripPrefix(backupUploadBase+"/", tusH))
			mux.Handle(backupUploadBase, http.StripPrefix(backupUploadBase, tusH))
			srv.backupGCStop = make(chan struct{})
			srv.startBackupUploadGC()
		}
	}

	// Merge DB-persisted WLED settings over the env/config defaults — the
	// database is the source of truth once configured from the Settings page.
	// (The shared cfg pointer is also seen by the WebSocket server and the
	// WLED manager, which are constructed afterwards.)
	if dbWS, err := store.GetWLEDSettings(context.Background()); err == nil && dbWS != nil {
		if dbWS.GlobalBrightness > 0 {
			cfg.WLED.GlobalBrightness = dbWS.GlobalBrightness
		}
		if dbWS.HighlightColorLocate != "" {
			cfg.WLED.HighlightColorLocate = dbWS.HighlightColorLocate
		}
		if dbWS.HighlightColorReturn != "" {
			cfg.WLED.HighlightColorReturn = dbWS.HighlightColorReturn
		}
		if dbWS.HighlightColourSuggestedReturn != "" {
			cfg.WLED.HighlightColourSuggestedReturn = dbWS.HighlightColourSuggestedReturn
		}
		if dbWS.HighlightDuration > 0 {
			cfg.WLED.HighlightDuration = dbWS.HighlightDuration
		}
		if dbWS.StatusColorMissing != "" {
			cfg.WLED.StatusColorMissing = dbWS.StatusColorMissing
		}
		if dbWS.StatusColorOverride != "" {
			cfg.WLED.StatusColorOverride = dbWS.StatusColorOverride
		}
		// NULL = never chosen in the UI: the MDNS_ENABLED env var keeps
		// governing; a stored value (either way) wins over the env var.
		if dbWS.MDNSEnabled != nil {
			cfg.MDNS.Enabled = *dbWS.MDNSEnabled
		}
	}

	srv.registerRoutes()

	srv.server = &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Server.Port),
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	return srv
}

// Mux returns the underlying ServeMux for additional route registration (e.g., WebSocket).
func (s *HTTPServer) Mux() *http.ServeMux {
	return s.mux
}

// SetWebSocketServer sets the WebSocket server reference for broadcast capabilities.
func (s *HTTPServer) SetWebSocketServer(ws *WebSocketServer) {
	s.wsServer = ws
}

// SetDiscoverer sets the mDNS discoverer reference for runtime start/stop control.
func (s *HTTPServer) SetDiscoverer(d *simplelibmdns.Discoverer) {
	s.discoverer = d
}

// registerRoutes sets up all API and static file routes.
func (s *HTTPServer) registerRoutes() {
	// API routes
	s.mux.HandleFunc("/api/health", s.handleHealth)
	s.mux.HandleFunc("/api/config", s.handleGetConfig)
	// Settings routes must be registered before the general /api/config
	s.mux.HandleFunc("/api/settings", s.handleGetSettings)
	s.mux.HandleFunc("/api/settings/library", s.handleUpdateLibrarySettings)
	s.mux.HandleFunc("/api/settings/wled", s.handleUpdateWLEDSettings)
	s.mux.HandleFunc("/api/settings/mdns", s.handleUpdateMDNSSettings)
	s.mux.HandleFunc("/api/settings/destroy", s.handleDestroyAndReset)
	s.mux.HandleFunc("/api/settings/destroy/status", s.handleDestroyStatus)
	s.mux.HandleFunc("/api/covers/cache", s.handleCacheCover)
	s.mux.HandleFunc("/api/covers/stats", s.handleCoverStats)
	s.mux.HandleFunc("/api/covers/clear-ol", s.handleClearOLCache)
	s.mux.HandleFunc("/api/covers/clear-user", s.handleClearUserUploads)
	s.mux.HandleFunc("/api/covers/delete", s.handleDeleteCover)
	s.mux.HandleFunc("/api/covers/upload", s.handleUploadCover)
	// Import/Export routes
	s.mux.HandleFunc("/api/export/books", s.handleExportBooks)
	s.mux.HandleFunc("/api/export/config", s.handleExportConfig)
	s.mux.HandleFunc("/api/import/books", s.handleImportBooks)
	s.mux.HandleFunc("/api/import/config", s.handleImportConfig)
	s.mux.HandleFunc("/api/backup/export", s.handleExportBackup)
	s.mux.HandleFunc("/api/backup/restore", s.handleRestoreBackup)
	s.mux.HandleFunc("/api/backup/restore/commit", s.handleCommitRestore)
	s.mux.HandleFunc("/api/setup", s.handleSetup)
	// Setup wizard's database step: the live connection check + the one-shot save
	s.mux.HandleFunc("/api/database/verify", s.handleVerifyDatabase)
	s.mux.HandleFunc("/api/database/config", s.handleSaveDatabaseConfig)
	// More specific /api/books/* routes must be registered before the general /api/books
	s.mux.HandleFunc("/api/books/ol-search", s.handleOpenLibrarySearch)
	s.mux.HandleFunc("/api/books/search", s.handleSearchBooks)
	s.mux.HandleFunc("/api/books/checkout", s.handleCheckOutBook)
	s.mux.HandleFunc("/api/books/checkin", s.handleCheckInBook)
	s.mux.HandleFunc("/api/books/suggest-location", s.handleSuggestLocation)
	s.mux.HandleFunc("/api/books/by-container", s.handleBooksByContainer)
	s.mux.HandleFunc("/api/books/update", s.handleUpdateBook)
	s.mux.HandleFunc("/api/books/missing", s.handleToggleMissing)
	s.mux.HandleFunc("/api/books/resolve-missing", s.handleResolveMissing)
	s.mux.HandleFunc("/api/books/delete", s.handleDeleteBook)
	s.mux.HandleFunc("/api/books/scan", s.handleScanISBN)
	// Batch move — the ignore decision modal's [Move them…] path
	s.mux.HandleFunc("/api/books/move", s.handleMoveBooks)
	// Batch unshelve — the ignore decision modal's [Defer to Inbox] path
	s.mux.HandleFunc("/api/books/unshelve", s.handleUnshelveBooks)
	s.mux.HandleFunc("/api/books", s.handleListBooks)
	s.mux.HandleFunc("/api/inbox/awaiting", s.handleListInboxAwaiting)
	// Demo data: seed / remove the fixed demo shelf, containers, books
	s.mux.HandleFunc("/api/demo-data/add", s.handleDemoDataAdd)
	s.mux.HandleFunc("/api/demo-data/remove", s.handleDemoDataRemove)
	// More specific routes must be registered before general ones
	s.mux.HandleFunc("/api/shelves/suggest-letter", s.handleSuggestShelfLetter)
	s.mux.HandleFunc("/api/shelves/grid", s.handleCreateShelfGrid)
	s.mux.HandleFunc("/api/shelves/image", s.handleUploadShelfImage)
	s.mux.HandleFunc("/api/shelves/canvas-position", s.handleUpdateCanvasPosition)
	s.mux.HandleFunc("/api/shelves/save-layout", s.handleSaveShelfLayout)
	s.mux.HandleFunc("/api/shelves/", s.handleShelves) // trailing slash catches subpaths
	s.mux.HandleFunc("/api/shelves", s.handleShelves)
	// Container lifecycle config (span / label / ignored on/off)
	s.mux.HandleFunc("/api/containers/config", s.handleContainerConfig)
	s.mux.HandleFunc("/api/containers", s.handleContainers)
	s.mux.HandleFunc("/api/led-mappings", s.handleLEDMappingWizard)
	s.mux.HandleFunc("/api/led-mappings/save", s.handleSaveLEDMapping)
	s.mux.HandleFunc("/api/led-mappings/update", s.handleUpdateLEDMapping)
	s.mux.HandleFunc("/api/led-mappings/container", s.handleGetLEDMappingsByContainer)
	s.mux.HandleFunc("/api/led-mappings/all", s.handleListLEDMappings)
	// The subtree catches a bare mapping UUID (DELETE /api/led-mappings/{uuid});
	// the exact sub-routes above are longer and take precedence.
	s.mux.HandleFunc("/api/led-mappings/", s.handleDeleteLEDMapping)
	s.mux.HandleFunc("/api/wled/stop-animations", s.handleStopAllAnimations)
	s.mux.HandleFunc("/api/wled/locate-container", s.handleLocateContainer)
	s.mux.HandleFunc("/api/wled/scan", s.handleScanWLEDNetwork)
	s.mux.HandleFunc("/api/wled/status", s.handleGetWLEDStatus)
	s.mux.HandleFunc("/api/wled/locate-state", s.handleGetWLEDSLocateState)
	s.mux.HandleFunc("/api/wled/highlight-held", s.handleHeldHighlights)
	s.mux.HandleFunc("/api/wled/highlight-held/release", s.handleReleaseHeldHighlights)
	s.mux.HandleFunc("/api/containers/dimensions", s.handleUpdateContainerDimensions)
	s.mux.HandleFunc("/api/containers/reset-adjusted", s.handleResetContainerAdjusted)
	s.mux.HandleFunc("/api/led-controllers", s.handleListLEDControllers)
	s.mux.HandleFunc("/api/led-controllers/discovered", s.handleDiscoveredWLEDs)
	s.mux.HandleFunc("/api/led-controllers/outputs", s.handleLEDControllerOutputs)
	s.mux.HandleFunc("/api/led-controllers/apply-output", s.handleApplyLEDOutput)
	s.mux.HandleFunc("/api/led-controllers/re-provision", s.handleReprovisionLEDController)
	s.mux.HandleFunc("/api/led-controllers/output-ratio", s.handleSaveOutputRatio)
	s.mux.HandleFunc("/api/led-controllers/configure", s.handleConfigureLEDController)
	s.mux.HandleFunc("/api/led-controllers/inspect", s.handleInspectLEDController)
	s.mux.HandleFunc("/api/led-controllers/adopt", s.handleAdoptLEDController)
	s.mux.HandleFunc("/api/led-controllers/abandon", s.handleAbandonLEDController)
	s.mux.HandleFunc("/api/led-controllers/identify", s.handleIdentifyLEDController)
	s.mux.HandleFunc("/api/led-controllers/identify/stop", s.handleStopIdentifyLEDController)
	s.mux.HandleFunc("/api/led-controllers/effect-table/refresh", s.handleRefreshLEDEffectTable)
	s.mux.HandleFunc("/api/stats", s.handleStats)

	// Serve cached cover images and shelf photos from the local covers directory
	if s.coverCache != nil && s.coverCache.IsEnabled() {
		s.mux.Handle("/covers/", http.StripPrefix("/covers/", http.FileServer(http.Dir(s.coverCache.Cfg.Path))))
	} else {
		// Still serve covers/ directory for shelf images even when cache is disabled
		s.mux.Handle("/covers/", http.StripPrefix("/covers/", http.FileServer(http.Dir("./covers"))))
	}

	// Serve shelf reference photos (backend/shelf-photos/; volume-mounted in
	// Docker). The /covers/ route above remains for photos stored before the
	// shelf-photos/ location existed.
	s.mux.Handle("/shelf-photos/", http.StripPrefix("/shelf-photos/", http.FileServer(http.Dir("./shelf-photos"))))

	// Static files (Svelte frontend) — served after API routes
	webUISub, err := fs.Sub(webUIFiles, "webui")
	if err == nil {
		s.mux.Handle("/", http.FileServer(http.FS(webUISub)))
	} else {
		// Fallback: serve a simple page if webui files aren't embedded yet
		s.mux.HandleFunc("/", s.handleIndexFallback)
	}
}

// ListenAndServe starts the HTTP server.
func (s *HTTPServer) ListenAndServe() error {
	return s.server.ListenAndServe()
}

// Shutdown gracefully stops the HTTP server.
func (s *HTTPServer) Shutdown(ctx context.Context) error {
	if s.backupGCStop != nil {
		close(s.backupGCStop)
	}
	s.cleanupAllRestoreSessions()
	return s.server.Shutdown(ctx)
}

// --- Handlers ---

// APIResponse is the standard JSON envelope every API handler returns
// (Success + Data on 2xx, Success=false + Error on 4xx/5xx).
type APIResponse struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
}

func jsonResponse(w http.ResponseWriter, status int, resp APIResponse) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	data, err := json.Marshal(resp)
	if err != nil {
		http.Error(w, "failed to encode response", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(data)
}

func (s *HTTPServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]string{
		"status":  "ok",
		"version": version.Version,
	}})
}

func (s *HTTPServer) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := s.store.GetLibraryConfig(r.Context())
		if err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: cfg})
	case http.MethodPost, http.MethodPut:
		var cfg models.LibraryConfig
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
			return
		}
		if err := s.store.SaveLibraryConfig(r.Context(), &cfg); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		jsonResponse(w, 200, APIResponse{Success: true})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *HTTPServer) handleIndexFallback(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	log.Println("Serving fallback index (webui files not yet embedded)")
	w.Header().Set("Content-Type", "text/html")
	_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><title>SimpleLibrary</title></head><body><h1>SimpleLibrary</h1><p>Frontend not yet built. Run <code>cd frontend && npm run build</code>.</p></body></html>`))
}
