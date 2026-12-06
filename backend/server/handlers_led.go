// HTTP handlers for LED mappings and WLED controller operations.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	simplelibmdns "simplelibrary/mdns"
	"simplelibrary/models"
	"simplelibrary/services"
	"simplelibrary/wled"
)

// deviceProbeClient is the bounded HTTP client used to talk directly to a
// WLED controller from request handlers (manual add, output inspection).
var deviceProbeClient = &http.Client{Timeout: 5 * time.Second}

// handleLEDMappingWizard handles POST /api/led-mappings (map LEDs to container with insert/append mode)
func (s *HTTPServer) handleLEDMappingWizard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ContainerUUID         string                       `json:"container_uuid"`
		ControllerUUID        string                       `json:"controller_uuid"`
		Mode                  string                       `json:"mode"` // "append", "insert"
		InsertBeforeContainer string                       `json:"insert_before_container,omitempty"`
		Segments              []services.LEDMappingSegment `json:"segments"` // up to 8 segments
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.ContainerUUID == "" || req.ControllerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid and controller_uuid are required"})
		return
	}

	if len(req.Segments) == 0 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "at least one segment is required"})
		return
	}

	var err error
	switch req.Mode {
	case "insert":
		if req.InsertBeforeContainer == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "insert_before_container is required for insert mode"})
			return
		}
		err = s.shelfSvc.InsertLEDMapping(r.Context(), req.ContainerUUID, req.ControllerUUID,
			req.InsertBeforeContainer, req.Segments)
	default: // "append" is default
		err = s.shelfSvc.MapLEDsToContainer(r.Context(), req.ContainerUUID, req.ControllerUUID, req.Segments)
	}

	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}

	// Play confirmation animation after successful mapping
	if s.wled != nil {
		s.wled.PlayConfirmationAnimation(req.ContainerUUID)
	}

	jsonResponse(w, 200, APIResponse{Success: true})
}

func (s *HTTPServer) handleListLEDControllers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		controllers, err := s.store.ListLEDControllers(r.Context())
		if err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
			return
		}
		if controllers == nil {
			controllers = []models.LEDController{}
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: controllers})
	case http.MethodPost:
		s.handleAddLEDController(w, r)
	default:
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
	}
}

