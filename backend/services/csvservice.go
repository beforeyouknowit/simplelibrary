// Package services provides CSV import/export functionality for the book library and system configuration.
package services

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"simplelibrary/database"
	"simplelibrary/models"
)

// CSVService handles importing and exporting data in CSV format.
type CSVService struct {
	store database.Store
}

// NewCSVService creates a new CSV service.
func NewCSVService(store database.Store) *CSVService {
	return &CSVService{store: store}
}

// ConfigCSVVersion is the format version of the sectioned system-configuration
// CSV, written as a leading "simplelibrary_csv_version" marker row. Version 2
// adds the container span fields (span_rows / span_cols / spanned_by), the
// saved canvas rect (canvas_x/y/w/h), the user's canvas adjustments
// (adjusted_*_mm), and the shelf fill colour + reference-photo fields
// (fill_colour / image_url / photo_*). Version 3 expands the settings section
// to the full library config (fit-clearance threshold, overflow-removal mode,
// check-in auto-navigate, spine display) plus the WLED settings row
// (brightness, highlight + status colours, highlight duration). Version 4
// adds the mDNS discovery flag (mdns_enabled) to the settings row. Version 1
// predates spans. The importer maps columns BY NAME, so older files (narrower
// headers) still import — their missing columns simply read as zero/nil.
// The Books CSV is a separate, stable header-first format and carries no
// version row.
const ConfigCSVVersion = 4

// --- Book Library Export ---

// ExportBooks returns a CSV reader containing all books in the library.
func (s *CSVService) ExportBooks(ctx context.Context) (*csv.Reader, error) {
	books, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		return nil, fmt.Errorf("list books: %w", err)
	}

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	// Write header
	header := []string{
		"book_uuid", "isbn13", "asin", "asin_store", "title", "authors",
		"edition", "publisher", "publisher_country", "language", "pages",
		"spine_depth_mm", "spine_length_mm", "spine_width_mm",
		"is_checked_in", "is_missing", "last_location", "cover_url",
		"created_at", "updated_at",
	}
	if err := w.Write(header); err != nil {
		return nil, fmt.Errorf("write header: %w", err)
	}

	for _, b := range books {
		record := []string{
			b.BookUUID,
			b.ISBN13,
			b.ASIN,
			b.ASINStore,
			b.Title,
			b.Authors,
			b.Edition,
			b.Publisher,
			b.PublisherCountry,
			b.Language,
			strconv.Itoa(b.Pages),
			strconv.FormatFloat(b.SpineDepth, 'f', 2, 64),
			strconv.FormatFloat(b.SpineLength, 'f', 2, 64),
			strconv.FormatFloat(b.SpineWidth, 'f', 2, 64),
			boolToStr(b.IsCheckedIn),
			boolToStr(b.IsMissing),
			b.LastLocation,
			b.CoverURL,
			b.CreatedAt.Format(time.RFC3339),
			b.UpdatedAt.Format(time.RFC3339),
		}
		if err := w.Write(record); err != nil {
			return nil, fmt.Errorf("write record: %w", err)
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("flush csv: %w", err)
	}

	r := csv.NewReader(&buf)
	return r, nil
}

// ExportBooksCSV returns the CSV content as a string.
func (s *CSVService) ExportBooksCSV(ctx context.Context) (string, error) {
	reader, err := s.ExportBooks(ctx)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read record: %w", err)
		}

		w := csv.NewWriter(&buf)
		if err := w.Write(record); err != nil {
			return "", fmt.Errorf("write record: %w", err)
		}
		w.Flush()
		if w.Error() != nil {
			return "", fmt.Errorf("flush: %w", err)
		}
	}

	return buf.String(), nil
}

// --- Book Library Import ---

// BookRowFilter decides, row by row, whether a books-CSV row is imported
// (a row it rejects is neither imported nor counted as an error).
type BookRowFilter func(record []string, colIndex map[string]int) bool

// ImportBooksOptions tunes a book import: a per-row filter and source-UUID
// preservation for newly created books (a created book takes the CSV's
// book_uuid when present and valid; rows whose book already exists by ISBN
// keep the target book's UUID either way).
type ImportBooksOptions struct {
	RowFilter          BookRowFilter
	PreserveSourceUUID bool
}

// ImportBooksResult tracks the results of a book import operation.
type ImportBooksResult struct {
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"` // Duplicates or already existing
	Errors   []string `json:"errors,omitempty"`
}

// ImportBooks imports every row of a books CSV (the [Import Books] path
// and any caller that wants the plain semantics: no filter, fresh UUIDs).
func (s *CSVService) ImportBooks(ctx context.Context, reader *csv.Reader) (*ImportBooksResult, error) {
	return s.ImportBooksFiltered(ctx, reader, nil)
}

