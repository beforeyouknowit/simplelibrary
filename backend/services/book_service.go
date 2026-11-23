// Package services provides business logic for book operations.
package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"simplelibrary/database"
	"simplelibrary/models"
)

// BookService handles book-related business logic.
type BookService struct {
	store database.Store
}

// NewBookService creates a new book service.
func NewBookService(store database.Store) *BookService {
	return &BookService{store: store}
}

// ErrBookNotFound is returned by ScanISBN when the scanned ISBN is unknown to
// the library.
var ErrBookNotFound = errors.New("book not found in library")

// ScanISBN resolves a scanned ISBN barcode against the library. Known books are
// returned as-is — the caller routes the scan (the app-level prompt offers
// "show details" / "go to check-in" for them; the add-book flow handles
// unknown ISBNs). The scan surfaces the book directly; it never mutates state.
func (s *BookService) ScanISBN(ctx context.Context, isbn13 string) (*models.Book, error) {
	book, err := s.store.GetBookByISBN13(ctx, isbn13)
	if err != nil {
		return nil, ErrBookNotFound
	}
	return book, nil
}

// CheckOutBook marks a book as checked out.
func (s *BookService) CheckOutBook(ctx context.Context, isbn13 string, username string) error {
	book, err := s.store.GetBookByISBN13(ctx, isbn13)
	if err != nil {
		return fmt.Errorf("book not found: %w", err)
	}

	if !book.IsCheckedIn {
		return fmt.Errorf("book is already checked out")
	}

	book.IsCheckedIn = false
	if err := s.store.UpdateBook(ctx, book); err != nil {
		return fmt.Errorf("update book: %w", err)
	}

	// Create transaction record
	tx := &models.BookTransaction{
		BookUUID:    book.BookUUID,
		Type:        "checkout",
		Description: fmt.Sprintf("Checked out by %s", username),
		User:        username,
		Timestamp:   time.Now(),
	}
	if err := s.store.CreateTransaction(ctx, tx); err != nil {
		log.Printf("Warning: could not create checkout transaction: %v", err)
	}

	return nil
}

// CheckInBook marks a book as checked in and updates its location.
func (s *BookService) CheckInBook(ctx context.Context, isbn13 string, username string, location string) error {
	book, err := s.store.GetBookByISBN13(ctx, isbn13)
	if err != nil {
		return fmt.Errorf("book not found: %w", err)
	}

	if book.IsCheckedIn {
		return fmt.Errorf("book is already checked in")
	}

	book.IsCheckedIn = false // Will be set true after location confirmation
	book.LastLocation = location
	if err := s.store.UpdateBook(ctx, book); err != nil {
		return fmt.Errorf("update book: %w", err)
	}

	// Create transaction record
	tx := &models.BookTransaction{
		BookUUID:    book.BookUUID,
		Type:        "checkin",
		Description: fmt.Sprintf("Checked in by %s to location %s", username, location),
		User:        username,
		Timestamp:   time.Now(),
	}
	if err := s.store.CreateTransaction(ctx, tx); err != nil {
		log.Printf("Warning: could not create checkin transaction: %v", err)
	}

	return nil
}

// ConfirmCheckIn finalizes the check-in by setting IsCheckedIn to true.
func (s *BookService) ConfirmCheckIn(ctx context.Context, isbn13 string) error {
	book, err := s.store.GetBookByISBN13(ctx, isbn13)
	if err != nil {
		return err
	}

	book.IsCheckedIn = true
	return s.store.UpdateBook(ctx, book)
}

// MarkMissing marks a book as missing from the library.
func (s *BookService) MarkMissing(ctx context.Context, bookUUID string, username string) error {
	book, err := s.store.GetBookByUUID(ctx, bookUUID)
	if err != nil {
		return err
	}

	book.IsMissing = true
	if err := s.store.UpdateBook(ctx, book); err != nil {
		return err
	}

	tx := &models.BookTransaction{
		BookUUID:    bookUUID,
		Type:        "missing",
		Description: fmt.Sprintf("Marked as missing by %s", username),
		User:        username,
		Timestamp:   time.Now(),
	}
	return s.store.CreateTransaction(ctx, tx)
}
