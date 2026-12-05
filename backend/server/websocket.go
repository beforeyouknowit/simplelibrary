// Package server provides the WebSocket server for real-time client sync.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/wled"

	"github.com/gorilla/websocket"
)

// wsClient wraps a single WebSocket connection. gorilla/websocket panics on
// concurrent writes to one connection, so every WriteJSON is serialised on
// writeMu. This matters once broadcasts can overlap — e.g. a slow client is
// still receiving led_highlight_done while led_highlight_active is broadcast.
type wsClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

// WebSocketServer manages WebSocket connections and real-time event broadcasting.
type WebSocketServer struct {
	cfg     *simplelib.Config
	store   database.Store
	wled    *wled.Manager
	clients map[*wsClient]bool
	mu      sync.RWMutex
}

// WSEvent represents a real-time event broadcast to connected clients.
type WSEvent struct {
	Type    string      `json:"type"` // "book_updated", "stats_changed", "led_highlight", etc.
	Payload interface{} `json:"payload"`
}

// upgrader configures the WebSocket upgrader with CORS-friendly defaults.
var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow all origins for local/self-hosted use
	},
}

// NewWebSocketServer creates a new WebSocket server.
func NewWebSocketServer(cfg *simplelib.Config, store database.Store, wledMgr *wled.Manager) (*WebSocketServer, error) {
	ws := &WebSocketServer{
		cfg:     cfg,
		store:   store,
		wled:    wledMgr,
		clients: make(map[*wsClient]bool),
	}

	return ws, nil
}

// Start begins listening for WebSocket connections.
func (ws *WebSocketServer) Start() error {
	return nil // Integrates with the HTTP mux; no separate start needed
}

// Stop gracefully shuts down the WebSocket server by closing all connections.
func (ws *WebSocketServer) Stop() {
	ws.mu.Lock()
	defer ws.mu.Unlock()

	for client := range ws.clients {
		_ = client.conn.Close()
	}
	log.Println("WebSocket server stopped.")
}

// RegisterRoutes mounts the WebSocket handler on the HTTP mux.
func (ws *WebSocketServer) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/ws", ws.handleConnection)
	log.Println("WebSocket routes registered at /ws")
}

// handleConnection upgrades an HTTP connection to WebSocket and manages the client lifecycle.
func (ws *WebSocketServer) handleConnection(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("WebSocket upgrade error: %v", err)
		return
	}

	client := &wsClient{conn: conn}
	ws.mu.Lock()
	ws.clients[client] = true
	ws.mu.Unlock()

	clientID := conn.RemoteAddr().String()
	log.Printf("WebSocket client connected: %s", clientID)

	// Send current stats to the newly connected client
	if stats, err := ws.store.GetLibraryStats(context.Background()); err == nil {
		ws.sendToClient(client, WSEvent{Type: "stats_updated", Payload: stats})
	}

	// Send the current WLED controller connection statuses (live updates
	// arrive later as wled_controller_status broadcasts).
	if ws.wled != nil {
		ws.sendToClient(client, WSEvent{Type: "wled_controller_status", Payload: ws.wled.ControllerStatuses()})
	}

	// Read loop: handle incoming messages from this client
	go ws.readPump(client, clientID)
}

// readPump reads messages from a single client and dispatches events.
func (ws *WebSocketServer) readPump(client *wsClient, clientID string) {
	defer func() {
		ws.mu.Lock()
		delete(ws.clients, client)
		_ = client.conn.Close()
		ws.mu.Unlock()
		log.Printf("WebSocket client disconnected: %s", clientID)
	}()

	for {
		_, msgBytes, err := client.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				log.Printf("WebSocket read error for %s: %v", clientID, err)
			}
			return
		}

		var event WSEvent
		if err := json.Unmarshal(msgBytes, &event); err != nil {
			log.Printf("Invalid WebSocket message from %s: %v", clientID, err)
			continue
		}

		switch event.Type {
		case "scan_isbn":
			if isbn, ok := event.Payload.(string); ok {
				ws.handleBarcodeScan(client, clientID, isbn)
			}
		case "locate_book":
			if bookUUID, ok := event.Payload.(string); ok {
				ws.handleLocateBook(client, clientID, bookUUID)
			}
		case "return_book":
			if isbn, ok := event.Payload.(string); ok {
				ws.handleReturnBook(client, clientID, isbn)
			}
		default:
			log.Printf("Unknown WebSocket event type from %s: %s", clientID, event.Type)
		}
	}
}

// sendToClient writes a JSON message to a single client with a write
// deadline. Writes are serialised on the per-connection mutex.
func (ws *WebSocketServer) sendToClient(client *wsClient, event WSEvent) {
	client.writeMu.Lock()
	defer client.writeMu.Unlock()
	_ = client.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := client.conn.WriteJSON(event); err != nil {
		log.Printf("WebSocket send error: %v", err)
	}
}