// handleAddLEDController handles POST /api/led-controllers — the manual-add
// path for controllers mDNS never saw (different VLAN, mDNS filtering, a
// custom port, or the user simply typed the address). The URL is verified
// with the same probe as mDNS adoption, the controller row is created and
// dialed, and the device's declared outputs are returned so the UI can go
// straight into the output-configuration step.
func (s *HTTPServer) handleAddLEDController(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string `json:"name"`
		LANURL string `json:"lan_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	lanURL := normalizeControllerURL(req.LANURL)
	if lanURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "lan_url must be a valid http:// or https:// address"})
		return
	}

	// One controller row per device: reject a duplicate URL so a retry can't
	// create a second row (and a second dial) for the same box.
	existing, err := s.store.ListLEDControllers(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}
	for i := range existing {
		if existing[i].LANURL != "" && normalizeControllerURL(existing[i].LANURL) == lanURL {
			jsonResponse(w, 409, APIResponse{
				Success: false,
				Error:   fmt.Sprintf("a controller at %s is already registered (%s)", lanURL, existing[i].Name),
				Data:    existing[i],
			})
			return
		}
	}

	// Verify it is actually a WLED before touching the database.
	probe := simplelibmdns.ProbeWLEDURL(deviceProbeClient, lanURL)
	if !probe.Valid() {
		jsonResponse(w, 400, APIResponse{
			Success: false,
			Error:   "that address does not look like a WLED controller (GET /json reported no WLED identity) — check the URL and that the controller is powered on",
		})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = probe.Name
	}
	if name == "" {
		name = hostFromControllerURL(lanURL)
	}

	ctrl := &models.LEDController{
		ControllerUUID: uuid.New().String(),
		Name:           name,
		LANURL:         lanURL,
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
	}
	// Capture the device's effect table (non-fatal, like at adoption).
	s.captureEffectTable(r.Context(), ctrl)

	if err := s.store.CreateLEDController(r.Context(), ctrl); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "could not save controller: " + err.Error()})
		return
	}
	if s.wled != nil {
		if err := s.wled.AddController(ctrl); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: "controller verified but could not be registered: " + err.Error()})
			return
		}
	}

	// A box the scan had also seen must not linger in the available registry
	// once the user adds it by URL.
	if s.discoverer != nil {
		s.discoverer.MarkAdopted(ctrl.Name, ctrl.AvahiName, lanURL)
	}

	// Best-effort: fetch the declared outputs now so the UI can immediately
	// offer the output-configuration step. A failure here does not undo the
	// successful add — the UI re-fetches on demand.
	data := map[string]any{
		"controller": ctrl,
		"probe":      map[string]string{"name": probe.Name, "version": probe.Version},
	}
	if info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, lanURL); err == nil {
		data["outputs"] = info
	} else {
		data["outputs_error"] = err.Error()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: data})
}

// normalizeControllerURL canonicalizes a user-entered controller address
// (trailing slash stripped); it reports "" for anything that is not an http
// or https URL.
func normalizeControllerURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		if raw == "" {
			return ""
		}
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.TrimSuffix(raw, "/")
}

// hostFromControllerURL extracts the hostname from a controller URL, for a
// sensible display-name fallback.
func hostFromControllerURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Hostname()
}

// joinOutputRatios stamps the SL-side ratio data onto an output report
// (live or snapshot): every output gets the era its type was resolved for,
// and each one with a confirmed snapshot gets the user-confirmed ratio —
// zeroed, with RatioInvalidated, when the device now declares a different
// type for that output (the strip was swapped: the old ratio no longer
// describes it, so the wizard's Strip Ratio step asks again).
//
// b.Type == 0 (a pre-type-recording snapshot) is treated as "unchanged":
// there is no baseline to contradict, so the saved ratio stands.
func joinOutputRatios(ctrl *models.LEDController, info *wled.OutputsInfo) {
	byIndex := make(map[int]models.WLEDOutputBinding, len(ctrl.ConfirmedOutputs))
	for _, b := range ctrl.ConfirmedOutputs {
		byIndex[b.Index] = b
	}
	for i := range info.Outputs {
		o := &info.Outputs[i]
		o.Era = info.OutputsModel
		b, ok := byIndex[o.Index]
		if !ok {
			continue
		}
		if b.Type == 0 || b.Type == o.Type {
			o.Ratio = b.Ratio
		} else {
			o.Ratio = 0
			o.RatioInvalidated = true
		}
	}
}

// handleLEDControllerOutputs handles GET
// /api/led-controllers/outputs?controller_uuid=… OR ?url=… — the
// controller's LED outputs for the mapping wizard. The UUID form prefers a
// LIVE read of the device (both firmware eras); when the box is unreachable
// it falls back to the confirmed-output snapshot taken at configuration
// time. The URL form (the setup wizard's pre-adopt path, where no database
// row exists yet) is live-only: it probes the address for WLED identity,
// reads the device, and 400s/502s when the box is not a WLED or is
// unreachable. Either way the client gets one uniform {outputs, source}
// shape (source = "live" or "snapshot"), so the output tiles + pixel-range
// space are identical in both cases. Nothing is written to the device.
func (s *HTTPServer) handleLEDControllerOutputs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	controllerUUID := r.URL.Query().Get("controller_uuid")
	rawURL := r.URL.Query().Get("url")
	if controllerUUID == "" && rawURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid or url query parameter is required"})
		return
	}

	// The pre-adopt path: the controller is not in the database, so there is
	// no snapshot to fall back on — the read is live-only. The probe mirrors
	// the inspect endpoint's identity check (a dead box fails the probe and
	// 400s, matching inspect semantics).
	if controllerUUID == "" {
		lanURL := normalizeControllerURL(rawURL)
		if lanURL == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "url must be a valid http:// or https:// controller address"})
			return
		}
		if !simplelibmdns.ProbeWLEDURL(deviceProbeClient, lanURL).Valid() {
			jsonResponse(w, 400, APIResponse{
				Success: false,
				Error:   "that address does not look like a WLED controller (GET /json reported no WLED identity) — check that it is powered on and on the same network",
			})
			return
		}
		info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, lanURL)
		if err != nil {
			jsonResponse(w, 502, APIResponse{
				Success: false,
				Error:   fmt.Sprintf("cannot read the controller's configuration at %s: %v", lanURL, err),
			})
			return
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
			"outputs": info,
			"types":   wled.LEDTypeCatalog(info.OutputsModel),
			"source":  "live",
		}})
		return
	}

	ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), controllerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
		return
	}
	if ctrl.LANURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller has no LAN URL"})
		return
	}

	info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, ctrl.LANURL)
	if err == nil {
		joinOutputRatios(ctrl, info)
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
			"outputs": info,
			"types":   wled.LEDTypeCatalog(info.OutputsModel),
			"source":  "live",
		}})
		return
	}

	// The device is unreachable: fall back to the saved confirmed-output
	// snapshot, so the wizard can still show the last-known outputs (flagged
	// as a snapshot) and the user can still walk the rest of the steps.
	// Type names + addressable classification are re-derived era-aware on
	// the server (the snapshot records the era); nothing is guessed client-side.
	if len(ctrl.ConfirmedOutputs) > 0 {
		snap := &wled.OutputsInfo{Outputs: []wled.Output{}}
		for _, b := range ctrl.ConfirmedOutputs {
			snap.Outputs = append(snap.Outputs, wled.Output{
				Index:       b.Index,
				Label:       b.Label,
				Type:        b.Type,
				TypeName:    wled.LEDTypeName(b.Type, b.Era),
				Addressable: wled.IsAddressableType(b.Type, b.Era),
				PixelStart:  b.PixelStart,
				PixelLen:    b.PixelLen,
				Era:         b.Era,
				Ratio:       b.Ratio,
			})
		}
		snap.Name = ctrl.Name
		if snap.OutputsModel == "" && len(snap.Outputs) > 0 {
			snap.OutputsModel = snap.Outputs[0].Era
		}
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
			"outputs": snap,
			"types":   wled.LEDTypeCatalog(snap.OutputsModel),
			"source":  "snapshot",
		}})
		return
	}

	jsonResponse(w, 502, APIResponse{
		Success: false,
		Error:   fmt.Sprintf("cannot reach the controller at %s: %v — check that it is powered on and on the same network", ctrl.LANURL, err),
	})
}

// handleApplyLEDOutput handles POST /api/led-controllers/apply-output — the
// guided "LED outputs" wizard's apply step: it writes the wizard's fields
// (type / start / length / mA-per-LED) to ONE of the controller's outputs
// via a full cfg round-trip, and returns a fresh output report.
//
// The request takes a URL rather than a controller UUID on purpose: in the
// adopt modal the user adopts an output's layout before the controller's row
// is persisted, and the modal already holds the URL. The addressable/type
// guards live here so no other caller can write a nonsense layout.
func (s *HTTPServer) handleApplyLEDOutput(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		URL         string `json:"url"`
		OutputIndex int    `json:"output_index"`
		Type        int    `json:"type"`
		Start       int    `json:"start"`
		Length      int    `json:"length"`
		MAPerLed    int    `json:"ma_per_led"` // 0 = leave the limiter as-is
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	lanURL := normalizeControllerURL(req.URL)
	if lanURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "url must be a valid http:// or https:// controller address"})
		return
	}
	if req.Length < 1 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "length must be at least 1 pixel"})
		return
	}
	if req.Start < 0 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "start must be 0 or greater"})
		return
	}
	// A typo guard: the cfg write extends the pixel buffer to fit the span,
	// so an implausibly long strip ("100000") would over-allocate the
	// firmware's RAM and brick the box. Real product strips top out far
	// below this.
	if req.Start+req.Length > 10000 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: fmt.Sprintf("a strip of %d pixels is implausibly long — please re-check the length from the strip's packaging", req.Start+req.Length)})
		return
	}

	info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, lanURL)
	if err != nil {
		jsonResponse(w, 502, APIResponse{Success: false, Error: fmt.Sprintf("cannot reach the controller at %s: %v", lanURL, err)})
		return
	}
	out, ok := info.DeclaredOutput(req.OutputIndex)
	if !ok {
		jsonResponse(w, 404, APIResponse{Success: false, Error: fmt.Sprintf("output %d is not declared on this controller (it declares %d output(s))", req.OutputIndex, len(info.Outputs))})
		return
	}
	if !out.Addressable {
		jsonResponse(w, 400, APIResponse{Success: false, Error: fmt.Sprintf("output %d (%s) is a non-addressable output — only data outputs can be configured", req.OutputIndex, out.TypeName)})
		return
	}
	if !wled.IsAddressableType(req.Type, info.OutputsModel) {
		jsonResponse(w, 400, APIResponse{Success: false, Error: fmt.Sprintf("LED type %d is not an addressable type on this firmware build", req.Type)})
		return
	}

	newInfo, err := wled.ApplyOutputConfig(r.Context(), deviceProbeClient, lanURL, req.OutputIndex, wled.ApplyOutputFields{
		Type: req.Type, Start: req.Start, Length: req.Length, MAPerLed: req.MAPerLed,
	})
	if err != nil {
		jsonResponse(w, 502, APIResponse{Success: false, Error: err.Error()})
		return
	}

	log.Printf("WLED output %d of %s reconfigured: type=%d start=%d len=%d ma=%d", req.OutputIndex, lanURL, req.Type, req.Start, req.Length, req.MAPerLed)
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
		"outputs": newInfo,
		"source":  "live",
	}})
}

// handleConfigureLEDController handles POST /api/led-controllers/configure —
// the user's confirmation of which of the device's declared outputs are
// bound to SimpleLibrary (and the pixel range each occupies). Each submitted
// range is validated against a FRESH read of the device, so the snapshot is
// always one the hardware actually reported.
func (s *HTTPServer) handleConfigureLEDController(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ControllerUUID   string                     `json:"controller_uuid"`
		ConfirmedOutputs []models.WLEDOutputBinding `json:"confirmed_outputs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.ControllerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid is required"})
		return
	}

	ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), req.ControllerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
		return
	}
	if ctrl.LANURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller has no LAN URL"})
		return
	}

	// The snapshot as it stands BEFORE this save — the drift baseline the
	// reconciliation below compares against.
	oldBindings := ctrl.ConfirmedOutputs

	// Re-read the device and validate every confirmed range against the
	// declared outputs. Out-of-range or unknown indices are rejected rather
	// than silently clamped: a mis-confirmed range would light the wrong
	// pixels of the wrong strip, which is worse than no light.
	info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, ctrl.LANURL)
	if err != nil {
		jsonResponse(w, 502, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("cannot reach the controller at %s to verify the outputs: %v", ctrl.LANURL, err),
		})
		return
	}
	if err := applyConfirmedOutputs(ctrl, req.ConfirmedOutputs, info); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: err.Error()})
		return
	}

	if err := s.store.UpdateLEDController(r.Context(), ctrl); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "could not save the confirmed outputs: " + err.Error()})
		return
	}

	// Drift reconciliation: any output whose declaration changed since the
	// saved baseline (the strip was swapped) may now be shorter than the
	// mappings built for it. Mappings that no longer fit the output's NEW
	// pixel range are removed so the containers can be mapped again; ones
	// that still fit are kept, exactly as the modal's warning promised.
	removed, err := s.reconcileDriftedMappings(r.Context(), ctrl.ControllerUUID, oldBindings, info)
	if err != nil {
		log.Printf("WLED controller configured: %s (%s) — mapping reconciliation failed: %v", ctrl.Name, ctrl.LANURL, err)
		removed = 0
	}

	log.Printf("WLED controller configured: %s (%s) — %d output(s) confirmed, %d stale mapping(s) removed", ctrl.Name, ctrl.LANURL, len(req.ConfirmedOutputs), removed)
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
		"controller":       ctrl,
		"removed_mappings": removed,
	}})
}