// ImportBooksFiltered is ImportBooks with per-row options: rows the filter
// rejects are skipped (not imported, not errors), and newly created books
// may preserve their source UUID.
func (s *CSVService) ImportBooksFiltered(ctx context.Context, reader *csv.Reader, opts *ImportBooksOptions) (*ImportBooksResult, error) {
	result := &ImportBooksResult{}

	// Read header row
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}

	colIndex := make(map[string]int)
	for i, col := range header {
		colIndex[strings.TrimSpace(strings.ToLower(col))] = i
	}

	// Validate required columns
	if _, ok := colIndex["isbn13"]; !ok {
		return nil, fmt.Errorf("missing required column: isbn13")
	}

	lineNum := 1 // Header is line 1
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		lineNum++
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("Line %d: parse error: %v", lineNum, err))
			continue
		}
		if opts != nil && opts.RowFilter != nil && !opts.RowFilter(record, colIndex) {
			continue // the caller decided this row is not imported
		}

		if err := s.importBookRow(ctx, record, colIndex, opts); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("Line %d: %v", lineNum, err))
		} else {
			result.Imported++
		}
	}

	return result, nil
}

func (s *CSVService) importBookRow(ctx context.Context, record []string, colIndex map[string]int, opts *ImportBooksOptions) error {
	get := func(col string) string {
		if idx, ok := colIndex[col]; ok && idx < len(record) {
			return strings.TrimSpace(record[idx])
		}
		return ""
	}

	getFloat := func(col string) float64 {
		v, _ := strconv.ParseFloat(get(col), 64)
		return v
	}

	getInt := func(col string) int {
		v, _ := strconv.Atoi(get(col))
		return v
	}

	isbn13 := get("isbn13")
	if isbn13 == "" {
		return fmt.Errorf("missing ISBN-13")
	}

	// Check if book already exists by ISBN
	if existing, err := s.store.GetBookByISBN13(ctx, isbn13); err == nil {
		// Update existing book instead of creating duplicate
		existing.Title = get("title")
		if existing.Title == "" {
			existing.Title = isbn13 // Fallback
		}
		if get("authors") != "" {
			existing.Authors = get("authors")
		}
		if get("publisher") != "" {
			existing.Publisher = get("publisher")
		}
		if get("cover_url") != "" {
			existing.CoverURL = get("cover_url")
		}
		if getFloat("spine_depth_mm") > 0 {
			existing.SpineDepth = getFloat("spine_depth_mm")
		}
		if getFloat("spine_length_mm") > 0 {
			existing.SpineLength = getFloat("spine_length_mm")
		}
		if getFloat("spine_width_mm") > 0 {
			existing.SpineWidth = getFloat("spine_width_mm")
		}
		// Preserve the book's last known container when the target has it —
		// a stale reference (its home wasn't imported) must not strand the
		// book in a phantom location.
		if loc := get("last_location"); loc != "" {
			if _, err := s.store.GetContainerByUUID(ctx, loc); err == nil {
				existing.LastLocation = loc
			}
		}
		existing.UpdatedAt = time.Now()

		return s.store.UpdateBook(ctx, existing)
	}

	// Create new book. A restore may preserve the book's source UUID (the
	// CSV's book_uuid, when present and well-formed) so a re-restore and the
	// reconciliation decisions can key on the same identity; the plain CSV
	// import path keeps minting fresh ones.
	bookUUID := uuid.New().String()
	if opts != nil && opts.PreserveSourceUUID {
		if u := get("book_uuid"); u != "" {
			if _, err := uuid.Parse(u); err == nil {
				bookUUID = u
			}
		}
	}
	book := &models.Book{
		BookUUID:         bookUUID,
		ISBN13:           isbn13,
		ASIN:             get("asin"),
		ASINStore:        get("asin_store"),
		Title:            get("title"),
		Authors:          get("authors"),
		Edition:          get("edition"),
		Publisher:        get("publisher"),
		PublisherCountry: get("publisher_country"),
		Language:         get("language"),
		Pages:            getInt("pages"),
		SpineDepth:       getFloat("spine_depth_mm"),
		SpineLength:      getFloat("spine_length_mm"),
		SpineWidth:       getFloat("spine_width_mm"),
		CoverURL:         get("cover_url"),
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
	}

	// A brand-new book takes the circulation status the CSV carried, so a
	// restore reproduces the source library's state (missing / checked-out
	// books land in the Inbox on the other side). A missing cell (older or
	// hand-written CSVs) keeps the historical defaults: checked in, not missing.
	if v := get("is_checked_in"); v != "" {
		book.IsCheckedIn = parseBool(v)
	} else {
		book.IsCheckedIn = true
	}
	book.IsMissing = parseBool(get("is_missing"))

	if get("title") == "" {
		book.Title = isbn13 // Use ISBN as title fallback
	}

	// Preserve the book's last known container when the target has it —
	// a stale reference (its home wasn't imported) must not strand the
	// book in a phantom location.
	if loc := get("last_location"); loc != "" {
		if _, err := s.store.GetContainerByUUID(ctx, loc); err == nil {
			book.LastLocation = loc
		}
	}

	return s.store.CreateBook(ctx, book)
}

// --- System Configuration Export ---

