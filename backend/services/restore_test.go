// Tests for the universal backup RESTORE pipeline (services.BackupService.
// Restore): fresh-library restore, the shelf-ignore cascade, idempotency,
// the merge-into-existing case, and the verification failures (wrong
// whole-file hash, tampered part).
package services_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

// restoreFixtureUUDs keeps the fixture IDs in one place.
const (
	restoreShelfA = "aaaa0001-0000-0000-0000-000000000001"
	restoreShelfB = "aaaa0002-0000-0000-0000-000000000002"
	restoreContA1 = "bbbb0001-0000-0000-0000-000000000001"
	restoreContA2 = "bbbb0002-0000-0000-0000-000000000002"
	restoreContB1 = "bbbb0003-0000-0000-0000-000000000003"
	restoreBook1  = "cccc0001-0000-0000-0000-000000000001"
	restoreBook2  = "cccc0002-0000-0000-0000-000000000002"
	restoreBook3  = "cccc0003-0000-0000-0000-000000000003"
)

// seedRestoreSource builds the source library the restore tests export:
//
//	Shelf A (photo set) ─ A-1 (book 1, checked in), A-2 (empty)
//	Shelf B (no photo) ─── B-1 (book 3, missing)
//	book 2 — checked in, unlocated (already in the source's inbox)
//
// plus two covers (one referenced, one orphaned) and two shelf photos (one
// referenced, one orphaned).
func seedRestoreSource(t *testing.T, store database.Store, coversDir, photosDir string, setupComplete bool) {
	t.Helper()
	ctx := context.Background()

	// A fully-set-up source library is what the canonical tests back up:
	// its identity (name, completed setup) and its non-default WLED
	// settings are the values a full restore is expected to carry.
	cfg := &models.LibraryConfig{
		LibraryName: "Source Library", Timezone: "America/Vancouver", SetupComplete: setupComplete,
	}
	if err := store.SaveLibraryConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveLibraryConfig: %v", err)
	}
	if err := store.SaveWLEDSettings(ctx, &models.WLEDSettings{
		ID: 1, GlobalBrightness: 200,
		HighlightColorLocate: "#00FF99", HighlightColorReturn: "#3366CC",
		HighlightDuration: 25, StatusColorMissing: "#990033", StatusColorOverride: "#663399",
	}); err != nil {
		t.Fatalf("SaveWLEDSettings: %v", err)
	}

	shelfA := &models.Shelf{
		ShelfUUID: restoreShelfA, Letter: "A", Description: "Desk shelf",
		Width: 800, Height: 800, Depth: 300, GridRows: 1, GridColumns: 2,
		ImageURL: "/shelf-photos/A-Desk-Shelf.png",
	}
	shelfB := &models.Shelf{
		ShelfUUID: restoreShelfB, Letter: "B", Description: "Floor shelf",
		Width: 800, Height: 1600, Depth: 300, GridRows: 1, GridColumns: 1,
	}
	for _, sh := range []*models.Shelf{shelfA, shelfB} {
		if err := store.CreateShelf(ctx, sh); err != nil {
			t.Fatalf("CreateShelf %s: %v", sh.Letter, err)
		}
	}
	containers := []*models.Container{
		{ContainerUUID: restoreContA1, BelongsToShelf: restoreShelfA, GridColumn: 0, DisplayLabel: "A-1"},
		{ContainerUUID: restoreContA2, BelongsToShelf: restoreShelfA, GridColumn: 1, DisplayLabel: "A-2"},
		{ContainerUUID: restoreContB1, BelongsToShelf: restoreShelfB, DisplayLabel: "B-1"},
	}
	for _, c := range containers {
		c.Width, c.Height, c.Depth = 300, 400, 300
		if err := store.CreateContainer(ctx, c); err != nil {
			t.Fatalf("CreateContainer %s: %v", c.DisplayLabel, err)
		}
	}
	books := []*models.Book{
		{BookUUID: restoreBook1, ISBN13: "9780000000001", Title: "Shelved Book", Authors: "A Author", LastLocation: restoreContA1, IsCheckedIn: true},
		{BookUUID: restoreBook2, ISBN13: "9780000000002", Title: "Inbox Book", Authors: "B Author", IsCheckedIn: true},
		{BookUUID: restoreBook3, ISBN13: "9780000000003", Title: "Missing Book", Authors: "C Author", LastLocation: restoreContB1, IsCheckedIn: false, IsMissing: true},
	}
	for _, b := range books {
		if err := store.CreateBook(ctx, b); err != nil {
			t.Fatalf("CreateBook %s: %v", b.ISBN13, err)
		}
	}

	for dir, files := range map[string]map[string][]byte{
		coversDir: {
			"9780000000001-L.jpg": []byte("cover-bytes-book-1"),
			"9780000000099-L.jpg": []byte("cover-bytes-orphan"),
		},
		photosDir: {
			"A-Desk-Shelf.png": []byte("photo-bytes-a"),
			"Z-Old-Shelf.png":  []byte("photo-bytes-orphan"),
		},
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		for name, data := range files {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatalf("write %s/%s: %v", dir, name, err)
			}
		}
	}
}

