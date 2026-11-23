// Handler tests for the container lifecycle endpoints:
// POST /api/containers/config, POST /api/books/move, and
// POST /api/books/unshelve.
//
// The test server (newShelvesTestServer) owns an INTERNAL store, so every
// fixture must be seeded THROUGH the API (the pattern seedTwoShelves uses).
package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// postJSONEnvelope posts a body to path on the test server and decodes the envelope.
func postJSONEnvelope(t *testing.T, ts *httptest.Server, path, body string) (int, apiResponse) {
	t.Helper()
	resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("POST %s: decode: %v", path, err)
	}
	return resp.StatusCode, out
}

// getJSONEnvelope GETs path and decodes the envelope.
func getJSONEnvelope(t *testing.T, ts *httptest.Server, path string) apiResponse {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("GET %s: decode: %v", path, err)
	}
	return out
}

// moveFixture seeds (via the API) a gridRows×gridCols shelf of 100×100×100
// containers with two books resting in its first container: one that fits
// (checked in, then store-confirmed — a PRESENT resident at home, not
// awaiting) and one that is too tall (resting via a forced fit override,
// never checked in). Returns the first container's UUID, its label, and the
// book UUIDs.
func moveFixture(t *testing.T, ts *httptest.Server, gridRows, gridCols int) (containerUUID, label, fits, tooTall string) {
	t.Helper()

	// Shelf + its containers (the grid endpoint returns both).
	gridBody := fmt.Sprintf(`{"letter":"A","grid_rows":%d,"grid_columns":%d,"container_width":100,"container_height":100,"container_depth":100}`, gridRows, gridCols)
	status, out := postJSONEnvelope(t, ts, "/api/shelves/grid", gridBody)
	if status != 201 || !out.Success {
		t.Fatalf("grid: status=%d %+v", status, out)
	}
	var data struct {
		Containers []struct {
			ContainerUUID string `json:"container_uuid"`
			DisplayLabel  string `json:"display_label"`
		} `json:"containers"`
	}
	if err := json.Unmarshal(out.Data, &data); err != nil || len(data.Containers) == 0 {
		t.Fatalf("grid: bad containers payload: %v", err)
	}
	containerUUID, label = data.Containers[0].ContainerUUID, data.Containers[0].DisplayLabel

	// Two books (a create alone leaves them location-less — i.e. in the inbox —
	// so each gets a location via the update endpoint below; the fitting one is
	// then checked in and store-confirmed).
	for _, b := range []struct{ title, isbn, spines string }{
		{"Fits", "9790000000011", `"spine_length":50,"spine_width":50,"spine_depth":10`},
		{"Too Tall", "9790000000028", `"spine_length":500,"spine_width":50,"spine_depth":10`},
	} {
		body := `{"isbn13":"` + b.isbn + `","title":"` + b.title + `",` + b.spines + `}`
		status, out := postJSONEnvelope(t, ts, "/api/books", body)
		if status != 201 && status != 200 {
			t.Fatalf("create %s: status=%d %+v", b.title, status, out)
		}
		var bd struct {
			BookUUID string `json:"book_uuid"`
		}
		if err := json.Unmarshal(out.Data, &bd); err != nil {
			t.Fatalf("create %s: decode: %v", b.title, err)
		}
		// Set its location. The update endpoint persists the RAW payload (a
		// partial one would zero the spine dims), so re-send the title and
		// dims alongside the location; the force-override keeps the tall book
		// resting here too.
		upd := `{"book_uuid":"` + bd.BookUUID + `","title":"` + b.title + `","location":"` + label + `",` + b.spines + `,"force_fit_override":true}`
		status, out = postJSONEnvelope(t, ts, "/api/books/update", upd)
		if status != 200 {
			t.Fatalf("locate %s: status=%d %+v", b.title, status, out)
		}
		// Only the fitting book is checked in: it is a PRESENT resident, so
		// the ignore decision rules flag it. The tall book stays checked out.
		if b.title == "Fits" {
			// The check-in endpoint takes the container UUID (the update endpoint
			// above took the label) — the ignore rules key on the UUID.
			status, out = postJSONEnvelope(t, ts, "/api/books/checkin",
				`{"book_uuid":"`+bd.BookUUID+`","location":"`+containerUUID+`"}`)
			if status != 200 {
				t.Fatalf("check-in %s: status=%d %+v", b.title, status, out)
			}
			fits = bd.BookUUID
			// Store-confirm (as the user would after shelving): the check-in set
			// NeedsPlacement=true, so clear it for the book to rest "at home"
			// (out of the inbox) before any ignore the tests perform. The update
			// endpoint persists the RAW payload, so send the full book object.
			list := getJSONEnvelope(t, ts, "/api/books")
			var books []map[string]any
			if err := json.Unmarshal(list.Data, &books); err != nil {
				t.Fatalf("list books: %v", err)
			}
			for i := range books {
				if books[i]["book_uuid"] != bd.BookUUID {
					continue
				}
				books[i]["needs_placement"] = false
				payload, err := json.Marshal(books[i])
				if err != nil {
					t.Fatalf("store-confirm %s: marshal: %v", b.title, err)
				}
				status, out = postJSONEnvelope(t, ts, "/api/books/update", string(payload))
				if status != 200 {
					t.Fatalf("store-confirm %s: status=%d %+v", b.title, status, out)
				}
				break
			}
		} else {
			tooTall = bd.BookUUID
		}
	}
	return
}