// ExportConfigCSV returns a CSV string containing shelves, containers, LED mappings, and settings.
func (s *CSVService) ExportConfigCSV(ctx context.Context) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	// Format version marker (leading row, before the first section). The
	// importer tolerates both v1 files (no marker) and v2; see
	// ConfigCSVVersion.
	_ = w.Write([]string{"simplelibrary_csv_version", strconv.Itoa(ConfigCSVVersion)})

	// --- Section: shelves ---
	if err := s.exportShelvesSection(ctx, w); err != nil {
		return "", fmt.Errorf("export shelves: %w", err)
	}

	// --- Section: containers ---
	if err := s.exportContainersSection(ctx, w); err != nil {
		return "", fmt.Errorf("export containers: %w", err)
	}

	// --- Section: led_mappings ---
	if err := s.exportLEDMappingsSection(ctx, w); err != nil {
		return "", fmt.Errorf("export LED mappings: %w", err)
	}

	// --- Section: led_controllers ---
	if err := s.exportLEDControllersSection(ctx, w); err != nil {
		return "", fmt.Errorf("export LED controllers: %w", err)
	}

	// --- Section: settings ---
	if err := s.exportSettingsSection(ctx, w); err != nil {
		return "", fmt.Errorf("export settings: %w", err)
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return "", fmt.Errorf("flush csv: %w", err)
	}

	return buf.String(), nil
}

func (s *CSVService) exportShelvesSection(ctx context.Context, w *csv.Writer) error {
	shelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return err
	}

	_ = w.Write([]string{"section", "shelves"})
	_ = w.Write([]string{
		"shelf_uuid", "letter", "description", "width_mm", "height_mm", "depth_mm",
		"ignored", "grid_rows", "grid_columns", "fill_order",
		"container_width_mm", "container_height_mm", "container_depth_mm",
		"fill_colour", "image_url", "photo_x", "photo_y", "photo_w", "photo_h",
		"tab_order",
	})

	for _, sh := range shelves {
		_ = w.Write([]string{
			sh.ShelfUUID,
			sh.Letter,
			sh.Description,
			strconv.FormatFloat(sh.Width, 'f', 2, 64),
			strconv.FormatFloat(sh.Height, 'f', 2, 64),
			strconv.FormatFloat(sh.Depth, 'f', 2, 64),
			boolToStr(sh.Ignored),
			strconv.Itoa(sh.GridRows),
			strconv.Itoa(sh.GridColumns),
			sh.FillOrder,
			strconv.FormatFloat(sh.ContainerWidth, 'f', 2, 64),
			strconv.FormatFloat(sh.ContainerHeight, 'f', 2, 64),
			strconv.FormatFloat(sh.ContainerDepth, 'f', 2, 64),
			sh.FillColour,
			sh.ImageURL,
			strconv.FormatFloat(sh.PhotoX, 'f', 2, 64),
			strconv.FormatFloat(sh.PhotoY, 'f', 2, 64),
			strconv.FormatFloat(sh.PhotoW, 'f', 2, 64),
			strconv.FormatFloat(sh.PhotoH, 'f', 2, 64),
			strconv.Itoa(sh.TabOrder),
		})
	}

	return nil
}

func (s *CSVService) exportContainersSection(ctx context.Context, w *csv.Writer) error {
	containers, err := s.store.ListContainers(ctx)
	if err != nil {
		return err
	}

	_ = w.Write([]string{"section", "containers"})
	_ = w.Write([]string{
		"container_uuid", "belongs_to_shelf", "grid_row", "grid_column",
		"display_label", "description", "width_mm", "height_mm", "depth_mm",
		"diagonal_edge_json", "ignored",
		"span_rows", "span_cols", "spanned_by",
		"canvas_x", "canvas_y", "canvas_w", "canvas_h",
		"adjusted_width_mm", "adjusted_height_mm", "adjusted_x_mm", "adjusted_y_mm",
	})

	for _, c := range containers {
		_ = w.Write([]string{
			c.ContainerUUID,
			c.BelongsToShelf,
			strconv.Itoa(c.GridRow),
			strconv.Itoa(c.GridColumn),
			c.DisplayLabel,
			c.Description,
			strconv.FormatFloat(c.Width, 'f', 2, 64),
			strconv.FormatFloat(c.Height, 'f', 2, 64),
			strconv.FormatFloat(c.Depth, 'f', 2, 64),
			c.DiagonalEdge,
			boolToStr(c.Ignored),
			formatOptionalInt(c.SpanRows),
			formatOptionalInt(c.SpanCols),
			c.SpannedBy,
			strconv.FormatFloat(c.CanvasX, 'f', 2, 64),
			strconv.FormatFloat(c.CanvasY, 'f', 2, 64),
			strconv.FormatFloat(c.CanvasW, 'f', 2, 64),
			strconv.FormatFloat(c.CanvasH, 'f', 2, 64),
			formatOptionalFloat(c.AdjustedWidthMM),
			formatOptionalFloat(c.AdjustedHeightMM),
			formatOptionalFloat(c.AdjustedXMM),
			formatOptionalFloat(c.AdjustedYMM),
		})
	}

	return nil
}

func (s *CSVService) exportLEDMappingsSection(ctx context.Context, w *csv.Writer) error {
	controllers, err := s.store.ListLEDControllers(ctx)
	if err != nil {
		return err
	}

	_ = w.Write([]string{"section", "led_mappings"})
	_ = w.Write([]string{
		"mapping_uuid", "belongs_to_container", "controller_uuid",
		"pixel_start", "pixel_end", "output", "position", "layout", "order_index",
		"pixel_pitch_mm", "strip_width_mm", "strip_height_mm",
		"mount_offset_x", "mount_offset_y",
	})

	for _, ctrl := range controllers {
		mappings, err := s.store.ListLEDMappingsByController(ctx, ctrl.ControllerUUID)
		if err != nil {
			continue
		}

		for _, m := range mappings {
			_ = w.Write([]string{
				m.MappingUUID,
				m.BelongsToContainer,
				m.ControllerUUID,
				strconv.Itoa(m.PixelStart),
				strconv.Itoa(m.PixelEnd),
				strconv.Itoa(m.Output),
				m.Position,
				m.Layout,
				strconv.Itoa(m.OrderIndex),
				strconv.FormatFloat(m.PixelPitchMM, 'f', 2, 64),
				strconv.FormatFloat(m.StripWidthMM, 'f', 2, 64),
				strconv.FormatFloat(m.StripHeightMM, 'f', 2, 64),
				strconv.FormatFloat(m.MountOffsetX, 'f', 2, 64),
				strconv.FormatFloat(m.MountOffsetY, 'f', 2, 64),
			})
		}
	}

	return nil
}