// restoreFixture wires a source library, a fresh target (store + service +
// image dirs), and the exported archive. The source is a fully-set-up
// library (the canonical case); restoreFixtureWith picks the source's
// setup_complete value — the stale-flag trap case uses false.
func restoreFixture(t *testing.T) (tgtStore database.Store, tgtSvc *services.BackupService, archivePath, srcCovers, tgtCovers, tgtPhotos string, archiveSHA string) {
	return restoreFixtureWith(t, true)
}

func restoreFixtureWith(t *testing.T, sourceSetupComplete bool) (tgtStore database.Store, tgtSvc *services.BackupService, archivePath, srcCovers, tgtCovers, tgtPhotos string, archiveSHA string) {
	t.Helper()

	srcStore := newTestStore(t)
	srcCovers = filepath.Join(t.TempDir(), "src-covers")
	srcPhotos := filepath.Join(t.TempDir(), "src-photos")
	seedRestoreSource(t, srcStore, srcCovers, srcPhotos, sourceSetupComplete)
	srcSvc := services.NewBackupService(srcStore, services.NewCSVService(srcStore), srcCovers, srcPhotos)

	tgtStore = newTestStore(t)
	if err := tgtStore.SaveLibraryConfig(context.Background(), &models.LibraryConfig{LibraryName: "Target Library", Timezone: "America/Vancouver"}); err != nil {
		t.Fatalf("target config: %v", err)
	}
	tgtCovers = filepath.Join(t.TempDir(), "tgt-covers")
	tgtPhotos = filepath.Join(t.TempDir(), "tgt-photos")
	tgtSvc = services.NewBackupService(tgtStore, services.NewCSVService(tgtStore), tgtCovers, tgtPhotos)

	archivePath = filepath.Join(t.TempDir(), "backup.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	if _, err := srcSvc.Export(context.Background(), f, services.BackupFormatZip); err != nil {
		f.Close()
		t.Fatalf("Export: %v", err)
	}
	f.Close()

	sum := sha256.Sum256(mustReadFile(t, archivePath))
	archiveSHA = hex.EncodeToString(sum[:])
	return tgtStore, tgtSvc, archivePath, srcCovers, tgtCovers, tgtPhotos, archiveSHA
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// TestRestoreIntoFreshLibrary is the canonical recovery path: a backup of a
// populated library restored into an empty installation.
func TestRestoreIntoFreshLibrary(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, tgtCovers, tgtPhotos, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	res, err := tgtSvc.Restore(ctx, archivePath, services.RestoreRequest{SHA256: archiveSHA})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}

	// Configuration: both shelves + all three containers land, with their
	// source UUIDs.
	if res.ConfigImport.ShelvesImported != 2 || res.ConfigImport.ContainersImported != 3 {
		t.Errorf("config import = %d shelves / %d containers, want 2 / 3 (skipped %d)", res.ConfigImport.ShelvesImported, res.ConfigImport.ContainersImported, res.ConfigImport.Skipped)
	}
	// Books: all three import; the placed one keeps its home, the missing one
	// keeps its status (the circulation-status fidelity).
	if res.BooksImport.Imported != 3 {
		t.Fatalf("books imported = %d, want 3 (errors: %v)", res.BooksImport.Imported, res.BooksImport.Errors)
	}
	books, err := tgtStore.ListBooks(ctx, database.BookFilter{})
	if err != nil || len(books) != 3 {
		t.Fatalf("target books = %d (err %v), want 3", len(books), err)
	}
	for i := range books {
		switch books[i].ISBN13 {
		case "9780000000001":
			if books[i].LastLocation != restoreContA1 {
				t.Errorf("book 1 location = %q, want %q (its container came back)", books[i].LastLocation, restoreContA1)
			}
		case "9780000000003":
			if !books[i].IsMissing || books[i].LastLocation != restoreContB1 {
				t.Errorf("book 3 state = missing=%v loc=%q, want missing + home B-1", books[i].IsMissing, books[i].LastLocation)
			}
		}
	}
	// Settings: the target was a FRESH install (setup incomplete), so the
	// backup's identity is applied — the wizard path's full restore.
	cfg, err := tgtStore.GetLibraryConfig(ctx)
	if err != nil || cfg.LibraryName != "Source Library" {
		t.Errorf("target library name = %q (err %v), want the backup's \"Source Library\" (fresh install takes the source identity)", cfg.LibraryName, err)
	}
	if !cfg.SetupComplete {
		t.Errorf("target setup_complete = false after the restore, want true (the backup carried a completed setup)")
	}
	wled, err := tgtStore.GetWLEDSettings(ctx)
	if err != nil || wled == nil {
		t.Fatalf("WLED settings after the fresh restore: %v (%+v)", err, wled)
	}
	if wled.GlobalBrightness != 200 || wled.HighlightColorLocate != "#00FF99" || wled.HighlightDuration != 25 {
		t.Errorf("WLED settings not carried over: %+v", wled)
	}

	// Orphan books: book 2 was unlocated in the source → it arrives in the
	// Inbox and is reported.
	if len(res.OrphanBooks) != 1 || res.OrphanBooks[0].ISBN13 != "9780000000002" {
		t.Errorf("orphan books = %+v, want exactly book 2", res.OrphanBooks)
	}

	// Images: four files copied verbatim (two covers, two photos); the two
	// dereferenced ones are reported.
	if res.CoverFilesCopied != 2 || res.ShelfPhotosCopied != 2 {
		t.Errorf("images copied = %d covers / %d photos, want 2 / 2", res.CoverFilesCopied, res.ShelfPhotosCopied)
	}
	if got := mustReadFile(t, filepath.Join(tgtCovers, "9780000000001-L.jpg")); !bytes.Equal(got, []byte("cover-bytes-book-1")) {
		t.Errorf("cover bytes differ after restore: %q", got)
	}
	if got := mustReadFile(t, filepath.Join(tgtPhotos, "Z-Old-Shelf.png")); !bytes.Equal(got, []byte("photo-bytes-orphan")) {
		t.Errorf("orphan photo still copied verbatim: %q", got)
	}
	if len(res.OrphanPhotos) != 1 {
		t.Errorf("orphan photos = %+v, want 1 (the unreferenced shelf photo)", res.OrphanPhotos)
	}
	if len(res.OrphanCoverImages) != 1 {
		t.Errorf("orphan covers = %+v, want 1 (the unreferenced cover)", res.OrphanCoverImages)
	}

	// Plan: two shelves, neither in the (fresh) target.
	if len(res.Plan) != 2 {
		t.Fatalf("plan rows = %d, want 2", len(res.Plan))
	}
	for _, p := range res.Plan {
		if p.InTarget {
			t.Errorf("plan shelf %s flagged InTarget against a fresh library", p.ShelfUUID)
		}
	}
}

