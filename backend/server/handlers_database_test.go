package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/server"
)

// fakeCouchDB answers like a CouchDB server: it requires the given basic-auth
// (when non-empty) and identifies itself in the GET / body the way the
// connection probe checks for.
func fakeCouchDB(t *testing.T, wantUser, wantPass string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wantUser != "" {
			user, pass, ok := r.BasicAuth()
			if !ok || user != wantUser || pass != wantPass {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized","reason":"credentials required"}`))
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"couchdb":"welcome","version":"3.3.2"}`))
	}))
}

func fakeCouchDBAddr(t *testing.T, ts *httptest.Server) (host, port string) {
	t.Helper()
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("parse fake URL: %v", err)
	}
	return u.Hostname(), u.Port()
}

// closedPort returns a localhost port that nothing is listening on.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	return port
}

func newDatabaseStepServer(t *testing.T) (*httptest.Server, database.Store) {
	t.Helper()
	store := newTestStore(t)
	cfg := &simplelib.Config{
		AppEnv: simplelib.AppEnvDevelopment,
		Database: simplelib.DatabaseConfig{
			Type:    "sqlite",
			Charset: "utf-8",
		},
	}
	srv := server.NewHTTPServer(cfg, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(ts.Close)
	return ts, store
}

// postDatabaseJSON hits path with a JSON body and decodes the APIResponse.
func postDatabaseJSON(t *testing.T, ts *httptest.Server, path, body string) (int, map[string]any, string) {
	t.Helper()
	resp, err := http.Post(ts.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	var out struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
		Error   string         `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s response: %v", path, err)
	}
	return resp.StatusCode, out.Data, out.Error
}

// TestVerifyDatabaseEndpoint covers the wizard's "Check connection": the pure
// probe against a fake CouchDB (success / auth failure / unreachable) and the
// D6 validation gates.
func TestVerifyDatabaseEndpoint(t *testing.T) {
	fake := fakeCouchDB(t, "admin", "secret")
	defer fake.Close()
	host, port := fakeCouchDBAddr(t, fake)

	ts, _ := newDatabaseStepServer(t)

	status, data, errMsg := postDatabaseJSON(t, ts, "/api/database/verify",
		`{"host":"`+host+`","port":"`+port+`","user":"admin","pass":"secret"}`)
	if status != http.StatusOK || data["ok"] != true {
		t.Fatalf("correct creds: status %d ok=%v err=%q, want 200/true", status, data["ok"], errMsg)
	}

	// Wrong password → the server's auth-failure reason (inside data, per
	// the {ok, error} contract), still HTTP 200 — the check ran; it just
	// didn't connect.
	status, data, _ = postDatabaseJSON(t, ts, "/api/database/verify",
		`{"host":"`+host+`","port":"`+port+`","user":"admin","pass":"wrong"}`)
	if status != http.StatusOK || data["ok"] != false || !strings.Contains(fmt.Sprint(data["error"]), "authentication") {
		t.Fatalf("wrong pass: status %d ok=%v data-error=%q, want 200/false/auth-failure", status, data["ok"], data["error"])
	}

	// Nothing listening → a connection reason, not a panic.
	status, data, _ = postDatabaseJSON(t, ts, "/api/database/verify",
		`{"host":"127.0.0.1","port":"`+closedPort(t)+`","user":"admin","pass":"x"}`)
	if status != http.StatusOK || data["ok"] != false || data["error"] == "" {
		t.Fatalf("unreachable: status %d ok=%v data-error=%q, want 200/false/reason", status, data["ok"], data["error"])
	}

	// A 200 that doesn't identify as CouchDB is not a pass (the probe looks
	// for the self-identifying token in the body).
	notCouch := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer notCouch.Close()
	nh, np := fakeCouchDBAddr(t, notCouch)
	status, data, _ = postDatabaseJSON(t, ts, "/api/database/verify",
		`{"host":"`+nh+`","port":"`+np+`","user":"admin","pass":"x"}`)
	if status != http.StatusOK || data["ok"] != false || !strings.Contains(fmt.Sprint(data["error"]), "CouchDB") {
		t.Fatalf("non-couchdb 200: status %d ok=%v data-error=%q, want 200/false/does-not-look-like-CouchDB", status, data["ok"], data["error"])
	}

	// The D6 validation gates (all 400, with a field-named reason).
	cases := []struct {
		name, body string
	}{
		{"empty host", `{"host":"","port":"5984","user":"admin","pass":"x"}`},
		{"leading-hyphen label", `{"host":"-bad","port":"5984","user":"admin","pass":"x"}`},
		{"trailing-hyphen label", `{"host":"bad-","port":"5984","user":"admin","pass":"x"}`},
		{"underscore label", `{"host":"bad_host","port":"5984","user":"admin","pass":"x"}`},
		{"port zero", `{"host":"192.0.2.5","port":"0","user":"admin","pass":"x"}`},
		{"port too big", `{"host":"192.0.2.5","port":"65536","user":"admin","pass":"x"}`},
		{"port not a number", `{"host":"192.0.2.5","port":"abc","user":"admin","pass":"x"}`},
		{"empty user", `{"host":"192.0.2.5","port":"5984","user":"","pass":"x"}`},
	}
	for _, tc := range cases {
		status, _, errMsg = postDatabaseJSON(t, ts, "/api/database/verify", tc.body)
		if status != http.StatusBadRequest || errMsg == "" {
			t.Errorf("%s: status %d err=%q, want 400 with a reason", tc.name, status, errMsg)
		}
	}

	// Valid grammar that the gates must ACCEPT (a 200 with a probe result,
	// never a 400): the fake's own address in both IP spellings connects,
	// the mDNS-style hostname is unresolvable and reports a clean failure.
	accept := []struct {
		name, hostShape string
		wantOK          bool
	}{
		{"bare IP", host, true},
		{"bracketed IP", "[" + host + "]", true},
		{"mDNS-style hostname", "db.local", false},
	}
	for _, tc := range accept {
		body := `{"host":"` + tc.hostShape + `","port":"` + port + `","user":"admin","pass":"secret"}`
		status, data, _ := postDatabaseJSON(t, ts, "/api/database/verify", body)
		if status != http.StatusOK {
			t.Errorf("%s: status %d, want 200 (accepted, then probed)", tc.name, status)
		} else if data["ok"] != tc.wantOK {
			t.Errorf("%s: ok=%v, want %v", tc.name, data["ok"], tc.wantOK)
		}
	}
}