// handleSaveOutputRatio handles POST /api/led-controllers/output-ratio —
// the LED wizard's Strip Ratio step persisting the user-confirmed
// physical-emitter:virtual-pixel ratio for one of the controller's
// confirmed outputs. The ratio lives on the CONFIRMED-OUTPUT BINDING (it is
// a property of the strip wired to that output, not of any one mapping):
// it outlives individual mappings on the output, and output re-configuration
// resets it when the declared type changes. ratio 0 clears a saved ratio
// (back to "unknown" — the step asks again next time).
func (s *HTTPServer) handleSaveOutputRatio(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ControllerUUID string `json:"controller_uuid"`
		OutputIndex    int    `json:"output_index"`
		Ratio          int    `json:"ratio"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.ControllerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid is required"})
		return
	}
	// 0 = clear a saved ratio; anything else must be a plausible one.
	if req.Ratio != 0 && !wled.PlausibleRatio(req.Ratio) {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "ratio must be 0 (clear) or between 1 and 64 physical LEDs per virtual pixel"})
		return
	}

	ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), req.ControllerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
		return
	}
	if !ctrl.Configured {
		jsonResponse(w, 409, APIResponse{Success: false, Error: "this controller's outputs are not configured yet — configure them (Settings → LED) before confirming a strip ratio"})
		return
	}
	for i := range ctrl.ConfirmedOutputs {
		if ctrl.ConfirmedOutputs[i].Index != req.OutputIndex {
			continue
		}
		ctrl.ConfirmedOutputs[i].Ratio = req.Ratio
		if err := s.store.UpdateLEDController(r.Context(), ctrl); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: "could not save the strip ratio: " + err.Error()})
			return
		}
		log.Printf("WLED output ratio saved: %s output %d ratio=%d", ctrl.Name, req.OutputIndex, req.Ratio)
		jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{"controller": ctrl}})
		return
	}
	jsonResponse(w, 400, APIResponse{Success: false, Error: fmt.Sprintf("output %d is not one of this controller's confirmed outputs", req.OutputIndex)})
}

// applyConfirmedOutputs validates the user-confirmed output ranges against a
// fresh read of the device and writes them onto the controller (marking it
// configured). Out-of-range or unknown indices are rejected rather than
// silently clamped: a mis-confirmed range would light the wrong pixels of
// the wrong strip, which is worse than no light.
func applyConfirmedOutputs(ctrl *models.LEDController, confirmed []models.WLEDOutputBinding, info *wled.OutputsInfo) error {
	oldBindingByIndex := make(map[int]models.WLEDOutputBinding, len(ctrl.ConfirmedOutputs))
	for _, b := range ctrl.ConfirmedOutputs {
		oldBindingByIndex[b.Index] = b
	}
	for i, b := range confirmed {
		declared, ok := info.DeclaredOutput(b.Index)
		if !ok {
			return fmt.Errorf("confirmed output %d does not exist on this device (it declares %d output(s))", b.Index, len(info.Outputs))
		}
		if b.PixelStart < declared.PixelStart || b.PixelEnd < b.PixelStart || b.PixelEnd > declared.PixelStart+declared.PixelLen-1 {
			return fmt.Errorf("confirmed output %d (%s) pixel range %d-%d falls outside its declared range %d-%d",
				b.Index, declared.Label, b.PixelStart, b.PixelEnd, declared.PixelStart, declared.PixelStart+declared.PixelLen-1)
		}
		confirmed[i].Label = declared.Label
		confirmed[i].PixelStart = b.PixelStart
		confirmed[i].PixelEnd = b.PixelEnd
		// Snapshot the device's CURRENT declaration (type code + pixel count
		// + era). The server sets these from its own fresh read — never from
		// the client — so the drift baseline in the database is one the
		// hardware actually reported.
		confirmed[i].Type = declared.Type
		confirmed[i].PixelLen = declared.PixelLen
		confirmed[i].Era = info.OutputsModel

		// The ratio is USER knowledge, not device state — the wizard submits
		// it, the adopt-configuration modal does not. Three cases: the
		// client confirmed one (keep it, unless the strip's type changed);
		// the client said nothing (0) and the strip is unchanged (inherit the
		// saved one — legacy clients predate the field); the declared type
		// changed (reset to 0: a swapped strip's ratio no longer applies, so
		// the Strip Ratio step asks again).
		confirmed[i].Ratio = b.Ratio
		if old, ok := oldBindingByIndex[b.Index]; ok {
			if old.Type != declared.Type {
				confirmed[i].Ratio = 0
			} else if confirmed[i].Ratio == 0 {
				confirmed[i].Ratio = old.Ratio
			}
		}
	}
	ctrl.Configured = true
	ctrl.ConfirmedOutputs = confirmed
	return nil
}

// wledOutputChange is one drift finding: a saved confirmed output whose
// device declaration no longer matches (type and/or pixel count), with what
// a save will do about the mappings bound to it.
type wledOutputChange struct {
	Index       int    `json:"index"`
	Label       string `json:"label"`
	TypeChanged bool   `json:"type_changed"`
	OldTypeName string `json:"old_type_name,omitempty"`
	NewTypeName string `json:"new_type_name,omitempty"`
	OldLen      int    `json:"old_len"`
	NewLen      int    `json:"new_len"`
	// Mappings is how many LED mappings are bound to that output.
	Mappings int `json:"mappings"`
	// Reset is how many of those no longer fit the output's NEW pixel range
	// and will be removed when the user saves the configuration (0 = every
	// mapping still fits, or the output only changed type at equal length).
	Reset int `json:"reset"`
}

// diffWLEDOutputs compares the controller's saved confirmed-output snapshot
// against a fresh poll of the device. A binding counts as changed when the
// device now reports a different type code or a different pixel count (an
// output that vanished entirely is the extreme case: everything on it
// resets). Baselines that were never recorded (0) are skipped — there is
// nothing to compare against, and guessing would scare the user for nothing.
func (s *HTTPServer) diffWLEDOutputs(ctx context.Context, ctrl *models.LEDController, info *wled.OutputsInfo) []wledOutputChange {
	if !ctrl.Configured || len(ctrl.ConfirmedOutputs) == 0 {
		return nil
	}
	mappings, err := s.store.ListLEDMappingsByController(ctx, ctrl.ControllerUUID)
	if err != nil {
		mappings = nil // drift display degrades; reconciliation is safe to skip
	}

	var changes []wledOutputChange
	for _, binding := range ctrl.ConfirmedOutputs {
		oldName := wled.LEDTypeName(binding.Type, info.OutputsModel) // "Type N" when 0/unknown
		declared, stillThere := info.DeclaredOutput(binding.Index)
		if !stillThere {
			bound, reset := mappingDrift(binding, mappings, -1, -1)
			if bound == 0 && binding.Type == 0 && binding.PixelLen == 0 {
				continue // never recorded, nothing on it, vanished — nothing to say
			}
			changes = append(changes, wledOutputChange{
				Index:       binding.Index,
				Label:       binding.Label,
				TypeChanged: binding.Type != 0,
				OldTypeName: oldName,
				OldLen:      binding.PixelLen,
				Mappings:    bound,
				Reset:       reset,
			})
			continue
		}

		typeChanged := binding.Type != 0 && declared.Type != binding.Type
		lenChanged := binding.PixelLen > 0 && declared.PixelLen != binding.PixelLen
		if !typeChanged && !lenChanged {
			continue
		}

		bound, reset := mappingDrift(binding, mappings, declared.PixelStart, declared.PixelStart+declared.PixelLen-1)
		changes = append(changes, wledOutputChange{
			Index:       binding.Index,
			Label:       binding.Label,
			TypeChanged: typeChanged,
			OldTypeName: oldName,
			NewTypeName: declared.TypeName,
			OldLen:      binding.PixelLen,
			NewLen:      declared.PixelLen,
			Mappings:    bound,
			Reset:       reset,
		})
	}
	return changes
}

// mappingDrift counts the mappings bound to one output and how many of them
// no longer fit the output's new pixel range (newStart/newEnd inclusive;
// negative values mean the output is gone, so every bound mapping overflows).
func mappingDrift(binding models.WLEDOutputBinding, mappings []models.LEDMapping, newStart, newEnd int) (bound, overflow int) {
	// `mappings` is already this controller's (the caller listed by
	// controller UUID), so the output index is the only filter needed.
	for i := range mappings {
		m := &mappings[i]
		if m.Output != binding.Index {
			continue
		}
		bound++
		if newStart < 0 || m.PixelStart < newStart || m.PixelEnd > newEnd {
			overflow++
		}
	}
	return bound, overflow
}

// reconcileDriftedMappings performs the mapping cleanup the drift warning
// promised. For every output whose declaration changed since the saved
// baseline, each mapping on that output is kept when it still fits the
// output's NEW pixel range (an equal-or-longer strip) and deleted when it no
// longer does (the strip shrank, or the output vanished) — the containers
// then simply show as unmapped, ready for the wizard.
func (s *HTTPServer) reconcileDriftedMappings(ctx context.Context, controllerUUID string, oldBindings []models.WLEDOutputBinding, info *wled.OutputsInfo) (int, error) {
	if len(oldBindings) == 0 {
		return 0, nil
	}
	oldByIndex := make(map[int]models.WLEDOutputBinding, len(oldBindings))
	for _, b := range oldBindings {
		oldByIndex[b.Index] = b
	}

	mappings, err := s.store.ListLEDMappingsByController(ctx, controllerUUID)
	if err != nil {
		return 0, fmt.Errorf("list the controller's mappings: %w", err)
	}
	if len(mappings) == 0 {
		return 0, nil
	}

	removed := 0
	for i := range mappings {
		m := &mappings[i]
		old, wasConfirmed := oldByIndex[m.Output]
		if !wasConfirmed {
			continue // its output was never confirmed — nothing to reconcile
		}
		declared, stillThere := info.DeclaredOutput(m.Output)
		changed := (old.Type != 0 && (!stillThere || declared.Type != old.Type)) ||
			(old.PixelLen > 0 && (!stillThere || declared.PixelLen != old.PixelLen))
		if !changed {
			continue
		}
		if stillThere && m.PixelStart >= declared.PixelStart && m.PixelEnd <= declared.PixelStart+declared.PixelLen-1 {
			continue // still fits the new range — keep
		}
		if err := s.store.DeleteLEDMappingByUUID(ctx, m.MappingUUID); err != nil {
			return removed, fmt.Errorf("delete stale mapping %s: %w", m.MappingUUID, err)
		}
		removed++
	}
	return removed, nil
}

// handleDiscoveredWLEDs handles GET /api/led-controllers/discovered — the
// verified WLED controllers the scan has seen that the user has NOT adopted
// yet (the panel's "available" list). Entries that match a database row by
// name or URL are filtered out: the database is the source of truth, so a
// box adopted through any path (manual URL add included) is never offered
// twice.
func (s *HTTPServer) handleDiscoveredWLEDs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	discovered := []simplelibmdns.DiscoveredWLED{}
	if s.discoverer != nil {
		discovered = s.discoverer.GetDiscovered()
	}

	lower := func(v string) string { return strings.ToLower(strings.TrimSpace(v)) }
	host := func(lanURL string) string {
		u, err := url.Parse(lanURL)
		if err != nil {
			return ""
		}
		return strings.ToLower(u.Hostname())
	}

	rows, err := s.store.ListLEDControllers(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}
	adopted := make(map[string]bool, len(rows)*2)
	for i := range rows {
		adopted[lower(rows[i].Name)] = true
		adopted[lower(rows[i].AvahiName)] = true
		if h := host(rows[i].LANURL); h != "" {
			adopted[h] = true
		}
	}

	filtered := discovered[:0]
	for _, entry := range discovered {
		known := lower(entry.Name) != "" && adopted[lower(entry.Name)]
		if !known && lower(entry.AvahiName) != "" {
			known = adopted[lower(entry.AvahiName)]
		}
		if !known {
			known = adopted[host(entry.LANURL)]
		}
		if !known {
			filtered = append(filtered, entry)
		}
	}
	if filtered == nil {
		filtered = []simplelibmdns.DiscoveredWLED{}
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: filtered})
}

// handleInspectLEDController handles GET
// /api/led-controllers/inspect?lan_url=… — the adopt-configuration modal's
// "poll the controller" call: a bounded probe for WLED identity plus a live
// read of the device's declared LED outputs. It works on controllers the
// user has NOT adopted yet (address-based), so the modal can show the box's
// configuration before it exists in the database.
func (s *HTTPServer) handleInspectLEDController(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	lanURL := normalizeControllerURL(r.URL.Query().Get("lan_url"))
	if lanURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "lan_url query parameter is required"})
		return
	}

	probe := simplelibmdns.ProbeWLEDURL(deviceProbeClient, lanURL)
	if !probe.Valid() {
		jsonResponse(w, 400, APIResponse{
			Success: false,
			Error:   "that address does not look like a WLED controller (GET /json reported no WLED identity) — check that it is powered on and on the same network",
		})
		return
	}

	info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, lanURL)
	if err != nil {
		jsonResponse(w, 502, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("cannot read the controller's configuration at %s: %v", lanURL, err),
		})
		return
	}

	data := map[string]any{
		"probe":   map[string]string{"name": probe.Name, "version": probe.Version},
		"outputs": info,
		// The guided wizard's type dropdown, era-matched to this box: the
		// same catalog the outputs endpoint serves, so the modal stays a
		// single-poll data source.
		"types": wled.LEDTypeCatalog(info.OutputsModel),
	}

	// The modal passes the controller's UUID when it already exists in the
	// library (an adopted box being re-adopted/refresed… re-poll'd). Then the
	// saved confirmed-output snapshot is compared against this fresh read, so
	// a strip the user swapped on the device is surfaced BEFORE they save.
	if controllerUUID := r.URL.Query().Get("controller_uuid"); controllerUUID != "" {
		if ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), controllerUUID); err == nil {
			if changes := s.diffWLEDOutputs(r.Context(), ctrl, info); len(changes) > 0 {
				data["changes"] = changes
			}
		}
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: data})
}

// handleAdoptLEDController handles POST /api/led-controllers/adopt — the
// user's explicit adoption of a discovered (or manually typed) controller:
// create the row, dial it, and (when the user confirmed outputs in the same
// modal) save that configuration. This is the ONLY path — besides the
// manual-add POST — that writes a controller to the database from the
// discovery side; the scan itself never does.
func (s *HTTPServer) handleAdoptLEDController(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		Name             string                     `json:"name"`
		LANURL           string                     `json:"lan_url"`
		AvahiName        string                     `json:"avahi_name"`
		ConfirmedOutputs []models.WLEDOutputBinding `json:"confirmed_outputs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	lanURL := normalizeControllerURL(req.LANURL)
	if lanURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "lan_url must be a valid http:// or https:// address"})
		return
	}

	existing, err := s.store.ListLEDControllers(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: err.Error()})
		return
	}
	for i := range existing {
		if existing[i].LANURL != "" && normalizeControllerURL(existing[i].LANURL) == lanURL {
			jsonResponse(w, 409, APIResponse{
				Success: false,
				Error:   fmt.Sprintf("a controller at %s is already registered (%s)", lanURL, existing[i].Name),
				Data:    existing[i],
			})
			return
		}
	}

	probe := simplelibmdns.ProbeWLEDURL(deviceProbeClient, lanURL)
	if !probe.Valid() {
		jsonResponse(w, 400, APIResponse{
			Success: false,
			Error:   "that address does not look like a WLED controller (GET /json reported no WLED identity) — check the URL and that the controller is powered on",
		})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = probe.Name
	}
	if name == "" {
		name = hostFromControllerURL(lanURL)
	}

	ctrl := &models.LEDController{
		ControllerUUID: uuid.New().String(),
		Name:           name,
		AvahiName:      req.AvahiName,
		LANURL:         lanURL,
		ControllerType: models.LEDControllerWLED,
		ConnectionType: "websocket",
	}
	// Capture the device's effect table at adoption (one /json/effects GET;
	// non-fatal — the stock table stays the fallback until a capture lands).
	s.captureEffectTable(r.Context(), ctrl)

	if s.wled != nil {
		if err := s.wled.AddController(ctrl); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: "controller verified but could not be registered: " + err.Error()})
			return
		}
	} else {
		if err := s.store.CreateLEDController(r.Context(), ctrl); err != nil {
			jsonResponse(w, 500, APIResponse{Success: false, Error: "could not save controller: " + err.Error()})
			return
		}
	}

	// The box is now the user's: clear it from the discovery registry
	// (available list + any prior declined record).
	if s.discoverer != nil {
		s.discoverer.MarkAdopted(ctrl.Name, ctrl.AvahiName, lanURL)
	}

	data := map[string]any{
		"controller": ctrl,
		"configured": false,
		"probe":      map[string]string{"name": probe.Name, "version": probe.Version},
	}

	// The modal confirms the outputs the user intends to use; when some were
	// submitted, validate them against a fresh device read and persist. A
	// failure here does not undo the adoption — the controller stays
	// registered (unconfigured) and the UI surfaces the error.
	if len(req.ConfirmedOutputs) > 0 {
		info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, lanURL)
		if err != nil {
			data["configure_error"] = fmt.Sprintf("controller adopted, but its outputs could not be verified: %v", err)
		} else {
			// The capture ran before the row existed; the table rides in on the
			// same persistence pass as the confirmed outputs.
			s.captureEffectTable(r.Context(), ctrl)
		}
		if err := applyConfirmedOutputs(ctrl, req.ConfirmedOutputs, info); err != nil {
			data["configure_error"] = err.Error()
		} else if err := s.store.UpdateLEDController(r.Context(), ctrl); err != nil {
			data["configure_error"] = "controller adopted, but its configuration could not be saved: " + err.Error()
		} else {
			data["configured"] = true
		}
	}

	// The row must survive a server restart in EVERY adoption path, not just
	// the confirmed-outputs one: when the manager owns the in-memory client
	// and no outputs were confirmed, nothing above created the row, and a
	// restart would silently lose the adoption (gap noted 2026-11-30; the
	// effect-table capture rides along in the same row). When the
	// no-manager branch ran, the row already exists and this is a no-op.
	if _, err := s.store.GetLEDControllerByUUID(r.Context(), ctrl.ControllerUUID); err != nil {
		if err := s.store.CreateLEDController(r.Context(), ctrl); err != nil {
			log.Printf("WLED controller persist for %s: %v (the adoption stands; the row waits for the next save)", ctrl.Name, err)
		}
	}

	log.Printf("WLED controller adopted: %s (%s) — %d output(s) confirmed", ctrl.Name, lanURL, len(req.ConfirmedOutputs))
	jsonResponse(w, 200, APIResponse{Success: true, Data: data})
}