func (s *CSVService) exportLEDControllersSection(ctx context.Context, w *csv.Writer) error {
	controllers, err := s.store.ListLEDControllers(ctx)
	if err != nil {
		return err
	}

	_ = w.Write([]string{"section", "led_controllers"})
	_ = w.Write([]string{
		"controller_uuid", "name", "avahi_name", "lan_url",
		"controller_type", "connection_type", "connected", "pixel_count",
		"configured", "confirmed_outputs", "effect_table",
	})

	for _, c := range controllers {
		_ = w.Write([]string{
			c.ControllerUUID,
			c.Name,
			c.AvahiName,
			c.LANURL,
			string(c.ControllerType),
			c.ConnectionType,
			boolToStr(c.Connected),
			strconv.Itoa(c.PixelCount),
			boolToStr(c.Configured),
			confirmedOutputsCSV(c.ConfirmedOutputs),
			effectTableCSV(c.EffectTable),
		})
	}

	return nil
}

func (s *CSVService) exportSettingsSection(ctx context.Context, w *csv.Writer) error {
	cfg, err := s.store.GetLibraryConfig(ctx)
	if err != nil {
		return err
	}

	// The WLED settings singleton (behind the Settings "LED Lighting" panel).
	// A fresh database seeds the row with the schema defaults, so a nil here
	// means the row was deleted: fall back to the documented defaults rather
	// than exporting blanks.
	wled, err := s.store.GetWLEDSettings(ctx)
	if err != nil {
		return err
	}
	if wled == nil {
		wled = &models.WLEDSettings{
			ID:                             1,
			GlobalBrightness:               models.DefaultWLEDBrightness,
			HighlightColorLocate:           models.DefaultWLEDColorLocate,
			HighlightColorReturn:           models.DefaultWLEDColorReturn,
			HighlightColourSuggestedReturn: models.DefaultWLEDColourSuggestedReturn,
			HighlightDuration:              models.DefaultWLEDHighlightDuration,
			StatusColorMissing:             models.DefaultWLEDStatusMissing,
			StatusColorOverride:            models.DefaultWLEDStatusOverride,
		}
	}

	_ = w.Write([]string{"section", "settings"})
	_ = w.Write([]string{
		"library_name", "timezone", "setup_complete", "sort_by", "database_type",
		"fit_clearance_threshold_pct", "overflow_removal_mode",
		"checkin_auto_navigate", "spine_display",
		"wled_global_brightness", "wled_highlight_color_locate",
		"wled_highlight_color_return", "wled_highlight_colour_suggested_return",
		"wled_highlight_duration", "wled_status_color_missing", "wled_status_color_override",
		"mdns_enabled",
	})

	_ = w.Write([]string{
		cfg.LibraryName,
		cfg.Timezone,
		boolToStr(cfg.SetupComplete),
		cfg.SortBy,
		cfg.DatabaseType,
		strconv.Itoa(cfg.FitClearanceThresholdPct),
		cfg.OverflowRemovalMode,
		boolToStr(cfg.CheckInAutoNavigate),
		cfg.SpineDisplay,
		strconv.Itoa(wled.GlobalBrightness),
		wled.HighlightColorLocate,
		wled.HighlightColorReturn,
		wled.HighlightColourSuggestedReturn,
		strconv.Itoa(wled.HighlightDuration),
		wled.StatusColorMissing,
		wled.StatusColorOverride,
		mdnsEnabledCSV(wled),
	})

	return nil
}

// --- System Configuration Import ---

// ConfigRowFilter decides, row by row, whether a configuration-section row is
// imported. It receives the section name (shelves / containers / led_mappings /
// led_controllers / settings), the raw record, and the section's header-name
// to column-index map; return true to import the row. A nil filter imports
// every row. The filter sees each data row exactly once, in file order.
type ConfigRowFilter func(section string, record []string, colIndex map[string]int) bool

// ImportConfigResult tracks the results of a config import operation.
type ImportConfigResult struct {
	ShelvesImported     int  `json:"shelves_imported"`
	ContainersImported  int  `json:"containers_imported"`
	LEDMapsImported     int  `json:"led_mappings_imported"`
	ControllersImported int  `json:"controllers_imported"`
	SettingsUpdated     bool `json:"settings_updated"`
	// Skipped counts the rows the row filter declined (not an error).
	Skipped int `json:"skipped,omitempty"`
	// CSVVersion is the file's simplelibrary_csv_version marker (0 = absent,
	// i.e. a v1 file).
	CSVVersion int      `json:"csv_version,omitempty"`
	Errors     []string `json:"errors,omitempty"`
}

