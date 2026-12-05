// HTTP handlers for the setup wizard's database-backend step:
// the live backend summary, the CouchDB connection check (no side effects),
// and the one-shot save of the wizard's choice into the couchdb_config row.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-kivik/kivik/v3"

	"simplelibrary/database"
	"simplelibrary/models"
)

// databaseSettingsMap serialises the live backend + the wizard's pre-fill
// values for GET /api/settings:
//   - type: the backend actually running (the wizard's badge)
//   - path: the resolved SQLite file, only when the live backend is sqlite
//   - host/port/user: pre-fill — the persisted wizard choice when it points
//     at couchdb, otherwise the environment's COUCHDB_* values
//   - pass: presence-only mask ("••••••" + pass_set) — never the cleartext
//   - charset: the server's character set for host/user names (v1: utf-8)
func (s *HTTPServer) databaseSettingsMap(ctx context.Context) map[string]any {
	typeName := s.store.BackendType()

	host, port, user, pass := s.cfg.Database.CouchDB.Host, s.cfg.Database.CouchDB.Port,
		s.cfg.Database.CouchDB.User, s.cfg.Database.CouchDB.Password
	if row, err := s.store.GetCouchDBConfig(ctx); err == nil && row != nil && row.Type == "couchdb" {
		host, port, user, pass = row.Host, row.Port, row.User, row.Password
	}

	m := map[string]any{
		"type":     typeName,
		"host":     host,
		"port":     port,
		"user":     user,
		"pass":     "",
		"pass_set": false,
		"charset":  s.cfg.Database.Charset,
	}
	if pass != "" {
		m["pass"] = "••••••"
		m["pass_set"] = true
	}
	if typeName == "sqlite" {
		m["path"] = s.cfg.Database.SQLite.Path
	}
	return m
}

// --- D6 validation (the wizard's hard gates, enforced server-side too) ---

// isValidDatabaseHost accepts a valid IPv4 or IPv6 address (bare or
// bracketed) or an mDNS-style hostname: one or more DNS labels, each 1-63
// chars of [a-zA-Z0-9-], no leading/trailing hyphen, dot-separated.
func isValidDatabaseHost(host string) bool {
	host = strings.TrimSpace(host)
	if len(host) == 0 || len(host) > 255 {
		return false
	}
	// Bracketed IPv6: [::1]
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		ip := net.ParseIP(strings.Trim(host, "[]"))
		return ip != nil
	}
	// Bare IP (v4 or v6)
	if ip := net.ParseIP(host); ip != nil {
		return true
	}
	// Dot-separated DNS labels
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') { //nolint:staticcheck // negated-disjunction is the clearest form for char validation
				return false
			}
		}
	}
	return true
}

func isValidDatabasePort(port string) bool {
	port = strings.TrimSpace(port)
	var n int
	if _, err := fmt.Sscanf(port, "%d", &n); err != nil || port != fmt.Sprint(n) {
		return false
	}
	return n >= 1 && n <= 65535
}

func isValidDatabaseUser(user string) bool {
	user = strings.TrimSpace(user)
	return len(user) > 0 && len(user) <= 255
}

// parseDatabasePort parses a validated port string.
func parseDatabasePort(port string) int {
	var n int
	_, _ = fmt.Sscanf(strings.TrimSpace(port), "%d", &n)
	return n
}

// probeCouchDB runs the minimal connection check: a plain GET / with the
// supplied basic-auth — CouchDB answers 200 with a JSON body identifying
// itself. No side effects of any kind (the check is pure).
func probeCouchDB(host string, port int, user, pass string) (bool, string) {
	hostNoBrackets := strings.Trim(host, "[]")
	u := &url.URL{Scheme: "http", Host: net.JoinHostPort(hostNoBrackets, fmt.Sprint(port)), Path: "/"}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return false, fmt.Sprintf("could not build the request: %v", err)
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Sprintf("could not connect to %s:%d: %v", hostNoBrackets, port, err)
	}
	defer resp.Body.Close() //nolint:errcheck
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))

	switch { //nolint:staticcheck // untagged switch is clearer for multi-condition status checks
	case resp.StatusCode == http.StatusOK:
		if strings.Contains(string(body), "couchdb") {
			return true, ""
		}
		return false, fmt.Sprintf("%s:%d answered, but does not look like CouchDB (HTTP %d)", hostNoBrackets, port, resp.StatusCode)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return false, "authentication failed — check the username and password"
	default:
		return false, fmt.Sprintf("connection failed (HTTP %d)", resp.StatusCode)
	}
}

