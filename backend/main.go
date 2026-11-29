// SimpleLibrary: A software system for organizing your personal library.
// Written by Ashley Theiss (@beforeyouknowit) — February 2024 to present.
// Licensed under MIT.

package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/homeassistant"
	"simplelibrary/internal/tz"
	simplelibmdns "simplelibrary/mdns"
	"simplelibrary/models"
	"simplelibrary/server"
	"simplelibrary/services"
	"simplelibrary/wled"
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime | log.Lshortfile)

	// Load environment configuration from .env
	if err := simplelib.LoadEnv(); err != nil {
		log.Fatalf("Failed to load .env configuration: %v", err)
	}

	cfg, err := simplelib.NewConfig()
	if err != nil {
		log.Fatalf("Failed to parse configuration: %v", err)
	}

	// Keep the process's timezone interpretation correct regardless of the
	// host: if the environment's time zone data is stale or absent, Init points
	// ZONEINFO at the embedded IANA snapshot (see internal/tz); otherwise it
	// leaves the host data in place. This must precede the process's first
	// timezone resolution, so it runs before anything that interprets a zone.
	tzCleanup := tz.Init()
	defer tzCleanup()

	fmt.Println("Welcome to SimpleLibrary.")
	fmt.Printf("Application environment: %s\n", cfg.AppEnv)

	// Apply the setup wizard's persisted database-backend choice over the
	// environment: a row pointing at couchdb switches the engine
	// + supplies its credentials. Non-fatal — a failure falls back to the
	// environment config (the wizard is the recovery path). Printed after the
	// merge so the banner reflects the engine that actually boots.
	if err := database.BootstrapCouchDBConfig(context.Background(), cfg); err != nil {
		log.Printf("Warning: couchdb_config bootstrap: %v", err)
	}
	fmt.Printf("Database backend: %s\n", cfg.Database.Type)

	// Initialize the pluggable database backend
	store, err := database.NewStore(cfg)
	if err != nil {
		log.Fatalf("Failed to initialize database backend: %v", err)
	}

	// Ensure schema / databases are initialized
	if err := store.Initialize(context.Background()); err != nil {
		log.Fatalf("Failed to initialize database schema: %v", err)
	}
	fmt.Println("Database initialized successfully.")

	// Heal span consistency across the whole library (idempotent, all
	// environments): containers whose stored
	// dimensions don't match their span's union (stale data from older
	// builds, CSV imports, or manual edits) are re-derived, and stale
	// span-coverage pointers are resolved, before the server serves.
	containerSvc := services.NewContainerService(store)
	if healed, err := containerSvc.HealSpanConsistency(context.Background()); err != nil {
		log.Printf("Warning: span consistency heal: %v", err)
	} else if healed > 0 {
		fmt.Printf("Span consistency: healed %d container(s)\n", healed)
	} else {
		fmt.Println("Span consistency: OK")
	}

	// Re-canonicalize the shelf-tab sequence (all environments —
	// same precedent as the span heal above): the server owns tab_order, so
	// on every boot the shelves are re-sequenced — demo shelf first (if
	// present), then A->Z by letter — regardless of what CSV imports, manual
	// edits, or older builds left behind. Clients re-read it on load.
	shelfSvc := services.NewShelfService(store)
	if n, err := shelfSvc.NormalizeTabOrder(context.Background()); err != nil {
		log.Printf("Warning: tab order normalize: %v", err)
	} else if n > 0 {
		fmt.Printf("Tab order: re-canonicalized %d shelf(s)\n", n)
	} else {
		fmt.Println("Tab order: OK")
	}

	// The background services below run fire-and-forget goroutines against
	// the database — they take the resilience decorator (bounded retry +
	// backoff) so a flaky connection rides through. The HTTP + WebSocket
	// request paths below keep the raw store: user-facing calls fail fast
	// and honestly rather than sit through retries.
	bgStore := database.NewResilientStore(store)

	// Initialize WLED manager (discovers controllers via mDNS and manages connections)
	wledMgr := wled.NewManager(cfg, bgStore)
	if err := wledMgr.Start(); err != nil {
		log.Printf("Warning: WLED manager failed to start: %v", err)
	} else {
		fmt.Println("WLED manager started.")
	}

	// Initialize mDNS discovery (for WLED controllers and peer SimpleLibrary instances)
	mdnsDiscoverer := simplelibmdns.NewDiscoverer(cfg, bgStore, wledMgr)
	if err := mdnsDiscoverer.Start(); err != nil {
		log.Printf("Warning: mDNS discovery failed to start: %v", err)
	} else {
		fmt.Println("mDNS discovery started.")
	}

	// Initialize Home Assistant integration (optional, skipped if not configured)
	var haClient *homeassistant.Client
	if cfg.HomeAssistant.Host != "" && cfg.HomeAssistant.Token != "" {
		haClient = homeassistant.NewClient(cfg, bgStore, wledMgr)
		if err := haClient.Start(); err != nil {
			log.Printf("Warning: Home Assistant integration failed to start: %v", err)
		} else {
			fmt.Println("Home Assistant integration started.")
		}
	}

	// Start the HTTP server (REST API + static file serving)
	httpServer := server.NewHTTPServer(cfg, store, wledMgr, haClient)

	// Start the Socket.io WebSocket server for real-time client sync
	wsServer, err := server.NewWebSocketServer(cfg, store, wledMgr)
	if err != nil {
		log.Fatalf("Failed to initialize WebSocket server: %v", err)
	}
	if err := wsServer.Start(); err != nil {
		log.Fatalf("Failed to start WebSocket server: %v", err)
	}
	fmt.Printf("WebSocket server started.\n")

	// Register WebSocket routes on the HTTP mux and set back-reference for broadcasts
	wsServer.RegisterRoutes(httpServer.Mux())
	httpServer.SetWebSocketServer(wsServer)
	httpServer.SetDiscoverer(mdnsDiscoverer)

	// Live WLED controller connection status → all connected clients, so UI
	// surfaces (container modal edge highlight, devices panel, wizard) update
	// without refetching.
	wledMgr.SetStatusNotifier(func(statuses []models.WLEDControllerStatus) {
		wsServer.BroadcastWLEDControllerStatus(statuses)
	})

	// The mDNS discovery registry changed (a box appeared / moved, was
	// adopted or abandoned, or the registry reset on a discovery restart) →
	// tell every connected client to re-fetch its discovered list, so the
	// settings panel updates live instead of waiting for a page refresh.
	mdnsDiscoverer.SetDiscoveryNotifier(func(reason string) {
		wsServer.BroadcastWLEDDiscoveryChanged(reason)
	})

	// Set up signal handling with a cancellable context AND a channel for the actual signal value
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Also capture the actual signal for logging purposes
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// Start HTTP server in a goroutine
	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	fmt.Printf("HTTP server listening on %s\n", addr)

	httpErr := make(chan error, 1) // Buffered channel to avoid goroutine leak
	go func() {
		httpErr <- httpServer.ListenAndServe()
	}()

	// Wait for either: HTTP startup error, signal (SIGINT/SIGTERM), or context cancellation
	select {
	case err := <-httpErr:
		// HTTP server failed to start (e.g., port already in use)
		if err != nil {
			log.Printf("HTTP server error: %v", err)
		}
	case sig := <-sigChan:
		log.Printf("Received signal %v", sig)
	case <-ctx.Done():
		// Context cancelled (e.g., by parent process or timeout)
	}

	cancel() // Ensure context is cancelled in all paths

	// --- Graceful shutdown sequence ---
	// Order matters: stop accepting new connections first, then drain existing ones.

	log.Println("Beginning graceful shutdown...")

	// 1. Cancel the signal context to unblock any context-aware goroutines
	cancel()

	// 2. Stop WebSocket server first (it's mounted on the HTTP mux)
	wsServer.Stop()

	// 3. Shutdown HTTP server with a timeout (drains active connections)
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server forced shutdown: %v", err)
	}

	// 4-6. Stop the integrations (WLED / mDNS / Home Assistant) under one
	// overall deadline: each step is bounded so a wedged integration (a dead
	// network, a stuck goroutine) cannot hold the shutdown hostage. The
	// process exits either way — the deadline just decides how much of the
	// orderly teardown actually runs.
	overallCtx, overallCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer overallCancel()

	shutdownStep(overallCtx, "WLED manager", wledMgr.Stop) // disconnects WebSocket clients
	shutdownStep(overallCtx, "mDNS discoverer", mdnsDiscoverer.Stop)
	if haClient != nil {
		shutdownStep(overallCtx, "Home Assistant client", haClient.Stop)
	}

	// 7. Close the database handle (local + fast — no deadline needed).
	if err := store.Close(context.Background()); err != nil {
		log.Printf("Failed to close database: %v", err)
	} else {
		log.Println("Database closed.")
	}

	fmt.Println("SimpleLibrary stopped.")
}

// shutdownStep runs one integration-stop step, bounding it by the overall
// shutdown deadline. Steps that respect the deadline finish on their own;
// anything still running when the deadline passes is logged and abandoned
// (its goroutines die with the process).
func shutdownStep(overallCtx context.Context, name string, stop func()) {
	if overallCtx.Err() != nil {
		log.Printf("Shutdown: skipping %s (overall deadline already passed)", name)
		return
	}
	done := make(chan struct{})
	go func() {
		stop()
		close(done)
	}()
	select {
	case <-done:
	case <-overallCtx.Done():
		log.Printf("Shutdown: %s did not finish within the overall deadline; continuing", name)
	}
}