// TestRestoreIntoFreshLibraryIncompleteSource is the stale-flag trap: the
// backup comes from a library that never completed setup, so its config CSV
// round-trips setup_complete=false. The fresh target must still end up
// completed — a restore into a fresh install IS setup completion — or the
// boot gate would show the wizard on every reload of a fully restored
// library (and the stale flag would corrupt the later merge-into-existing
// rule, letting a Settings-page restore clobber the live identity).
func TestRestoreIntoFreshLibraryIncompleteSource(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, archiveSHA := restoreFixtureWith(t, false)
	ctx := context.Background()

	res, err := tgtSvc.Restore(ctx, archivePath, services.RestoreRequest{SHA256: archiveSHA})
	if err != nil {
		t.Fatalf("Restore: %v (errors: %v)", err, res.Errors)
	}
	if res.BooksImport.Imported != 3 {
		t.Fatalf("books imported = %d, want 3 (errors: %v)", res.BooksImport.Imported, res.BooksImport.Errors)
	}
	cfg, err := tgtStore.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("GetLibraryConfig: %v", err)
	}
	if !cfg.SetupComplete {
		t.Errorf("target setup_complete = false after a fresh restore from an incomplete source, want true (a restore into a fresh install completes setup regardless of the source's flag)")
	}
	if cfg.LibraryName != "Source Library" {
		t.Errorf("target library name = %q, want \"Source Library\" (the source identity still applies on a fresh target)", cfg.LibraryName)
	}
}

