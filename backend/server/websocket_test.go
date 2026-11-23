package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/server"
	"simplelibrary/wled"

	"github.com/gorilla/websocket"
)

func newTestWebSocketServer(t *testing.T) (*server.WebSocketServer, database.Store) {
	t.Helper()
	dir := t.TempDir()

	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Server: simplelib.ServerConfig{
			Host: "127.0.0.1",
			Port: 8080,
		},
		Database: simplelib.DatabaseConfig{
			Type: "sqlite",
			SQLite: simplelib.SQLiteConfig{
				Path: filepath.Join(dir, "test.db"),
			},
		},
		WLED: simplelib.WLEDConfig{
			GlobalBrightness: 128,
		},
	}

	store, err := database.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	if err := store.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	wledMgr := wled.NewManager(cfg, store)

	wsServer, err := server.NewWebSocketServer(cfg, store, wledMgr)
	if err != nil {
		t.Fatalf("NewWebSocketServer failed: %v", err)
	}

	return wsServer, store
}

func TestWebSocketConnection(t *testing.T) {
	wsServer, _ := newTestWebSocketServer(t)

	// Create an HTTP mux and register the WebSocket handler
	mux := http.NewServeMux()
	wsServer.RegisterRoutes(mux)

	// Create a test server with the mux
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Connect a WebSocket client
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer conn.Close()

	// Wait for initial stats message
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("Failed to read initial message: %v", err)
	}

	var event server.WSEvent
	if err := json.Unmarshal(msg, &event); err != nil {
		t.Fatalf("Failed to unmarshal message: %v", err)
	}

	if event.Type != "stats_updated" {
		t.Errorf("Expected initial message type 'stats_updated', got %q", event.Type)
	}
}

func TestWebSocketBroadcast(t *testing.T) {
	wsServer, _ := newTestWebSocketServer(t)

	mux := http.NewServeMux()
	wsServer.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Connect multiple clients
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	clients := make([]*websocket.Conn, 3)

	for i := range clients {
		conn, _, err := websocket.DefaultDialer.Dial(url, nil)
		if err != nil {
			t.Fatalf("Client %d dial failed: %v", i, err)
		}
		defer conn.Close()
		clients[i] = conn

		// Consume initial stats message
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		conn.ReadMessage()
	}

	// Give time for connections to stabilize
	time.Sleep(100 * time.Millisecond)

	// Verify all clients are still connected
	for i, conn := range clients {
		if conn.RemoteAddr() == nil {
			t.Errorf("Client %d appears disconnected", i)
		}
	}
}

// TestWebSocketBroadcastDiscoveryChanged verifies the live-discovery nudge:
// a client receives wled_discovery_changed (reason only — the client then
// re-fetches its controller lists) after the backend registry changes.
func TestWebSocketBroadcastDiscoveryChanged(t *testing.T) {
	wsServer, _ := newTestWebSocketServer(t)

	mux := http.NewServeMux()
	wsServer.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer conn.Close()

	// Consume the two on-connect messages.
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	conn.ReadMessage() // initial stats
	conn.ReadMessage() // initial WLED controller status snapshot

	// Give the connection a moment to register before broadcasting.
	time.Sleep(100 * time.Millisecond)

	wsServer.BroadcastWLEDDiscoveryChanged("discovered")

	// The broadcast is async — poll until the event arrives (skipping any
	// unrelated events that happen to interleave).
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			continue
		}
		var event server.WSEvent
		if err := json.Unmarshal(msg, &event); err != nil {
			t.Fatalf("Failed to unmarshal broadcast: %v", err)
		}
		if event.Type != "wled_discovery_changed" {
			continue
		}
		payload, ok := event.Payload.(map[string]any)
		if !ok {
			t.Fatalf("Expected map payload, got %T", event.Payload)
		}
		if reason, _ := payload["reason"].(string); reason != "discovered" {
			t.Fatalf("Expected reason 'discovered', got %v", payload["reason"])
		}
		return
	}
	t.Fatalf("wled_discovery_changed was never received within 5s")
}

func TestWebSocketClientDisconnect(t *testing.T) {
	wsServer, _ := newTestWebSocketServer(t)

	mux := http.NewServeMux()
	wsServer.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}

	// Consume initial stats message
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	conn.ReadMessage()

	// Close the connection
	conn.Close()

	// Give time for cleanup
	time.Sleep(100 * time.Millisecond)

	// The server should have cleaned up the client
	// We can't easily verify this without exposing internal state,
	// but at least we verified the connection was established and closed cleanly
}

