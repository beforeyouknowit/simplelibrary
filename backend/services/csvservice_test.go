// Tests for the CSV module (services.CSVService): the sectioned system-config
// round-trip (export → import → re-read), the span / canvas / adjustment
// fields of ConfigCSVVersion 2, the version marker + delta tolerance (v1
// files, future versions), and the name-based column mapping.
package services_test

import (
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

func floatPtr(f float64) *float64 { return &f }

// newImportStore returns a second, EMPTY temporary store to import into.
// (Each newTestStore call gets its own t.TempDir() database.)
func newImportStore(t *testing.T) database.Store {
	t.Helper()
	return newTestStore(t)
}

// readAllCSV parses a full CSV document into records (variable field counts,
// mirroring the production reader setup in handlers_importexport.go).
func readAllCSV(t *testing.T, data string) [][]string {
	t.Helper()
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = -1
	var records [][]string
	for {
		rec, err := reader.Read()
		if err == io.EOF {
			return records
		}
		if err != nil {
			t.Fatalf("read csv: %v", err)
		}
		records = append(records, rec)
	}
}

// headerIndex maps a header row to normalized (trimmed, lowercased) column
// names — the same normalization the importer uses.
func headerIndex(t *testing.T, row []string) map[string]int {
	t.Helper()
	idx := make(map[string]int, len(row))
	for i, col := range row {
		idx[strings.TrimSpace(strings.ToLower(col))] = i
	}
	return idx
}

// field fetches a record value by (normalized) column name.
func field(t *testing.T, idx map[string]int, rec []string, name string) string {
	t.Helper()
	i, ok := idx[name]
	if !ok {
		t.Fatalf("column %q not in header", name)
	}
	if i >= len(rec) {
		t.Fatalf("record shorter than column %q (%d fields)", name, len(rec))
	}
	return rec[i]
}

// sectionRecords returns (headerIndex, dataRows) for a named CSV section.
func sectionRecords(t *testing.T, records [][]string, section string) (map[string]int, [][]string) {
	t.Helper()
	var header []string
	var rows [][]string
	current := ""
	for _, rec := range records {
		if len(rec) >= 2 && strings.TrimSpace(strings.ToLower(rec[0])) == "section" {
			current = strings.TrimSpace(strings.ToLower(rec[1]))
			continue
		}
		if current != section {
			continue
		}
		if header == nil {
			header = rec
			continue
		}
		rows = append(rows, rec)
	}
	if header == nil {
		t.Fatalf("section %q not found in CSV", section)
	}
	return headerIndex(t, header), rows
}

// configFixture builds the canonical round-trip fixture in a store:
// a 2x2 shelf with a 2x2 spanner (union dims, canvas rect, adjusted rect),
// three absorbed cells, an un-adjusted container, plus an LED controller +
// mapping and library settings.
func configFixture(t *testing.T, store database.Store) {
	t.Helper()

	sh := &models.Shelf{
		ShelfUUID:   "shelf-s",
		Letter:      "S",
		Description: "Round-trip fixture shelf",
		Width:       800, Height: 800, Depth: 300,
		FillColour: "#123456",
		ImageURL:   "/shelf-photos/S-round-trip.png",
		PhotoX:     10, PhotoY: 20, PhotoW: 100.5, PhotoH: 200.25,
		GridRows: 2, GridColumns: 2,
		FillOrder:       "reading",
		ContainerWidth:  400,
		ContainerHeight: 400,
		ContainerDepth:  300,
	}
	if err := store.CreateShelf(ctx, sh); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}

	mk := func(uuid, label string, row, col int, extra func(*models.Container)) {
		c := &models.Container{
			ContainerUUID:  uuid,
			BelongsToShelf: sh.ShelfUUID,
			GridRow:        row,
			GridColumn:     col,
			DisplayLabel:   label,
			Width:          400, Height: 400, Depth: 300,
		}
		if extra != nil {
			extra(c)
		}
		if err := store.CreateContainer(ctx, c); err != nil {
			t.Fatalf("CreateContainer(%s): %v", label, err)
		}
	}

	// The 2x2 spanner: union bounding-box dims + a saved canvas rect + a
	// user canvas adjustment.
	mk("c-s1", "S-1", 0, 0, func(c *models.Container) {
		c.SpanRows = ptr(2)
		c.SpanCols = ptr(2)
		c.Width, c.Height = 800, 800 // the union of the covered 2x2 cells
		c.CanvasX, c.CanvasY, c.CanvasW, c.CanvasH = 0, 0, 120.5, 120.5
		c.AdjustedWidthMM = floatPtr(780.25)
		c.AdjustedHeightMM = floatPtr(790)
		c.AdjustedXMM = floatPtr(5.5)
		c.AdjustedYMM = floatPtr(0)
	})
	// Absorbed cells: ignored + ghosted, linked to the spanner.
	for i, pos := range [][2]int{{0, 1}, {1, 0}, {1, 1}} {
		mk("c-s"+string(rune('2'+i)), "S-"+string(rune('2'+i)), pos[0], pos[1], func(c *models.Container) {
			c.Ignored = true
			c.SpannedBy = "c-s1"
		})
	}

	ctrl := &models.LEDController{
		ControllerUUID: "ctrl-1",
		Name:           "Fixture Controller",
		AvahiName:      "fixture.local",
		LANURL:         "http://192.0.2.50:8081",
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
		Connected:      true,
		PixelCount:     50,
		Configured:     true,
		ConfirmedOutputs: []models.WLEDOutputBinding{
			{Index: 1, Label: "Fixture strip", PixelStart: 0, PixelEnd: 9},
		},
	}
	if err := store.CreateLEDController(ctx, ctrl); err != nil {
		t.Fatalf("CreateLEDController: %v", err)
	}

	mapping := &models.LEDMapping{
		MappingUUID:        "map-1",
		BelongsToContainer: "c-s1",
		ControllerUUID:     "ctrl-1",
		PixelStart:         0,
		PixelEnd:           9,
		Output:             1,
		Position:           "top",
		Layout:             "left",
		OrderIndex:         0,
		PixelPitchMM:       3.2,
		StripWidthMM:       10,
		StripHeightMM:      5,
		MountOffsetX:       5.5,
		MountOffsetY:       0,
	}
	if err := store.CreateLEDMapping(ctx, mapping); err != nil {
		t.Fatalf("CreateLEDMapping: %v", err)
	}

	cfg, err := store.GetLibraryConfig(ctx)
	if err != nil {
		cfg = &models.LibraryConfig{}
	}
	cfg.LibraryName = "Round Trip Library"
	cfg.Timezone = "America/Vancouver"
	cfg.SetupComplete = true
	cfg.SortBy = "title"
	// The expanded settings columns: deliberately non-default values, so a
	// round trip that drops or zeroes any of them fails the assertions.
	cfg.FitClearanceThresholdPct = 25
	cfg.OverflowRemovalMode = "present-first"
	cfg.CheckInAutoNavigate = true
	cfg.SpineDisplay = "all"
	if err := store.SaveLibraryConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveLibraryConfig: %v", err)
	}
	wledMDNS := false // deliberately non-default: a round trip that drops the column reads nil
	if err := store.SaveWLEDSettings(ctx, &models.WLEDSettings{
		ID: 1, GlobalBrightness: 200,
		HighlightColorLocate: "#00FF99", HighlightColorReturn: "#3366CC",
		HighlightDuration: 25, StatusColorMissing: "#990033", StatusColorOverride: "#663399",
		MDNSEnabled: &wledMDNS,
	}); err != nil {
		t.Fatalf("SaveWLEDSettings: %v", err)
	}
}