// TestRestoreIgnoredShelf is the reconciliation cascade: skipping one shelf
// skips its containers and imports its books unlocated (they land in the
// Inbox and are reported as orphans) — and it deletes nothing.
func TestRestoreIgnoredShelf(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	res, err := tgtSvc.Restore(ctx, archivePath, services.RestoreRequest{
		SHA256:            archiveSHA,
		IgnoredShelfUUIDs: []string{restoreShelfB},
	})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}

	shelves, _ := tgtStore.ListShelves(ctx)
	if len(shelves) != 1 || shelves[0].ShelfUUID != restoreShelfA {
		t.Fatalf("target shelves = %+v, want only shelf A", shelves)
	}
	if _, err := tgtStore.GetContainerByUUID(ctx, restoreContB1); err == nil {
		t.Errorf("ignored shelf's container was imported")
	}

	// Book 3's home was skipped → imported unlocated, reported as orphan.
	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if len(books) != 3 {
		t.Fatalf("books = %d, want 3 (an ignore must not drop books)", len(books))
	}
	seenOrphan := false
	for i := range res.OrphanBooks {
		if res.OrphanBooks[i].ISBN13 == "9780000000003" {
			seenOrphan = true
			if res.OrphanBooks[i].SourceLocation != "B-1" {
				t.Errorf("orphan source location = %q, want \"B-1\" (the skipped home)", res.OrphanBooks[i].SourceLocation)
			}
		}
	}
	if !seenOrphan {
		t.Errorf("skipped-shelf book missing from orphan report: %+v", res.OrphanBooks)
	}
	if res.ConfigImport.Skipped == 0 {
		t.Errorf("config import skipped nothing; the cascade should skip shelf B's rows")
	}
}

// TestRestoreIdempotent: restoring the same archive twice must add nothing
// new (the importers upsert by source UUID / ISBN).
func TestRestoreIdempotent(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	for round := 1; round <= 2; round++ {
		if _, err := tgtSvc.Restore(ctx, archivePath, services.RestoreRequest{SHA256: archiveSHA}); err != nil {
			t.Fatalf("Restore round %d: %v", round, err)
		}
		shelves, _ := tgtStore.ListShelves(ctx)
		containers, _ := tgtStore.ListContainers(ctx)
		books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
		if len(shelves) != 2 || len(containers) != 3 || len(books) != 3 {
			t.Fatalf("round %d: %d shelves / %d containers / %d books, want 2 / 3 / 3 (duplicates?)", round, len(shelves), len(containers), len(books))
		}
	}
}