// broadcast sends an event to all connected clients.
// Runs asynchronously to avoid blocking HTTP handlers.
func (ws *WebSocketServer) broadcast(eventType string, data interface{}) {
	go func() {
		ws.mu.RLock()
		clients := make([]*wsClient, 0, len(ws.clients))
		for client := range ws.clients {
			clients = append(clients, client)
		}
		ws.mu.RUnlock()

		event := WSEvent{Type: eventType, Payload: data}
		deadClients := make([]*wsClient, 0)

		for _, client := range clients {
			// Serialise per connection: a slow client can hold its own lock
			// without blocking writes to other connections.
			client.writeMu.Lock()
			_ = client.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			err := client.conn.WriteJSON(event)
			client.writeMu.Unlock()
			if err != nil {
				deadClients = append(deadClients, client)
			}
		}

		// Clean up dead clients after broadcast
		if len(deadClients) > 0 {
			ws.mu.Lock()
			for _, client := range deadClients {
				delete(ws.clients, client)
				_ = client.conn.Close()
			}
			ws.mu.Unlock()
		}
	}()
}

// BroadcastWLEDControllerStatus pushes a live WLED controller connection
// status snapshot to all connected clients (wired from the WLED manager's
// status notifier by the application entry point).
func (ws *WebSocketServer) BroadcastWLEDControllerStatus(statuses []models.WLEDControllerStatus) {
	ws.broadcast("wled_controller_status", statuses)
}

// BroadcastWLEDDiscoveryChanged nudges every connected client to re-fetch
// the discovered-controllers list after the backend discovery registry
// changed (wired from the mDNS discoverer's discovery notifier). The payload
// carries only the reason — the database/registry is the source of truth for
// what the panel shows, so clients simply refresh rather than trusting a
// pushed snapshot.
func (ws *WebSocketServer) BroadcastWLEDDiscoveryChanged(reason string) {
	ws.broadcast("wled_discovery_changed", map[string]any{"reason": reason})
}

// broadcastStats sends current library stats to all connected clients.
func (ws *WebSocketServer) broadcastStats() {
	if stats, err := ws.store.GetLibraryStats(context.Background()); err == nil {
		ws.broadcast("stats_updated", stats)
	}
}

// handleBarcodeScan processes an ISBN barcode scan from a client.
func (ws *WebSocketServer) handleBarcodeScan(client *wsClient, clientID, isbn string) {
	log.Printf("Client %s scanned ISBN: %s", clientID, isbn)
	// TODO: Implement full barcode scan flow (lookup book, checkin/checkout logic)
	ws.sendToClient(client, WSEvent{Type: "scan_result", Payload: map[string]any{
		"isbn":    isbn,
		"found":   false,
		"message": "Barcode scan processing not yet implemented.",
	}})
}

// handleLocateBook triggers LED highlight for a book's location.
func (ws *WebSocketServer) handleLocateBook(client *wsClient, clientID, bookUUID string) {
	log.Printf("Client %s requested locate for book: %s", clientID, bookUUID)

	book, err := ws.store.GetBookByUUID(context.Background(), bookUUID)
	if err != nil {
		ws.sendToClient(client, WSEvent{Type: "locate_result", Payload: map[string]any{
			"success": false,
			"message": fmt.Sprintf("Book not found: %v", err),
		}})
		return
	}

	if book.LastLocation == "" {
		ws.sendToClient(client, WSEvent{Type: "locate_result", Payload: map[string]any{
			"success": false,
			"message": "Book has no known location.",
		}})
		return
	}

	// Trigger LED highlight via WLED manager; capture the done channel so we
	// can broadcast when the animation has actually finished.
	var done <-chan struct{}
	if ws.wled != nil {
		done = ws.wled.HighlightLocation(book.LastLocation, ws.cfg.WLED.HighlightColorLocate, ws.cfg.WLED.HighlightDuration)
	}

	ws.sendToClient(client, WSEvent{Type: "locate_result", Payload: map[string]any{
		"success":  true,
		"location": book.LastLocation,
		"message":  fmt.Sprintf("LEDs highlighting location for: %s", book.Title),
	}})

	// Broadcast to all clients that a locate animation is active. Clients
	// match on container_uuid (the book's container); duration is advisory.
	ws.broadcast("led_highlight_active", map[string]any{
		"kind":           wled.HighlightKindLocate,
		"location":       book.LastLocation,
		"container_uuid": book.LastLocation,
		"duration":       ws.cfg.WLED.HighlightDuration,
		"color_hex":      ws.cfg.WLED.HighlightColorLocate,
	})

	// Broadcast when the highlight has finished so indicators can revert.
	if done != nil {
		go func() {
			<-done
			ws.broadcast("led_highlight_done", map[string]any{
				"kind":           wled.HighlightKindLocate,
				"location":       book.LastLocation,
				"container_uuid": book.LastLocation,
			})
		}()
	}
}

// handleReturnBook processes a book return (checkin) via barcode scan.
func (ws *WebSocketServer) handleReturnBook(client *wsClient, clientID, isbn string) {
	log.Printf("Client %s requested return for ISBN: %s", clientID, isbn)
	// TODO: Implement full return flow (lookup by ISBN, update checkin status, suggest location)
	ws.sendToClient(client, WSEvent{Type: "return_result", Payload: map[string]any{
		"isbn":    isbn,
		"success": false,
		"message": "Return book processing not yet implemented.",
	}})
}
