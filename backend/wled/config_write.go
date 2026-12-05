// Package wled — config_write.go: SL-managed writes of a controller's LED
// output configuration (the guided "LED outputs" wizard's apply step).
//
// WLED persists its LED hardware in the cfg document: the per-output entries
// live under hw.led.ins (a top-level "outputs" array is the fallback shape
// some builds/forks use), and the pixel buffer size under the top-level
// "leds" object. A cfg POST is a full-document round trip — the WLED web UI
// itself reads the cfg, edits it, and posts the whole thing back — which is
// exactly what this does: it keeps every vendor field it doesn't understand
// byte-for-byte and touches only the keys the wizard manages.
//
// Only the keys the wizard exposes are written:
//
//   - "type": the LED type code (era-specific — the caller must have looked
//     it up against the same era this cfg was parsed with).
//   - "start" / "len": the output's span in the flat pixel buffer.
//   - "limm": the auto-brightness limiter's mA/LED (modern key; an older
//     build that predates it simply ignores the key).
//
// The buffer ("leds"."count") is extended when the new span exceeds it, so
// the firmware's re-init after the cfg save has a big enough pixel buffer;
// it is never shrunk below its current value (other outputs may depend on
// the existing span, and shrinking a buffer WLED didn't ask for is how you
// brick a working setup).
package wled

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ApplyOutputFields is the wizard's editable set for one output. A zero
// MAPerLed means "leave the current limiter setting alone".
type ApplyOutputFields struct {
	Type     int `json:"type"`
	Start    int `json:"start"`
	Length   int `json:"length"`
	MAPerLed int `json:"ma_per_led"`
}

// ApplyOutputConfig writes the wizard's fields for the output at outputIdx to
// the controller's cfg, then returns a FRESH output report (the device
// re-inits its LED hardware on a cfg save, so the pre-write report no longer
// describes the box). The caller is responsible for the semantic guards:
// the output must be addressable and the type era-appropriate (the handler
// enforces both before calling here).
func ApplyOutputConfig(ctx context.Context, httpClient *http.Client, baseURL string, outputIdx int, fields ApplyOutputFields) (*OutputsInfo, error) {
	baseURL = strings.TrimSuffix(baseURL, "/")

	cfgResp, err := getJSON(ctx, httpClient, baseURL+"/json/cfg")
	if err != nil {
		return nil, fmt.Errorf("read /json/cfg from %s: %w", baseURL, err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(cfgResp, &cfg); err != nil {
		return nil, fmt.Errorf("decode /json/cfg from %s: %w", baseURL, err)
	}

	raws, where := locateInsArray(cfg)
	if where == "" || outputIdx < 0 || outputIdx >= len(raws) {
		return nil, fmt.Errorf("output %d is not declared on %s (it declares %d output(s))", outputIdx, baseURL, len(raws))
	}
	entry, ok := raws[outputIdx].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("output %d of %s has an unparseable cfg entry", outputIdx, baseURL)
	}

	entry["type"] = fields.Type
	entry["start"] = fields.Start
	entry["len"] = fields.Length
	if fields.MAPerLed > 0 {
		entry["limm"] = fields.MAPerLed
	}

	// Extend (never shrink) the pixel buffer to cover the new span.
	end := fields.Start + fields.Length
	if end > 1 {
		leds, _ := cfg["leds"].(map[string]any)
		if leds == nil {
			leds = map[string]any{}
			cfg["leds"] = leds
		}
		if count, ok := leds["count"].(float64); !ok || int(count) < end {
			leds["count"] = end
		}
	}

	body, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("encode updated cfg: %w", err)
	}
	if err := postJSON(ctx, httpClient, baseURL+"/json/cfg", body); err != nil {
		return nil, fmt.Errorf("write /json/cfg to %s: %w", baseURL, err)
	}

	info, err := FetchOutputsInfo(ctx, httpClient, baseURL)
	if err != nil {
		// The cfg save succeeded but the post-write read failed: the box is
		// mid-re-init. Report the save as done with a warning-free nil —
		// the caller re-reads on its next poll.
		return nil, fmt.Errorf("cfg written to %s, but the post-write read failed: %w (the layout is saved; the next poll will confirm it)", baseURL, err)
	}
	return info, nil
}

// locateInsArray finds the per-output entry array in a cfg document. It
// returns the entries and a short name of where they live ("") when the
// document has neither known shape.
func locateInsArray(cfg map[string]any) ([]any, string) {
	if hw, ok := cfg["hw"].(map[string]any); ok {
		if led, ok := hw["led"].(map[string]any); ok {
			if ins, ok := led["ins"].([]any); ok {
				return ins, "hw.led.ins"
			}
		}
	}
	if outputs, ok := cfg["outputs"].([]any); ok {
		return outputs, "outputs"
	}
	return nil, ""
}

// postJSON performs a bounded POST of a JSON document. 78's vendor-safe
// write rules apply: application/json content type, 200 required, no
// retry-with-mutation (a failed cfg write is reported, never guessed at).
func postJSON(ctx context.Context, httpClient *http.Client, url string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	return nil
}
