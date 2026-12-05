package wled

// bench_prototype_test.go — a manual bench tool, hidden from the normal
// suite: it fires the real identify run at a real controller.
//
// Run it from backend/ (point BENCH_URL at your development controller —
// the same address as DEV_WLED_CONTROLLER_IP in the project .env):
//
//	BENCH_URL=http://<your-controller> APP_ENV=development \
//	  go test -count=1 -run TestBenchIdentify -v ./wled/
//
// It always skips unless BENCH_URL is set explicitly, so the regular gate
// is unaffected (it never fires the bench controller on its own). The run is 15 s of the configured identify effect (Running
// 128/128) in a fixed hue across the whole pixel buffer, then the normal
// stop sequence (graceful fade + neutral reset + temp-segment delete), so
// the box always rests dark afterwards. Note: any effect the user has
// playing on the box is stopped by the neutral reset — that is the
// takeover behaviour by design.

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestBenchIdentify(t *testing.T) {
	base := os.Getenv("BENCH_URL")
	if base == "" {
		t.Skip("manual bench tool — set BENCH_URL to your development controller to run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// Zero-value info: the run derives its span from the box's live
	// segments, so it always covers whatever the buffer holds today.
	err := RunIdentify(ctx, http.DefaultClient, base, &OutputsInfo{}, -1,
		15*time.Second, 2*time.Second,
		IdentifyOptions{Colour: 0xFF00FF, EffectName: "Running", Speed: 128, Width: 128})
	t.Logf("identify run ended: err=%v ctx=%v", err, ctx.Err())
}