// TestRestoreMergeIntoExisting is the diverged-target case: a target that
// already has a same-letter shelf and a same-ISBN book. The backup's shelf is
// new by UUID (it imports, flagged as a letter conflict), the book upserts
// without duplicating, and the target's settings survive.
func TestRestoreMergeIntoExisting(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	// An established install: setup already completed, with its own identity.
	// The settings section of the backup must therefore be skipped.
	cfg, err := tgtStore.GetLibraryConfig(ctx)
	if err != nil {
		t.Fatalf("get target config: %v", err)
	}
	cfg.SetupComplete = true
	if err := tgtStore.SaveLibraryConfig(ctx, cfg); err != nil {
		t.Fatalf("mark target established: %v", err)
	}
	if err := tgtStore.SaveWLEDSettings(ctx, &models.WLEDSettings{
		ID: 1, GlobalBrightness: 42, HighlightColorLocate: "#112233",
	}); err != nil {
		t.Fatalf("save target WLED settings: %v", err)
	}

	// A diverged target: its own shelf A (different UUID, same letter) with
	// its own container, and its own copy of book 1 living there.
	divShelf := &models.Shelf{ShelfUUID: "eeee0001-0000-0000-0000-000000000001", Letter: "A", Description: "Target's own shelf", Width: 400, Height: 400, Depth: 200, GridRows: 1, GridColumns: 1}
	if err := tgtStore.CreateShelf(ctx, divShelf); err != nil {
		t.Fatal(err)
	}
	divCont := &models.Container{ContainerUUID: "eeee0002-0000-0000-0000-000000000002", BelongsToShelf: divShelf.ShelfUUID, DisplayLabel: "A-1", Width: 300, Height: 300, Depth: 200}
	if err := tgtStore.CreateContainer(ctx, divCont); err != nil {
		t.Fatal(err)
	}
	if err := tgtStore.CreateBook(ctx, &models.Book{BookUUID: "eeee0003-0000-0000-0000-000000000003", ISBN13: "9780000000001", Title: "Target's Edit", LastLocation: divCont.ContainerUUID, IsCheckedIn: true}); err != nil {
		t.Fatal(err)
	}

	res, err := tgtSvc.Restore(ctx, archivePath, services.RestoreRequest{SHA256: archiveSHA})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}

	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if n := countISBN(books, "9780000000001"); n != 1 {
		t.Errorf("book 1 count = %d after merge, want 1 (upsert, not duplicate)", n)
	}
	shelves, _ := tgtStore.ListShelves(ctx)
	if len(shelves) != 3 {
		t.Errorf("target shelves = %d after merge, want 3 (the diverged one + the backup's two)", len(shelves))
	}
	cfgAfter, _ := tgtStore.GetLibraryConfig(ctx)
	if cfgAfter.LibraryName != "Target Library" {
		t.Errorf("merge overwrote the target's library name to %q", cfgAfter.LibraryName)
	}
	if !cfgAfter.SetupComplete {
		t.Errorf("merge clobbered the target's setup_complete flag")
	}
	// The established install keeps its own WLED settings too.
	wled, _ := tgtStore.GetWLEDSettings(ctx)
	if wled == nil || wled.GlobalBrightness != 42 || wled.HighlightColorLocate != "#112233" {
		t.Errorf("merge overwrote the target's WLED settings: %+v", wled)
	}
	// The backup's same-letter shelf is new by UUID → imported, flagged.
	flg := false
	for _, p := range res.Plan {
		if p.ShelfUUID == restoreShelfA && p.LetterConflict {
			flg = true
		}
	}
	if !flg {
		t.Errorf("plan did not flag the letter conflict for the backup's shelf A: %+v", res.Plan)
	}
}

func countISBN(books []models.Book, isbn string) int {
	n := 0
	for i := range books {
		if books[i].ISBN13 == isbn {
			n++
		}
	}
	return n
}

// TestRestoreChecksumMismatch: a wrong whole-file hash stops the pipeline
// before anything is imported.
func TestRestoreChecksumMismatch(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, _ := restoreFixture(t)
	ctx := context.Background()

	res, err := tgtSvc.Restore(ctx, archivePath, services.RestoreRequest{SHA256: "0000000000000000000000000000000000000000000000000000000000000000"})
	if err == nil {
		t.Fatalf("Restore accepted a mismatching whole-file hash (result %+v)", res)
	}
	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if len(books) != 0 {
		t.Errorf("books imported despite failed verification: %d", len(books))
	}
}