func newCSVService(t *testing.T, store database.Store) *services.CSVService {
	t.Helper()
	return services.NewCSVService(store)
}

// TestExportConfigCSV_VersionMarkerAndColumns pins the current export shape:
// the leading version row, and the new span / canvas / adjustment /
// presentation columns in both data sections.
func TestExportConfigCSV_VersionMarkerAndColumns(t *testing.T) {
	store := newTestStore(t)
	configFixture(t, store)

	data, err := newCSVService(t, store).ExportConfigCSV(ctx)
	if err != nil {
		t.Fatalf("ExportConfigCSV: %v", err)
	}
	records := readAllCSV(t, data)

	if len(records) < 2 {
		t.Fatalf("expected at least a version row + sections, got %d records", len(records))
	}
	if records[0][0] != "simplelibrary_csv_version" || records[0][1] != strconv.Itoa(services.ConfigCSVVersion) {
		t.Errorf("version row = %v, want [simplelibrary_csv_version %d]", records[0], services.ConfigCSVVersion)
	}

	shIdx, shRows := sectionRecords(t, records, "shelves")
	for _, col := range []string{"fill_colour", "image_url", "photo_x", "photo_y", "photo_w", "photo_h"} {
		if _, ok := shIdx[col]; !ok {
			t.Errorf("shelves header missing %q", col)
		}
	}
	if len(shRows) != 1 {
		t.Fatalf("shelves rows = %d, want 1", len(shRows))
	}
	row := shRows[0]
	if got := field(t, shIdx, row, "fill_colour"); got != "#123456" {
		t.Errorf("fill_colour = %q, want #123456", got)
	}
	if got := field(t, shIdx, row, "image_url"); got != "/shelf-photos/S-round-trip.png" {
		t.Errorf("image_url = %q", got)
	}
	if got := field(t, shIdx, row, "photo_w"); got != "100.50" {
		t.Errorf("photo_w = %q, want 100.50", got)
	}

	cIdx, cRows := sectionRecords(t, records, "containers")
	for _, col := range []string{"span_rows", "span_cols", "spanned_by", "canvas_x", "canvas_y", "canvas_w", "canvas_h", "adjusted_width_mm", "adjusted_height_mm", "adjusted_x_mm", "adjusted_y_mm"} {
		if _, ok := cIdx[col]; !ok {
			t.Errorf("containers header missing %q", col)
		}
	}
	if len(cRows) != 4 {
		t.Fatalf("containers rows = %d, want 4", len(cRows))
	}
	byUUID := map[string][]string{}
	for _, r := range cRows {
		byUUID[field(t, cIdx, r, "container_uuid")] = r
	}
	s1 := byUUID["c-s1"]
	if got := field(t, cIdx, s1, "span_rows"); got != "2" {
		t.Errorf("spanner span_rows = %q, want 2", got)
	}
	if got := field(t, cIdx, s1, "span_cols"); got != "2" {
		t.Errorf("spanner span_cols = %q, want 2", got)
	}
	if got := field(t, cIdx, s1, "spanned_by"); got != "" {
		t.Errorf("spanner spanned_by = %q, want empty", got)
	}
	if got := field(t, cIdx, s1, "adjusted_width_mm"); got != "780.25" {
		t.Errorf("spanner adjusted_width_mm = %q, want 780.25", got)
	}
	if got := field(t, cIdx, s1, "canvas_w"); got != "120.50" {
		t.Errorf("spanner canvas_w = %q, want 120.50", got)
	}
	s2 := byUUID["c-s2"]
	if got := field(t, cIdx, s2, "span_rows"); got != "" {
		t.Errorf("absorbed span_rows = %q, want empty (nil)", got)
	}
	if got := field(t, cIdx, s2, "spanned_by"); got != "c-s1" {
		t.Errorf("absorbed spanned_by = %q, want c-s1", got)
	}
	if got := field(t, cIdx, s2, "ignored"); got != "true" {
		t.Errorf("absorbed ignored = %q, want true", got)
	}

	mIdx, mRows := sectionRecords(t, records, "led_mappings")
	for _, col := range []string{"output", "position", "pixel_pitch_mm", "strip_width_mm", "mount_offset_x", "mount_offset_y"} {
		if _, ok := mIdx[col]; !ok {
			t.Errorf("led_mappings header missing %q", col)
		}
	}
	if len(mRows) != 1 {
		t.Fatalf("led_mappings rows = %d, want 1", len(mRows))
	}
	if got := field(t, mIdx, mRows[0], "position"); got != "top" {
		t.Errorf("mapping position = %q, want top", got)
	}

	ctrlIdx, ctrlRows := sectionRecords(t, records, "led_controllers")
	for _, col := range []string{"controller_type", "configured", "confirmed_outputs"} {
		if _, ok := ctrlIdx[col]; !ok {
			t.Errorf("led_controllers header missing %q", col)
		}
	}
	if len(ctrlRows) != 1 {
		t.Fatalf("led_controllers rows = %d, want 1", len(ctrlRows))
	}
	if got := field(t, ctrlIdx, ctrlRows[0], "controller_type"); got != "wled" {
		t.Errorf("controller_type = %q, want wled", got)
	}

	sIdx, sRows := sectionRecords(t, records, "settings")
	if _, ok := sIdx["mdns_enabled"]; !ok {
		t.Errorf("settings header missing mdns_enabled")
	}
	if len(sRows) == 1 {
		if got := field(t, sIdx, sRows[0], "mdns_enabled"); got != "false" {
			t.Errorf("mdns_enabled = %q, want false", got)
		}
	}
}