// ImportConfig reads a CSV reader and imports system configuration (every row).
func (s *CSVService) ImportConfig(ctx context.Context, reader *csv.Reader) (*ImportConfigResult, error) {
	return s.ImportConfigFiltered(ctx, reader, nil)
}

// ImportConfigFiltered is ImportConfig with an optional per-row filter: rows the
// filter declines are counted as skipped and left untouched in the store. The
// import itself is additive — no row or record in the store is ever removed.
func (s *CSVService) ImportConfigFiltered(ctx context.Context, reader *csv.Reader, rowFilter ConfigRowFilter) (*ImportConfigResult, error) {
	result := &ImportConfigResult{}

	// Read all records and group by section
	type sectionData struct {
		name   string
		header []string // The header row (column names)
		rows   [][]string
	}

	var sections []sectionData
	currentSection := ""

	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("parse error: %v", err))
			continue
		}

		if len(row) < 1 {
			continue
		}

		// Check if this is a section header: first field = "section"
		if strings.TrimSpace(strings.ToLower(row[0])) == "section" && len(row) >= 2 {
			// Start a new section
			sectionName := strings.TrimSpace(strings.ToLower(row[1]))
			sections = append(sections, sectionData{name: sectionName})
			currentSection = sectionName
			continue // Skip the section header row itself
		}

		// Before the first section: the optional format-version marker row
		// ("simplelibrary_csv_version",N). Everything else here is skipped.
		if currentSection == "" {
			if strings.TrimSpace(strings.ToLower(row[0])) == "simplelibrary_csv_version" && len(row) >= 2 {
				result.CSVVersion = parseInt(row[1])
			}
			continue
		}

		// Find the current section in our list
		for i := len(sections) - 1; i >= 0; i-- {
			if sections[i].name == currentSection {
				// First row for this section is the header
				if sections[i].header == nil {
					sections[i].header = row
				} else {
					// Subsequent rows are data
					sections[i].rows = append(sections[i].rows, row)
				}
				break
			}
		}
	}

	// Required columns per section — a section whose header lacks one is
	// skipped with a single error (the v1→v2 column additions never remove a
	// required one, so this only fires for truncated/malformed files).
	requiredBySection := map[string][]string{
		"shelves":         {"shelf_uuid"},
		"containers":      {"container_uuid", "belongs_to_shelf"},
		"led_mappings":    {"mapping_uuid"},
		"led_controllers": {"controller_uuid"},
		"settings":        {"library_name"},
	}

	// Process each section. Columns map BY NAME from the section's header row,
	// so column order is free and v1 (narrower) files still import — missing
	// columns read as zero/nil values.
	for _, sec := range sections {
		colIndex := colIndexFromRow(sec.header)

		var missing []string
		for _, req := range requiredBySection[sec.name] {
			if _, ok := colIndex[req]; !ok {
				missing = append(missing, req)
			}
		}
		if len(missing) > 0 {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: missing required column(s): %s", sec.name, strings.Join(missing, ", ")))
			continue
		}

		switch sec.name {
		case "shelves":
			for _, row := range sec.rows {
				if rowFilter != nil && !rowFilter(sec.name, row, colIndex) {
					result.Skipped++
					continue
				}
				if err := s.importShelfRow(ctx, row, colIndex); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("shelves: %v", err))
				} else {
					result.ShelvesImported++
				}
			}
		case "containers":
			for _, row := range sec.rows {
				if rowFilter != nil && !rowFilter(sec.name, row, colIndex) {
					result.Skipped++
					continue
				}
				if err := s.importContainerRow(ctx, row, colIndex); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("containers: %v", err))
				} else {
					result.ContainersImported++
				}
			}
		case "led_mappings":
			for _, row := range sec.rows {
				if rowFilter != nil && !rowFilter(sec.name, row, colIndex) {
					result.Skipped++
					continue
				}
				if err := s.importLEDMappingRow(ctx, row, colIndex); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("led_mappings: %v", err))
				} else {
					result.LEDMapsImported++
				}
			}
		case "led_controllers":
			for _, row := range sec.rows {
				if rowFilter != nil && !rowFilter(sec.name, row, colIndex) {
					result.Skipped++
					continue
				}
				if err := s.importLEDControllerRow(ctx, row, colIndex); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("led_controllers: %v", err))
				} else {
					result.ControllersImported++
				}
			}
		case "settings":
			for _, row := range sec.rows {
				if rowFilter != nil && !rowFilter(sec.name, row, colIndex) {
					result.Skipped++
					continue
				}
				if err := s.importSettingsRow(ctx, row, colIndex); err != nil {
					result.Errors = append(result.Errors, fmt.Sprintf("settings: %v", err))
				} else {
					result.SettingsUpdated = true
				}
			}
		}
	}

	// A CSV written by a NEWER SimpleLibrary than this binary supports: import
	// best-effort (unrecognized columns are simply ignored) but warn loudly —
	// the unknown fields will be silently dropped if the user re-exports later.
	if result.CSVVersion > ConfigCSVVersion {
		result.Errors = append(result.Errors, fmt.Sprintf("warning: CSV format version %d is newer than this server supports (%d); unrecognized columns were ignored", result.CSVVersion, ConfigCSVVersion))
	}

	return result, nil
}

