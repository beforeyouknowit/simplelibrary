// The stop-animations endpoint settles every controller to the neutral rest —
// a debugging convenience, not a production capability. Its only consumer is
// the Dashboard button (itself dev-gated in the frontend); these tests guard
// the API-level gate so a hidden button is not the only boundary.
package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/server"
	"simplelibrary/wled"
)

func TestStopAllAnimations_GatedToDevelopment(t *testing.T) {
	store := newTestStore(t)
	mgr := wled.NewManager(&simplelib.Config{}, nil)

	for _, tc := range []struct {
		env  simplelib.AppEnv
		want int
	}{
		{simplelib.AppEnvDevelopment, http.StatusOK},
		{simplelib.AppEnvStaging, http.StatusForbidden},
		{simplelib.AppEnvProduction, http.StatusForbidden},
	} {
		t.Run(string(tc.env), func(t *testing.T) {
			cfg := &simplelib.Config{AppEnv: tc.env}
			srv := server.NewHTTPServer(cfg, store, mgr, nil)
			ts := httptest.NewServer(srv.Mux())
			defer ts.Close()

			req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/wled/stop-animations", strings.NewReader(`{}`))
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("POST /api/wled/stop-animations: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("%s env: status = %d, want %d", tc.env, resp.StatusCode, tc.want)
			}
		})
	}
}