func TestContainerConfigEndpoint(t *testing.T) {
	ts := newShelvesTestServer(t)
	containerUUID, _, _, _ := moveFixture(t, ts, 4, 4)

	// Span 2×3 fits within the fixture's 4×4 grid and round-trips.
	status, out := postJSONEnvelope(t, ts, "/api/containers/config",
		`{"container_uuid":"`+containerUUID+`","span_rows":2,"span_cols":3}`)
	if status != 200 || !out.Success {
		t.Fatalf("span config: status=%d %+v", status, out)
	}
	list := getJSONEnvelope(t, ts, "/api/containers")
	var cs []map[string]any
	if err := json.Unmarshal(list.Data, &cs); err != nil {
		t.Fatalf("decode containers: %v", err)
	}
	found := false
	for _, c := range cs {
		if c["container_uuid"] == containerUUID {
			found = true
			if c["span_rows"] != float64(2) || c["span_cols"] != float64(3) {
				t.Errorf("round-trip span = %v×%v, want 2×3", c["span_rows"], c["span_cols"])
			}
		}
	}
	if !found {
		t.Fatal("container missing from list")
	}

	// Ignoring a container with a resident: the 200 lists the flagged books.
	status, out = postJSONEnvelope(t, ts, "/api/containers/config",
		`{"container_uuid":"`+containerUUID+`","ignored":true}`)
	if status != 200 || !out.Success {
		t.Fatalf("ignore: status=%d %+v", status, out)
	}
}

func TestMoveBooksEndpoint(t *testing.T) {
	ts := newShelvesTestServer(t)
	containerUUID, _, fits, tooTall := moveFixture(t, ts, 1, 1)

	status, out := postJSONEnvelope(t, ts, "/api/books/move",
		`{"destination_container":"`+containerUUID+`","book_uuids":["`+fits+`","`+tooTall+`","no-such-uuid"]}`)
	if status != 200 || !out.Success {
		t.Fatalf("move: status=%d %+v", status, out)
	}
	var raw struct {
		Moved          []string `json:"moved"`
		FitFailures    []any    `json:"fit_failures"`
		SkippedMissing []string `json:"skipped_missing"`
	}
	if err := json.Unmarshal(out.Data, &raw); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if len(raw.Moved) != 1 || raw.Moved[0] != fits {
		t.Errorf("moved = %v, want [%s]", raw.Moved, fits)
	}
	if len(raw.FitFailures) != 1 {
		t.Errorf("fit_failures = %d entries, want 1 (the too-tall book)", len(raw.FitFailures))
	}
	if len(raw.SkippedMissing) != 0 {
		t.Errorf("skipped_missing = %v, want empty", raw.SkippedMissing)
	}
}

func TestMoveBooksEndpoint_IgnoredDestination(t *testing.T) {
	ts := newShelvesTestServer(t)
	containerUUID, _, fits, _ := moveFixture(t, ts, 1, 1)

	status, out := postJSONEnvelope(t, ts, "/api/containers/config",
		`{"container_uuid":"`+containerUUID+`","ignored":true}`)
	if status != 200 {
		t.Fatalf("ignore: status=%d %+v", status, out)
	}
	status, out = postJSONEnvelope(t, ts, "/api/books/move",
		`{"destination_container":"`+containerUUID+`","book_uuids":["`+fits+`"]}`)
	if status != 409 {
		t.Errorf("move to ignored container: status=%d, want 409 (%+v)", status, out)
	}
}

func TestMoveBooksEndpoint_Validation(t *testing.T) {
	ts := newShelvesTestServer(t)
	if status, _ := postJSONEnvelope(t, ts, "/api/books/move", `{"destination_container":"","book_uuids":["x"]}`); status != 400 {
		t.Errorf("missing destination: status=%d, want 400", status)
	}
	if status, _ := postJSONEnvelope(t, ts, "/api/books/move", `{"destination_container":"nope","book_uuids":[]}`); status != 400 {
		t.Errorf("empty book list: status=%d, want 400", status)
	}
	if status, _ := postJSONEnvelope(t, ts, "/api/books/move", `{"destination_container":"nope","book_uuids":["x"]}`); status != 404 {
		t.Errorf("unknown destination: status=%d, want 404", status)
	}
}

