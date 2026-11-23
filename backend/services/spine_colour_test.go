package services_test

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/services"
)

// writeCoverFile writes a solid-colour JPEG cover file into the cache directory.
func writeCoverFile(t *testing.T, dir, name string, c color.Color) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 120, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 120; x++ {
			img.Set(x, y, c)
		}
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
}

func newSpineColourService(t *testing.T) (*services.CoverCacheService, string) {
	t.Helper()
	dir := t.TempDir()
	svc := services.NewCoverCacheService(simplelib.CoverCacheConfig{
		Enabled: true,
		Path:    dir,
	})
	return svc, dir
}

// assertHexClose compares a hex colour to a wanted RGB triple with a per-channel
// tolerance (lossy JPEG encoding of solid fills drifts slightly).
func assertHexClose(t *testing.T, hex string, wantR, wantG, wantB, tol int) {
	t.Helper()
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		t.Fatalf("parse %q: %v", hex, err)
	}
	if d := r - wantR; d < -tol || d > tol {
		t.Errorf("r = %d, want %d ± %d (from %q)", r, wantR, tol, hex)
	}
	if d := g - wantG; d < -tol || d > tol {
		t.Errorf("g = %d, want %d ± %d (from %q)", g, wantG, tol, hex)
	}
	if d := b - wantB; d < -tol || d > tol {
		t.Errorf("b = %d, want %d ± %d (from %q)", b, wantB, tol, hex)
	}
}

func TestSpineColour_AverageCover(t *testing.T) {
	svc, dir := newSpineColourService(t)

	writeCoverFile(t, dir, "9780000000010-L.jpg", color.RGBA{R: 255, G: 0, B: 0, A: 255})

	hex, err := svc.AverageCoverColour("9780000000010")
	if err != nil {
		t.Fatalf("AverageCoverColour failed: %v", err)
	}
	if !strings.HasPrefix(hex, "#") || len(hex) != 7 {
		t.Fatalf("hex = %q, want 7-char hex string", hex)
	}
	assertHexClose(t, hex, 255, 0, 0, 8)
}

func TestSpineColour_UserUploadPreferred(t *testing.T) {
	svc, dir := newSpineColourService(t)

	// Both an OL cached L variant (red) and a user upload (green) exist;
	// the upload must win (same priority as cover URL resolution).
	writeCoverFile(t, dir, "9780000000011-L.jpg", color.RGBA{R: 255, G: 0, B: 0, A: 255})
	uploadDir := filepath.Join(dir, "user-uploads")
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		t.Fatalf("mkdir user-uploads: %v", err)
	}
	writeCoverFile(t, uploadDir, "9780000000011.jpg", color.RGBA{R: 0, G: 255, B: 0, A: 255})

	hex, err := svc.AverageCoverColour("9780000000011")
	if err != nil {
		t.Fatalf("AverageCoverColour failed: %v", err)
	}
	assertHexClose(t, hex, 0, 255, 0, 8)
}

func TestSpineColour_MissingCover(t *testing.T) {
	svc, _ := newSpineColourService(t)

	hex, err := svc.AverageCoverColour("9780000000012")
	if hex != "" {
		t.Errorf("hex = %q, want empty for missing cover", hex)
	}
	if err == nil {
		t.Error("AverageCoverColour should fail for a missing cover")
	}
}

func TestSpineColour_HasCoverFile(t *testing.T) {
	svc, dir := newSpineColourService(t)

	if svc.HasCoverFile("9780000000013") {
		t.Error("HasCoverFile = true, want false (no files)")
	}
	writeCoverFile(t, dir, "9780000000013-L.jpg", color.RGBA{R: 10, G: 20, B: 30, A: 255})
	if !svc.HasCoverFile("9780000000013") {
		t.Error("HasCoverFile = false, want true (L variant on disk)")
	}
}

func TestSpineColour_AsyncCompute(t *testing.T) {
	svc, dir := newSpineColourService(t)
	writeCoverFile(t, dir, "9780000000014-L.jpg", color.RGBA{R: 255, G: 0, B: 0, A: 255})

	done := make(chan string, 4)
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	cb := func(hex string) {
		mu.Lock()
		calls++
		mu.Unlock()
		done <- hex
		<-release // block until released so the first call stays in-flight
	}

	svc.ComputeSpineColourAsync("9780000000014", cb)
	svc.ComputeSpineColourAsync("9780000000014", cb) // must be deduped (in-flight)

	select {
	case hex := <-done:
		assertHexClose(t, hex, 255, 0, 0, 8)
	case <-time.After(5 * time.Second):
		t.Fatal("onDone was not called")
	}
	close(release)

	// Give any (incorrect) duplicate a moment to fire, then verify dedupe.
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	n := calls
	mu.Unlock()
	if n != 1 {
		t.Errorf("onDone called %d times, want 1 (in-flight dedupe)", n)
	}
}

func TestSpineColour_DisabledService(t *testing.T) {
	dir := t.TempDir()
	svc := services.NewCoverCacheService(simplelib.CoverCacheConfig{
		Enabled: false,
		Path:    dir,
	})

	if svc.HasCoverFile("9780000000015") {
		t.Error("HasCoverFile = true on a disabled service")
	}
	if hex, err := svc.AverageCoverColour("9780000000015"); err == nil || hex != "" {
		t.Errorf("AverageCoverColour on disabled service = (%q, %v), want (\"\", error)", hex, err)
	}

	called := make(chan struct{})
	svc.ComputeSpineColourAsync("9780000000015", func(string) { close(called) })
	select {
	case <-called:
		t.Error("onDone called on a disabled service")
	case <-time.After(100 * time.Millisecond):
	}
}
