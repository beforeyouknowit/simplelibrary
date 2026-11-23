package services_test

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	simplelib "simplelibrary/config"
	"simplelibrary/services"
)

// createTestImage generates a simple test JPEG image.
func createTestImage(width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// newTestServerWithCover creates an HTTP server that serves a JPEG cover image.
func newTestServerWithCover(t *testing.T, imgData []byte) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(imgData)
	}))
}

func newTestCoverCache(t *testing.T, enabled bool) (*services.CoverCacheService, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := simplelib.CoverCacheConfig{
		Enabled: enabled,
		Path:    dir,
	}

	svc := services.NewCoverCacheService(cfg)
	return svc, dir
}

func TestCoverCache_Disabled(t *testing.T) {
	svc, _ := newTestCoverCache(t, false)

	if svc.IsEnabled() {
		t.Error("IsEnabled = true, want false")
	}

	// Caching should fail when disabled
	if _, err := svc.CacheCover("9780000000000", "http://example.com/cover.jpg"); err == nil {
		t.Error("CacheCover should fail when cache is disabled")
	}
}

func TestCoverCache_CacheAndRetrieve(t *testing.T) {
	dir := t.TempDir()
	svc := services.NewCoverCacheService(simplelib.CoverCacheConfig{
		Enabled: true,
		Path:    dir,
	})

	isbn := "9780000000001"
	imgData := createTestImage(400, 600)
	srv := newTestServerWithCover(t, imgData)
	defer srv.Close()

	// Cache the cover via HTTP download (S variant generated sync, M async)
	url, err := svc.CacheCover(isbn, srv.URL)
	if err != nil {
		t.Fatalf("CacheCover failed: %v", err)
	}

	if url == "" {
		t.Error("CacheCover returned empty URL")
	}

	// L variant should be immediately available (it was just downloaded)
	cachedL := svc.GetCachedURL(isbn, "L")
	if cachedL == "" {
		t.Error("GetCachedURL returned empty string for L variant after caching")
	}

	// S variant is generated synchronously by CacheCover, should be available immediately
	cachedS := svc.GetCachedURL(isbn, "S")
	if cachedS == "" {
		t.Error("GetCachedURL returned empty string for S variant (generated sync)")
	}

	// M variant is generated async — give it a moment then check
	cachedM := svc.GetCachedURL(isbn, "M")
	if cachedM == "" {
		t.Error("GetCachedURL returned empty string for M variant")
	}

	// Wait for async M variant file to actually be written on disk
	time.Sleep(200 * time.Millisecond)

	// Re-check M — the file should now exist
	cachedM2 := svc.GetCachedURL(isbn, "M")
	if cachedM2 == "" {
		t.Error("GetCachedURL still empty for M variant after wait")
	}
}

func TestCoverCache_GetUncached(t *testing.T) {
	svc, _ := newTestCoverCache(t, true)

	url := svc.GetCachedURL("9780000000002", "M")
	if url != "" {
		t.Errorf("GetCachedURL for uncached ISBN = %q, want empty", url)
	}
}

func TestCoverCache_Clear(t *testing.T) {
	dir := t.TempDir()
	svc := services.NewCoverCacheService(simplelib.CoverCacheConfig{
		Enabled: true,
		Path:    dir,
	})

	imgData := createTestImage(400, 600)
	srv := newTestServerWithCover(t, imgData)
	defer srv.Close()

	// Cache two covers
	for _, isbn := range []string{"9780000000010", "9780000000011"} {
		if _, err := svc.CacheCover(isbn, srv.URL); err != nil {
			t.Fatalf("CacheCover for %s failed: %v", isbn, err)
		}
	}

	// Wait for async variants to finish
	time.Sleep(300 * time.Millisecond)

	stats := svc.CacheStats()
	if stats["cached_count"].(int) < 2 {
		t.Errorf("CacheStats cached_count = %d, want >= 2", stats["cached_count"])
	}

	// Clear the cache
	if err := svc.ClearCache(); err != nil {
		t.Fatalf("ClearCache failed: %v", err)
	}

	// Verify files are gone
	files, _ := os.ReadDir(dir)
	if len(files) != 0 {
		t.Errorf("Expected 0 files after clear, got %d", len(files))
	}

	// Verify stats are reset
	stats = svc.CacheStats()
	if stats["cached_count"].(int) != 0 {
		t.Errorf("CacheStats cached_count after clear = %d, want 0", stats["cached_count"])
	}
}

func TestCoverCache_Stats(t *testing.T) {
	dir := t.TempDir()
	svc := services.NewCoverCacheService(simplelib.CoverCacheConfig{
		Enabled: true,
		Path:    dir,
	})

	imgData := createTestImage(400, 600)
	srv := newTestServerWithCover(t, imgData)
	defer srv.Close()

	// Cache a cover
	if _, err := svc.CacheCover("9780000000020", srv.URL); err != nil {
		t.Fatalf("CacheCover failed: %v", err)
	}

	// Wait for async variants to finish
	time.Sleep(200 * time.Millisecond)

	stats := svc.CacheStats()
	if stats["cached_count"].(int) < 1 {
		t.Errorf("CacheStats cached_count = %d, want >= 1", stats["cached_count"])
	}

	totalSize := stats["total_size_bytes"].(int64)
	if totalSize <= 0 {
		t.Errorf("CacheStats total_size_bytes = %d, want > 0", totalSize)
	}

	if stats["enabled"] != true {
		t.Error("CacheStats enabled = false, want true")
	}

	if stats["path"] != dir {
		t.Errorf("CacheStats path = %q, want %q", stats["path"], dir)
	}
}

func TestCoverCache_Idempotent(t *testing.T) {
	dir := t.TempDir()
	svc := services.NewCoverCacheService(simplelib.CoverCacheConfig{
		Enabled: true,
		Path:    dir,
	})

	isbn := "9780000000030"
	imgData := createTestImage(400, 600)
	srv := newTestServerWithCover(t, imgData)
	defer srv.Close()

	// Cache the same ISBN twice — second call should return cached URL without re-downloading
	url1, err := svc.CacheCover(isbn, srv.URL)
	if err != nil {
		t.Fatalf("First CacheCover failed: %v", err)
	}

	time.Sleep(100 * time.Millisecond) // Let S variant finish

	url2, err := svc.CacheCover(isbn, srv.URL)
	if err != nil {
		t.Fatalf("Second CacheCover failed: %v", err)
	}

	if url1 != url2 {
		t.Errorf("Second CacheCover returned different URL: %q vs %q", url1, url2)
	}
}