// TestConfigRoundTrip_SpanStructure is the core regression: a spanned shelf
// must survive export → import with its span, its absorbed cells, and its
// union dimensions intact.
func TestConfigRoundTrip_SpanStructure(t *testing.T) {
	storeA := newTestStore(t)
	configFixture(t, storeA)

	data, err := newCSVService(t, storeA).ExportConfigCSV(ctx)
	if err != nil {
		t.Fatalf("ExportConfigCSV: %v", err)
	}

	storeB := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = -1
	result, err := newCSVService(t, storeB).ImportConfig(ctx, reader)
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if result.CSVVersion != services.ConfigCSVVersion {
		t.Errorf("result.CSVVersion = %d, want %d", result.CSVVersion, services.ConfigCSVVersion)
	}
	if result.ShelvesImported != 1 {
		t.Errorf("ShelvesImported = %d, want 1", result.ShelvesImported)
	}
	if result.ContainersImported != 4 {
		t.Errorf("ContainersImported = %d, want 4", result.ContainersImported)
	}
	if len(result.Errors) > 0 {
		t.Errorf("unexpected import errors: %v", result.Errors)
	}

	shelf, err := storeB.GetShelfByUUID(ctx, "shelf-s")
	if err != nil {
		t.Fatalf("re-read shelf: %v", err)
	}
	if shelf.FillColour != "#123456" {
		t.Errorf("shelf FillColour = %q, want #123456", shelf.FillColour)
	}
	if shelf.ImageURL != "/shelf-photos/S-round-trip.png" {
		t.Errorf("shelf ImageURL = %q", shelf.ImageURL)
	}
	if shelf.PhotoW != 100.5 || shelf.PhotoH != 200.25 {
		t.Errorf("shelf photo geometry = %vx%v, want 100.5x200.25", shelf.PhotoW, shelf.PhotoH)
	}

	spanner, err := storeB.GetContainerByUUID(ctx, "c-s1")
	if err != nil {
		t.Fatalf("re-read spanner: %v", err)
	}
	if spanner.RowSpan() != 2 || spanner.ColSpan() != 2 {
		t.Errorf("spanner span = %dx%d, want 2x2", spanner.RowSpan(), spanner.ColSpan())
	}
	if spanner.Width != 800 || spanner.Height != 800 {
		t.Errorf("spanner union dims = %vx%v, want 800x800", spanner.Width, spanner.Height)
	}
	for _, uuid := range []string{"c-s2", "c-s3", "c-s4"} {
		c, err := storeB.GetContainerByUUID(ctx, uuid)
		if err != nil {
			t.Fatalf("re-read %s: %v", uuid, err)
		}
		if !c.Ignored {
			t.Errorf("%s: want ignored (absorbed)", uuid)
		}
		if c.SpannedBy != "c-s1" {
			t.Errorf("%s: SpannedBy = %q, want c-s1", uuid, c.SpannedBy)
		}
	}
}