func (s *CSVService) importShelfRow(ctx context.Context, record []string, colIndex map[string]int) error {
	shelf := &models.Shelf{
		ShelfUUID:       csvField(record, colIndex, "shelf_uuid"),
		Letter:          csvField(record, colIndex, "letter"),
		Description:     csvField(record, colIndex, "description"),
		Width:           parseFloat(csvField(record, colIndex, "width_mm")),
		Height:          parseFloat(csvField(record, colIndex, "height_mm")),
		Depth:           parseFloat(csvField(record, colIndex, "depth_mm")),
		Ignored:         parseBool(csvField(record, colIndex, "ignored")),
		GridRows:        parseInt(csvField(record, colIndex, "grid_rows")),
		GridColumns:     parseInt(csvField(record, colIndex, "grid_columns")),
		FillOrder:       csvField(record, colIndex, "fill_order"),
		ContainerWidth:  parseFloat(csvField(record, colIndex, "container_width_mm")),
		ContainerHeight: parseFloat(csvField(record, colIndex, "container_height_mm")),
		ContainerDepth:  parseFloat(csvField(record, colIndex, "container_depth_mm")),
		FillColour:      csvField(record, colIndex, "fill_colour"),
		ImageURL:        csvField(record, colIndex, "image_url"),
		PhotoX:          parseFloat(csvField(record, colIndex, "photo_x")),
		PhotoY:          parseFloat(csvField(record, colIndex, "photo_y")),
		PhotoW:          parseFloat(csvField(record, colIndex, "photo_w")),
		PhotoH:          parseFloat(csvField(record, colIndex, "photo_h")),
		TabOrder:        parseInt(csvField(record, colIndex, "tab_order")),
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}

	if shelf.ShelfUUID == "" {
		return fmt.Errorf("row missing shelf_uuid")
	}

	// Check if shelf exists; update if so, create otherwise
	if existing, err := s.store.GetShelfByUUID(ctx, shelf.ShelfUUID); err == nil {
		// The CSV format carries no canvas_x/y — keep the shelf's saved canvas
		// position so an export/import round-trip can't wipe the user's layout
		// (a zeroed position would clear it back to the computed reflow).
		shelf.CanvasX, shelf.CanvasY = existing.CanvasX, existing.CanvasY
		*existing = *shelf
		return s.store.UpdateShelf(ctx, existing)
	}

	// New shelf: place it right of the user's existing shelves (see
	// SuggestCanvasPosition) instead of dropping it into the reflow.
	shelf.CanvasX, shelf.CanvasY = SuggestCanvasPosition(s.store, ctx, shelf)

	return s.store.CreateShelf(ctx, shelf)
}

func (s *CSVService) importContainerRow(ctx context.Context, record []string, colIndex map[string]int) error {
	container := &models.Container{
		ContainerUUID:    csvField(record, colIndex, "container_uuid"),
		BelongsToShelf:   csvField(record, colIndex, "belongs_to_shelf"),
		GridRow:          parseInt(csvField(record, colIndex, "grid_row")),
		GridColumn:       parseInt(csvField(record, colIndex, "grid_column")),
		DisplayLabel:     csvField(record, colIndex, "display_label"),
		Description:      csvField(record, colIndex, "description"),
		Width:            parseFloat(csvField(record, colIndex, "width_mm")),
		Height:           parseFloat(csvField(record, colIndex, "height_mm")),
		Depth:            parseFloat(csvField(record, colIndex, "depth_mm")),
		DiagonalEdge:     csvField(record, colIndex, "diagonal_edge_json"),
		Ignored:          parseBool(csvField(record, colIndex, "ignored")),
		SpanRows:         parseNullableInt(csvField(record, colIndex, "span_rows")),
		SpanCols:         parseNullableInt(csvField(record, colIndex, "span_cols")),
		SpannedBy:        csvField(record, colIndex, "spanned_by"),
		CanvasX:          parseFloat(csvField(record, colIndex, "canvas_x")),
		CanvasY:          parseFloat(csvField(record, colIndex, "canvas_y")),
		CanvasW:          parseFloat(csvField(record, colIndex, "canvas_w")),
		CanvasH:          parseFloat(csvField(record, colIndex, "canvas_h")),
		AdjustedWidthMM:  parseNullableFloat(csvField(record, colIndex, "adjusted_width_mm")),
		AdjustedHeightMM: parseNullableFloat(csvField(record, colIndex, "adjusted_height_mm")),
		AdjustedXMM:      parseNullableFloat(csvField(record, colIndex, "adjusted_x_mm")),
		AdjustedYMM:      parseNullableFloat(csvField(record, colIndex, "adjusted_y_mm")),
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
	}

	if container.ContainerUUID == "" || container.BelongsToShelf == "" {
		return fmt.Errorf("row missing container_uuid/belongs_to_shelf")
	}

	if existing, err := s.store.GetContainerByUUID(ctx, container.ContainerUUID); err == nil {
		*existing = *container
		return s.store.UpdateContainer(ctx, existing)
	}

	return s.store.CreateContainer(ctx, container)
}