// handleAbandonLEDController handles POST /api/led-controllers/abandon — the
// user's explicit removal of an adopted controller: its LED mappings are
// deleted (they would otherwise dangle), the row is removed, the live client
// is disconnected, and the box is remembered as declined for the duration of
// the discovery session so the scan does not immediately re-offer it (a full
// mDNS off → on cycle resets the registry, after which the box is offered
// again). The physical controller itself is untouched.
func (s *HTTPServer) handleAbandonLEDController(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ControllerUUID string `json:"controller_uuid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.ControllerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid is required"})
		return
	}

	ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), req.ControllerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
		return
	}

	removed, err := s.store.DeleteLEDMappingsByController(r.Context(), ctrl.ControllerUUID)
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "could not remove the controller's LED mappings: " + err.Error()})
		return
	}
	if err := s.store.DeleteLEDController(r.Context(), ctrl.ControllerUUID); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "could not delete the controller: " + err.Error()})
		return
	}

	if s.wled != nil {
		s.wled.RemoveController(ctrl.ControllerUUID)
	}
	if s.discoverer != nil {
		s.discoverer.MarkDeclined(ctrl.Name, ctrl.AvahiName, ctrl.LANURL)
	}

	log.Printf("WLED controller abandoned: %s (%s) — %d mapping(s) removed", ctrl.Name, ctrl.LANURL, removed)
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{"removed_mappings": removed}})
}

// handleIdentifyLEDController handles POST /api/led-controllers/identify —
// the user-initiated identify animation (a single-hue pulse on a temporary
// segment) on a controller, targeted at the whole device (output -1 or
// absent), one declared output, or an explicit 1-based sub-range within that
// output (pixel_start/pixel_end). It runs over plain HTTP in a goroutine and
// returns immediately with the run mode so the UI can display the button.
//
// duration_secs 0 = HOLD: the run stays on until POST identify/stop (the
// wizard sends it on step exit / close / save; the button's re-press sends
// it as a toggle). A server-side backstop (HeldBackstop) still bounds a
// hold run, so a dead browser cannot leave the strip lit.
func (s *HTTPServer) handleIdentifyLEDController(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ControllerUUID string `json:"controller_uuid"`
		LANURL         string `json:"lan_url"`
		Output         *int   `json:"output"`
		// The run's single hue (0xRRGGBB) — the button's random pick, echoed
		// by its swatch. The wire name c1 is kept from the old two-band
		// payload; the legacy c2/palette/effect fields are accepted but
		// unused (the pulse is brightness-driven; the vendor build drops
		// palette fields regardless).
		Colour       int    `json:"c1"`
		SecondColour int    `json:"c2"`
		Palette      int    `json:"palette"`
		Effect       string `json:"effect"`
		// 0 = hold; 15 is the default.
		DurationSecs *float64 `json:"duration_secs"`
		// 1-based WITHIN the targeted output (the wizard's local space);
		// absent = the whole output / device. Clamped to the output's
		// declared span on the device side.
		PixelStart *int `json:"pixel_start"`
		PixelEnd   *int `json:"pixel_end"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	// The target is resolved before the payload is validated: an unknown
	// controller 404s regardless of the (missing) animation fields.
	lanURL := ""
	if strings.TrimSpace(req.LANURL) != "" {
		lanURL = normalizeControllerURL(req.LANURL)
	}
	if lanURL == "" {
		if req.ControllerUUID == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid or lan_url is required"})
			return
		}
		ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), req.ControllerUUID)
		if err != nil {
			jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
			return
		}
		lanURL = normalizeControllerURL(ctrl.LANURL)
		if lanURL == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "controller has no LAN URL"})
			return
		}
	}

	for _, c := range []int{req.Colour, req.SecondColour} {
		if c < 0 || c > 0xFFFFFF {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "colour values must be 0..0xFFFFFF"})
			return
		}
	}
	if req.Colour == 0 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "the identify colour (c1) is required"})
		return
	}
	if req.Palette < 0 || req.Palette > 100 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "palette index out of range"})
		return
	}
	duration := 15 * time.Second
	holding := false
	if req.DurationSecs != nil {
		if *req.DurationSecs < 0 || *req.DurationSecs > 60 {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "duration_secs must be between 0 and 60"})
			return
		}
		if *req.DurationSecs == 0 {
			holding = true
		} else {
			duration = time.Duration(*req.DurationSecs * float64(time.Second))
		}
	}
	if req.PixelStart != nil && *req.PixelStart < 1 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "pixel_start must be >= 1"})
		return
	}
	if req.PixelEnd != nil && *req.PixelEnd < 1 {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "pixel_end must be >= 1"})
		return
	}

	output := -1
	if req.Output != nil {
		output = *req.Output
	}

	info, err := wled.FetchOutputsInfo(r.Context(), deviceProbeClient, lanURL)
	if err != nil {
		jsonResponse(w, 502, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("cannot reach the controller at %s: %v", lanURL, err),
		})
		return
	}
	if output >= 0 {
		if _, ok := info.DeclaredOutput(output); !ok {
			jsonResponse(w, 400, APIResponse{Success: false, Error: fmt.Sprintf("output %d is not declared on this controller (it declares %d output(s))", output, len(info.Outputs))})
			return
		}
	}

	const fade = 500 * time.Millisecond

	parentCtx, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := parentCtx, cancelParent
	if holding {
		// A hold run persists until the stop endpoint; the backstop keeps a
		// dead browser from leaving the strip lit.
		var cancelBackstop context.CancelFunc
		ctx, cancelBackstop = context.WithTimeout(parentCtx, wled.HeldBackstop)
		cancel = func() { cancelBackstop(); cancelParent() }
	}

	runDuration := duration
	if holding {
		runDuration = 0
	}
	pixelStart, pixelEnd := 0, 0
	if req.PixelStart != nil {
		pixelStart = *req.PixelStart
	}
	if req.PixelEnd != nil {
		pixelEnd = *req.PixelEnd
	}

	// The run supersedes any identify already in flight for this address (the
	// user's repeated presses — or a range change mid-run — must not race the
	// older run's stop sequence), and the 200 returns immediately.
	done := make(chan struct{})
	cleanup, superseded := wled.SupersedeIdentify(lanURL, cancel, done)
	go func() {
		defer close(done)
		defer cancel()
		defer cleanup()
		// A superseded run's stop sequence runs on a FRESH context and
		// outlives its cancellation: its neutral takeover disables every
		// live segment, including a replacement that created its temp
		// segment in the meantime. Wait for the superseded cleanup to
		// finish before creating ours, so our segment is never killed by
		// the older run (the range-resize glitch: the new band flashed,
		// the whole strip went dark, the run kept "playing" on a dead
		// segment).
		if err := wled.WaitSuperseded(ctx, superseded); err != nil {
			return // a stop or a newer press won the race; the superseded cleanup still runs
		}
		if err := wled.RunIdentify(ctx, deviceProbeClient, lanURL, info, output, runDuration, fade, wled.IdentifyOptions{
			Colour:      req.Colour,
			PixelStart:  pixelStart,
			PixelEnd:    pixelEnd,
			EffectName:  s.cfg.WLED.EffectIdentify,
			NeutralName: s.cfg.WLED.EffectNeutral,
			Speed:       s.cfg.WLED.IdentifySpeed,
			Width:       s.cfg.WLED.IdentifyWidth,
		}); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			log.Printf("WLED identify run failed for %s: %v", lanURL, err)
		}
	}()

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
		"duration": runDuration.Seconds(),
		"hold":     holding,
	}})
}