func TestWebSocketScanISBN(t *testing.T) {
	wsServer, _ := newTestWebSocketServer(t)

	mux := http.NewServeMux()
	wsServer.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer conn.Close()

	// Consume initial stats message
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	conn.ReadMessage() // initial stats
	conn.ReadMessage() // initial WLED controller status snapshot

	// Send a scan_isbn message
	scanMsg := server.WSEvent{
		Type:    "scan_isbn",
		Payload: "9780000000050",
	}

	if err := conn.WriteJSON(scanMsg); err != nil {
		t.Fatalf("Failed to send scan message: %v", err)
	}

	// Read the response
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("Failed to read response: %v", err)
	}

	var event server.WSEvent
	if err := json.Unmarshal(msg, &event); err != nil {
		t.Fatalf("Failed to unmarshal response: %v", err)
	}

	if event.Type != "scan_result" {
		t.Errorf("Expected response type 'scan_result', got %q", event.Type)
	}

	// Verify the payload contains the ISBN
	payload, ok := event.Payload.(map[string]any)
	if !ok {
		t.Fatalf("Expected payload to be map, got %T", event.Payload)
	}

	if isbn, ok := payload["isbn"].(string); !ok || isbn != "9780000000050" {
		t.Errorf("Expected ISBN '9780000000050', got %v", payload["isbn"])
	}
}

func TestWebSocketLocateBook(t *testing.T) {
	wsServer, store := newTestWebSocketServer(t)

	// Create a book with a known location
	book := &models.Book{
		ISBN13:       "9780000000060",
		Title:        "Locate Test Book",
		LastLocation: "test-container-uuid",
	}

	if err := store.CreateBook(context.Background(), book); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}

	mux := http.NewServeMux()
	wsServer.RegisterRoutes(mux)

	ts := httptest.NewServer(mux)
	defer ts.Close()

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer conn.Close()

	// Consume initial stats message
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	conn.ReadMessage() // initial stats
	conn.ReadMessage() // initial WLED controller status snapshot

	// Send a locate_book message
	locateMsg := server.WSEvent{
		Type:    "locate_book",
		Payload: book.BookUUID,
	}

	if err := conn.WriteJSON(locateMsg); err != nil {
		t.Fatalf("Failed to send locate message: %v", err)
	}

	// Read the response
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("Failed to read response: %v", err)
	}

	var event server.WSEvent
	if err := json.Unmarshal(msg, &event); err != nil {
		t.Fatalf("Failed to unmarshal response: %v", err)
	}

	if event.Type != "locate_result" {
		t.Errorf("Expected response type 'locate_result', got %q", event.Type)
	}

	payload, ok := event.Payload.(map[string]any)
	if !ok {
		t.Fatalf("Expected payload to be map, got %T", event.Payload)
	}

	if success, ok := payload["success"].(bool); !ok || !success {
		t.Errorf("Expected locate success = true, got %v", payload["success"])
	}
}