// TestConfigRoundTrip_AdjustedAndCanvas pins the user's canvas state:
// adjusted (virtual) dims + position and the saved canvas rect travel through
// the round-trip, and un-adjusted containers stay un-adjusted (nil, not 0).
func TestConfigRoundTrip_AdjustedAndCanvas(t *testing.T) {
	storeA := newTestStore(t)
	configFixture(t, storeA)

	data, err := newCSVService(t, storeA).ExportConfigCSV(ctx)
	if err != nil {
		t.Fatalf("ExportConfigCSV: %v", err)
	}

	storeB := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = -1
	if _, err := newCSVService(t, storeB).ImportConfig(ctx, reader); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}

	s1, err := storeB.GetContainerByUUID(ctx, "c-s1")
	if err != nil {
		t.Fatalf("re-read c-s1: %v", err)
	}
	if s1.AdjustedWidthMM == nil || *s1.AdjustedWidthMM != 780.25 {
		t.Errorf("AdjustedWidthMM = %v, want 780.25", s1.AdjustedWidthMM)
	}
	if s1.AdjustedHeightMM == nil || *s1.AdjustedHeightMM != 790 {
		t.Errorf("AdjustedHeightMM = %v, want 790", s1.AdjustedHeightMM)
	}
	if s1.AdjustedXMM == nil || *s1.AdjustedXMM != 5.5 {
		t.Errorf("AdjustedXMM = %v, want 5.5", s1.AdjustedXMM)
	}
	if s1.CanvasW != 120.5 || s1.CanvasH != 120.5 {
		t.Errorf("canvas rect = %vx%v, want 120.5x120.5", s1.CanvasW, s1.CanvasH)
	}
	if !s1.IsAdjusted() {
		t.Error("IsAdjusted() = false after round-trip, want true")
	}

	// An absorbed (never adjusted) container must stay nil — not 0.
	s2, err := storeB.GetContainerByUUID(ctx, "c-s2")
	if err != nil {
		t.Fatalf("re-read c-s2: %v", err)
	}
	if s2.AdjustedWidthMM != nil || s2.AdjustedHeightMM != nil {
		t.Errorf("c-s2 adjusted = %v/%v, want nil/nil", s2.AdjustedWidthMM, s2.AdjustedHeightMM)
	}
	if s2.IsAdjusted() {
		t.Error("c-s2 IsAdjusted() = true, want false")
	}
}