func (s *CSVService) importLEDMappingRow(ctx context.Context, record []string, colIndex map[string]int) error {
	mapping := &models.LEDMapping{
		MappingUUID:        csvField(record, colIndex, "mapping_uuid"),
		BelongsToContainer: csvField(record, colIndex, "belongs_to_container"),
		ControllerUUID:     csvField(record, colIndex, "controller_uuid"),
		PixelStart:         parseInt(csvField(record, colIndex, "pixel_start")),
		PixelEnd:           parseInt(csvField(record, colIndex, "pixel_end")),
		Output:             parseInt(csvField(record, colIndex, "output")),
		Position:           csvField(record, colIndex, "position"),
		Layout:             csvField(record, colIndex, "layout"),
		OrderIndex:         parseInt(csvField(record, colIndex, "order_index")),
		PixelPitchMM:       parseFloat(csvField(record, colIndex, "pixel_pitch_mm")),
		StripWidthMM:       parseFloat(csvField(record, colIndex, "strip_width_mm")),
		StripHeightMM:      parseFloat(csvField(record, colIndex, "strip_height_mm")),
		MountOffsetX:       parseFloat(csvField(record, colIndex, "mount_offset_x")),
		MountOffsetY:       parseFloat(csvField(record, colIndex, "mount_offset_y")),
		CreatedAt:          time.Now(),
		UpdatedAt:          time.Now(),
	}

	if existing, err := s.store.GetLEDMappingByUUID(ctx, mapping.MappingUUID); err == nil {
		*existing = *mapping
		return s.store.UpdateLEDMapping(ctx, existing)
	}

	return s.store.CreateLEDMapping(ctx, mapping)
}

