package server_test

import (
	"context"
	"testing"

	"simplelibrary/models"
)

func TestStatsEndpoint(t *testing.T) {
	store := newTestStore(t)

	// Create some books with different statuses
	for i := 0; i < 3; i++ {
		book := &models.Book{
			ISBN13:      "978000000" + string(rune('0'+i)),
			Title:       "Book " + string(rune('A'+i)),
			IsCheckedIn: i < 2,
		}
		if err := store.CreateBook(context.Background(), book); err != nil {
			t.Fatalf("CreateBook failed: %v", err)
		}
	}

	stats, err := store.GetLibraryStats(context.Background())
	if err != nil {
		t.Fatalf("GetLibraryStats failed: %v", err)
	}

	if stats.TotalBooks != 3 {
		t.Errorf("TotalBooks = %d, want 3", stats.TotalBooks)
	}

	if stats.CheckedIn != 2 {
		t.Errorf("CheckedIn = %d, want 2", stats.CheckedIn)
	}

	if stats.CheckedOut != 1 {
		t.Errorf("CheckedOut = %d, want 1", stats.CheckedOut)
	}
}