// The ignore action must also surface in the inbox: a flagged resident appears
// in /api/inbox/awaiting (NeedsPlacement), while a book whose home was turned
// off is still listed with NO location label (the ignored container is
// excluded from label enrichment).
func TestIgnoreSurfacesInInbox(t *testing.T) {
	ts := newShelvesTestServer(t)
	containerUUID, _, fits, _ := moveFixture(t, ts, 1, 1)

	// The fixture book is checked in and store-confirmed (NeedsPlacement=false,
	// home pointer set), so before the ignore the inbox is empty of it.
	inbox := getJSONEnvelope(t, ts, "/api/inbox/awaiting")
	var before []map[string]any
	_ = json.Unmarshal(inbox.Data, &before)
	seenBefore := func() int {
		n := 0
		for _, b := range before {
			if b["book_uuid"] == fits {
				n++
			}
		}
		return n
	}()
	if seenBefore != 0 {
		t.Fatalf("fixture book unexpectedly in the inbox before the ignore")
	}

	status, out := postJSONEnvelope(t, ts, "/api/containers/config",
		`{"container_uuid":"`+containerUUID+`","ignored":true}`)
	if status != 200 || !out.Success {
		t.Fatalf("ignore: status=%d %+v", status, out)
	}

	inbox = getJSONEnvelope(t, ts, "/api/inbox/awaiting")
	var after []map[string]any
	_ = json.Unmarshal(inbox.Data, &after)
	found := false
	for _, b := range after {
		if b["book_uuid"] == fits {
			found = true
			// The ignored container must not enrich a label for it.
			if loc, _ := b["location"].(string); loc != "" {
				t.Errorf("location label = %q, want empty (container ignored)", loc)
			}
		}
	}
	if !found {
		t.Fatal("flagged book missing from the inbox after the ignore")
	}
}

func TestUnshelveBooksEndpoint(t *testing.T) {
	ts := newShelvesTestServer(t)
	_, _, fits, tooTall := moveFixture(t, ts, 1, 1)

	status, out := postJSONEnvelope(t, ts, "/api/books/unshelve",
		`{"book_uuids":["`+fits+`","`+tooTall+`","no-such-uuid"]}`)
	if status != 200 || !out.Success {
		t.Fatalf("unshelve: status=%d %+v", status, out)
	}
	var raw struct {
		Unshelved           []string `json:"unshelved"`
		SkippedMissing      []string `json:"skipped_missing"`
		SkippedNotCheckedIn []string `json:"skipped_not_checked_in"`
	}
	if err := json.Unmarshal(out.Data, &raw); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if len(raw.Unshelved) != 1 || raw.Unshelved[0] != fits {
		t.Errorf("unshelved = %v, want [%s]", raw.Unshelved, fits)
	}
	// The checked-out book is skipped: a checked-out book's stale location is
	// not a "placement" to defer (flagging it needs-placement would be wrong).
	if len(raw.SkippedNotCheckedIn) != 1 || raw.SkippedNotCheckedIn[0] != tooTall {
		t.Errorf("skipped_not_checked_in = %v, want [%s]", raw.SkippedNotCheckedIn, tooTall)
	}
	if len(raw.SkippedMissing) != 0 {
		t.Errorf("skipped_missing = %v, want empty", raw.SkippedMissing)
	}

	// The unshelved book: location cleared, still checked in, flagged for
	// placement — and it now surfaces in the inbox.
	list := getJSONEnvelope(t, ts, "/api/books")
	var books []map[string]any
	if err := json.Unmarshal(list.Data, &books); err != nil {
		t.Fatalf("list books: %v", err)
	}
	seen := false
	for _, b := range books {
		if b["book_uuid"] != fits {
			continue
		}
		seen = true
		if loc, _ := b["last_location"].(string); loc != "" {
			t.Errorf("last_location = %q, want empty", loc)
		}
		if b["needs_placement"] != true {
			t.Errorf("needs_placement = %v, want true", b["needs_placement"])
		}
		if b["is_checked_in"] != true {
			t.Errorf("is_checked_in = %v, want true (unshelve keeps the book checked in)", b["is_checked_in"])
		}
	}
	if !seen {
		t.Fatal("fixture book missing from the book list")
	}

	inbox := getJSONEnvelope(t, ts, "/api/inbox/awaiting")
	var awaiting []map[string]any
	_ = json.Unmarshal(inbox.Data, &awaiting)
	found := false
	for _, b := range awaiting {
		if b["book_uuid"] == fits {
			found = true
		}
	}
	if !found {
		t.Error("unshelved book missing from the inbox awaiting list")
	}
}

func TestUnshelveBooksEndpoint_Validation(t *testing.T) {
	ts := newShelvesTestServer(t)
	if status, _ := postJSONEnvelope(t, ts, "/api/books/unshelve", `{"book_uuids":[]}`); status != 400 {
		t.Errorf("empty list: status=%d, want 400", status)
	}
	resp, err := http.Post(ts.URL+"/api/books/unshelve", "application/json", bytes.NewReader([]byte("not json")))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("invalid JSON: status=%d, want 400", resp.StatusCode)
	}
}