// TestImportConfig_V1DeltaTolerance: a v1 file (no version marker, the old
// 13/11-column headers) must import cleanly, with the new fields at their
// zero/nil values.
func TestImportConfig_V1DeltaTolerance(t *testing.T) {
	v1 := strings.Join([]string{
		"section,shelves",
		"shelf_uuid,letter,description,width_mm,height_mm,depth_mm,ignored,grid_rows,grid_columns,fill_order,container_width_mm,container_height_mm,container_depth_mm",
		"shelf-old,A,Old shelf,800,1000,300,false,2,2,reading,400,500,300",
		"section,containers",
		"container_uuid,belongs_to_shelf,grid_row,grid_column,display_label,description,width_mm,height_mm,depth_mm,diagonal_edge_json,ignored",
		"c-old1,shelf-old,0,0,A-1,,300,300,300,,false",
	}, "\n")

	store := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(v1))
	reader.FieldsPerRecord = -1
	result, err := newCSVService(t, store).ImportConfig(ctx, reader)
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if result.CSVVersion != 0 {
		t.Errorf("CSVVersion = %d, want 0 (absent)", result.CSVVersion)
	}
	if result.ShelvesImported != 1 || result.ContainersImported != 1 {
		t.Errorf("imported = %d shelves / %d containers, want 1/1", result.ShelvesImported, result.ContainersImported)
	}
	if len(result.Errors) > 0 {
		t.Errorf("unexpected errors: %v", result.Errors)
	}

	shelf, err := store.GetShelfByUUID(ctx, "shelf-old")
	if err != nil {
		t.Fatalf("re-read shelf: %v", err)
	}
	// CreateShelf applies the canonical default to an empty fill colour, so a
	// v1 shelf (no colour column) imports with the default — not a random colour.
	if shelf.FillColour != models.DefaultShelfFillColour {
		t.Errorf("v1 shelf FillColour = %q, want the default %q", shelf.FillColour, models.DefaultShelfFillColour)
	}
	c, err := store.GetContainerByUUID(ctx, "c-old1")
	if err != nil {
		t.Fatalf("re-read container: %v", err)
	}
	if c.SpanRows != nil || c.SpanCols != nil {
		t.Errorf("v1 container span = %v/%v, want nil/nil", c.SpanRows, c.SpanCols)
	}
	if c.SpannedBy != "" {
		t.Errorf("v1 container SpannedBy = %q, want empty", c.SpannedBy)
	}
}

// TestImportConfig_FutureVersionWarns: a file from a NEWER SimpleLibrary
// (version 99, with an unknown column) imports best-effort — values that map
// still land, and a loud warning is recorded.
func TestImportConfig_FutureVersionWarns(t *testing.T) {
	future := strings.Join([]string{
		"simplelibrary_csv_version,99",
		"section,shelves",
		"shelf_uuid,letter,description,width_mm,height_mm,depth_mm,ignored,grid_rows,grid_columns,fill_order,container_width_mm,container_height_mm,container_depth_mm,fill_colour,image_url,photo_x,photo_y,photo_w,photo_h",
		"shelf-f,F,Future shelf,800,1000,300,false,1,2,reading,400,500,300,#111111,,0,0,0,0",
		"section,containers",
		"container_uuid,belongs_to_shelf,grid_row,grid_column,display_label,description,width_mm,height_mm,depth_mm,diagonal_edge_json,ignored,span_rows,span_cols,spanned_by,canvas_x,canvas_y,canvas_w,canvas_h,adjusted_width_mm,adjusted_height_mm,adjusted_x_mm,adjusted_y_mm,mystery_col",
		"c-f1,shelf-f,0,0,F-1,,300,300,300,,false,1,1,,0,0,10,10,,, ,garbage",
	}, "\n")

	store := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(future))
	reader.FieldsPerRecord = -1
	result, err := newCSVService(t, store).ImportConfig(ctx, reader)
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if result.CSVVersion != 99 {
		t.Errorf("CSVVersion = %d, want 99", result.CSVVersion)
	}
	if result.ShelvesImported != 1 || result.ContainersImported != 1 {
		t.Errorf("imported = %d shelves / %d containers, want 1/1", result.ShelvesImported, result.ContainersImported)
	}
	warned := false
	for _, e := range result.Errors {
		if strings.Contains(e, "newer than this server supports") {
			warned = true
		}
	}
	if !warned {
		t.Errorf("expected a newer-version warning in Errors, got %v", result.Errors)
	}

	c, err := store.GetContainerByUUID(ctx, "c-f1")
	if err != nil {
		t.Fatalf("re-read container: %v", err)
	}
	if c.Width != 300 || c.DisplayLabel != "F-1" {
		t.Errorf("mapped values wrong: %q %v", c.DisplayLabel, c.Width)
	}
}