// TestRestoreTamperedPart: corrupt one archive part (and skip the whole-file
// hash, as if the client's hash predated the corruption) — the per-part
// checksums must still reject it.
func TestRestoreTamperedPart(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, _ := restoreFixture(t)
	ctx := context.Background()

	// Rewrite the zip with one byte flipped in the cover part.
	raw := mustReadFile(t, archivePath)
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	tamperedPath := filepath.Join(filepath.Dir(archivePath), "tampered.zip")
	out, err := os.Create(tamperedPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(out)
	for _, ze := range zr.File {
		src, err := ze.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(src)
		src.Close()
		if ze.Name == "covers/9780000000001-L.jpg" && len(data) > 0 {
			data[0] ^= 0xff
		}
		hdr := &zip.FileHeader{Name: ze.Name, Method: ze.Method}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	zw.Close()
	out.Close()

	if _, err := tgtSvc.Restore(ctx, tamperedPath, services.RestoreRequest{}); err == nil {
		t.Fatal("Restore accepted a tampered archive part")
	}
	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if len(books) != 0 {
		t.Errorf("books imported despite a tampered part: %d", len(books))
	}
}

// --- Prepare / Commit session pipeline ---

// TestPrepareWritesNothing is the safety pin of the interactive flow: the
// pre-import phase computes the reconciliation data against the current
// library without touching it (rows or image files).
func TestPrepareWritesNothing(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, tgtCovers, tgtPhotos, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	sess, err := tgtSvc.Prepare(ctx, archivePath, archiveSHA)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	defer sess.Cleanup()

	shelves, _ := tgtStore.ListShelves(ctx)
	containers, _ := tgtStore.ListContainers(ctx)
	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if len(shelves) != 0 || len(containers) != 0 || len(books) != 0 {
		t.Fatalf("Prepare wrote to the library: %d shelves / %d containers / %d books", len(shelves), len(containers), len(books))
	}
	for dir, name := range map[string]string{tgtCovers: "9780000000001-L.jpg", tgtPhotos: "A-Desk-Shelf.png"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("Prepare wrote image file %s/%s", dir, name)
		}
	}

	prep := sess.Prep()
	if prep == nil {
		t.Fatal("session carries no reconciliation data")
	}
	if prep.TargetShelves != 0 {
		t.Errorf("target_shelves = %d against a fresh library, want 0", prep.TargetShelves)
	}
	if len(prep.Plan) != 2 {
		t.Errorf("plan rows = %d, want 2", len(prep.Plan))
	}
	// The consolidated table: one row per backup book, then one row per cover
	// file that matches no book (the fixture's stray cover).
	if len(prep.Books) != 4 {
		t.Errorf("reconciliation rows = %d, want 4 (3 books + 1 stray cover): %+v", len(prep.Books), prep.Books)
	}
	// Predicted orphan shelf photos under the default decisions.
	if len(prep.OrphanPhotos) != 1 {
		t.Errorf("predicted orphan photos = %d, want 1: %+v", len(prep.OrphanPhotos), prep.OrphanPhotos)
	}
}

// TestPrepareConsolidatedTable pins the shape of the books-and-covers rows
// against a FRESH target: every backup book gets a row with its home data
// and cover availability, and the stray cover gets its own row (blank
// Title/Authors, a reason, and the size flag).
func TestPrepareConsolidatedTable(t *testing.T) {
	_, tgtSvc, archivePath, _, _, _, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	sess, err := tgtSvc.Prepare(ctx, archivePath, archiveSHA)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	defer sess.Cleanup()

	prep := sess.Prep()
	rows := prep.Books
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4: %+v", len(rows), rows)
	}

	byISBN := make(map[string]services.RestoreBookRow)
	for _, r := range rows {
		byISBN[r.ISBN13] = r
	}

	shelved, ok := byISBN["9780000000001"]
	if !ok {
		t.Fatalf("no row for book 1: %+v", rows)
	}
	if shelved.BookUUID != restoreBook1 {
		t.Errorf("book 1 uuid = %q, want %q", shelved.BookUUID, restoreBook1)
	}
	if shelved.HomeContainer != "A-1" || shelved.ShelfLetter != "A" || shelved.HomeShelfUUID != restoreShelfA {
		t.Errorf("book 1 home = %q/%q/%q, want A-1/A/%q", shelved.HomeContainer, shelved.ShelfLetter, shelved.HomeShelfUUID, restoreShelfA)
	}
	if shelved.ISBNInTarget {
		t.Error("book 1 flagged in-target against a fresh library")
	}
	if shelved.Reason != "" {
		t.Errorf("book 1 reason = %q, want none (a fresh restore has no conflicts)", shelved.Reason)
	}
	if shelved.CoverS || shelved.CoverM || !shelved.CoverL {
		t.Errorf("book 1 covers = S:%v M:%v L:%v, want only the L variant (the fixture carries one -L file)", shelved.CoverS, shelved.CoverM, shelved.CoverL)
	}

	inbox, ok := byISBN["9780000000002"]
	if !ok {
		t.Fatalf("no row for book 2: %+v", rows)
	}
	if inbox.HomeShelfUUID != "" || inbox.HomeContainer != "" {
		t.Errorf("book 2 home = %q/%q, want unlocated (it sat in the source's inbox)", inbox.HomeShelfUUID, inbox.HomeContainer)
	}
	if !inbox.IsCheckedIn {
		t.Error("book 2 should be checked in")
	}

	// The stray cover: a row with a path (its decision key), a blank title,
	// the size flag, and a reason.
	stray := rows[3]
	if stray.Path != "covers/9780000000099-L.jpg" {
		t.Fatalf("row 4 = %+v, want the stray cover", stray)
	}
	if stray.BookUUID != "" || stray.Title != "" {
		t.Errorf("stray cover row = %+v, want a book-less row (blank uuid/title)", stray)
	}
	if stray.Reason != "no book in the library matches its ISBN" {
		t.Errorf("stray cover reason = %q", stray.Reason)
	}
	if !stray.CoverL {
		t.Errorf("stray cover size flag = %+v, want L", stray)
	}
}