func (s *CSVService) importLEDControllerRow(ctx context.Context, record []string, colIndex map[string]int) error {
	ctrl := &models.LEDController{
		ControllerUUID: csvField(record, colIndex, "controller_uuid"),
		Name:           csvField(record, colIndex, "name"),
		AvahiName:      csvField(record, colIndex, "avahi_name"),
		LANURL:         csvField(record, colIndex, "lan_url"),
		ControllerType: models.LEDControllerType(csvField(record, colIndex, "controller_type")),
		ConnectionType: csvField(record, colIndex, "connection_type"),
		Connected:      parseBool(csvField(record, colIndex, "connected")),
		PixelCount:     parseInt(csvField(record, colIndex, "pixel_count")),
		Configured:     parseBool(csvField(record, colIndex, "configured")),
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	// The confirmed-output snapshot is a JSON column; a corrupt cell degrades
	// to "no snapshot" rather than failing the whole controller row.
	if raw := csvField(record, colIndex, "confirmed_outputs"); strings.TrimSpace(raw) != "" {
		var bindings []models.WLEDOutputBinding
		if err := json.Unmarshal([]byte(raw), &bindings); err == nil {
			ctrl.ConfirmedOutputs = bindings
		}
	}
	// Same degrade-to-empty rule for the effect table (old archives lack the
	// column entirely, which csvField already reads as "").
	if raw := csvField(record, colIndex, "effect_table"); strings.TrimSpace(raw) != "" {
		var table []string
		if err := json.Unmarshal([]byte(raw), &table); err == nil {
			ctrl.EffectTable = table
		}
	}

	if existing, err := s.store.GetLEDControllerByUUID(ctx, ctrl.ControllerUUID); err == nil {
		*existing = *ctrl
		return s.store.UpdateLEDController(ctx, existing)
	}

	return s.store.CreateLEDController(ctx, ctrl)
}

func (s *CSVService) importSettingsRow(ctx context.Context, record []string, colIndex map[string]int) error {
	cfg, err := s.store.GetLibraryConfig(ctx)
	if err != nil {
		cfg = &models.LibraryConfig{}
	}

	cfg.LibraryName = csvField(record, colIndex, "library_name")
	cfg.Timezone = csvField(record, colIndex, "timezone")
	cfg.SetupComplete = parseBool(csvField(record, colIndex, "setup_complete"))
	cfg.SortBy = csvField(record, colIndex, "sort_by")
	// Don't overwrite database_type from import — it's determined at setup time

	// The columns added after the v2 format map by name, so a file written
	// before the expansion simply lacks them: apply each only when present
	// (and non-blank), so an older import cannot zero the stored values.
	setIf := func(col string, fn func(string)) {
		if _, ok := colIndex[col]; ok {
			if v := csvField(record, colIndex, col); v != "" {
				fn(v)
			}
		}
	}
	setIf("fit_clearance_threshold_pct", func(v string) { cfg.FitClearanceThresholdPct = parseInt(v) })
	setIf("overflow_removal_mode", func(v string) { cfg.OverflowRemovalMode = v })
	setIf("checkin_auto_navigate", func(v string) { cfg.CheckInAutoNavigate = parseBool(v) })
	setIf("spine_display", func(v string) { cfg.SpineDisplay = v })

	cfg.UpdatedAt = time.Now()
	if err := s.store.SaveLibraryConfig(ctx, cfg); err != nil {
		return err
	}

	// The WLED settings row travels with the settings section: a restore that
	// applies the settings takes the source's colours and brightness too.
	wledCols := []string{
		"wled_global_brightness", "wled_highlight_color_locate", "wled_highlight_color_return",
		"wled_highlight_colour_suggested_return", "wled_highlight_duration",
		"wled_status_color_missing", "wled_status_color_override",
	}
	hasWLED := false
	for _, col := range wledCols {
		if _, ok := colIndex[col]; ok {
			hasWLED = true
			break
		}
	}
	if !hasWLED {
		return nil // a pre-expansion file carries no WLED settings
	}

	wled, err := s.store.GetWLEDSettings(ctx)
	if err != nil {
		return fmt.Errorf("wled settings: %w", err)
	}
	if wled == nil {
		wled = &models.WLEDSettings{ID: 1}
	}
	setIfWLED := func(col string, fn func(string)) {
		if _, ok := colIndex[col]; ok {
			if v := csvField(record, colIndex, col); v != "" {
				fn(v)
			}
		}
	}
	setIfWLED("wled_global_brightness", func(v string) { wled.GlobalBrightness = parseInt(v) })
	setIfWLED("wled_highlight_color_locate", func(v string) { wled.HighlightColorLocate = v })
	setIfWLED("wled_highlight_color_return", func(v string) { wled.HighlightColorReturn = v })
	setIfWLED("wled_highlight_colour_suggested_return", func(v string) { wled.HighlightColourSuggestedReturn = v })
	// A pre-split (legacy) CSV carries no suggestion column: the restored row
	// must default, not blank, or the next export would write an empty value.
	if wled.HighlightColourSuggestedReturn == "" {
		wled.HighlightColourSuggestedReturn = models.DefaultWLEDColourSuggestedReturn
	}
	setIfWLED("wled_highlight_duration", func(v string) { wled.HighlightDuration = parseInt(v) })
	setIfWLED("wled_status_color_missing", func(v string) { wled.StatusColorMissing = v })
	setIfWLED("wled_status_color_override", func(v string) { wled.StatusColorOverride = v })
	// The mDNS discovery flag shares the wled_settings row (its own settings
	// domain, so its column is not wled_-prefixed): a pre-expansion file
	// simply lacks it, and an empty cell keeps the stored value.
	if _, ok := colIndex["mdns_enabled"]; ok {
		if v := csvField(record, colIndex, "mdns_enabled"); v != "" {
			if b, err := strconv.ParseBool(v); err == nil {
				wled.MDNSEnabled = &b
			}
		}
	}
	wled.UpdatedAt = time.Now()
	return s.store.SaveWLEDSettings(ctx, wled)
}

// --- Helper Functions ---

func boolToStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// mdnsEnabledCSV renders the nullable discovery flag for the settings row:
// an unset flag exports empty (a restore leaves it unset — the env var
// keeps governing).
func mdnsEnabledCSV(s *models.WLEDSettings) string {
	if s.MDNSEnabled == nil {
		return ""
	}
	return boolToStr(*s.MDNSEnabled)
}

// effectTableCSV renders the captured effect table for the CSV cell; empty
// when never captured (old archives carry no such column).
func effectTableCSV(table []string) string {
	if len(table) == 0 {
		return ""
	}
	b, err := json.Marshal(table)
	if err != nil {
		return ""
	}
	return string(b)
}

// confirmedOutputsCSV renders the confirmed-output snapshot as a single JSON
// cell. The csv.Writer quotes it (it contains commas/braces), and the import
// side unquotes and decodes it again.
func confirmedOutputsCSV(bindings []models.WLEDOutputBinding) string {
	if len(bindings) == 0 {
		return ""
	}
	b, err := json.Marshal(bindings)
	if err != nil {
		return ""
	}
	return string(b)
}

func parseBool(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "true" || s == "1" || s == "yes"
}

func parseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func parseInt(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

// colIndexFromRow maps normalized (trimmed, lowercased) header names to column
// positions — the same scheme the books importer uses. A nil/empty header
// yields an empty map, so every lookup reads as zero (v1 tolerance).
func colIndexFromRow(header []string) map[string]int {
	idx := make(map[string]int, len(header))
	for i, col := range header {
		idx[strings.TrimSpace(strings.ToLower(col))] = i
	}
	return idx
}

// csvField returns the record value for a header name, or "" when the column
// is absent from the header or the row is shorter than the index.
func csvField(record []string, colIndex map[string]int, name string) string {
	if i, ok := colIndex[name]; ok && i < len(record) {
		return record[i]
	}
	return ""
}

// formatOptionalInt exports a *int as "" when nil (the CSV null marker).
func formatOptionalInt(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

// formatOptionalFloat exports a *float64 as "" when nil (the CSV null marker).
func formatOptionalFloat(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', 2, 64)
}

// parseNullableInt parses "" as nil; an unparseable value is also nil rather
// than 0 (a corrupt cell must not become a bogus span or size).
func parseNullableInt(s string) *int {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &v
}

// parseNullableFloat is the *float64 analogue of parseNullableInt.
func parseNullableFloat(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// LogImportResult logs the results of an import operation.
func LogImportResult(result interface{}) {
	switch r := result.(type) {
	case *ImportBooksResult:
		log.Printf("Book import complete: %d imported, %d errors", r.Imported, len(r.Errors))
		for _, e := range r.Errors {
			log.Printf("  Import error: %s", e)
		}
	case *ImportConfigResult:
		log.Printf("Config import complete: %d shelves, %d containers, %d LED mappings, %d controllers, settings=%v",
			r.ShelvesImported, r.ContainersImported, r.LEDMapsImported,
			r.ControllersImported, r.SettingsUpdated)
		for _, e := range r.Errors {
			log.Printf("  Import error: %s", e)
		}
	}
}