// TestImportConfig_ColumnOrderIndependent: the config importer maps by header
// NAME, so a shuffled column order must land every value in the right field
// (the old positional importer would have garbled this).
func TestImportConfig_ColumnOrderIndependent(t *testing.T) {
	shuffled := strings.Join([]string{
		"section,shelves",
		"shelf_uuid,letter,description,width_mm,height_mm,depth_mm,ignored,grid_rows,grid_columns,fill_order,container_width_mm,container_height_mm,container_depth_mm,fill_colour,image_url,photo_x,photo_y,photo_w,photo_h",
		"shelf-q,Q,Shuffled shelf,700,900,300,false,2,3,reading,233,450,300,#AABBCC,,0,0,0,0",
		"section,containers",
		"display_label,grid_column,grid_row,depth_mm,width_mm,height_mm,diagonal_edge_json,ignored,adjusted_x_mm,adjusted_y_mm,adjusted_width_mm,adjusted_height_mm,canvas_x,canvas_y,canvas_w,canvas_h,span_rows,span_cols,spanned_by,description,belongs_to_shelf,container_uuid",
		"Q-1,2,0,300,233,450,,false,1.5,2.5,200,400,10,20,30,40,1,2,,Side table cell,shelf-q,c-q1",
	}, "\n")

	store := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(shuffled))
	reader.FieldsPerRecord = -1
	result, err := newCSVService(t, store).ImportConfig(ctx, reader)
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}

	c, err := store.GetContainerByUUID(ctx, "c-q1")
	if err != nil {
		t.Fatalf("re-read container: %v (uuid column was last — name mapping failed)", err)
	}
	if c.DisplayLabel != "Q-1" {
		t.Errorf("DisplayLabel = %q, want Q-1", c.DisplayLabel)
	}
	if c.BelongsToShelf != "shelf-q" {
		t.Errorf("BelongsToShelf = %q, want shelf-q", c.BelongsToShelf)
	}
	if c.GridRow != 0 || c.GridColumn != 2 {
		t.Errorf("grid position = (%d,%d), want (0,2)", c.GridRow, c.GridColumn)
	}
	if c.Width != 233 || c.Height != 450 || c.Depth != 300 {
		t.Errorf("dims = %vx%vx%v, want 233x450x300", c.Width, c.Height, c.Depth)
	}
	if c.AdjustedWidthMM == nil || *c.AdjustedWidthMM != 200 {
		t.Errorf("AdjustedWidthMM = %v, want 200", c.AdjustedWidthMM)
	}
	if c.CanvasX != 10 || c.CanvasW != 30 {
		t.Errorf("canvas x/w = %v/%v, want 10/30", c.CanvasX, c.CanvasW)
	}
}