// TestPrepareMergeIntoExisting pins the diverged-target rows: a book whose
// ISBN is already in the library gets the update reason + its current
// location, and its cover annotates the book row (no duplicate cover row).
func TestPrepareMergeIntoExisting(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	divShelf := &models.Shelf{ShelfUUID: "eeee0001-0000-0000-0000-000000000001", Letter: "A", Description: "Target's own shelf", Width: 400, Height: 400, Depth: 200, GridRows: 1, GridColumns: 1}
	if err := tgtStore.CreateShelf(ctx, divShelf); err != nil {
		t.Fatal(err)
	}
	divCont := &models.Container{ContainerUUID: "eeee0002-0000-0000-0000-000000000002", BelongsToShelf: divShelf.ShelfUUID, DisplayLabel: "A-1", Width: 300, Height: 300, Depth: 200}
	if err := tgtStore.CreateContainer(ctx, divCont); err != nil {
		t.Fatal(err)
	}
	if err := tgtStore.CreateBook(ctx, &models.Book{BookUUID: "eeee0003-0000-0000-0000-000000000003", ISBN13: "9780000000001", Title: "Target's Edit", LastLocation: divCont.ContainerUUID, IsCheckedIn: true}); err != nil {
		t.Fatal(err)
	}

	sess, err := tgtSvc.Prepare(ctx, archivePath, archiveSHA)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	defer sess.Cleanup()

	prep := sess.Prep()
	if prep.TargetShelves != 1 {
		t.Errorf("target_shelves = %d, want 1", prep.TargetShelves)
	}

	var row *services.RestoreBookRow
	for i := range prep.Books {
		if prep.Books[i].ISBN13 == "9780000000001" && prep.Books[i].BookUUID == restoreBook1 {
			row = &prep.Books[i]
		}
	}
	if row == nil {
		t.Fatalf("no backup row for book 1: %+v", prep.Books)
	}
	if !row.ISBNInTarget {
		t.Error("book 1 not flagged in-target (its ISBN is in the library)")
	}
	if row.Reason != "already in your library — will be updated" {
		t.Errorf("book 1 reason = %q", row.Reason)
	}
	if row.TargetLocation != "Shelf A · A-1" {
		t.Errorf("book 1 destination = %q, want \"Shelf A · A-1\"", row.TargetLocation)
	}
	if !row.CoverL {
		t.Errorf("book 1 covers = %+v, want the L variant (the backup's cover matches its ISBN)", row)
	}

	// The cover matched a backup book, so it must NOT also appear as a stray row.
	for _, r := range prep.Books {
		if r.Path == "covers/9780000000001-L.jpg" {
			t.Errorf("matched cover also appeared as a stray row: %+v", r)
		}
	}
	if len(prep.Books) != 4 {
		t.Errorf("rows = %d, want 4 (3 books + the one truly stray cover): %+v", len(prep.Books), prep.Books)
	}
}