// fakeCouchDBWithConfig is a fakeCouchDB that also serves its config
// database with a single document carrying the library name. It speaks the
// driver's cookie-auth dialect: a POST /_session issues the AuthSession
// cookie the kivik couchdb driver exchanges for DSN credentials (it never
// sends HTTP basic auth for a URL-embedded user).
func fakeCouchDBWithConfig(t *testing.T, wantUser, wantPass, libraryName string) *httptest.Server {
	t.Helper()
	const sessionCookie = "testsess123"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_session" && r.Method == http.MethodPost {
			w.Header().Set("Set-Cookie", "AuthSession="+sessionCookie+"; Path=/")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"userCtx":{"name":"` + wantUser + `","roles":[]}}`))
			return
		}
		if wantUser != "" {
			authorised := false
			if user, pass, ok := r.BasicAuth(); ok && user == wantUser && pass == wantPass {
				authorised = true
			}
			if c, err := r.Cookie("AuthSession"); err == nil && c.Value == sessionCookie {
				authorised = true
			}
			if !authorised {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized","reason":"credentials required"}`))
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/_all_docs") {
			_, _ = fmt.Fprintf(w, `{"rows":[{"id":"config","key":"config","doc":{"library_name":%q}}]}`, libraryName)
			return
		}
		_, _ = w.Write([]byte(`{"couchdb":"welcome","version":"3.3.2"}`))
	}))
}

// TestVerifyDatabase_RemoteLibraryName: a successful probe surfaces the
// remote's stored library name; a config DB without (or malformed with) a
// document keeps the verify a success with an empty name.
func TestVerifyDatabase_RemoteLibraryName(t *testing.T) {
	fake := fakeCouchDBWithConfig(t, "admin", "secret", "Remote Library")
	defer fake.Close()
	host, port := fakeCouchDBAddr(t, fake)
	ts, _ := newDatabaseStepServer(t)

	status, data, errMsg := postDatabaseJSON(t, ts, "/api/database/verify",
		`{"host":"`+host+`","port":"`+port+`","user":"admin","pass":"secret"}`)
	if status != http.StatusOK || data["ok"] != true {
		t.Fatalf("verify = %d ok=%v %q, want 200/true", status, data["ok"], errMsg)
	}
	if data["library_name"] != "Remote Library" {
		t.Errorf("library_name = %v, want %q", data["library_name"], "Remote Library")
	}

	// The plain fake answers every path with the welcome body — no config
	// document — so the name must come back empty, still a success.
	empty := fakeCouchDB(t, "admin", "secret")
	defer empty.Close()
	eh, ep := fakeCouchDBAddr(t, empty)
	status, data, _ = postDatabaseJSON(t, ts, "/api/database/verify",
		`{"host":"`+eh+`","port":"`+ep+`","user":"admin","pass":"secret"}`)
	if status != http.StatusOK || data["ok"] != true {
		t.Fatalf("empty-config verify = %d ok=%v, want 200/true", status, data["ok"])
	}
	if data["library_name"] != "" {
		t.Errorf("library_name = %v, want empty", data["library_name"])
	}
}