// TestConfigRoundTrip_LEDAndSettings: the remaining config sections keep
// working end-to-end, including the newly exported mapping position/geometry
// and the controller type.
func TestConfigRoundTrip_LEDAndSettings(t *testing.T) {
	storeA := newTestStore(t)
	configFixture(t, storeA)

	data, err := newCSVService(t, storeA).ExportConfigCSV(ctx)
	if err != nil {
		t.Fatalf("ExportConfigCSV: %v", err)
	}

	storeB := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = -1
	result, err := newCSVService(t, storeB).ImportConfig(ctx, reader)
	if err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if result.ControllersImported != 1 || result.LEDMapsImported != 1 {
		t.Errorf("LED imports = %d controllers / %d mappings, want 1/1", result.ControllersImported, result.LEDMapsImported)
	}
	if !result.SettingsUpdated {
		t.Error("SettingsUpdated = false, want true")
	}

	ctrl, err := storeB.GetLEDControllerByUUID(ctx, "ctrl-1")
	if err != nil {
		t.Fatalf("re-read controller: %v", err)
	}
	if ctrl.ControllerType != models.LEDControllerWLED {
		t.Errorf("ControllerType = %q, want wled", ctrl.ControllerType)
	}
	if ctrl.ConnectionType != "websocket" || ctrl.PixelCount != 50 {
		t.Errorf("connection = %q/%d, want websocket/50", ctrl.ConnectionType, ctrl.PixelCount)
	}
	if !ctrl.Configured {
		t.Error("Configured = false, want true after round-trip")
	}
	if len(ctrl.ConfirmedOutputs) != 1 || ctrl.ConfirmedOutputs[0].PixelEnd != 9 || ctrl.ConfirmedOutputs[0].Label != "Fixture strip" {
		t.Errorf("ConfirmedOutputs = %#v, want one 0..9 binding labelled Fixture strip", ctrl.ConfirmedOutputs)
	}

	mappings, err := storeB.ListLEDMappingsByController(ctx, "ctrl-1")
	if err != nil {
		t.Fatalf("list mappings: %v", err)
	}
	if len(mappings) != 1 {
		t.Fatalf("mappings = %d, want 1", len(mappings))
	}
	m := mappings[0]
	if m.Position != "top" || m.Layout != "left" {
		t.Errorf("position/layout = %q/%q, want top/left", m.Position, m.Layout)
	}
	if m.PixelStart != 0 || m.PixelEnd != 9 {
		t.Errorf("pixels = %d..%d, want 0..9", m.PixelStart, m.PixelEnd)
	}
	if m.Output != 1 {
		t.Errorf("Output = %d, want 1", m.Output)
	}
	if m.PixelPitchMM != 3.2 || m.StripWidthMM != 10 || m.MountOffsetX != 5.5 {
		t.Errorf("strip geometry = %v/%v/%v, want 3.2/10/5.5", m.PixelPitchMM, m.StripWidthMM, m.MountOffsetX)
	}

	cfg, err := storeB.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("re-read settings: %v", err)
	}
	if cfg.LibraryName != "Round Trip Library" {
		t.Errorf("LibraryName = %q", cfg.LibraryName)
	}
	if cfg.Timezone != "America/Vancouver" {
		t.Errorf("Timezone = %q", cfg.Timezone)
	}
	if !cfg.SetupComplete {
		t.Error("SetupComplete = false, want true")
	}
	if cfg.SortBy != "title" {
		t.Errorf("SortBy = %q, want title", cfg.SortBy)
	}
	if cfg.FitClearanceThresholdPct != 25 {
		t.Errorf("FitClearanceThresholdPct = %d, want 25", cfg.FitClearanceThresholdPct)
	}
	if cfg.OverflowRemovalMode != "present-first" {
		t.Errorf("OverflowRemovalMode = %q, want present-first", cfg.OverflowRemovalMode)
	}
	if !cfg.CheckInAutoNavigate {
		t.Error("CheckInAutoNavigate = false, want true")
	}
	if cfg.SpineDisplay != "all" {
		t.Errorf("SpineDisplay = %q, want all", cfg.SpineDisplay)
	}

	wled, err := storeB.GetWLEDSettings(ctx)
	if err != nil || wled == nil {
		t.Fatalf("re-read WLED settings: %v (%+v)", err, wled)
	}
	if wled.GlobalBrightness != 200 || wled.HighlightColorLocate != "#00FF99" ||
		wled.HighlightColorReturn != "#3366CC" || wled.HighlightDuration != 25 ||
		wled.StatusColorMissing != "#990033" || wled.StatusColorOverride != "#663399" {
		t.Errorf("WLED settings did not round-trip: %+v", wled)
	}
	if wled.MDNSEnabled == nil || *wled.MDNSEnabled {
		t.Errorf("mdns_enabled = %v, want false (the fixture's explicit value)", wled.MDNSEnabled)
	}
}

// TestExportImportConfigCSV_TabOrderRoundTrip — the shelf-tab sequence
// column is written on export and survives the import round-trip
// into a second store.
func TestExportImportConfigCSV_TabOrderRoundTrip(t *testing.T) {
	store := newTestStore(t)
	configFixture(t, store)

	sh, err := store.GetShelfByUUID(ctx, "shelf-s")
	if err != nil {
		t.Fatalf("GetShelfByUUID: %v", err)
	}
	sh.TabOrder = 3
	if err := store.UpdateShelf(ctx, sh); err != nil {
		t.Fatalf("UpdateShelf: %v", err)
	}

	data, err := newCSVService(t, store).ExportConfigCSV(ctx)
	if err != nil {
		t.Fatalf("ExportConfigCSV: %v", err)
	}

	// The exported row carries the value.
	records := readAllCSV(t, data)
	shIdx, shRows := sectionRecords(t, records, "shelves")
	if len(shRows) != 1 {
		t.Fatalf("shelves rows = %d, want 1", len(shRows))
	}
	if got := field(t, shIdx, shRows[0], "tab_order"); got != "3" {
		t.Errorf("exported tab_order = %q, want 3", got)
	}

	// Import into a fresh store; the value must survive.
	storeB := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = -1
	if _, err := newCSVService(t, storeB).ImportConfig(ctx, reader); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}

	got, err := storeB.GetShelfByUUID(ctx, "shelf-s")
	if err != nil {
		t.Fatalf("GetShelfByUUID after import: %v", err)
	}
	if got.TabOrder != 3 {
		t.Errorf("imported tab_order = %d, want 3", got.TabOrder)
	}
}

