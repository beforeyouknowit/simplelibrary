package server_test

import (
	"testing"

	simplelib "simplelibrary/config"
	"simplelibrary/services"
)

func TestCoverCacheEndpoint(t *testing.T) {
	dir := t.TempDir()
	cfg := simplelib.CoverCacheConfig{
		Enabled: true,
		Path:    dir,
	}

	svc := services.NewCoverCacheService(cfg)

	if !svc.IsEnabled() {
		t.Error("IsEnabled = false, want true")
	}

	stats := svc.CacheStats()
	if stats["cached_count"].(int) != 0 {
		t.Errorf("Initial cached_count = %d, want 0", stats["cached_count"])
	}

	if stats["total_size_bytes"].(int64) != 0 {
		t.Errorf("Initial total_size_bytes = %d, want 0", stats["total_size_bytes"])
	}

	if stats["enabled"] != true {
		t.Error("Stats enabled = false, want true")
	}

	if stats["path"] != dir {
		t.Errorf("Stats path = %q, want %q", stats["path"], dir)
	}
}
