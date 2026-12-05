// Package homeassistant provides integration with Home Assistant.
package homeassistant

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/wled"

	"github.com/gorilla/websocket"
)

const (
	baseURL      = "http://%s/api"
	wsURL        = "ws://%s/ws"
	entityPrefix = "sensor.simple_library_"
	lightEntity  = "light.simple_library_leds"
	selectEntity = "select.simple_library_led_effect"
)

// Client manages the Home Assistant integration.
type Client struct {
	cfg        *simplelib.Config
	store      database.Store
	wledMgr    *wled.Manager
	httpClient *http.Client
	wsConn     *websocket.Conn
	enabled    bool
	stopChan   chan struct{}
}

// NewClient creates a new Home Assistant client.
func NewClient(cfg *simplelib.Config, store database.Store, wledMgr *wled.Manager) *Client {
	return &Client{
		cfg:        cfg,
		store:      store,
		wledMgr:    wledMgr,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		stopChan:   make(chan struct{}),
	}
}

// Start establishes the connection to Home Assistant and registers entities.
func (c *Client) Start() error {
	log.Printf("Connecting to Home Assistant at %s", c.cfg.HomeAssistant.Host)

	// Verify connection
	if err := c.verifyConnection(); err != nil {
		return fmt.Errorf("home assistant connection failed: %w", err)
	}

	c.enabled = true
	log.Println("Home Assistant connected successfully.")

	// Register entities (sensors, lights, selects)
	if err := c.registerEntities(); err != nil {
		log.Printf("Warning: Home Assistant entity registration failed: %v", err)
	}

	// Start periodic stats update loop
	go c.updateLoop()

	return nil
}

// Stop disconnects from Home Assistant.
func (c *Client) Stop() {
	c.enabled = false
	close(c.stopChan)
	if c.wsConn != nil {
		_ = c.wsConn.Close()
	}
	log.Println("Home Assistant integration stopped.")
}

// verifyConnection tests the HA API token and host.
func (c *Client) verifyConnection() error {
	url := fmt.Sprintf(baseURL+"/is_running", c.cfg.HomeAssistant.Host)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.HomeAssistant.Token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("home assistant returned status: %d", resp.StatusCode)
	}

	return nil
}

// registerEntities creates custom entities in Home Assistant via the legacy service.
func (c *Client) registerEntities() error {
	// Note: Home Assistant deprecated the legacy "register_entity" service.
	// For a production integration, you would use a custom component or the
	// Home Assistant WebSocket API with proper entity registration.
	// For now, we use the REST API to update sensor states directly.

	sensors := []struct {
		Name  string
		State any
		Attrs map[string]any
	}{
		{"total_books", 0, nil},
		{"checked_out", 0, nil},
		{"missing_books", 0, nil},
		{"inbox_count", 0, nil},
	}

	for _, s := range sensors {
		if err := c.updateSensor(entityPrefix+s.Name, s.State, s.Attrs); err != nil {
			log.Printf("Warning: HA sensor %s registration failed: %v", s.Name, err)
		}
	}

	return nil
}

// updateLoop periodically fetches library stats and updates HA sensors.
func (c *Client) updateLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	// Initial update
	c.updateStats()

	for {
		select {
		case <-c.stopChan:
			return
		case <-ticker.C:
			c.updateStats()
		}
	}
}

// updateStats fetches current library stats and pushes them to Home Assistant.
func (c *Client) updateStats() {
	if !c.enabled {
		return
	}

	stats, err := c.store.GetLibraryStats(context.Background())
	if err != nil {
		log.Printf("HA stats update error: %v", err)
		return
	}

	_ = c.updateSensor(entityPrefix+"total_books", stats.TotalBooks, nil)
	_ = c.updateSensor(entityPrefix+"checked_out", stats.CheckedOut, map[string]any{
		"state_class":         "measurement",
		"unit_of_measurement": "books",
	})
	_ = c.updateSensor(entityPrefix+"missing_books", stats.Missing, map[string]any{
		"state_class":         "measurement",
		"unit_of_measurement": "books",
	})
	_ = c.updateSensor(entityPrefix+"inbox_count", stats.InboxCount, map[string]any{
		"state_class":         "measurement",
		"unit_of_measurement": "books",
	})

	log.Printf("HA sensors updated: total=%d, checked_out=%d, missing=%d, inbox=%d",
		stats.TotalBooks, stats.CheckedOut, stats.Missing, stats.InboxCount)
}

// updateSensor updates a Home Assistant sensor state via the REST API.
func (c *Client) updateSensor(entityID string, state any, attributes map[string]any) error {
	url := fmt.Sprintf(baseURL+"/states/%s", c.cfg.HomeAssistant.Host, entityID)

	payload := map[string]any{
		"state": state,
	}
	if attributes != nil {
		payload["attributes"] = attributes
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest("POST", url, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.HomeAssistant.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("HA update %s returned status: %d", entityID, resp.StatusCode)
	}

	return nil
}

// HandleBrightnessCommand processes a brightness change from Home Assistant.
func (c *Client) HandleBrightnessCommand(brightness int) {
	if c.wledMgr != nil {
		c.wledMgr.SetGlobalBrightness(uint8(brightness))
	}
}

// HandleColorCommand processes a color change from Home Assistant.
func (c *Client) HandleColorCommand(hexColor string) {
	if c.wledMgr != nil {
		c.wledMgr.SetGlobalColor(hexColor)
	}
}

// HandleEffectCommand processes an effect change from Home Assistant.
func (c *Client) HandleEffectCommand(effectName string) {
	if c.wledMgr == nil {
		return
	}

	// Map effect names to WLED effect indices
	effectMap := map[string]int{
		"off":      0,
		"static":   0,
		"blink":    1,
		"breath":   2,
		"rainbow":  14,
		"rainwave": 15,
	}

	if idx, ok := effectMap[strings.ToLower(effectName)]; ok {
		c.wledMgr.SetGlobalEffect(idx)
	} else {
		log.Printf("Unknown HA LED effect: %s", effectName)
	}
}