// handleStopIdentifyLEDController handles POST /api/led-controllers/identify/stop
// — stops the in-flight identify run for a controller (the identify button's
// re-press sends it as a toggle; the wizard sends it on step exit / modal
// close / save). The run's stop sequence (fade + neutral takeover + temp-
// segment deletion) then completes asynchronously on the server. 200 with
// stopped=false when nothing was in flight (idempotent).
func (s *HTTPServer) handleStopIdentifyLEDController(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ControllerUUID string `json:"controller_uuid"`
		LANURL         string `json:"lan_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	lanURL := ""
	if strings.TrimSpace(req.LANURL) != "" {
		lanURL = normalizeControllerURL(req.LANURL)
	}
	if lanURL == "" {
		if req.ControllerUUID == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid or lan_url is required"})
			return
		}
		ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), req.ControllerUUID)
		if err != nil {
			jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
			return
		}
		lanURL = normalizeControllerURL(ctrl.LANURL)
		if lanURL == "" {
			jsonResponse(w, 400, APIResponse{Success: false, Error: "controller has no LAN URL"})
			return
		}
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{"stopped": wled.StopIdentify(lanURL)}})
}

// captureEffectTable reads the device's own /json/effects list into the
// controller row (vendor builds reorder/rename the effect table relative to
// official WLED, and effect selection is by name against it). The fetch is
// NON-FATAL: an unreachable box or an unsupported endpoint leaves the stored
// table untouched, and effect resolution degrades to the stock WLED table.
func (s *HTTPServer) captureEffectTable(ctx context.Context, ctrl *models.LEDController) {
	lanURL := normalizeControllerURL(ctrl.LANURL)
	if lanURL == "" {
		return
	}
	table, err := wled.FetchEffects(ctx, deviceProbeClient, lanURL)
	if err != nil {
		log.Printf("WLED effect-table capture for %s: %v (the stock table remains the resolution fallback)", ctrl.Name, err)
		return
	}
	ctrl.EffectTable = table
}

// handleRefreshLEDEffectTable handles POST /api/led-controllers/effect-table/refresh
// — re-reads the device's /json/effects and re-persists it on the controller
// row (the wizard and the adopt modal call it on open: firmware updates
// silently change the table, and the persisted copy is what resolution
// consults). Also re-seeds the in-memory client's cached table so the next
// effect write in this process uses the fresh one. 502 when the device
// doesn't answer — the stored table keeps serving in the meantime.
func (s *HTTPServer) handleRefreshLEDEffectTable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ControllerUUID string `json:"controller_uuid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.ControllerUUID) == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid is required"})
		return
	}

	ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), req.ControllerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
		return
	}

	lanURL := normalizeControllerURL(ctrl.LANURL)
	table, err := wled.FetchEffects(r.Context(), deviceProbeClient, lanURL)
	if err != nil {
		jsonResponse(w, 502, APIResponse{Success: false, Error: "the controller didn't answer the effect-table read (its stored table keeps serving): " + err.Error()})
		return
	}

	ctrl.EffectTable = table
	if err := s.store.UpdateLEDController(r.Context(), ctrl); err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "could not persist the effect table: " + err.Error()})
		return
	}
	// Re-seed the in-memory client (its cached table predates the refresh).
	if s.wled != nil {
		s.wled.SetEffectTable(req.ControllerUUID, table)
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{
		"effect_table": ctrl.EffectTable,
	}})
}