// TestCommitAppliesDecisions drives the session commit with all three
// decision kinds at once: an ignored shelf (cascade), an ignored orphan
// book (not imported), and discarded orphan images (files removed) — and it
// preserves the source book UUIDs on the books that do import.
func TestCommitAppliesDecisions(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, tgtCovers, tgtPhotos, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	sess, err := tgtSvc.Prepare(ctx, archivePath, archiveSHA)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	res, err := tgtSvc.Commit(ctx, sess, services.RestoreRequest{
		IgnoredShelfUUIDs: []string{restoreShelfB},
		IgnoredBookUUIDs:  []string{restoreBook2},
		IgnoredImagePaths: []string{"covers/9780000000099-L.jpg", "shelf-photos/Z-Old-Shelf.png"},
	})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}

	shelves, _ := tgtStore.ListShelves(ctx)
	if len(shelves) != 1 || shelves[0].ShelfUUID != restoreShelfA {
		t.Fatalf("shelves = %+v, want only shelf A (B ignored)", shelves)
	}
	containers, _ := tgtStore.ListContainers(ctx)
	if len(containers) != 2 {
		t.Errorf("containers = %d, want 2 (the ignored shelf's container must not land)", len(containers))
	}
	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if len(books) != 2 {
		t.Fatalf("books = %d, want 2 (the ignored book must not import): %+v", len(books), books)
	}
	if countISBN(books, "9780000000002") != 0 {
		t.Error("the ignored orphan book was imported anyway")
	}
	for i := range books {
		if books[i].ISBN13 == "9780000000003" {
			if books[i].BookUUID != restoreBook3 {
				t.Errorf("book 3 uuid = %q, want source uuid %q (preserved on restore)", books[i].BookUUID, restoreBook3)
			}
			if books[i].LastLocation != "" {
				t.Errorf("book 3 location = %q, want unlocated (its shelf was ignored)", books[i].LastLocation)
			}
		}
	}
	if res.BooksIgnored != 1 {
		t.Errorf("books_ignored = %d, want 1", res.BooksIgnored)
	}
	if len(res.OrphanBooks) != 1 || res.OrphanBooks[0].ISBN13 != "9780000000003" {
		t.Errorf("post-flight orphans = %+v, want book 3 (stranded by the ignored shelf)", res.OrphanBooks)
	}
	// The ignored images were never copied at all — an [Ignore] writes
	// nothing, so it cannot reach a file the library still references.
	if res.CoverFilesCopied != 1 || res.ShelfPhotosCopied != 1 {
		t.Errorf("images copied = %d/%d, want 1/1 (the ignored files are never written)", res.CoverFilesCopied, res.ShelfPhotosCopied)
	}
	if res.ImagesIgnored != 2 {
		t.Errorf("images_ignored = %d, want 2", res.ImagesIgnored)
	}
	if _, err := os.Stat(filepath.Join(tgtCovers, "9780000000099-L.jpg")); !os.IsNotExist(err) {
		t.Error("discarded orphan cover still exists on disk")
	}
	if _, err := os.Stat(filepath.Join(tgtPhotos, "Z-Old-Shelf.png")); !os.IsNotExist(err) {
		t.Error("discarded orphan photo still exists on disk")
	}
	if len(res.OrphanPhotos) != 0 {
		t.Errorf("final orphan photos = %+v, want none (the only one was ignored)", res.OrphanPhotos)
	}
	if len(res.OrphanCoverImages) != 0 {
		t.Errorf("final orphan covers = %+v, want none (the only one was ignored)", res.OrphanCoverImages)
	}
}

// TestCommitStrayBookUUIDIsNoOp is the never-delete pin at the book level:
// a UUID in the ignore list that does not actually name an archive book is a
// no-op — the merge adds what the archive carries, and drops nothing.
func TestCommitStrayBookUUIDIsNoOp(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, _ := restoreFixture(t)
	ctx := context.Background()

	sess, err := tgtSvc.Prepare(ctx, archivePath, "")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	res, err := tgtSvc.Commit(ctx, sess, services.RestoreRequest{
		IgnoredBookUUIDs: []string{"ffffffff-ffff-ffff-ffff-ffffffffffff"}, // names no archive row
	})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}

	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if len(books) != 3 {
		t.Fatalf("books = %d, want 3 (a stray ignore must drop nothing)", len(books))
	}
	if res.BooksIgnored != 0 {
		t.Errorf("books_ignored = %d, want 0 (the stray UUID names no book)", res.BooksIgnored)
	}
}

// TestCommitIgnoresShelvedBook is the consolidated-table decision: every
// reconciliation row — a book with a home included — carries [Keep]/
// [Ignore], and an ignore means "do not import / do not update" (additive
// merge: the target's library is never touched by an ignore).
func TestCommitIgnoresShelvedBook(t *testing.T) {
	tgtStore, tgtSvc, archivePath, _, _, _, archiveSHA := restoreFixture(t)
	ctx := context.Background()

	sess, err := tgtSvc.Prepare(ctx, archivePath, archiveSHA)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	res, err := tgtSvc.Commit(ctx, sess, services.RestoreRequest{
		IgnoredBookUUIDs: []string{restoreBook1}, // shelved in the backup; a user decision, not a stray
	})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}

	books, _ := tgtStore.ListBooks(ctx, database.BookFilter{})
	if len(books) != 2 {
		t.Fatalf("books = %d, want 2 (the ignored book must not import): %+v", len(books), books)
	}
	if countISBN(books, "9780000000001") != 0 {
		t.Error("the ignored shelved book was imported anyway")
	}
	if res.BooksIgnored != 1 {
		t.Errorf("books_ignored = %d, want 1", res.BooksIgnored)
	}
}
