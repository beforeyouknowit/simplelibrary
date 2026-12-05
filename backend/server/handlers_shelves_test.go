// Handler-level tests for the shelves domain's aggregate-arrange
// endpoint: the bulk canvas-position save behind the Shelves
// canvas' "Save Layout" toolbar action.
package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/models"
	"simplelibrary/server"
)

type apiResponse struct {
	Success bool            `json:"success"`
	Error   string          `json:"error"`
	Data    json.RawMessage `json:"data"`
}

func newShelvesTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	store := newTestStore(t)
	srv := server.NewHTTPServer(&simplelib.Config{}, store, nil, nil)
	ts := httptest.NewServer(srv.Mux())
	t.Cleanup(func() { ts.Close() })
	return ts
}

// postSaveLayout posts to /api/shelves/save-layout and decodes the envelope.
func postSaveLayout(t *testing.T, ts *httptest.Server, positions []map[string]any) (int, apiResponse) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"positions": positions})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	resp, err := http.Post(ts.URL+"/api/shelves/save-layout", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("POST save-layout: %v", err)
	}
	defer resp.Body.Close()
	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp.StatusCode, out
}

// seedTwoShelves creates two shelves in the test store and returns their UUIDs.
func seedTwoShelves(t *testing.T, srv *httptest.Server) (string, string) {
	t.Helper()
	// The handler test server owns its store internally; seed through the API
	// is not possible (no create-by-position endpoint), so use the grid
	// endpoint with distinct letters.
	for _, letter := range []string{"A", "C"} {
		payload := []byte(`{"letter":"` + letter + `","width":830,"height":1000,"depth":330,"grid_rows":1,"grid_columns":1,"container_width":400,"container_height":200}`)
		resp, err := http.Post(srv.URL+"/api/shelves/grid", "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatalf("POST grid %s: %v", letter, err)
		}
		resp.Body.Close()
		if resp.StatusCode != 201 { // created
			t.Fatalf("POST grid %s: status %d", letter, resp.StatusCode)
		}
	}
	resp, err := http.Get(srv.URL + "/api/shelves")
	if err != nil {
		t.Fatalf("GET shelves: %v", err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []models.Shelf `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode shelves: %v", err)
	}
	if len(list.Data) != 2 {
		t.Fatalf("seeded shelves = %d, want 2", len(list.Data))
	}
	return list.Data[0].ShelfUUID, list.Data[1].ShelfUUID
}

func TestSaveShelfLayout_PersistsPositions(t *testing.T) {
	ts := newShelvesTestServer(t)
	uuidA, uuidC := seedTwoShelves(t, ts)

	status, out := postSaveLayout(t, ts, []map[string]any{
		{"shelf_uuid": uuidA, "canvas_x": 120.5, "canvas_y": 340.25},
		{"shelf_uuid": uuidC, "canvas_x": 0, "canvas_y": 0}, // explicit clear
	})
	if status != 200 {
		t.Fatalf("status = %d, want 200 (success=%v error=%q)", status, out.Success, out.Error)
	}
	if !out.Success {
		t.Fatalf("success = false: %q", out.Error)
	}

	// Verify through the read path: the positions round-trip verbatim.
	resp, err := http.Get(ts.URL + "/api/shelves")
	if err != nil {
		t.Fatalf("GET shelves: %v", err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []models.Shelf `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode shelves: %v", err)
	}
	byUUID := map[string]models.Shelf{}
	for _, s := range list.Data {
		byUUID[s.ShelfUUID] = s
	}
	if got := byUUID[uuidA].CanvasX; got != 120.5 {
		t.Errorf("shelf A canvas_x = %v, want 120.5", got)
	}
	if got := byUUID[uuidA].CanvasY; got != 340.25 {
		t.Errorf("shelf A canvas_y = %v, want 340.25", got)
	}
	if got := byUUID[uuidC].CanvasX; got != 0 {
		t.Errorf("shelf C canvas_x = %v, want 0 (cleared)", got)
	}

	// The other fields must be untouched by a position save.
	if got := byUUID[uuidA].Width; got != 830 {
		t.Errorf("shelf A width = %v, want 830 (untouched)", got)
	}
}

// TestSaveShelfLayout_PersistsPhotoGeometry covers the reference-photo
// extension: photo_* are pointer-optional — present values
// persist, absent values leave the stored geometry untouched.
func TestSaveShelfLayout_PersistsPhotoGeometry(t *testing.T) {
	ts := newShelvesTestServer(t)
	uuidA, uuidC := seedTwoShelves(t, ts)

	// Save A's position WITH adjusted photo geometry; C's position without any
	// photo fields (the canvas sends photo_* only for adjusted photos).
	status, out := postSaveLayout(t, ts, []map[string]any{
		{"shelf_uuid": uuidA, "canvas_x": 5, "canvas_y": 6, "photo_x": -12.5, "photo_y": -3.7, "photo_w": 96.25, "photo_h": 27.8},
		{"shelf_uuid": uuidC, "canvas_x": 1, "canvas_y": 2},
	})
	if status != 200 || !out.Success {
		t.Fatalf("status=%d success=%v error=%q", status, out.Success, out.Error)
	}

	resp, err := http.Get(ts.URL + "/api/shelves")
	if err != nil {
		t.Fatalf("GET shelves: %v", err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []models.Shelf `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode shelves: %v", err)
	}
	byUUID := map[string]models.Shelf{}
	for _, s := range list.Data {
		byUUID[s.ShelfUUID] = s
	}

	a := byUUID[uuidA]
	if a.PhotoX != -12.5 || a.PhotoY != -3.7 || a.PhotoW != 96.25 || a.PhotoH != 27.8 {
		t.Errorf("shelf A photo geometry = (%v,%v,%v,%v), want (-12.5,-3.7,96.25,27.8)", a.PhotoX, a.PhotoY, a.PhotoW, a.PhotoH)
	}
	if c := byUUID[uuidC]; c.PhotoX != 0 || c.PhotoY != 0 || c.PhotoW != 0 || c.PhotoH != 0 {
		t.Errorf("shelf C photo geometry = (%v,%v,%v,%v), want zeros (absent fields untouched)", c.PhotoX, c.PhotoY, c.PhotoW, c.PhotoH)
	}

	// A subsequent position-only save must leave A's photo geometry intact
	// (nil = keep), while still moving the shelf.
	status, out = postSaveLayout(t, ts, []map[string]any{
		{"shelf_uuid": uuidA, "canvas_x": 77, "canvas_y": 88},
	})
	if status != 200 || !out.Success {
		t.Fatalf("second save: status=%d success=%v error=%q", status, out.Success, out.Error)
	}
	a = getShelfByUUID(t, ts, uuidA)
	if a.CanvasX != 77 || a.CanvasY != 88 {
		t.Errorf("shelf A canvas position = (%v,%v), want (77,88)", a.CanvasX, a.CanvasY)
	}
	if a.PhotoX != -12.5 || a.PhotoW != 96.25 {
		t.Errorf("shelf A photo geometry changed by position-only save: (%v,%v)", a.PhotoX, a.PhotoW)
	}
}

func TestSaveShelfLayout_PartialFailureReportsButSavesValidOnes(t *testing.T) {
	ts := newShelvesTestServer(t)
	uuidA, _ := seedTwoShelves(t, ts)

	status, out := postSaveLayout(t, ts, []map[string]any{
		{"shelf_uuid": uuidA, "canvas_x": 10, "canvas_y": 20},
		{"shelf_uuid": "does-not-exist", "canvas_x": 1, "canvas_y": 1},
	})
	if status != 500 {
		t.Fatalf("status = %d, want 500 (partial failure)", status)
	}
	if out.Success {
		t.Errorf("success = true on partial failure")
	}
	// The valid entry was still persisted.
	resp, err := http.Get(ts.URL + "/api/shelves")
	if err != nil {
		t.Fatalf("GET shelves: %v", err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []models.Shelf `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode shelves: %v", err)
	}
	for _, s := range list.Data {
		if s.ShelfUUID == uuidA {
			if s.CanvasX != 10 || s.CanvasY != 20 {
				t.Errorf("shelf A = (%v,%v), want (10,20)", s.CanvasX, s.CanvasY)
			}
		}
	}
}

func TestSaveShelfLayout_Validation(t *testing.T) {
	ts := newShelvesTestServer(t)

	// Empty positions → 400.
	status, out := postSaveLayout(t, ts, []map[string]any{})
	if status != 400 {
		t.Errorf("empty positions: status = %d, want 400 (error=%q)", status, out.Error)
	}

	// Non-POST → 405.
	resp, err := http.Get(ts.URL + "/api/shelves/save-layout")
	if err != nil {
		t.Fatalf("GET save-layout: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 405 {
		t.Errorf("GET save-layout: status = %d, want 405", resp.StatusCode)
	}

	// The store round-trip is exercised end-to-end above; keep a direct store
	// sanity check that (0,0) is the "no saved position" sentinel the
	// frontend's layout resolver relies on (omitempty drops it from JSON).
	store := newTestStore(t)
	shelf := &models.Shelf{ShelfUUID: "x", Letter: "Z"}
	if err := store.CreateShelf(context.Background(), shelf); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	got, err := store.GetShelfByUUID(context.Background(), "x")
	if err != nil {
		t.Fatalf("GetShelfByUUID: %v", err)
	}
	if got.CanvasX != 0 || got.CanvasY != 0 {
		t.Errorf("new shelf canvas position = (%v,%v), want (0,0)", got.CanvasX, got.CanvasY)
	}
}

// --- Edit Shelf: PATCH /api/shelves/:uuid + reference photo ---

func getShelfByUUID(t *testing.T, ts *httptest.Server, uuid string) models.Shelf {
	t.Helper()
	resp, err := http.Get(ts.URL + "/api/shelves")
	if err != nil {
		t.Fatalf("GET shelves: %v", err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []models.Shelf `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("decode shelves: %v", err)
	}
	for _, s := range list.Data {
		if s.ShelfUUID == uuid {
			return s
		}
	}
	t.Fatalf("shelf %s not found in list", uuid)
	return models.Shelf{}
}

func patchShelf(t *testing.T, ts *httptest.Server, uuid, body string) (int, apiResponse) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPatch, ts.URL+"/api/shelves/"+uuid, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PATCH: %v", err)
	}
	defer resp.Body.Close()
	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp.StatusCode, out
}

// TestCreateShelfGrid_Spans pins the wizard's drag-to-merge at the API
// level: the request's spans decode, the spanner is created with the span +
// union size, the covered cell gets no record, and the payload reports the
// actual container set.
func TestCreateShelfGrid_Spans(t *testing.T) {
	ts := newShelvesTestServer(t)

	payload := `{"letter":"T","description":"Span shelf","width":1200,"height":600,"depth":300,` +
		`"grid_rows":2,"grid_columns":4,"fill_order":"reading",` +
		`"container_width":300,"container_height":300,"container_depth":300,` +
		`"spans":[{"grid_row":0,"grid_column":0,"span_rows":1,"span_cols":2}]}`
	resp, err := http.Post(ts.URL+"/api/shelves/grid", "application/json", bytes.NewReader([]byte(payload)))
	if err != nil {
		t.Fatalf("POST grid: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	var out struct {
		Data struct {
			Shelf      models.Shelf       `json:"shelf"`
			Containers []models.Container `json:"containers"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Data.Containers) != 7 {
		t.Fatalf("%d containers, want 7 (one cell merged)", len(out.Data.Containers))
	}
	spanner := out.Data.Containers[0] // K-1 is the first record (origin of the span)
	if spanner.DisplayLabel != "T-1" || spanner.RowSpan() != 1 || spanner.ColSpan() != 2 {
		t.Errorf("first container = %s %dx%d, want T-1 1x2", spanner.DisplayLabel, spanner.RowSpan(), spanner.ColSpan())
	}
	if spanner.Width != 600 || spanner.Height != 300 {
		t.Errorf("spanner dims = %vx%v, want 600x300", spanner.Width, spanner.Height)
	}
	for _, c := range out.Data.Containers {
		if c.DisplayLabel == "T-2" {
			t.Error("T-2 (covered by the span) must not be in the payload")
		}
	}
}

// TestCreateShelfGrid_WizardPayloadContract pins the EXACT JSON shape the
// wizard sends — a near-miss worth pinning: the wizard once serialised `grid_col`
// while the struct tag was `grid_column`, so Go silently zeroed every
// column — two spans collided at (0,0) ("spans overlap"), and a SINGLE span
// would have "succeeded" in the wrong place with no error. This test decodes
// the real payload (two spans, depth-only, zero container W/H, one disabled
// cell) and asserts the spans land in their real columns and the disabled
// cell's record is Ignored.
func TestCreateShelfGrid_WizardPayloadContract(t *testing.T) {
	ts := newShelvesTestServer(t)

	payload := `{"letter":"S","description":"Contract shelf","width":1200,"height":900,"depth":300,` +
		`"grid_rows":3,"grid_columns":2,"fill_order":"reading","uniformity":"all-different",` +
		`"container_width":0,"container_height":0,"container_depth":300,"fill_colour":"#F5F5F5",` +
		`"spans":[{"grid_row":0,"grid_column":0,"span_rows":1,"span_cols":2},{"grid_row":2,"grid_column":0,"span_rows":1,"span_cols":2}],` +
		`"container_dims":[],` +
		`"ignored_cells":[{"grid_row":1,"grid_column":1}]}`
	resp, err := http.Post(ts.URL+"/api/shelves/grid", "application/json", bytes.NewReader([]byte(payload)))
	if err != nil {
		t.Fatalf("POST grid: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("status = %d, want 201 (two non-overlapping spans)", resp.StatusCode)
	}
	var out struct {
		Data struct {
			Shelf      models.Shelf       `json:"shelf"`
			Containers []models.Container `json:"containers"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// 3×2 grid, both row-pairs merged → 1 + 2 + 1 = 4 records.
	if len(out.Data.Containers) != 4 {
		t.Fatalf("%d containers, want 4", len(out.Data.Containers))
	}
	var spanRows []int
	for _, c := range out.Data.Containers {
		if c.ColSpan() == 2 && c.GridColumn != 0 {
			t.Errorf("spanner %s: grid_column = %d, want 0 (a zeroed decode would land every span in column 0)", c.DisplayLabel, c.GridColumn)
		}
		if c.RowSpan() == 1 && c.ColSpan() == 2 {
			spanRows = append(spanRows, c.GridRow)
		}
	}
	if len(spanRows) != 2 || spanRows[0] != 0 || spanRows[1] != 2 {
		t.Errorf("span rows = %v, want [0 2] (the two merged pairs in their real rows)", spanRows)
	}
	// The disabled cell (1,1) = S-4 in reading order: its record is created
	// Ignored=true, and nothing else is.
	for _, c := range out.Data.Containers {
		if c.DisplayLabel == "S-4" && !c.Ignored {
			t.Error("S-4 (the disabled cell) must be Ignored=true")
		}
		if c.DisplayLabel != "S-4" && c.Ignored {
			t.Errorf("%s must not be ignored (only S-4 is disabled)", c.DisplayLabel)
		}
	}
}

// TestCreateShelfGrid_SpanValidationErrors pins the 400 mapping: an
// out-of-bounds span and an out-of-bounds dimension override are user-input
// errors (400), not server faults (500).
func TestCreateShelfGrid_SpanValidationErrors(t *testing.T) {
	ts := newShelvesTestServer(t)

	post := func(body string) int {
		t.Helper()
		resp, err := http.Post(ts.URL+"/api/shelves/grid", "application/json", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatalf("POST grid: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}

	if status := post(`{"letter":"U","grid_rows":2,"grid_columns":2,"spans":[{"grid_row":0,"grid_column":0,"span_rows":1,"span_cols":3}]}`); status != 400 {
		t.Errorf("out-of-bounds span: status = %d, want 400", status)
	}
	if status := post(`{"letter":"U","grid_rows":2,"grid_columns":2,"container_dims":[{"grid_row":9,"grid_column":0,"width":400}]}`); status != 400 {
		t.Errorf("out-of-bounds override: status = %d, want 400", status)
	}
}

// TestUpdateShelfPATCH covers the Edit Shelf modal's save: omitted fields keep
// their values, letter collisions 409, bad hex 400, unknown shelf 404.
func TestUpdateShelfPATCH(t *testing.T) {
	ts := newShelvesTestServer(t)
	uuidA, uuidC := seedTwoShelves(t, ts)

	// Description-only patch: everything else preserved.
	status, out := patchShelf(t, ts, uuidA, `{"description":"Brown Bekant Den"}`)
	if status != 200 || !out.Success {
		t.Fatalf("PATCH description: status %d, %+v", status, out)
	}
	s := getShelfByUUID(t, ts, uuidA)
	if s.Description != "Brown Bekant Den" || s.Letter != "A" || s.Width != 830 {
		t.Errorf("partial patch corrupted fields: %+v", s)
	}

	// Letter collision → 409 (C is taken).
	status, out = patchShelf(t, ts, uuidA, `{"letter":"C"}`)
	if status != 409 {
		t.Errorf("PATCH letter=C: status %d, want 409 (%s)", status, out.Error)
	}

	// Bad colour → 400.
	status, out = patchShelf(t, ts, uuidA, `{"fill_colour":"not-a-colour"}`)
	if status != 400 {
		t.Errorf("PATCH bad colour: status %d, want 400", status)
	}

	// Free letter → 200.
	status, _ = patchShelf(t, ts, uuidA, `{"letter":"G"}`)
	if status != 200 {
		t.Errorf("PATCH letter=G: status %d, want 200", status)
	}

	// Unknown shelf → 404.
	status, _ = patchShelf(t, ts, "no-such-uuid", `{"description":"x"}`)
	if status != 404 {
		t.Errorf("PATCH unknown: status %d, want 404", status)
	}

	_ = uuidC
}

// TestShelfPhotoUploadDeleteRoundTrip verifies the new photo pipeline: the
// human-readable filename (letter-description.ext), the format gate, static
// serving, and the delete clearing URL + file.
func TestShelfPhotoUploadDeleteRoundTrip(t *testing.T) {
	// The photo handler writes relative to the working directory — redirect
	// it into the test's temp dir (go.mod is 1.23: no t.Chdir).
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { os.Chdir(orig) })

	ts := newShelvesTestServer(t)
	_, uuidC := seedTwoShelves(t, ts)
	status, _ := patchShelf(t, ts, uuidC, `{"description":"Brown Bekant Den"}`)
	if status != 200 {
		t.Fatalf("seed description: %d", status)
	}

	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

	upload := func(t *testing.T, name string, content []byte) (int, apiResponse) {
		t.Helper()
		var buf bytes.Buffer
		mr := multipart.NewWriter(&buf)
		f, err := mr.CreateFormField("shelf_uuid")
		if err != nil {
			t.Fatalf("form field: %v", err)
		}
		f.Write([]byte(uuidC))
		ff, err := mr.CreateFormFile("image", name)
		if err != nil {
			t.Fatalf("form file: %v", err)
		}
		ff.Write(content)
		if err := mr.Close(); err != nil {
			t.Fatalf("close multipart: %v", err)
		}
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/shelves/image", io.NopCloser(&buf))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "multipart/form-data; boundary="+mr.Boundary())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		defer resp.Body.Close()
		var out apiResponse
		json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// Disallowed format → 400.
	if status, out := upload(t, "shot.gif", []byte{1, 2, 3}); status != 400 {
		t.Errorf("gif upload: status %d, want 400 (%s)", status, out.Error)
	}

	// PNG → 200 with the human-readable name.
	status, out := upload(t, "C-Brown-Bekant-Den.png", png)
	if status != 200 {
		t.Fatalf("png upload: status %d (%s)", status, out.Error)
	}
	var photo struct {
		ImageURL string `json:"image_url"`
	}
	json.Unmarshal(out.Data, &photo)
	if photo.ImageURL != "/shelf-photos/C-Brown-Bekant-Den.png" {
		t.Errorf("image_url = %q, want /shelf-photos/C-Brown-Bekant-Den.png", photo.ImageURL)
	}
	if _, err := os.Stat("shelf-photos/C-Brown-Bekant-Den.png"); err != nil {
		t.Errorf("photo file missing on disk: %v", err)
	}

	// Static serving.
	resp, err := http.Get(ts.URL + "/shelf-photos/C-Brown-Bekant-Den.png")
	if err != nil {
		t.Fatalf("GET photo: %v", err)
	}
	if resp.StatusCode != 200 {
		t.Errorf("GET photo: status %d, want 200", resp.StatusCode)
	}

	// Delete → file gone + URL cleared.
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/shelves/"+uuidC+"/photo", nil)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete photo: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Fatalf("delete photo: status %d", resp2.StatusCode)
	}
	if _, err := os.Stat("shelf-photos/C-Brown-Bekant-Den.png"); !os.IsNotExist(err) {
		t.Errorf("photo file still present after delete")
	}
	s := getShelfByUUID(t, ts, uuidC)
	if s.ImageURL != "" {
		t.Errorf("image_url = %q after delete, want empty", s.ImageURL)
	}
}

// TestShelfPhotoRenameFollowsLetter verifies Stage 2 of the rename feature:
// changing a shelf's letter re-points its stored reference photo at the new
// letter-convention filename (the file moves on disk and ImageURL is updated).
func TestShelfPhotoRenameFollowsLetter(t *testing.T) {
	// The photo handler writes relative to the working directory — redirect it
	// into the test's temp dir (go.mod is 1.23: no t.Chdir).
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { os.Chdir(orig) })

	ts := newShelvesTestServer(t)
	_, uuidC := seedTwoShelves(t, ts)

	if status, _ := patchShelf(t, ts, uuidC, `{"description":"Brown Bekant Den"}`); status != 200 {
		t.Fatalf("seed description: %d", status)
	}

	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")
	var buf bytes.Buffer
	mr := multipart.NewWriter(&buf)
	if f, err := mr.CreateFormField("shelf_uuid"); err != nil {
		t.Fatalf("form field: %v", err)
	} else {
		f.Write([]byte(uuidC))
	}
	if ff, err := mr.CreateFormFile("image", "photo.png"); err != nil {
		t.Fatalf("form file: %v", err)
	} else {
		ff.Write(png)
	}
	if err := mr.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/shelves/image", io.NopCloser(&buf))
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+mr.Boundary())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("upload: status %d", resp.StatusCode)
	}

	s := getShelfByUUID(t, ts, uuidC)
	if s.ImageURL != "/shelf-photos/C-Brown-Bekant-Den.png" {
		t.Fatalf("image_url before rename = %q, want /shelf-photos/C-Brown-Bekant-Den.png", s.ImageURL)
	}

	// Rename C → B (B is free; A is taken).
	if status, _ := patchShelf(t, ts, uuidC, `{"letter":"B"}`); status != 200 {
		t.Fatalf("rename C→B: %d", status)
	}
	s = getShelfByUUID(t, ts, uuidC)
	if s.ImageURL != "/shelf-photos/B-Brown-Bekant-Den.png" {
		t.Errorf("image_url after rename = %q, want /shelf-photos/B-Brown-Bekant-Den.png", s.ImageURL)
	}
	if _, err := os.Stat("shelf-photos/B-Brown-Bekant-Den.png"); err != nil {
		t.Errorf("renamed photo file missing: %v", err)
	}
	if _, err := os.Stat("shelf-photos/C-Brown-Bekant-Den.png"); !os.IsNotExist(err) {
		t.Errorf("old photo file still present after rename")
	}
}

// TestDuplicateShelfEndpoint covers the duplicate route
// POST /api/shelves/{uuid}/duplicate: the non-duplicate-POST 405 guard, the
// not-found 404, and the success shape (new letter, fresh containers, no photo).
func TestDuplicateShelfEndpoint(t *testing.T) {
	ts := newShelvesTestServer(t)

	body := `{"letter":"A","description":"source","width":1200,"height":2000,"depth":350,"grid_rows":2,"grid_columns":2,"fill_order":"reading","container_width":300,"container_height":250,"container_depth":300,"fill_colour":"#123456"}`
	resp, err := http.Post(ts.URL+"/api/shelves/grid", "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("create grid: %v", err)
	}
	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("create grid: status %d (success=%v err=%q)", resp.StatusCode, out.Success, out.Error)
	}
	var seeded struct {
		Shelf struct {
			ShelfUUID string `json:"shelf_uuid"`
			Letter    string `json:"letter"`
		} `json:"shelf"`
		Containers []map[string]any `json:"containers"`
	}
	if err := json.Unmarshal(out.Data, &seeded); err != nil {
		t.Fatalf("decode seed data: %v", err)
	}
	if seeded.Shelf.ShelfUUID == "" || seeded.Shelf.Letter != "A" || len(seeded.Containers) != 4 {
		t.Fatalf("bad seed: %+v (containers=%d)", seeded.Shelf, len(seeded.Containers))
	}

	// 405: a POST that is not the /duplicate sub-path.
	resp2, err := http.Post(ts.URL+"/api/shelves/some-junk", "application/json", bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("POST junk: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 405 {
		t.Errorf("POST /api/shelves/some-junk status = %d, want 405", resp2.StatusCode)
	}

	// 404: an unknown shelf UUID.
	resp3, err := http.Post(ts.URL+"/api/shelves/00000000-0000-0000-0000-000000000000/duplicate", "application/json", bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("POST unknown duplicate: %v", err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != 404 {
		t.Errorf("duplicate of unknown shelf: status = %d, want 404", resp3.StatusCode)
	}

	// 201: the success path.
	resp4, err := http.Post(ts.URL+"/api/shelves/"+seeded.Shelf.ShelfUUID+"/duplicate", "application/json", bytes.NewReader(nil))
	if err != nil {
		t.Fatalf("POST duplicate: %v", err)
	}
	var out4 apiResponse
	if err := json.NewDecoder(resp4.Body).Decode(&out4); err != nil {
		t.Fatalf("decode duplicate: %v", err)
	}
	resp4.Body.Close()
	if resp4.StatusCode != 201 {
		t.Fatalf("duplicate: status %d (success=%v err=%q)", resp4.StatusCode, out4.Success, out4.Error)
	}
	var dup struct {
		Shelf struct {
			ShelfUUID string `json:"shelf_uuid"`
			Letter    string `json:"letter"`
			ImageURL  string `json:"image_url"`
		} `json:"shelf"`
		Containers []map[string]any `json:"containers"`
	}
	if err := json.Unmarshal(out4.Data, &dup); err != nil {
		t.Fatalf("decode duplicate data: %v", err)
	}
	if dup.Shelf.Letter != "B" {
		t.Errorf("duplicate letter = %q, want B", dup.Shelf.Letter)
	}
	if dup.Shelf.ShelfUUID == seeded.Shelf.ShelfUUID {
		t.Error("duplicate reused the source shelf UUID")
	}
	if dup.Shelf.ImageURL != "" {
		t.Errorf("duplicate image_url = %q, want empty (no photo copy)", dup.Shelf.ImageURL)
	}
	if len(dup.Containers) != 4 {
		t.Errorf("duplicate containers = %d, want 4", len(dup.Containers))
	}

	// The shelf list now carries both.
	resp5, err := http.Get(ts.URL + "/api/shelves")
	if err != nil {
		t.Fatalf("GET shelves: %v", err)
	}
	var list struct {
		Success bool             `json:"success"`
		Data    []map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp5.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	resp5.Body.Close()
	if len(list.Data) != 2 {
		t.Errorf("shelf list = %d shelves, want 2", len(list.Data))
	}
}