// handleVerifyDatabase is the wizard's "Check connection": validate, resolve
// a blank password against the stored row, and run the pure probe.
func (s *HTTPServer) handleVerifyDatabase(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Host string `json:"host"`
		Port string `json:"port"`
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	// A blank password means "the stored one" (the wizard masks it).
	if req.Pass == "" {
		if row, err := s.store.GetCouchDBConfig(r.Context()); err == nil && row != nil {
			req.Pass = row.Password
		}
	}

	if !isValidDatabaseHost(req.Host) {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "host: enter a valid IPv4/IPv6 address or hostname"})
		return
	}
	if !isValidDatabasePort(req.Port) {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "port: enter a number between 1 and 65535"})
		return
	}
	if !isValidDatabaseUser(req.User) {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "user: enter a username"})
		return
	}

	ok, reason := probeCouchDB(strings.TrimSpace(req.Host), parseDatabasePort(req.Port), strings.TrimSpace(req.User), req.Pass)

	data := map[string]any{
		"ok":    ok,
		"error": reason, // empty on success
	}
	if ok {
		// The remote's stored library name (the destroy modal's double
		// opt-in). Best-effort: a failed read leaves it empty and the
		// verify stays a success.
		data["library_name"] = readRemoteLibraryName(strings.TrimSpace(req.Host), parseDatabasePort(req.Port), strings.TrimSpace(req.User), req.Pass)
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: data})
}

// readRemoteLibraryName reads the library name the remote CouchDB has stored
// (the first document in its config database), with a fresh short-lived
// client. Best-effort: any failure yields an empty string.
func readRemoteLibraryName(host string, port int, user, pass string) string {
	hostNoBrackets := strings.Trim(host, "[]")
	hostport := net.JoinHostPort(hostNoBrackets, fmt.Sprint(port))
	var couchURL string
	if user != "" {
		couchURL = fmt.Sprintf("http://%s:%s@%s", user, pass, hostport)
	} else {
		couchURL = fmt.Sprintf("http://%s", hostport)
	}
	client, err := kivik.New("couch-bounded", couchURL)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	rows, err := client.DB(ctx, database.CouchDBName("Config")).AllDocs(ctx, kivik.Options{"include_docs": true})
	if err != nil {
		return ""
	}
	defer rows.Close() //nolint:errcheck
	if !rows.Next() {
		return ""
	}
	var doc struct {
		LibraryName string `json:"library_name"`
	}
	if err := rows.ScanDoc(&doc); err != nil {
		return ""
	}
	return doc.LibraryName
}

// handleSaveDatabaseConfig is the wizard's one-shot save on Next:
// the chosen type + CouchDB credentials land in the couchdb_config row. A
// blank pass keeps the stored password; a "sqlite" save nulls the
// credentials (the switch-back path). Takes effect at the next restart.
func (s *HTTPServer) handleSaveDatabaseConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Type string `json:"type"`
		Host string `json:"host"`
		Port string `json:"port"`
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	ctx := r.Context()
	stored, err := s.store.GetCouchDBConfig(ctx)
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to read the database config: " + err.Error()})
		return
	}
	storedPass := ""
	if stored != nil {
		storedPass = stored.Password
	}

	switch req.Type {
	case "sqlite":
		// The switch-back path: type sqlite, credentials nulled.
		if err := s.store.SaveCouchDBConfig(ctx, &models.CouchDBConfig{Type: "sqlite"}); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to save the database config: " + err.Error()})
			return
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
			"message": "SQLite selected — it takes effect when the server restarts.",
		}})
	case "couchdb":
		if !isValidDatabaseHost(req.Host) {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "host: enter a valid IPv4/IPv6 address or hostname"})
			return
		}
		if !isValidDatabasePort(req.Port) {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "port: enter a number between 1 and 65535"})
			return
		}
		if !isValidDatabaseUser(req.User) {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "user: enter a username"})
			return
		}
		pass := req.Pass
		if pass == "" {
			pass = storedPass // blank = keep the stored password
		}
		cfg := &models.CouchDBConfig{
			Type:     "couchdb",
			Host:     strings.TrimSpace(req.Host),
			Port:     parseDatabasePort(req.Port),
			User:     strings.TrimSpace(req.User),
			Password: pass,
		}
		if err := s.store.SaveCouchDBConfig(ctx, cfg); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to save the database config: " + err.Error()})
			return
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
			"message": "CouchDB selected — it takes effect when the server restarts.",
		}})
	default:
		jsonResponse(w, 400, APIResponse{Success: false, Error: "type: must be \"sqlite\" or \"couchdb\""})
	}
}