// TestSaveDatabaseConfigEndpoint: the couchdb row round-trips, a blank pass
// keeps the stored password, invalid input is rejected, and the sqlite save
// is the switch-back (credentials nulled).
func TestSaveDatabaseConfigEndpoint(t *testing.T) {
	ts, store := newDatabaseStepServer(t)
	ctx := context.Background()

	if row, err := store.GetCouchDBConfig(ctx); err != nil || row != nil {
		t.Fatalf("initial row = %+v (err %v), want absent", row, err)
	}

	status, _, errMsg := postDatabaseJSON(t, ts, "/api/database/config",
		`{"type":"couchdb","host":"192.0.2.5","port":"5984","user":"admin","pass":"secret"}`)
	if status != http.StatusOK || errMsg != "" {
		t.Fatalf("save couchdb: status %d err=%q, want 200", status, errMsg)
	}
	row, err := store.GetCouchDBConfig(ctx)
	if err != nil {
		t.Fatalf("GetCouchDBConfig: %v", err)
	}
	if row == nil || row.Type != "couchdb" || row.Host != "192.0.2.5" ||
		row.Port != 5984 || row.User != "admin" || row.Password != "secret" {
		t.Fatalf("row after save = %+v, want the full couchdb choice", row)
	}

	// A blank pass keeps the stored password.
	status, _, _ = postDatabaseJSON(t, ts, "/api/database/config",
		`{"type":"couchdb","host":"192.0.2.6","port":"5985","user":"admin","pass":""}`)
	if status != http.StatusOK {
		t.Fatalf("save with blank pass: status %d, want 200", status)
	}
	row, _ = store.GetCouchDBConfig(ctx)
	if row.Host != "192.0.2.6" || row.Port != 5985 || row.Password != "secret" {
		t.Fatalf("row after blank-pass save = %+v, want updated host/port + kept password", row)
	}

	// The same D6 gates as the verify endpoint.
	cases := []struct {
		name, body string
	}{
		{"bad host", `{"type":"couchdb","host":"-x","port":"5984","user":"admin","pass":"x"}`},
		{"bad port", `{"type":"couchdb","host":"192.0.2.5","port":"99999","user":"admin","pass":"x"}`},
		{"empty user", `{"type":"couchdb","host":"192.0.2.5","port":"5984","user":"","pass":"x"}`},
		{"unknown type", `{"type":"postgres","host":"192.0.2.5","port":"5984","user":"admin","pass":"x"}`},
	}
	for _, tc := range cases {
		status, _, errMsg = postDatabaseJSON(t, ts, "/api/database/config", tc.body)
		if status != http.StatusBadRequest || errMsg == "" {
			t.Errorf("%s: status %d err=%q, want 400 with a reason", tc.name, status, errMsg)
		}
	}
	if row, _ = store.GetCouchDBConfig(ctx); row.Host != "192.0.2.6" {
		t.Errorf("rejected saves must not modify the row: %+v", row)
	}

	// The switch-back path: type sqlite, credentials nulled.
	status, _, _ = postDatabaseJSON(t, ts, "/api/database/config", `{"type":"sqlite"}`)
	if status != http.StatusOK {
		t.Fatalf("save sqlite: status %d, want 200", status)
	}
	row, _ = store.GetCouchDBConfig(ctx)
	if row == nil || row.Type != "sqlite" || row.Host != "" || row.Port != 0 ||
		row.User != "" || row.Password != "" {
		t.Fatalf("row after switch-back = %+v, want type sqlite with nulled credentials", row)
	}
}

// TestSaveDatabaseConfigVerifyBlankPassResolution pins the spec's
// "blank pass resolves against the stored row server-side" rule for the
// verify endpoint: a stored password lets a blank-pass check authenticate.
func TestVerifyDatabase_BlankPassResolvesStored(t *testing.T) {
	fake := fakeCouchDB(t, "admin", "secret")
	defer fake.Close()
	host, port := fakeCouchDBAddr(t, fake)

	ts, store := newDatabaseStepServer(t)
	if err := store.SaveCouchDBConfig(context.Background(), &models.CouchDBConfig{
		Type: "couchdb", Host: host, Port: mustIntTest(port), User: "admin", Password: "secret",
	}); err != nil {
		t.Fatalf("SaveCouchDBConfig: %v", err)
	}

	status, data, errMsg := postDatabaseJSON(t, ts, "/api/database/verify",
		`{"host":"`+host+`","port":"`+port+`","user":"admin","pass":""}`)
	if status != http.StatusOK || data["ok"] != true {
		t.Fatalf("blank pass with a stored one: status %d ok=%v err=%q, want 200/true", status, data["ok"], errMsg)
	}
}

func mustIntTest(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