// handleGetWLEDStatus returns the live (in-memory) connection status of every
// managed WLED controller. Unlike the database `connected` column (written
// only on discovery/import), this reflects the WLED manager's current
// WebSocket state — the source of truth for client UI.
func (s *HTTPServer) handleGetWLEDStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	statuses := []models.WLEDControllerStatus{}
	if s.wled != nil {
		statuses = s.wled.ControllerStatuses()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: statuses})
}

// handleGetWLEDSLocateState returns the locate/highlight animations currently
// in flight (server-authoritative). Canvases fetch this on mount so a locate
// begun while their canvas was unmounted (e.g. triggered from the Books page
// or the Edit Book modal) re-lights its container instead of being silently
// missed; expires_at lets each client arm a bounded safety timer in case the
// led_highlight_done event is ever lost.
func (s *HTTPServer) handleGetWLEDSLocateState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	highlights := []wled.ActiveHighlight{}
	if s.wled != nil {
		highlights = s.wled.ActiveHighlights()
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: highlights})
}

// handleGetLEDMappingsByContainer retrieves LED mappings for a specific container.
func (s *HTTPServer) handleGetLEDMappingsByContainer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	containerUUID := r.URL.Query().Get("container_uuid")
	if containerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid query parameter is required"})
		return
	}

	mappings, err := s.store.ListLEDMappingsByContainer(r.Context(), containerUUID)
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to list LED mappings"})
		return
	}

	if mappings == nil {
		mappings = []models.LEDMapping{}
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: mappings})
}

// handleListLEDMappings handles GET /api/led-mappings/all — every mapping in
// the library in one fetch (the Shelves page's all-shelves canvas renders a
// summary strip per container from this).
func (s *HTTPServer) handleListLEDMappings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	mappings, err := s.store.ListLEDMappings(r.Context())
	if err != nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to list LED mappings"})
		return
	}
	if mappings == nil {
		mappings = []models.LEDMapping{}
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: mappings})
}