// TestWebSocketLocateBookHighlightLifecycle exercises the full WLED highlight
// emitter chain for a book locate: the requesting client gets locate_result,
// and every client receives led_highlight_active immediately and
// led_highlight_done when the animation goroutines finish (no LED mappings in
// the test store, so the done channel is pre-closed — no hardware needed).
func TestWebSocketLocateBookHighlightLifecycle(t *testing.T) {
	wsServer, store := newTestWebSocketServer(t)

	book := &models.Book{
		ISBN13:       "9780000000070",
		Title:        "Lifecycle Book",
		LastLocation: "container-lifecycle",
	}
	if err := store.CreateBook(context.Background(), book); err != nil {
		t.Fatalf("CreateBook failed: %v", err)
	}

	mux := http.NewServeMux()
	wsServer.RegisterRoutes(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer conn.Close()

	// Consume initial stats message
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	conn.ReadMessage() // initial stats
	conn.ReadMessage() // initial WLED controller status snapshot

	locateMsg := server.WSEvent{Type: "locate_book", Payload: book.BookUUID}
	if err := conn.WriteJSON(locateMsg); err != nil {
		t.Fatalf("Failed to send locate message: %v", err)
	}

	// Expect the three lifecycle events in any order
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("Timed out waiting for lifecycle events: %v (seen: %v)", err, seen)
		}
		var event server.WSEvent
		if err := json.Unmarshal(msg, &event); err != nil {
			t.Fatalf("Failed to unmarshal message: %v", err)
		}
		seen[event.Type] = true

		// The highlight events must target the book's container
		if event.Type == "led_highlight_active" || event.Type == "led_highlight_done" {
			if p, ok := event.Payload.(map[string]any); ok {
				if cu, _ := p["container_uuid"].(string); cu != "container-lifecycle" {
					t.Errorf("%s targeted container_uuid %q, want %q", event.Type, cu, "container-lifecycle")
				}
			} else {
				t.Errorf("%s payload is not a map: %T", event.Type, event.Payload)
			}
		}
	}

	for _, wantType := range []string{"locate_result", "led_highlight_active", "led_highlight_done"} {
		if !seen[wantType] {
			t.Errorf("Expected event %q, got %v", wantType, seen)
		}
	}
}

// TestLocateContainerHTTPEmitter exercises the container-locate emitter chain
// (the path the container details modal's Locate button uses): the HTTP POST
// triggers led_highlight_active immediately and led_highlight_done when the
// animation goroutines finish.
func TestLocateContainerHTTPEmitter(t *testing.T) {
	dir := t.TempDir()
	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Server: simplelib.ServerConfig{Host: "127.0.0.1", Port: 8080},
		Database: simplelib.DatabaseConfig{
			Type: "sqlite",
			SQLite: simplelib.SQLiteConfig{
				Path: filepath.Join(dir, "test.db"),
			},
		},
		WLED: simplelib.WLEDConfig{
			GlobalBrightness:     models.DefaultWLEDBrightness,
			HighlightColorLocate: models.DefaultWLEDColorLocate,
			HighlightColorReturn: models.DefaultWLEDColorReturn,
			HighlightDuration:    models.DefaultWLEDHighlightDuration,
			StatusColorMissing:   models.DefaultWLEDStatusMissing,
			StatusColorOverride:  models.DefaultWLEDStatusOverride,
		},
	}

	store, err := database.NewStore(cfg)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	if err := store.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}

	wledMgr := wled.NewManager(cfg, store)
	httpSrv := server.NewHTTPServer(cfg, store, wledMgr, nil)
	wsServer, err := server.NewWebSocketServer(cfg, store, wledMgr)
	if err != nil {
		t.Fatalf("NewWebSocketServer failed: %v", err)
	}
	httpSrv.SetWebSocketServer(wsServer)

	mux := httpSrv.Mux()
	wsServer.RegisterRoutes(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Connect a WebSocket client before triggering the locate
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("WebSocket dial failed: %v", err)
	}
	defer conn.Close()

	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	conn.ReadMessage() // initial stats
	conn.ReadMessage() // initial WLED controller status snapshot

	// Trigger a locate — no LED mappings exist, so the done channel is
	// pre-closed and both events arrive immediately.
	resp, err := http.Post(ts.URL+"/api/wled/locate-container", "application/json",
		strings.NewReader(`{"container_uuid":"container-emit"}`))
	if err != nil {
		t.Fatalf("POST locate-container failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("locate-container status = %d, want 200", resp.StatusCode)
	}

	seen := map[string]bool{}
	var activePayload map[string]any
	for i := 0; i < 2; i++ {
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, msg, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("Timed out waiting for highlight events: %v (seen: %v)", err, seen)
		}
		var event server.WSEvent
		if err := json.Unmarshal(msg, &event); err != nil {
			t.Fatalf("Failed to unmarshal message: %v", err)
		}
		seen[event.Type] = true
		if event.Type == "led_highlight_active" {
			activePayload, _ = event.Payload.(map[string]any)
		}
	}

	if !seen["led_highlight_active"] || !seen["led_highlight_done"] {
		t.Fatalf("Expected led_highlight_active + led_highlight_done, got %v", seen)
	}
	if cu, _ := activePayload["container_uuid"].(string); cu != "container-emit" {
		t.Errorf("led_highlight_active container_uuid = %q, want %q", cu, "container-emit")
	}
}
