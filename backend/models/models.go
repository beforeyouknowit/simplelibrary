// Package models defines the data structures used throughout SimpleLibrary.
// These structs map to both SQLite tables and CouchDB documents.
package models

import "time"

// Book represents a physical book in the library.
type Book struct {
	BookUUID         string    `json:"book_uuid" db:"book_uuid"`
	ISBN13           string    `json:"isbn13" db:"isbn13"`
	ASIN             string    `json:"asin,omitempty" db:"asin"`
	ASINStore        string    `json:"asin_store,omitempty" db:"asin_store"`
	Title            string    `json:"title" db:"title"`
	Authors          string    `json:"authors" db:"authors"`
	Edition          string    `json:"edition,omitempty" db:"edition"`
	Publisher        string    `json:"publisher,omitempty" db:"publisher"`
	PublisherCountry string    `json:"publisher_country,omitempty" db:"publisher_country"`
	Language         string    `json:"language,omitempty" db:"language"`
	Pages            int       `json:"pages,omitempty" db:"pages"`
	ReleaseYear      int       `json:"release_year,omitempty" db:"release_year"`
	SpineDepth       float64   `json:"spine_depth" db:"spine_depth"`   // millimeters
	SpineLength      float64   `json:"spine_length" db:"spine_length"` // millimeters
	SpineWidth       float64   `json:"spine_width" db:"spine_width"`   // millimeters
	IsCheckedIn      bool      `json:"is_checked_in" db:"is_checked_in"`
	IsMissing        bool      `json:"is_missing" db:"is_missing"`
	FitOverride      bool      `json:"fit_override" db:"fit_override"`             // user opted to store a book that exceeds the container's fit limits
	NeedsPlacement   bool      `json:"needs_placement" db:"needs_placement"`       // checked in, awaiting the user to confirm shelving (surfaces in the Inbox)
	LastLocation     string    `json:"last_location,omitempty" db:"last_location"` // ContainerUUID
	Location         string    `json:"location,omitempty"`                         // Display label (e.g. "A-3"), enriched at response time
	ShelfLetter      string    `json:"shelf_letter,omitempty"`                     // Parent shelf letter (e.g. "D"), enriched at response time
	ShelfDescription string    `json:"shelf_description,omitempty"`                // Parent shelf description (e.g. "Kallax"), enriched at response time
	CoverURL         string    `json:"cover_url,omitempty" db:"cover_url"`
	SpineColour      string    `json:"spine_colour,omitempty" db:"spine_colour"` // average cover colour (hex); computed server-side
	CreatedAt        time.Time `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time `json:"updated_at" db:"updated_at"`
}

// Shelf represents a physical bookshelf (furniture piece) in the library.
// LED mapping is handled through separate LEDMapping records linked to Containers.
type Shelf struct {
	ShelfUUID   string  `json:"shelf_uuid" db:"shelf_uuid"`
	Letter      string  `json:"letter" db:"letter"`                     // "A" through "Z" (scaffolded for AA-ZZ later)
	Description string  `json:"description,omitempty" db:"description"` // e.g., "White IKEA Bekant bookshelf"
	Width       float64 `json:"width,omitempty" db:"width"`             // overall furniture width (mm)
	Height      float64 `json:"height,omitempty" db:"height"`           // overall furniture height (mm)
	Depth       float64 `json:"depth,omitempty" db:"depth"`             // overall furniture depth (mm)
	Ignored     bool    `json:"ignored" db:"ignored"`

	// Reference photo of the bookshelf furniture (stored in backend/shelf-photos/)
	ImageURL string `json:"image_url,omitempty" db:"image_url"` // path or URL to shelf reference photo

	// Reference photo geometry (mm, relative to the shelf's top-left corner on
	// the aggregate canvas; the photo follows its shelf). All-zero = no stored
	// geometry: the photo renders at its upload default (125% of the shelf rect,
	// centred) until the user resizes it on the canvas.
	PhotoX float64 `json:"photo_x,omitempty" db:"photo_x"`
	PhotoY float64 `json:"photo_y,omitempty" db:"photo_y"`
	PhotoW float64 `json:"photo_w,omitempty" db:"photo_w"`
	PhotoH float64 `json:"photo_h,omitempty" db:"photo_h"`

	// Canvas presentation (all-shelves aggregate canvas)
	FillColour string  `json:"fill_colour,omitempty" db:"fill_colour"` // hex; the shelf body colour on the canvas
	CanvasX    float64 `json:"canvas_x,omitempty" db:"canvas_x"`       // mm; the shelf's position on the aggregate canvas
	CanvasY    float64 `json:"canvas_y,omitempty" db:"canvas_y"`       // mm; the shelf's position on the aggregate canvas

	// Grid layout configuration
	GridRows    int    `json:"grid_rows,omitempty" db:"grid_rows"`       // number of rows in the grid
	GridColumns int    `json:"grid_columns,omitempty" db:"grid_columns"` // number of columns in the grid
	FillOrder   string `json:"fill_order,omitempty" db:"fill_order"`     // "reading" (L→R, top→bottom) or "waterfall" (top→bottom, L→R)

	// Uniform container dimensions — applied to all containers when uniform=true
	ContainerWidth  float64 `json:"container_width,omitempty" db:"container_width"`   // mm
	ContainerHeight float64 `json:"container_height,omitempty" db:"container_height"` // mm
	ContainerDepth  float64 `json:"container_depth,omitempty" db:"container_depth"`   // mm

	// TabOrder is the shelf's position in the canonical shelf-tab sequence
	// server-maintained only. The Go server re-canonicalizes it —
	// the demo shelf first (if present), then A->Z by letter — at boot and
	// after every shelf create/update/delete/import. Clients render tabs in
	// this order; a user's drag-rearrangement is a LocalStorage overlay in the
	// browser and is NEVER persisted here. 0 = unassigned (transient window
	// before the next normalization pass assigns it).
	// No omitempty: 0 is meaningful. (Without omitempty the CouchDB
	// ScanDoc round-trip keeps the value; the json tag name drives it.)
	TabOrder int `json:"tab_order" db:"tab_order"`

	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// Container represents an individual storage cell within a shelf grid.
// LED mapping is handled through separate LEDMapping records (1:N relationship).
type Container struct {
	ContainerUUID  string `json:"container_uuid" db:"container_uuid"`
	BelongsToShelf string `json:"belongs_to_shelf" db:"belongs_to_shelf"` // ShelfUUID

	// Grid position within the parent shelf
	GridRow      int    `json:"grid_row" db:"grid_row"`           // 0-based row index
	GridColumn   int    `json:"grid_column" db:"grid_column"`     // 0-based column index
	DisplayLabel string `json:"display_label" db:"display_label"` // computed: "A-1", "D-8"

	// Grid span (container lifecycle): how many grid cells the
	// container covers. Pointer + omitempty ON PURPOSE: a span of 1 must still
	// serialize (a plain int would be dropped by omitempty — the same sentinel
	// bug class as the (0,0) canvas positions). nil = unset, treated as 1.
	SpanRows *int `json:"span_rows,omitempty" db:"span_rows"`
	SpanCols *int `json:"span_cols,omitempty" db:"span_cols"`

	// SpannedBy names the sibling container whose span COVERS this container's
	// cell (the span "merge" semantics): a span absorbs the live
	// records inside it (they are ignored + ghosted, with their books routed
	// through the ignore rules). Reverting the covering span re-enables them
	// automatically. A user-initiated ignore under a span leaves this empty —
	// the user's off is the user's, and un-spanning must not resurrect it.
	SpannedBy string `json:"spanned_by,omitempty" db:"spanned_by"`

	// Physical dimensions (mm) — per-container when non-uniform
	Description string  `json:"description,omitempty" db:"description"`
	Width       float64 `json:"width,omitempty" db:"width"`
	Height      float64 `json:"height,omitempty" db:"height"`
	Depth       float64 `json:"depth,omitempty" db:"depth"`

	// Diagonal edge support (staircase cabinetry) — stored as JSON string
	// Format: {"type":"slope","angle":30.5,"side":"top"}
	DiagonalEdge string `json:"diagonal_edge,omitempty" db:"diagonal_edge"`

	// Canvas position — pixel coordinates on the shelf's virtual canvas image
	CanvasX float64 `json:"canvas_x,omitempty" db:"canvas_x"` // x position in pixels on canvas
	CanvasY float64 `json:"canvas_y,omitempty" db:"canvas_y"` // y position in pixels on canvas
	CanvasW float64 `json:"canvas_w,omitempty" db:"canvas_w"` // width in pixels on canvas
	CanvasH float64 `json:"canvas_h,omitempty" db:"canvas_h"` // height in pixels on canvas

	Ignored   bool      `json:"ignored" db:"ignored"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`

	// Adjusted dimensions (mm) — the user's canvas-resized "virtual" container
	// used to reserve space for other objects on the physical shelf. Nullable:
	// when nil the container is un-adjusted and the fit-check/canvas fall back to
	// the physical Width/Height above. Only width/height are canvas-adjustable
	// (the 2-D canvas); depth always uses the physical Depth.
	AdjustedWidthMM  *float64 `json:"adjusted_width_mm,omitempty" db:"adjusted_width_mm"`
	AdjustedHeightMM *float64 `json:"adjusted_height_mm,omitempty" db:"adjusted_height_mm"`

	// Position of the virtual (canvas-adjusted) container in mm, relative to the
	// top-left of the physical rect. Nullable: nil = coincident with the physical
	// rect (un-adjusted). The UI clamps the virtual rect inside the physical one.
	AdjustedXMM *float64 `json:"adjusted_x_mm,omitempty" db:"adjusted_x_mm"`
	AdjustedYMM *float64 `json:"adjusted_y_mm,omitempty" db:"adjusted_y_mm"`

	// Usage is a transient, computed-at-response-time summary of how much of the
	// container's width is reserved. It is NOT persisted to the database.
	Usage *ContainerUsage `json:"usage,omitempty"`
}

// ContainerUsage summarises how much of a container's width is reserved by books
// whose last_location is that container. "Reserved" means any book physically
// assigned there (checked-out or missing books still reserve their slot, since the
// space is logically theirs). Computed server-side for every client.
type ContainerUsage struct {
	BookCount        int     `json:"book_count"`
	UsedWidthMM      float64 `json:"used_width_mm"`      // Σ of contained books' spine depth
	AvailableWidthMM float64 `json:"available_width_mm"` // max(0, effective width − used)
	EffectiveWidthMM float64 `json:"effective_width_mm"` // adjusted width if set, else physical
}

// EffectiveWidthMM returns the canvas-adjusted width when set, otherwise the
// physical width. This is the value the fit-check and the canvas rely on.
func (c *Container) EffectiveWidthMM() float64 {
	if c.AdjustedWidthMM != nil && *c.AdjustedWidthMM > 0 {
		return *c.AdjustedWidthMM
	}
	return c.Width
}

// EffectiveHeightMM returns the canvas-adjusted height when set, otherwise the
// physical height.
func (c *Container) EffectiveHeightMM() float64 {
	if c.AdjustedHeightMM != nil && *c.AdjustedHeightMM > 0 {
		return *c.AdjustedHeightMM
	}
	return c.Height
}

// IsAdjusted reports whether the user has canvas-resized this container to a
// different width or height than its physical dimensions.
func (c *Container) IsAdjusted() bool {
	return (c.AdjustedWidthMM != nil && *c.AdjustedWidthMM > 0) ||
		(c.AdjustedHeightMM != nil && *c.AdjustedHeightMM > 0)
}

// RowSpan returns the grid row span, treating unset (nil) or non-positive
// values as a single cell. Every span consumer goes through these helpers so
// the nil/1 distinction never leaks into business logic.
func (c *Container) RowSpan() int {
	if c.SpanRows != nil && *c.SpanRows > 0 {
		return *c.SpanRows
	}
	return 1
}

// ColSpan returns the grid column span (see RowSpan).
func (c *Container) ColSpan() int {
	if c.SpanCols != nil && *c.SpanCols > 0 {
		return *c.SpanCols
	}
	return 1
}

// LEDMapping represents a mapping of addressable LED pixels to a container.
// A single container can have multiple LEDMapping records (max 8 per container).
type LEDMapping struct {
	MappingUUID        string `json:"mapping_uuid" db:"mapping_uuid"`
	BelongsToContainer string `json:"belongs_to_container" db:"belongs_to_container"` // ContainerUUID

	ControllerUUID string `json:"controller_uuid" db:"controller_uuid"` // which WLED controller
	PixelStart     int    `json:"pixel_start" db:"pixel_start"`         // start index on controller output
	PixelEnd       int    `json:"pixel_end" db:"pixel_end"`             // end index (inclusive)
	// Output is the index of the WLED output (strip) this mapping is bound
	// to, confirmed at output-configuration time. 0 (the default) means
	// "let the device route": the pixel range addresses global pixels and
	// the device's own segment/output config decides where they land — which
	// is exactly right for single-strip controllers. For confirmed output
	// indices the client adds an "out" key to segment objects; builds that
	// don't understand it (older forks) simply ignore the key.
	Output int `json:"output" db:"output"`
	// WLEDSegment is the stable id of the device segment the provisioning
	// engine created for this mapping (a cfg seg[] entry, one per mapping
	// per data output). -1 = not yet provisioned. Re-provisioning reuses
	// the stored id where the mapping's output is unchanged, and drift
	// detection compares the applied plan against the next cfg read.
	WLEDSegment int    `json:"wled_segment" db:"wled_segment"`
	Position    string `json:"position" db:"position"`       // edge position: "top", "bottom", "left", "right", or custom
	Layout      string `json:"layout" db:"layout"`           // direction/orientation enum
	OrderIndex  int    `json:"order_index" db:"order_index"` // sequence position for insert/append

	// Physical strip mapping — relates virtual pixels to real-world positions
	PixelPitchMM  float64 `json:"pixel_pitch_mm,omitempty" db:"pixel_pitch_mm"`   // mm between adjacent pixels
	StripWidthMM  float64 `json:"strip_width_mm,omitempty" db:"strip_width_mm"`   // installed strip width (mm)
	StripHeightMM float64 `json:"strip_height_mm,omitempty" db:"strip_height_mm"` // installed strip thickness (mm)
	StripLengthMM float64 `json:"strip_length_mm,omitempty" db:"strip_length_mm"` // installed strip length (mm), = pixel span x pitch
	MountOffsetX  float64 `json:"mount_offset_x,omitempty" db:"mount_offset_x"`   // horizontal offset from container top-left (mm)
	MountOffsetY  float64 `json:"mount_offset_y,omitempty" db:"mount_offset_y"`   // vertical offset from container top-left (mm)
	// Strip densities confirmed in the wizard's density block (0 = unknown).
	// LedPerM is the PACKAGING figure (physical LEDs per metre) — it drives
	// the canvas strip's dot count; PxPerM is the spec's virtual
	// (addressable) pixels per metre (the readout + summary row).
	LedPerM float64 `json:"leds_per_m,omitempty" db:"leds_per_m"`
	PxPerM  float64 `json:"px_per_m,omitempty" db:"px_per_m"`

	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// LEDLayout constants — direction/orientation of pixel addressing.
const (
	LayoutHorizontalLTR = "horizontal-lefttoright"
	LayoutHorizontalRTL = "horizontal-righttoleft"
	LayoutVerticalTTB   = "vertical-toptobottom"
	LayoutVerticalBTT   = "vertical-bottomtotop"
	LayoutZigzag        = "zigzag"
	LayoutDiagonalBLTR  = "diagonal-bottomlefttotopright"
	LayoutDiagonalTLBR  = "diagonal-toplefttobottomright"
	LayoutDiagonalTRBL  = "diagonal-toprighttobottomleft"
	LayoutDiagonalBRBL  = "diagonal-bottomrighttotopleft" // typo preserved for consistency
)

// LEDControllerType distinguishes between different controller protocols.
type LEDControllerType string

// LED controller protocol values.
const (
	LEDControllerWLED   LEDControllerType = "wled"
	LEDControllerManual LEDControllerType = "manual"
)

// LEDController represents a WLED (or compatible) controller on the network.
type LEDController struct {
	ControllerUUID string            `json:"controller_uuid" db:"controller_uuid"`
	Name           string            `json:"name,omitempty" db:"name"`
	AvahiName      string            `json:"avahi_name,omitempty" db:"avahi_name"`
	LANURL         string            `json:"lan_url,omitempty" db:"lan_url"`
	ControllerType LEDControllerType `json:"controller_type" db:"controller_type"` // "wled" or "manual"
	ConnectionType string            `json:"connection_type" db:"connection_type"` // "websocket" or "http"
	Connected      bool              `json:"connected" db:"connected"`
	PixelCount     int               `json:"pixel_count,omitempty" db:"pixel_count"`
	// Configured is true once the user has confirmed which of the device's
	// declared LED outputs are bound to SimpleLibrary (the output-
	// configuration step after manual add or mDNS adoption). Until then the
	// controller can connect, but its mappings may target the wrong physical
	// strip on a multi-output box.
	Configured bool `json:"configured" db:"configured"`
	// ConfirmedOutputs is the user-confirmed snapshot of the device's LED
	// outputs (index + label + pixel range), taken at configuration time.
	// It is the constraint the mapping wizard's pixel-range fields enforce.
	// SQLite persists this as a JSON text column; CouchDB as a JSON array.
	ConfirmedOutputs []WLEDOutputBinding `json:"confirmed_outputs,omitempty"`
	// EffectTable is the device's /json/effects list (index = the fx number
	// each effect registers under on THAT build — vendor builds reorder and
	// rename the list), captured at adoption and refreshed on demand. It is
	// what effect-by-name resolution consults before falling back to the
	// stock WLED table. SQLite persists it as a JSON text column.
	EffectTable []string  `json:"effect_table,omitempty"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

// WLEDOutputBinding is one user-confirmed LED output of a WLED controller:
// the device-declared output index (0-based, as reported by /json/cfg) with
// the pixel range it occupies. The pixel range is snapshot here at
// confirmation time so the mapping wizard can clamp its inputs even if the
// device's configuration later changes.
//
// Type and PixelLen snapshot the DEVICE'S DECLARATION at confirmation time
// (the strip's LED type code and firmware-reported pixel count). They are the
// baseline the adopt-configuration modal compares against on its next poll:
// if the user swapped the physical strip on that output (a different type,
// or a shorter/longer one), the modal shows the drift and the save performs
// the mapping reconciliation. 0 means "not recorded" — snapshots saved
// before the fields existed carry no baseline, and the comparison skips
// whatever is unknown rather than guessing.
type WLEDOutputBinding struct {
	Index      int    `json:"index" db:"index"`
	Label      string `json:"label,omitempty" db:"label"`
	PixelStart int    `json:"pixel_start" db:"pixel_start"`
	PixelEnd   int    `json:"pixel_end" db:"pixel_end"` // inclusive
	// Type is the WLED LED type code the device reported when this binding
	// was saved (0 = not recorded).
	Type int `json:"type,omitempty" db:"type"`
	// PixelLen is the firmware-reported pixel count of the output when this
	// binding was saved (0 = not recorded).
	PixelLen int `json:"pixel_len,omitempty" db:"pixel_len"`
	// Era is the firmware era (modern/legacy) the snapshot was taken on. The
	// same type CODE names different chips in the two eras, so the era is
	// what makes the saved snapshot's type readable (and addressable
	// classification correct) when the device is later unreachable and the
	// wizard falls back to it. "" = not recorded (pre-era snapshots).
	Era string `json:"era,omitempty" db:"era"`
	// Ratio is the user-confirmed number of physical LED emitter elements
	// per addressable (virtual) pixel on this output's strip: 1 = a single
	// surface-mount component per pixel (the common case), 3 or 6 = a
	// grouped construction (e.g. the WS2814), 2+ = independent white
	// element(s) alongside the RGB one(s). 0 = not yet known — the LED
	// wizard's Strip Ratio step asks for it (types whose construction the
	// ratio table doesn't know are assumed 1:1 and are never asked).
	// It persists with the binding and is reset to 0 whenever the output's
	// declared type changes (a swapped strip's ratio no longer applies).
	Ratio int `json:"ratio,omitempty" db:"ratio"`
}

// WLEDControllerStatus is the live (in-memory) connection status of a single
// WLED controller, as reported by the WLED manager. This live snapshot is the
// source of truth for client UI; the database LEDController.Connected column
// is kept in sync with these transitions as a convenience snapshot.
type WLEDControllerStatus struct {
	ControllerUUID string `json:"controller_uuid"`
	Name           string `json:"name,omitempty"`
	Connected      bool   `json:"connected"`
}

// BookTransaction records a library operation (checkin, checkout, move, etc.).
type BookTransaction struct {
	TransactionUUID string    `json:"transaction_uuid" db:"transaction_uuid"`
	BookUUID        string    `json:"book_uuid" db:"book_uuid"`
	Type            string    `json:"type" db:"type"` // "checkin", "checkout", "move", "new", "update", "delete", "missing"
	Description     string    `json:"description,omitempty" db:"description"`
	User            string    `json:"user,omitempty" db:"user"`
	Timezone        string    `json:"timezone,omitempty" db:"timezone"`
	Timestamp       time.Time `json:"timestamp" db:"timestamp"`
}

// SystemLog records system-level events.
type SystemLog struct {
	LogUUID   string    `json:"log_uuid" db:"log_uuid"`
	Type      string    `json:"type" db:"type"` // "alert", "status", "shelf", "container", "led", "user", "database"
	Notes     string    `json:"notes,omitempty" db:"notes"`
	Timestamp time.Time `json:"timestamp" db:"timestamp"`
}

// User represents a library user account.
type User struct {
	UserUUID        string    `json:"user_uuid" db:"user_uuid"`
	Username        string    `json:"username" db:"username"`
	EmailAddress    string    `json:"email_address" db:"email_address"`
	FirstName       string    `json:"first_name,omitempty" db:"first_name"`
	LastName        string    `json:"last_name,omitempty" db:"last_name"`
	PasswordHash    string    `json:"-" db:"password_hash"`                   // Never serialized to JSON
	PermissionLevel string    `json:"permission_level" db:"permission_level"` // "admin", "editor", "member", "viewer"
	Timezone        string    `json:"timezone,omitempty" db:"timezone"`
	MoodLightHex    string    `json:"moodlight_hex,omitempty" db:"moodlight_hex"`
	CreatedAt       time.Time `json:"created_at" db:"created_at"`
	LastSeen        time.Time `json:"last_seen" db:"last_seen"`
}

// Default values for WLED settings — used to seed the wled_settings row on
// a fresh database and as fallbacks where no row exists.
const (
	DefaultWLEDBrightness            = 128
	DefaultWLEDColorLocate           = "#FFD500" // drives the WLED animation, canvas highlights, and the locating status rect
	DefaultWLEDColorReturn           = "#00FF66"
	DefaultWLEDColourSuggestedReturn = "#00FF66" // fit-suggestion held light (split from color_return)
	DefaultWLEDHighlightDuration     = 10        // seconds
	DefaultWLEDStatusMissing         = "#BF0000" // spine status indicator: missing book
	DefaultWLEDStatusOverride        = "#BF5000" // spine status indicator: size fit override

	// Effect selection is by NAME, resolved per build against the
	// controller's own effect table (vendor builds reorder/rename the list
	// relative to official WLED — a baked-in fx number would select a
	// different effect on different hardware).
	DefaultWLEDEffectIdentify = "Running" // the identify test animation (a moving band in the identify hue)
	DefaultWLEDEffectLocate   = "Running" // the locate band (same look/speed/width as the identify)
	DefaultWLEDEffectStartup  = "Rainbow" // the brief startup wave
	DefaultWLEDEffectNeutral  = "Solid"   // the resting / off effect

	// WLED segment parameters for the identify effect (sx = speed, ix =
	// width/intensity; 128 is WLED's "medium" default for both).
	DefaultWLEDIdentifySpeed = 128
	DefaultWLEDIdentifyWidth = 128
)

// WLEDSettings stores the persisted WLED configuration (singleton row, id = 1).
// The database is the source of truth; environment variables only seed the
// initial defaults and the Settings page overrides them from here.
type WLEDSettings struct {
	ID                             int    `json:"id" db:"id"`
	GlobalBrightness               int    `json:"global_brightness" db:"global_brightness"` // 0-255
	HighlightColorLocate           string `json:"highlight_color_locate" db:"highlight_color_locate"`
	HighlightColorReturn           string `json:"highlight_color_return" db:"highlight_color_return"`
	HighlightColourSuggestedReturn string `json:"highlight_colour_suggested_return" db:"highlight_colour_suggested_return"` // fit-suggestion held light
	HighlightDuration              int    `json:"highlight_duration" db:"highlight_duration"`                               // seconds
	StatusColorMissing             string `json:"status_color_missing" db:"status_color_missing"`
	StatusColorOverride            string `json:"status_color_override" db:"status_color_override"`
	// MDNSEnabled persists the mDNS auto-discovery toggle. It shares this row
	// (the only singleton with the full persistence plumbing) even though it is
	// a networking setting, not a WLED lighting one. Nullable on purpose: a
	// NULL means "never chosen in the UI" and the MDNS_ENABLED env var governs.
	MDNSEnabled *bool     `json:"mdns_enabled" db:"mdns_enabled"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

// CouchDBConfig stores the setup wizard's database-backend choice + the
// CouchDB connection details (singleton row, id = 1). A row pointing at
// couchdb overrides the environment's COUCHDB_* credentials at the next boot
// (DB wins per field); a row of type "sqlite" (credentials nulled) is the
// switch-back path. An absent row = the environment governs.
type CouchDBConfig struct {
	ID        int       `json:"id" db:"id"`
	Type      string    `json:"type" db:"type"`
	Host      string    `json:"host" db:"host"`
	Port      int       `json:"port" db:"port"`
	User      string    `json:"user" db:"user"`
	Password  string    `json:"password" db:"password"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// LibraryConfig stores instance-level settings (from setup wizard).
type LibraryConfig struct {
	LibraryName   string `json:"library_name" db:"library_name"`
	Timezone      string `json:"timezone" db:"timezone"`
	SetupComplete bool   `json:"setup_complete" db:"setup_complete"`
	SortBy        string `json:"sort_by,omitempty" db:"sort_by"`   // "author", "title", "none"
	DatabaseType  string `json:"database_type" db:"database_type"` // "sqlite" or "couchdb"

	// FitClearanceThresholdPct is the percentage of a container's width/height/depth
	// below which a placement that does fit is flagged "tight", prompting the UI to
	// offer a second (safer) suggestion. Editable in Settings. Default 10.
	FitClearanceThresholdPct int `json:"fit_clearance_threshold_pct,omitempty" db:"fit_clearance_threshold_pct"`
	// OverflowRemovalMode controls the order in which books are removed when a
	// container is shrunk below the space its residents need: "positional" pops
	// from the resized edge (default); "present-first" yields not-present books
	// (missing/checked-out) before present ones. Editable in Settings.
	OverflowRemovalMode string `json:"overflow_removal_mode,omitempty" db:"overflow_removal_mode"`
	// CheckInAutoNavigate (Display): after the Check In page's "Return to Inbox"
	// batch empties the queue, navigate to the Inbox automatically. Default off.
	CheckInAutoNavigate bool `json:"checkin_auto_navigate" db:"checkin_auto_navigate"`
	// SpineDisplay (Display): how much book-spine detail the Shelves canvas
	// renders: "all" (simplified spines even in the aggregate view),
	// "selected" (spines only when a shelf is zoomed in — default) or "none".
	SpineDisplay string    `json:"spine_display,omitempty" db:"spine_display"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
}

// DefaultFitClearanceThresholdPct is the default "tight fit" clearance threshold
// (percent) used when the LibraryConfig row is absent or unset.
const DefaultFitClearanceThresholdPct = 10

// Overflow removal order options for LibraryConfig.OverflowRemovalMode, which controls
// how books are removed when a container is shrunk below the space its residents need.
const (
	OverflowRemovalModePositional   = "positional"    // pop from the resized edge (rightmost-first)
	OverflowRemovalModePresentFirst = "present-first" // yield not-present books first, then present from the edge
)

// DefaultOverflowRemovalMode is the default overflow removal order.
const DefaultOverflowRemovalMode = OverflowRemovalModePositional

// SpineDisplay values: how much book-spine detail the Shelves canvas renders.
const (
	SpineDisplayAll      = "all"      // simplified spines even in the aggregate view
	SpineDisplaySelected = "selected" // spines only when a shelf is zoomed in (default)
	SpineDisplayNone     = "none"     // never render spines on the Shelves canvas
	DefaultSpineDisplay  = SpineDisplaySelected
)

// DefaultShelfFillColour is the canvas body colour for shelves created without
// an explicit colour (a neutral light gray, matching the pre-aggregate canvas).
const DefaultShelfFillColour = "#F5F5F5"

// NeutralSpineColour is the fallback spine colour for books without a cover to
// derive a colour from (e.g. the demo books, when OpenLibrary has no cover).
// A mid gray that reads clearly in both themes.
const NeutralSpineColour = "#8E8E93"

// FitResult is the outcome of the fit-check for one book in one container.
type FitResult struct {
	Checked bool           `json:"checked"`           // false ⇒ skipped (no container / incomplete dimensions / no dims on the container)
	Fits    bool           `json:"fits"`              // true when unchecked (nothing could rule it out)
	Reasons []string       `json:"reasons,omitempty"` // human-readable, only populated when !Fits
	Usage   ContainerUsage `json:"usage,omitempty"`   // the container's occupancy used for the width rule
}

// FitSuggestion is one ranked candidate container returned by the suggestion engine.
type FitSuggestion struct {
	ContainerUUID    string  `json:"container_uuid"`
	DisplayLabel     string  `json:"display_label"`
	ShelfLetter      string  `json:"shelf_letter"`
	Fits             bool    `json:"fits"`
	IsCurrent        bool    `json:"is_current"`         // the container the book is (or was) in
	IsOccupied       bool    `json:"is_occupied"`        // already holds other books
	AvailableWidthMM float64 `json:"available_width_mm"` // free width after placing the book
	TightWidth       bool    `json:"tight_width"`        // clearance < threshold % of width
	TightHeight      bool    `json:"tight_height"`
	TightDepth       bool    `json:"tight_depth"`
	Tight            bool    `json:"tight"`      // any axis tight
	LedMapped        bool    `json:"led_mapped"` // an LED strip is mapped to this container (the UI can mark which chips are physically mappable)
}

// FitSuggestionResponse is the payload for the fit-failure / suggestion flows
// (both the Edit Book modal and the Check-In page consume it).
type FitSuggestionResponse struct {
	BookUUID      string          `json:"book_uuid,omitempty"`
	ContainerUUID string          `json:"container_uuid,omitempty"` // the checked target container
	FitsCurrent   bool            `json:"fits_current"`
	Reasons       []string        `json:"reasons,omitempty"`
	Usage         *ContainerUsage `json:"usage,omitempty"`
	Suggestions   []FitSuggestion `json:"suggestions"`   // ranked: [0]=first, [1]=second
	AnyFitFound   bool            `json:"any_fit_found"` // at least one container fits
}

// LibraryStats holds aggregate statistics for the dashboard and Home Assistant.
type LibraryStats struct {
	TotalBooks      int `json:"total_books"`
	CheckedOut      int `json:"checked_out"`
	CheckedIn       int `json:"checked_in"`
	Missing         int `json:"missing"`
	InboxCount      int `json:"inbox_count"` // books awaiting attention in the Inbox (no location, missing, or checked-in awaiting shelving)
	TotalShelves    int `json:"total_shelves"`
	TotalContainers int `json:"total_containers"`
}