// handleSaveLEDMapping saves a new LED mapping for a container.
func (s *HTTPServer) handleSaveLEDMapping(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ContainerUUID  string  `json:"container_uuid"`
		ControllerUUID string  `json:"controller_uuid"`
		PixelStart     int     `json:"pixel_start"`
		PixelEnd       int     `json:"pixel_end"`
		Output         int     `json:"output"`   // confirmed WLED output index (0 = device routing)
		Position       string  `json:"position"` // "top", "bottom", "left", "right", or custom
		Layout         string  `json:"layout"`   // "horizontal" or "vertical"
		OrderIndex     int     `json:"order_index"`
		PixelPitchMM   float64 `json:"pixel_pitch_mm"`
		StripWidthMM   float64 `json:"strip_width_mm"`
		StripHeightMM  float64 `json:"strip_height_mm"`
		StripLengthMM  float64 `json:"strip_length_mm"`
		MountOffsetX   float64 `json:"mount_offset_x"`
		MountOffsetY   float64 `json:"mount_offset_y"`
		LedPerM        float64 `json:"leds_per_m"`
		PxPerM         float64 `json:"px_per_m"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.ContainerUUID == "" || req.ControllerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid and controller_uuid are required"})
		return
	}

	if req.PixelStart < 0 || req.PixelEnd <= req.PixelStart {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid pixel range"})
		return
	}

	if req.Layout == "" {
		req.Layout = "horizontal"
	}

	// Create the LED mapping
	mapping := &models.LEDMapping{
		MappingUUID:        uuid.New().String(),
		BelongsToContainer: req.ContainerUUID,
		ControllerUUID:     req.ControllerUUID,
		PixelStart:         req.PixelStart,
		PixelEnd:           req.PixelEnd,
		Output:             req.Output,
		Position:           req.Position, // "top", "bottom", "left", "right", or custom
		Layout:             req.Layout,
		OrderIndex:         req.OrderIndex,
		PixelPitchMM:       req.PixelPitchMM,
		StripWidthMM:       req.StripWidthMM,
		StripHeightMM:      req.StripHeightMM,
		StripLengthMM:      req.StripLengthMM,
		MountOffsetX:       req.MountOffsetX,
		MountOffsetY:       req.MountOffsetY,
		LedPerM:            req.LedPerM,
		PxPerM:             req.PxPerM,
	}

	if err := s.store.CreateLEDMapping(r.Context(), mapping); err != nil {
		log.Printf("handleSaveLEDMapping: failed to create mapping: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to save LED mapping"})
		return
	}

	// Play confirmation animation on the new mapping
	if s.wled != nil {
		s.wled.PlayConfirmationAnimation(req.ContainerUUID)
	}

	// Idempotent re-apply: the device's segment set now includes the new
	// mapping (fire-and-forget — the save does not wait on the device).
	s.reprovisionAfterMappingChange(req.ControllerUUID)

	log.Printf("LED mapping saved: container=%s, controller=%s, pixels=%d-%d, position=%s",
		req.ContainerUUID, req.ControllerUUID, req.PixelStart, req.PixelEnd, req.Position)

	jsonResponse(w, 200, APIResponse{Success: true, Data: mapping})
}

// handleUpdateLEDMapping updates an existing LED mapping's position, dimensions, and layout.
// It loads the existing row and applies only the provided fields, so fields not sent by the
// client (e.g. controller, order index) are preserved.
func (s *HTTPServer) handleUpdateLEDMapping(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		MappingUUID    string  `json:"mapping_uuid"`
		ContainerUUID  string  `json:"container_uuid"`
		ControllerUUID string  `json:"controller_uuid"`
		PixelStart     int     `json:"pixel_start"`
		PixelEnd       int     `json:"pixel_end"`
		Output         int     `json:"output"`
		Position       string  `json:"position"`
		Layout         string  `json:"layout"`
		OrderIndex     int     `json:"order_index"`
		PixelPitchMM   float64 `json:"pixel_pitch_mm"`
		StripWidthMM   float64 `json:"strip_width_mm"`
		StripHeightMM  float64 `json:"strip_height_mm"`
		StripLengthMM  float64 `json:"strip_length_mm"`
		MountOffsetX   float64 `json:"mount_offset_x"`
		MountOffsetY   float64 `json:"mount_offset_y"`
		LedPerM        float64 `json:"leds_per_m"`
		PxPerM         float64 `json:"px_per_m"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.MappingUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "mapping_uuid is required"})
		return
	}

	if req.PixelStart < 0 || req.PixelEnd <= req.PixelStart {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid pixel range"})
		return
	}

	existing, err := s.store.GetLEDMappingByUUID(r.Context(), req.MappingUUID)
	if err != nil || existing == nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "mapping not found"})
		return
	}

	// Apply provided values onto the existing mapping
	existing.PixelStart = req.PixelStart
	existing.PixelEnd = req.PixelEnd
	existing.Output = req.Output
	existing.Position = req.Position
	if req.Layout != "" {
		existing.Layout = req.Layout
	}
	if existing.Layout == "" {
		existing.Layout = "horizontal"
	}
	existing.MountOffsetX = req.MountOffsetX
	existing.MountOffsetY = req.MountOffsetY
	if req.PixelPitchMM > 0 {
		existing.PixelPitchMM = req.PixelPitchMM
	}
	if req.StripWidthMM > 0 {
		existing.StripWidthMM = req.StripWidthMM
	}
	if req.StripHeightMM > 0 {
		existing.StripHeightMM = req.StripHeightMM
	}
	if req.StripLengthMM > 0 {
		existing.StripLengthMM = req.StripLengthMM
	}
	// Density is wizard-owned: only replace when the client sends a real
	// value, so an offset/layout update from the Edit modal never wipes it.
	if req.LedPerM > 0 {
		existing.LedPerM = req.LedPerM
	}
	if req.PxPerM > 0 {
		existing.PxPerM = req.PxPerM
	}
	if req.OrderIndex != 0 {
		existing.OrderIndex = req.OrderIndex
	}
	if req.ContainerUUID != "" {
		existing.BelongsToContainer = req.ContainerUUID
	}
	if req.ControllerUUID != "" {
		existing.ControllerUUID = req.ControllerUUID
	}

	if err := s.store.UpdateLEDMapping(r.Context(), existing); err != nil {
		log.Printf("handleUpdateLEDMapping: failed to update mapping: %v", err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to update LED mapping"})
		return
	}

	log.Printf("LED mapping updated: %s (pixels %d-%d, position=%s, layout=%s, offset=%d,%d)",
		req.MappingUUID, existing.PixelStart, existing.PixelEnd, existing.Position, existing.Layout,
		int(existing.MountOffsetX), int(existing.MountOffsetY))

	// Idempotent re-apply: the device's segment span now matches the edit.
	s.reprovisionAfterMappingChange(existing.ControllerUUID)

	jsonResponse(w, 200, APIResponse{Success: true, Data: existing})
}

// handleDeleteLEDMapping removes a single LED mapping (the Edit LED Strip
// modal's "Delete this mapping" action). It is registered on the
// /api/led-mappings/ subtree; the exact sub-routes (save / update / container
// / all) have their own registrations and take precedence, so this only ever
// sees a bare mapping UUID.
func (s *HTTPServer) handleDeleteLEDMapping(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	uuid := strings.Trim(strings.TrimPrefix(strings.Trim(r.URL.Path, "/"), "api/led-mappings"), "/")
	if uuid == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "mapping uuid is required"})
		return
	}
	// Defensive: the reserved sub-routes are registered separately and win,
	// but never treat a keyword as a UUID.
	switch uuid {
	case "save", "update", "container", "all":
		jsonResponse(w, 404, APIResponse{Success: false, Error: "not found"})
		return
	}

	existing, err := s.store.GetLEDMappingByUUID(r.Context(), uuid)
	if err != nil || existing == nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "mapping not found"})
		return
	}

	if err := s.store.DeleteLEDMappingByUUID(r.Context(), uuid); err != nil {
		log.Printf("handleDeleteLEDMapping: failed to delete mapping %s: %v", uuid, err)
		jsonResponse(w, 500, APIResponse{Success: false, Error: "failed to delete LED mapping"})
		return
	}

	log.Printf("LED mapping deleted: %s (container %s, controller %s)",
		uuid, existing.BelongsToContainer, existing.ControllerUUID)

	// Idempotent re-apply: the device's segment set sheds the deleted mapping.
	s.reprovisionAfterMappingChange(existing.ControllerUUID)

	jsonResponse(w, 200, APIResponse{Success: true, Data: existing})
}