// TestImportConfigCSV_OldShelvesHeader_WithoutTabOrder — a shelves section
// written before the tab_order column existed imports as unassigned (0) and
// the post-import normalize (server layer) self-heals the sequence; the
// importer itself must simply not fail on the missing column.
func TestImportConfigCSV_OldShelvesHeader_WithoutTabOrder(t *testing.T) {
	data := strings.Join([]string{
		"simplelibrary_csv_version,2",
		"section,shelves",
		"shelf_uuid,letter,description",
		"old-1,A,Old shelf",
		"old-2,B,Other shelf",
	}, "\n")

	storeB := newImportStore(t)
	reader := csv.NewReader(strings.NewReader(data))
	reader.FieldsPerRecord = -1
	if _, err := newCSVService(t, storeB).ImportConfig(ctx, reader); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}

	for _, uuid := range []string{"old-1", "old-2"} {
		sh, err := storeB.GetShelfByUUID(ctx, uuid)
		if err != nil {
			t.Fatalf("GetShelfByUUID(%s): %v", uuid, err)
		}
		if sh.TabOrder != 0 {
			t.Errorf("%s: tab_order = %d, want 0 (old header, unassigned)", uuid, sh.TabOrder)
		}
	}
}

// TestImportBooksPreservesLastLocation — a round-tripped books CSV keeps each
// book's container when the target has it (a same-installation export →
// destroy → import restores shelves, then books, back to their homes); a
// stale reference (no matching container) imports with no location instead of
// stranding the book in a phantom one.
func TestImportBooksPreservesLastLocation(t *testing.T) {
	ctx := context.Background()
	src := newTestStore(t)
	dst := newTestStore(t)

	seed := func(store database.Store) {
		sh := &models.Shelf{ShelfUUID: "sh-1", Letter: "A", Width: 800, Height: 2000, Depth: 300, GridRows: 1, GridColumns: 2}
		if err := store.CreateShelf(ctx, sh); err != nil {
			t.Fatalf("CreateShelf: %v", err)
		}
		ctr := &models.Container{ContainerUUID: "ct-1", BelongsToShelf: sh.ShelfUUID, GridRow: 0, GridColumn: 0, DisplayLabel: "A-1"}
		if err := store.CreateContainer(ctx, ctr); err != nil {
			t.Fatalf("CreateContainer: %v", err)
		}
	}
	seed(src)
	seed(dst)

	books := []*models.Book{
		{BookUUID: "bk-1", ISBN13: "9780000000010", Title: "At Home", IsCheckedIn: true, LastLocation: "ct-1"},
		{BookUUID: "bk-2", ISBN13: "9780000000011", Title: "Stale Home", IsCheckedIn: true, LastLocation: "ghost-container-uuid"},
	}
	for _, b := range books {
		if err := src.CreateBook(ctx, b); err != nil {
			t.Fatalf("CreateBook %s: %v", b.ISBN13, err)
		}
	}

	reader, err := services.NewCSVService(src).ExportBooks(ctx)
	if err != nil {
		t.Fatalf("ExportBooks: %v", err)
	}
	res, err := services.NewCSVService(dst).ImportBooks(ctx, reader)
	if err != nil {
		t.Fatalf("ImportBooks: %v", err)
	}
	if res.Imported != 2 {
		t.Fatalf("imported %d, want 2 (errors: %v)", res.Imported, res.Errors)
	}

	atHome, err := dst.GetBookByISBN13(ctx, "9780000000010")
	if err != nil {
		t.Fatalf("GetBookByISBN13: %v", err)
	}
	if atHome.LastLocation != "ct-1" {
		t.Errorf("LastLocation = %q, want ct-1 (its home exists in the target)", atHome.LastLocation)
	}

	stale, err := dst.GetBookByISBN13(ctx, "9780000000011")
	if err != nil {
		t.Fatalf("GetBookByISBN13: %v", err)
	}
	if stale.LastLocation != "" {
		t.Errorf("stale book LastLocation = %q, want empty (its home doesn't exist)", stale.LastLocation)
	}
}