// handleStopAllAnimations stops all animations on a controller.
func (s *HTTPServer) handleStopAllAnimations(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Development-only endpoint: it settles every controller to the neutral
	// rest, which is a debugging convenience, not a production capability.
	// The Dashboard's button is dev-gated in the frontend; this guard keeps
	// the API itself equally gated (a hidden button is not a boundary).
	if !s.cfg.AppEnv.IsDevelopment() {
		jsonResponse(w, 403, APIResponse{Success: false, Error: "stop-animations is a development-only endpoint"})
		return
	}

	var req struct {
		ControllerUUID string `json:"controller_uuid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if s.wled == nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "WLED manager not available"})
		return
	}

	// An empty controller_uuid targets every registered controller.
	s.wled.StopAllAnimations(req.ControllerUUID)

	jsonResponse(w, 200, APIResponse{Success: true})
}

// handleLocateContainer plays a locate animation on all LED strips mapped to the given container.
func (s *HTTPServer) handleLocateContainer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ContainerUUID string `json:"container_uuid"`
		ColorHex      string `json:"color_hex,omitempty"`     // e.g. "#FFAA00"
		DurationSecs  int    `json:"duration_secs,omitempty"` // default: 10
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	if req.ContainerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "container_uuid is required"})
		return
	}

	if s.wled == nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "WLED manager not available"})
		return
	}

	// Use defaults if not provided
	if req.ColorHex == "" {
		req.ColorHex = s.cfg.WLED.HighlightColorLocate
	}
	if req.DurationSecs <= 0 {
		req.DurationSecs = s.cfg.WLED.HighlightDuration
	}

	done := s.wled.LocateContainer(req.ContainerUUID, req.ColorHex, req.DurationSecs)

	// Broadcast the LED highlight lifecycle to connected clients so canvases
	// can drive a status indicator from the animation itself (not a local
	// timer). The active event fires immediately; the done event fires when
	// the animation goroutines have actually finished (duration + fade + off).
	if s.wsServer != nil {
		s.wsServer.broadcast("led_highlight_active", map[string]any{
			"kind":           wled.HighlightKindLocate,
			"container_uuid": req.ContainerUUID,
			"duration":       req.DurationSecs,
			// The canvas prefers the payload colour over its own settings token,
			// so a custom locate colour lights the canvas identically to the strip.
			"color_hex": req.ColorHex,
		})
		go func() {
			<-done
			s.wsServer.broadcast("led_highlight_done", map[string]any{
				"kind":           wled.HighlightKindLocate,
				"container_uuid": req.ContainerUUID,
			})
		}()
	}

	jsonResponse(w, 200, APIResponse{Success: true})
}

// handleScanWLEDNetwork triggers an mDNS scan for WLED controllers on the network.
func (s *HTTPServer) handleScanWLEDNetwork(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if s.discoverer == nil {
		jsonResponse(w, 500, APIResponse{Success: false, Error: "mDNS discoverer not available"})
		return
	}

	// Trigger a rescan of the network for WLED controllers
	s.discoverer.Rescan()

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]string{
		"message": "Network scan initiated. Results will be available shortly.",
	}})
}

// handleHeldHighlights lights the LED strips of the given containers with a
// gentle 2 Hz brightness pulse — the "highlight available" cue for the
// fit-suggestion and return-confirmation flows: the user is reading the modal
// and walking to the shelf, so the light stays on (pulsing) until released
// rather than running a timed wave that expires while they decide. It
// replaces any previously-held highlights.
//
// The pulse colour comes from the request's kind: "suggestion" →
// the persisted colour_suggested_return; anything else (absent/unknown, the
// pre-split clients) → the persisted color_return.
//
// Response data: { lit: [container_uuid, ...] } — the subset that actually
// has a strip on a registered controller (the client can mark exactly those
// chips). Broadcasts led_highlight_active (kind "held") per lit container so
// open canvases light up immediately.
func (s *HTTPServer) handleHeldHighlights(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ContainerUUIDs []string `json:"container_uuids"`
		Kind           string   `json:"kind"` // "suggestion" | "return" (absent/unknown → return)
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}

	// The held light's colour follows the flow: fit suggestions pulse in the
	// persisted colour_suggested_return, returns in the persisted
	// color_return (the pre-split default for absent/unknown kinds).
	heldKind := wled.NormaliseHeldKind(req.Kind)
	colour := s.cfg.WLED.HighlightColorReturn
	if heldKind == wled.HeldContextSuggestion {
		colour = s.cfg.WLED.HighlightColourSuggestedReturn
	}

	lit := []string{}
	if s.wled != nil {
		lit = s.wled.StartHeldHighlights(req.ContainerUUIDs, colour, heldKind)
	}

	if s.wsServer != nil {
		for _, uuid := range lit {
			s.wsServer.broadcast("led_highlight_active", map[string]any{
				"kind":           wled.HighlightKindHeld,
				"container_uuid": uuid,
				"context":        heldKind,
				"duration":       int(wled.HeldBackstop.Seconds()),
				"color_hex":      colour,
			})
		}
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{"lit": lit}})
}

// handleReleaseHeldHighlights turns off held highlights. An empty / absent
// container list releases ALL of them (the modal closed, or the
// placement/return resolved). Broadcasts led_highlight_done (kind "held") per
// released container so open canvases revert.
func (s *HTTPServer) handleReleaseHeldHighlights(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ContainerUUIDs []string `json:"container_uuids"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}

	released := []string{}
	if s.wled != nil {
		released = s.wled.ReleaseHeldHighlights(req.ContainerUUIDs)
	}

	if s.wsServer != nil {
		for _, uuid := range released {
			s.wsServer.broadcast("led_highlight_done", map[string]any{
				"kind":           wled.HighlightKindHeld,
				"container_uuid": uuid,
			})
		}
	}

	jsonResponse(w, 200, APIResponse{Success: true, Data: map[string]any{"released": released}})
}

// handleReprovisionLEDController handles POST /api/led-controllers/re-provision —
// the adopted row's [Re-provision]: makes the device's layout track
// SL's model. The engine (wled.Provision) supersedes the cfg's segment array
// with one segment per mapping on the data outputs, sizes the pixel buffer,
// and drives the box to the neutral resting state. The applied plan is
// persisted onto the mapping rows (the stable segment ids the drift
// detection later compares against the next cfg read).
func (s *HTTPServer) handleReprovisionLEDController(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonResponse(w, 405, APIResponse{Success: false, Error: "method not allowed"})
		return
	}

	var req struct {
		ControllerUUID string `json:"controller_uuid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "invalid JSON"})
		return
	}
	if req.ControllerUUID == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller_uuid is required"})
		return
	}

	ctrl, err := s.store.GetLEDControllerByUUID(r.Context(), req.ControllerUUID)
	if err != nil {
		jsonResponse(w, 404, APIResponse{Success: false, Error: "controller not found"})
		return
	}
	if ctrl.LANURL == "" {
		jsonResponse(w, 400, APIResponse{Success: false, Error: "controller has no LAN URL"})
		return
	}

	plan, warning, err := s.reprovisionController(r.Context(), req.ControllerUUID)
	if err != nil {
		jsonResponse(w, 502, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("could not provision the controller at %s: %v", ctrl.LANURL, err),
		})
		return
	}

	data := map[string]any{"plan": plan}
	if warning != "" {
		data["warning"] = warning
	}
	jsonResponse(w, 200, APIResponse{Success: true, Data: data})
}

// reprovisionController is the shared seam of the re-provision flow: it runs
// the provisioning engine for one controller (one segment per mapping on the
// data outputs, buffer sized, neutral resting state) and persists the applied
// plan onto the mapping rows. The returned warning is non-fatal (the layout
// was saved; only the resting-state write failed); err is a hard failure
// (nothing was written).
func (s *HTTPServer) reprovisionController(ctx context.Context, controllerUUID string) (*wled.ProvisionPlan, string, error) {
	mappings, err := s.store.ListLEDMappingsByController(ctx, controllerUUID)
	if err != nil {
		return nil, "", fmt.Errorf("could not read the controller's mappings: %w", err)
	}

	ctrl, err := s.store.GetLEDControllerByUUID(ctx, controllerUUID)
	if err != nil || ctrl.LANURL == "" {
		return nil, "", fmt.Errorf("controller has no LAN URL")
	}

	// Segment names come from the containers' display labels ("C-2"), so the
	// segments are recognisable if the user ever opens the WLED UI.
	names := map[string]string{}
	if containers, err := s.store.ListContainers(ctx); err == nil {
		for i := range containers {
			if containers[i].DisplayLabel != "" {
				names[containers[i].ContainerUUID] = containers[i].DisplayLabel
			}
		}
	}

	plan, err := wled.Provision(ctx, deviceProbeClient, ctrl.LANURL, mappings, names)
	if err != nil && plan == nil {
		return nil, "", fmt.Errorf("provisioning %s failed: %w", ctrl.LANURL, err)
	}

	// Persist the applied plan: the stable segment id on each mapping row
	// (the drift baseline). Skipped mappings keep their previous id.
	for i := range mappings {
		m := mappings[i]
		for _, seg := range plan.Segments {
			if seg.Mapping == m.MappingUUID {
				m.WLEDSegment = seg.ID
				break
			}
		}
		if m.WLEDSegment >= 0 {
			if err := s.store.UpdateLEDMapping(ctx, &m); err != nil {
				log.Printf("re-provision: persisting the segment id for mapping %s failed: %v", m.MappingUUID, err)
			}
		}
	}

	if err != nil {
		// The layout IS saved when only the resting-state write failed.
		return plan, err.Error(), nil
	}
	return plan, "", nil
}

// reprovisionAfterMappingChange is the idempotent re-apply hook: after any
// mapping mutation the controller's layout is re-provisioned so the device
// tracks SL's model. Fire-and-forget on a detached context — the mutation
// itself must not wait on (or fail because of) the device; a persistent
// divergence will surface as drift on the next poll instead.
func (s *HTTPServer) reprovisionAfterMappingChange(controllerUUID string) {
	if controllerUUID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, warning, err := s.reprovisionController(ctx, controllerUUID); err != nil {
			log.Printf("auto re-provision of %s failed: %v", controllerUUID, err)
		} else if warning != "" {
			log.Printf("auto re-provision of %s: %v", controllerUUID, warning)
		} else {
			log.Printf("auto re-provision of %s complete", controllerUUID)
		}
	}()
}
