// Universal backup restore pipeline (the import half of the backup service).
//
// A restore is two calls around one server-side session:
//
//   - Prepare verifies an archive on disk (whole-file checksum, then every
//     manifest part) and unpacks it, then computes everything the user must
//     decide on — the per-shelf plan, the consolidated books-and-covers
//     reconciliation table, and the predicted orphaned images — WITHOUT
//     writing anything to the library.
//   - Commit applies the user's decisions: configuration rows upsert by their
//     source UUIDs, books upsert by ISBN, image files copy byte-verbatim into
//     the live directories — except the files the user chose not to import,
//     which are never written at all.
//
// The merge is additive — nothing in the target library is ever deleted. The
// things the user can opt out of: shelves (the decision cascades to their
// containers and LED mappings, and strands their books), individual books
// (any reconciliation row: [Ignore] = do not import / do not update), and
// stray image files ([Ignore] = the file is simply never copied).
package services

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"simplelibrary/database"
	"simplelibrary/models"
)

// RestoreRequest carries the reconciliation decisions. SHA256 is the
// client-computed whole-file checksum of the archive ("" = skip the
// whole-file check; the per-part checksums still apply at Prepare). Every
// decision list is a client expression of intent: the server validates each
// entry against the archive itself, so a stale or stray entry is a no-op,
// never a deletion.
type RestoreRequest struct {
	SHA256            string   `json:"sha256"`
	IgnoredShelfUUIDs []string `json:"ignored_shelf_uuids,omitempty"` // shelves the user chose NOT to import (cascades to containers + LED mappings)
	IgnoredBookUUIDs  []string `json:"ignored_book_uuids,omitempty"`  // books the user chose NOT to import (any reconciliation row)
	IgnoredImagePaths []string `json:"ignored_image_paths,omitempty"` // stray image archive paths the user chose NOT to import (never copied)
}

// RestoreShelfPlan is one row of the reconciliation plan: a shelf in the
// backup with its subgraph census and how it relates to the target library.
type RestoreShelfPlan struct {
	ShelfUUID      string `json:"shelf_uuid"`
	Letter         string `json:"letter"`
	Description    string `json:"description,omitempty"`
	Containers     int    `json:"containers"`
	Books          int    `json:"books"`
	InTarget       bool   `json:"in_target"`
	LetterConflict bool   `json:"letter_conflict,omitempty"` // a different target shelf already uses this letter
	Ignored        bool   `json:"ignored,omitempty"`         // the user chose not to import this shelf
}

// RestoreBookRow is one row of the consolidated reconciliation table: a book
// the backup carried (decided by its source UUID) or a stray cover file that
// matches no book (decided by its archive path — its Title/Authors stay
// blank, so the row identifies a stray image rather than a book).
//
// The server sends raw ingredients; the client derives the live destination
// (and the "without a home" state) from the shelf decisions: a book's
// destination is its target location when it already lives in the library,
// its home container when that shelf comes back, and the awaiting-attention
// Inbox when the book was unlocated in the source or its shelf is ignored.
type RestoreBookRow struct {
	BookUUID       string `json:"book_uuid,omitempty"` // a book row's decision key ("" for a cover-only row)
	Path           string `json:"path,omitempty"`      // a cover row's decision key (the archive path)
	ISBN13         string `json:"isbn13,omitempty"`
	Title          string `json:"title,omitempty"`
	Authors        string `json:"authors,omitempty"`
	CoverS         bool   `json:"cover_s"`                   // the backup carries the small variant
	CoverM         bool   `json:"cover_m"`                   // the backup carries the medium variant
	CoverL         bool   `json:"cover_l"`                   // the backup carries the large variant
	ISBNInTarget   bool   `json:"isbn_in_target"`            // a book with this ISBN is already in the library
	TargetLocation string `json:"target_location,omitempty"` // where that existing book lives ("" = the Inbox)
	IsCheckedIn    bool   `json:"is_checked_in"`
	IsMissing      bool   `json:"is_missing,omitempty"`
	HomeShelfUUID  string `json:"home_shelf_uuid,omitempty"` // the book's home shelf in the backup ("" = unlocated in the source)
	HomeContainer  string `json:"home_container,omitempty"`  // its home container's display label (e.g. "C-3")
	ShelfLetter    string `json:"shelf_letter,omitempty"`    // the home shelf's letter ("" when unlocated)
	Reason         string `json:"reason,omitempty"`
}

// RestoreOrphanImage is an image file the archive carried that references
// nothing in the library. Kept by default (images are inert cache files,
// never silently deleted); an explicit user [Ignore] means the file is
// simply never copied.
type RestoreOrphanImage struct {
	Path   string `json:"path"` // archive path (also the key for an ignore decision)
	Size   int64  `json:"size"`
	Reason string `json:"reason"`
}

// RestorePrep is the pre-import view of a verified backup: everything the
// reconciliation phase shows the user, computed before the library is
// touched. Books and covers share one consolidated table (OrphanPhotos is
// the third section — covers never appear there; a cover row lives in the
// books table even when it matches nothing).
type RestorePrep struct {
	Format        string               `json:"format"`
	CreatedAt     string               `json:"created_at,omitempty"`
	Source        *BackupSource        `json:"source,omitempty"`
	TargetShelves int                  `json:"target_shelves"` // 0 = fresh-install restore (the client may skip the shelf-decision UI)
	Plan          []RestoreShelfPlan   `json:"plan"`
	Books         []RestoreBookRow     `json:"books"`
	OrphanPhotos  []RestoreOrphanImage `json:"orphan_photos"` // predicted under the default decisions; the commit recomputes the final set
	Errors        []string             `json:"errors,omitempty"`
}

// RestoreResult is the post-commit summary of a completed restore.
type RestoreResult struct {
	Format            string               `json:"format"`
	CreatedAt         string               `json:"created_at,omitempty"`
	Source            *BackupSource        `json:"source,omitempty"`
	Plan              []RestoreShelfPlan   `json:"plan"`
	ConfigImport      *ImportConfigResult  `json:"config_import"`
	BooksImport       *ImportBooksResult   `json:"books_import"`
	CoverFilesCopied  int                  `json:"cover_files_copied"`
	ShelfPhotosCopied int                  `json:"shelf_photos_copied"`
	OrphanBooks       []RestoreOrphanBook  `json:"orphan_books"`        // imported without a home (in the awaiting-attention Inbox)
	BooksIgnored      int                  `json:"books_ignored"`       // reconciliation rows the user chose not to import
	OrphanPhotos      []RestoreOrphanImage `json:"orphan_photos"`       // kept on disk, referencing no shelf
	OrphanCoverImages []RestoreOrphanImage `json:"orphan_cover_images"` // kept on disk, matching no book
	ImagesIgnored     int                  `json:"images_ignored"`      // image files the user chose not to import (never copied)
	Errors            []string             `json:"errors,omitempty"`
}

// RestoreOrphanBook is a book that ended a restore without a home: it was
// imported unlocated and surfaces in the awaiting-attention Inbox. The
// post-commit report lists it so the user sees what to handle.
type RestoreOrphanBook struct {
	BookUUID       string `json:"book_uuid"`
	ISBN13         string `json:"isbn13"`
	Title          string `json:"title,omitempty"`
	Authors        string `json:"authors,omitempty"`
	SourceLocation string `json:"source_location,omitempty"` // the book's home in the backup (container label, or "")
	IsCheckedIn    bool   `json:"is_checked_in"`
	IsMissing      bool   `json:"is_missing,omitempty"`
}

// RestoreSession is a verified, unpacked backup awaiting the user's
// reconciliation decisions. Prepare makes one (no library writes); Commit
// applies the decisions and consumes the session (its working directory is
// removed on return). The parsed rows are retained so Commit re-derives the
// decisions without re-reading the archive.
type RestoreSession struct {
	archivePath string
	unpackDir   string
	manifest    *BackupManifest
	shelves     []parsedShelf
	containers  []parsedContainer
	books       []parsedBook
	prep        *RestorePrep
}

// Cleanup removes the session's unpacked working directory. Idempotent.
func (s *RestoreSession) Cleanup() {
	if s != nil && s.unpackDir != "" {
		_ = os.RemoveAll(s.unpackDir)
	}
}

// Prep returns the reconciliation data Prepare computed (the plan the user
// decides on). Nil-safe.
func (s *RestoreSession) Prep() *RestorePrep {
	if s == nil {
		return nil
	}
	return s.prep
}

// Prepare runs the pre-import half of a restore: verify, unpack, and compute
// the reconciliation data (plan + consolidated books table + predicted
// orphaned images) against the CURRENT target library. It writes nothing to
// the library; the returned session retains the unpacked archive for Commit.
func (s *BackupService) Prepare(ctx context.Context, archivePath, expectedWholeSHA string) (*RestoreSession, error) {
	unpackDir, err := os.MkdirTemp("", "simplelibrary-restore-*")
	if err != nil {
		return nil, fmt.Errorf("create restore work dir: %w", err)
	}
	session := &RestoreSession{archivePath: archivePath, unpackDir: unpackDir}

	manifest, err := s.Verify(archivePath, expectedWholeSHA, unpackDir)
	if err != nil {
		session.Cleanup()
		return nil, err
	}
	session.manifest = manifest

	shelves, containers, err := readConfigSections(filepath.Join(unpackDir, ConfigCSVName))
	if err != nil {
		session.Cleanup()
		return nil, fmt.Errorf("parse backup config CSV: %w", err)
	}
	books, err := readBooksRows(filepath.Join(unpackDir, BooksCSVName))
	if err != nil {
		session.Cleanup()
		return nil, fmt.Errorf("parse backup books CSV: %w", err)
	}
	session.shelves, session.containers, session.books = shelves, containers, books

	prep := s.computePrep(ctx, manifest.Parts, shelves, containers, books)
	prep.Format = string(manifest.Format)
	prep.CreatedAt = manifest.CreatedAt
	prep.Source = &manifest.Source
	session.prep = prep
	return session, nil
}

// Commit applies the user's reconciliation decisions to the session and
// merges the backup into the library. It consumes the session (callers must
// not use it afterwards; the working directory is removed on return).
func (s *BackupService) Commit(ctx context.Context, sess *RestoreSession, req RestoreRequest) (*RestoreResult, error) {
	defer sess.Cleanup()

	res := &RestoreResult{
		Format:    string(sess.manifest.Format),
		CreatedAt: sess.manifest.CreatedAt,
		Source:    &sess.manifest.Source,
	}
	if sess.manifest.Version > BackupManifestVersion {
		res.Errors = append(res.Errors, fmt.Sprintf(
			"warning: backup manifest version %d is newer than this server supports (v%d); unrecognized fields were ignored",
			sess.manifest.Version, BackupManifestVersion))
	}

	// Resolve the decisions (trimmed; empty entries are dropped). The shelf
	// decision cascades to its containers and their LED mappings.
	ignoredShelves := make(map[string]bool, len(req.IgnoredShelfUUIDs))
	for _, u := range req.IgnoredShelfUUIDs {
		if u = strings.TrimSpace(u); u != "" {
			ignoredShelves[u] = true
		}
	}
	ignoredContainers := make(map[string]bool)
	for _, c := range sess.containers {
		if ignoredShelves[c.shelf] {
			ignoredContainers[c.uuid] = true
		}
	}
	ignoredBooks := make(map[string]bool, len(req.IgnoredBookUUIDs))
	for _, u := range req.IgnoredBookUUIDs {
		if u = strings.TrimSpace(u); u != "" {
			ignoredBooks[u] = true
		}
	}
	ignoredImages := make(map[string]bool, len(req.IgnoredImagePaths))
	for _, p := range req.IgnoredImagePaths {
		if p = strings.TrimSpace(p); p != "" {
			ignoredImages[p] = true
		}
	}

	res.Plan = s.planFromRows(ctx, sess.shelves, sess.containers, sess.books, ignoredShelves)

	// Capture the target's setup state before anything writes: a restore into
	// an install that has NOT completed setup IS setup completion, and the
	// flag is forced after the import (below) regardless of what the source
	// archive carried. A backup exported from a library that never completed
	// setup (a development-era install) round-trips setup_complete=false;
	// left as-is, the boot gate would then show the wizard on every reload of
	// a fully restored library, and the stale flag would also corrupt the
	// established-install merge rule (a later Settings-page restore would
	// apply the backup's identity to a running library). The source's
	// identity (name / timezone / preferences) still applies per the
	// fresh-install rule; completion is the target's state, not the source's.
	targetFresh := true
	if cfg, err := s.store.GetLibraryConfig(ctx); err == nil {
		targetFresh = !cfg.SetupComplete
	}

	cfgRes, err := s.importConfigParts(ctx, sess.unpackDir, targetFresh, ignoredShelves, ignoredContainers)
	if err != nil {
		return res, err
	}
	res.ConfigImport = cfgRes

	booksRes, err := s.csvSvc.ImportBooksFiltered(ctx, newCSVReader(filepath.Join(sess.unpackDir, BooksCSVName)), &ImportBooksOptions{
		RowFilter:          bookRowFilter(ignoredBooks),
		PreserveSourceUUID: true,
	})
	if err != nil {
		return res, err
	}
	res.BooksImport = booksRes
	res.BooksImport.Errors = append(booksRes.Errors, cfgRes.Errors...)

	// The image files land in the live directories byte-verbatim — except
	// the ones the user chose not to import, which are never written, so an
	// [Ignore] cannot reach a file the library still references.
	covers, photos, err := s.copyImageParts(sess.manifest, sess.unpackDir, ignoredImages)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
	}
	res.CoverFilesCopied = covers
	res.ShelfPhotosCopied = photos

	// Every write has succeeded: finalize setup on a fresh target (see the
	// targetFresh capture above). The source archive's own setup_complete
	// value — whatever it round-tripped — is deliberately ignored here.
	if targetFresh {
		cfg, err := s.store.GetLibraryConfig(ctx)
		if err != nil {
			return res, fmt.Errorf("restore completed but reading the library config to finalize setup failed: %w", err)
		}
		cfg.SetupComplete = true
		cfg.UpdatedAt = time.Now()
		if err := s.store.SaveLibraryConfig(ctx, cfg); err != nil {
			return res, fmt.Errorf("restore completed but persisting the setup flag failed: %w", err)
		}
	}

	// The final review lists are computed against the POST-merge library —
	// the merged rows ARE the reference set, so no decision list is needed:
	// an ignored book simply has no merged row, and its (copied) cover
	// therefore references nothing.
	mergedBooks, err := s.store.ListBooks(ctx, database.BookFilter{})
	if err != nil {
		return res, fmt.Errorf("list restored books: %w", err)
	}
	finalISBNs := make(map[string]bool, len(mergedBooks))
	for i := range mergedBooks {
		finalISBNs[mergedBooks[i].ISBN13] = true
	}
	mergedShelves, err := s.store.ListShelves(ctx)
	if err != nil {
		return res, fmt.Errorf("list restored shelves: %w", err)
	}
	photoNames := make(map[string]bool, len(mergedShelves))
	for i := range mergedShelves {
		if base := filepath.Base(mergedShelves[i].ImageURL); base != "" && base != "." {
			photoNames[base] = true
		}
	}

	res.OrphanBooks = finalOrphanBooks(mergedBooks, sess.books, sess.containers)
	res.OrphanCoverImages = orphanCoverParts(sess.manifest.Parts, finalISBNs, ignoredImages)
	res.OrphanPhotos = orphanPhotoParts(sess.manifest.Parts, photoNames, ignoredImages)
	res.BooksIgnored = countIgnoredBooks(ignoredBooks, sess.books)
	res.ImagesIgnored = countIgnoredImagePaths(ignoredImages, sess.manifest.Parts)
	return res, nil
}

// Restore is the one-shot pipeline (Prepare + Commit with default
// decisions): verify → plan → import → images → report. The interactive flow
// calls Prepare and Commit around the user's decisions instead; this remains
// for callers that want the linear path (everything imports, nothing is
// ignored).
func (s *BackupService) Restore(ctx context.Context, archivePath string, req RestoreRequest) (*RestoreResult, error) {
	sess, err := s.Prepare(ctx, archivePath, req.SHA256)
	if err != nil {
		return nil, err
	}
	return s.Commit(ctx, sess, req)
}

// --- Pre-import reconciliation data ---

// computePrep builds the pre-import view: the plan, the consolidated
// books-and-covers table, and the predicted orphaned shelf photos — all
// against the current target library, before anything writes.
func (s *BackupService) computePrep(ctx context.Context, parts []BackupPart, shelves []parsedShelf, containers []parsedContainer, books []parsedBook) *RestorePrep {
	targetShelves, _, targetISBNs, targetPhotoNames, targetLocations := s.targetState(ctx)
	return &RestorePrep{
		TargetShelves: len(targetShelves),
		Plan:          s.planFromRows(ctx, shelves, containers, books, nil),
		Books:         bookReconRows(parts, shelves, containers, books, targetISBNs, targetLocations),
		OrphanPhotos:  predictedOrphanPhotos(parts, shelves, targetPhotoNames),
	}
}

// targetState snapshots the target library: its shelves, containers, book
// ISBNs, shelf-photo references, and each book's display location — the sets
// the reconciliation compares the backup against.
func (s *BackupService) targetState(ctx context.Context) (shelves, containers, isbn, photoNames map[string]bool, locations map[string]string) {
	shelves = make(map[string]bool)
	containers = make(map[string]bool)
	isbn = make(map[string]bool)
	photoNames = make(map[string]bool)
	locations = make(map[string]string)

	shelfLetter := make(map[string]string)
	if list, err := s.store.ListShelves(ctx); err == nil {
		for i := range list {
			shelves[list[i].ShelfUUID] = true
			shelfLetter[list[i].ShelfUUID] = list[i].Letter
			if base := filepath.Base(list[i].ImageURL); base != "" && base != "." {
				photoNames[base] = true
			}
		}
	}
	containerLabel := make(map[string]string)
	containerShelf := make(map[string]string)
	if list, err := s.store.ListContainers(ctx); err == nil {
		for i := range list {
			containers[list[i].ContainerUUID] = true
			containerLabel[list[i].ContainerUUID] = list[i].DisplayLabel
			containerShelf[list[i].ContainerUUID] = list[i].BelongsToShelf
		}
	}
	if list, err := s.store.ListBooks(ctx, database.BookFilter{}); err == nil {
		for i := range list {
			isbn[list[i].ISBN13] = true
			locations[list[i].ISBN13] = displayLocation(list[i].LastLocation, containerLabel, containerShelf, shelfLetter)
		}
	}
	return shelves, containers, isbn, photoNames, locations
}

// displayLocation renders a book's container UUID as a human destination
// ("Shelf B · C-3"); a book without a resolvable container reads as the
// awaiting-attention Inbox.
func displayLocation(lastLocation string, containerLabel, containerShelf, shelfLetter map[string]string) string {
	label := containerLabel[lastLocation]
	if label == "" {
		return "Inbox"
	}
	if letter := shelfLetter[containerShelf[lastLocation]]; letter != "" {
		return "Shelf " + letter + " · " + label
	}
	return label
}

// planFromRows works out, per backup shelf, how the merge will land in the
// target library: its container/book census, whether the target already has
// it by UUID, and whether its letter is already taken by a different shelf.
func (s *BackupService) planFromRows(ctx context.Context, shelves []parsedShelf, containers []parsedContainer, books []parsedBook, ignoredShelves map[string]bool) []RestoreShelfPlan {
	targetShelves, _, _, _, _ := s.targetState(ctx)
	usedLetters := make(map[string]bool)
	if list, err := s.store.ListShelves(ctx); err == nil {
		for i := range list {
			usedLetters[strings.ToUpper(list[i].Letter)] = true
		}
	}

	containersByShelf := make(map[string][]string)
	for _, c := range containers {
		containersByShelf[c.shelf] = append(containersByShelf[c.shelf], c.uuid)
	}
	booksByLocation := make(map[string]int)
	for _, b := range books {
		if b.location != "" {
			booksByLocation[b.location]++
		}
	}

	plan := make([]RestoreShelfPlan, 0, len(shelves))
	for _, sh := range shelves {
		row := RestoreShelfPlan{
			ShelfUUID:   sh.uuid,
			Letter:      sh.letter,
			Description: sh.description,
			Containers:  len(containersByShelf[sh.uuid]),
			Ignored:     ignoredShelves[sh.uuid],
		}
		for _, cu := range containersByShelf[sh.uuid] {
			row.Books += booksByLocation[cu]
		}
		if targetShelves[sh.uuid] {
			row.InTarget = true
		} else if l := strings.ToUpper(sh.letter); l != "" && usedLetters[l] {
			row.LetterConflict = true
		}
		plan = append(plan, row)
	}
	return plan
}

// bookReconRows builds the consolidated reconciliation table: one row per
// backup book (its cover availability, where it will land, and a reason
// when one applies), followed by one row per cover file that matches no
// book. ISBNs already in the target library are annotated with a reason and
// the existing book's location — they import as upserts, kept by default.
func bookReconRows(parts []BackupPart, shelves []parsedShelf, containers []parsedContainer, books []parsedBook, targetISBNs map[string]bool, targetLocations map[string]string) []RestoreBookRow {
	containerShelf := make(map[string]string, len(containers))
	containerLabel := make(map[string]string, len(containers))
	for _, c := range containers {
		containerShelf[c.uuid] = c.shelf
		if c.label != "" {
			containerLabel[c.uuid] = c.label
		}
	}
	shelfLetter := make(map[string]string, len(shelves))
	for _, sh := range shelves {
		if sh.letter != "" {
			shelfLetter[sh.uuid] = sh.letter
		}
	}

	// isbnRef counts the references a cover's ISBN has in the merged state
	// under the DEFAULT decisions: the target library plus every backup book.
	isbnRef := make(map[string]int, len(targetISBNs)+len(books))
	for isbn := range targetISBNs {
		isbnRef[isbn]++
	}

	bookRows := make([]RestoreBookRow, 0, len(books))
	for _, b := range books {
		home := b.location
		row := RestoreBookRow{
			BookUUID:       b.uuid,
			ISBN13:         b.isbn,
			Title:          b.title,
			Authors:        b.authors,
			HomeShelfUUID:  containerShelf[home],
			HomeContainer:  containerLabel[home],
			ShelfLetter:    shelfLetter[containerShelf[home]],
			ISBNInTarget:   targetISBNs[b.isbn],
			TargetLocation: targetLocations[b.isbn],
		}
		row.IsCheckedIn = b.isCheckedIn
		row.IsMissing = b.isMissing
		if row.ISBNInTarget {
			row.Reason = "already in your library — will be updated"
		} else if row.IsMissing {
			row.Reason = "was missing in the backup"
		}
		if row.ISBN13 != "" {
			isbnRef[row.ISBN13]++
		}
		bookRows = append(bookRows, row)
	}
	sort.Slice(bookRows, func(i, j int) bool {
		if bookRows[i].Title != bookRows[j].Title {
			return bookRows[i].Title < bookRows[j].Title
		}
		return bookRows[i].ISBN13 < bookRows[j].ISBN13
	})
	rowIdxByISBN := make(map[string][]int)
	for i, row := range bookRows {
		if row.ISBN13 != "" {
			rowIdxByISBN[row.ISBN13] = append(rowIdxByISBN[row.ISBN13], i)
		}
	}

	// Cover parts: one that matches a book annotates that row's S/M/L flags;
	// one that matches nothing becomes its own row (blank Title/Authors).
	coverRows := make([]RestoreBookRow, 0)
	for _, p := range parts {
		dirName, rel, ok := splitPartDir(p.Name)
		if !ok || dirName != CoversDirName {
			continue
		}
		base := filepath.Base(rel)
		isbn := coverISBNFromFilename(base)
		if isbn != "" && isbnRef[isbn] > 0 {
			for _, idx := range rowIdxByISBN[isbn] {
				setCoverVariant(&bookRows[idx], base)
			}
			continue
		}
		row := RestoreBookRow{Path: p.Name, ISBN13: isbn}
		setCoverVariant(&row, base)
		if isbn == "" {
			row.Reason = "unrecognised cover file name"
		} else {
			row.Reason = "no book in the library matches its ISBN"
		}
		coverRows = append(coverRows, row)
	}
	sort.Slice(coverRows, func(i, j int) bool { return coverRows[i].Path < coverRows[j].Path })

	out := make([]RestoreBookRow, 0, len(bookRows)+len(coverRows))
	return append(append(out, bookRows...), coverRows...)
}

// setCoverVariant marks which size variant of a book's cover the backup
// carries (the filename's "-S"/"-M"/"-L" suffix).
func setCoverVariant(row *RestoreBookRow, filename string) {
	switch coverVariantFromFilename(filename) {
	case "S":
		row.CoverS = true
	case "M":
		row.CoverM = true
	case "L":
		row.CoverL = true
	}
}

// coverVariantFromFilename returns the size variant a cover file carries
// ("S", "M", or "L"; "" when the filename has no variant suffix).
func coverVariantFromFilename(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	for _, suffix := range []string{"-L", "-M", "-S"} {
		if strings.HasSuffix(base, suffix) {
			return suffix[1:]
		}
	}
	return ""
}

// predictedOrphanPhotos predicts, under the default decisions, the shelf
// photos that will reference nothing after the merge: the file is not
// referenced by any target shelf nor by any backup shelf. Covers never
// appear here — a stray cover row lives in the consolidated books table.
func predictedOrphanPhotos(parts []BackupPart, shelves []parsedShelf, targetPhotoNames map[string]bool) []RestoreOrphanImage {
	referenced := make(map[string]bool, len(targetPhotoNames)+len(shelves))
	for name := range targetPhotoNames {
		referenced[name] = true
	}
	for _, sh := range shelves {
		if base := filepath.Base(sh.image); base != "" && base != "." {
			referenced[base] = true
		}
	}
	var out []RestoreOrphanImage
	for _, p := range parts {
		dirName, rel, ok := splitPartDir(p.Name)
		if !ok || dirName != ShelfPhotosDir {
			continue
		}
		if !referenced[filepath.Base(rel)] {
			out = append(out, RestoreOrphanImage{Path: p.Name, Size: p.Size, Reason: "no shelf references this photo"})
		}
	}
	return out
}

// orphanCoverParts lists the archive's cover parts that reference no book in
// the given final state (an unrecognised filename, or an ISBN no book has),
// minus the parts the user chose not to import (those were never copied, so
// they are neither reported nor removable).
func orphanCoverParts(parts []BackupPart, finalISBNs map[string]bool, ignored map[string]bool) []RestoreOrphanImage {
	var out []RestoreOrphanImage
	for _, p := range parts {
		dirName, rel, ok := splitPartDir(p.Name)
		if !ok || dirName != CoversDirName || ignored[p.Name] {
			continue
		}
		isbn := coverISBNFromFilename(filepath.Base(rel))
		switch {
		case isbn == "":
			out = append(out, RestoreOrphanImage{Path: p.Name, Size: p.Size, Reason: "unrecognised cover file name"})
		case !finalISBNs[isbn]:
			out = append(out, RestoreOrphanImage{Path: p.Name, Size: p.Size, Reason: "no book in the library matches its ISBN"})
		}
	}
	return out
}

// orphanPhotoParts lists the archive's shelf-photo parts no shelf references
// in the given final state, minus the parts the user chose not to import.
func orphanPhotoParts(parts []BackupPart, photoNames map[string]bool, ignored map[string]bool) []RestoreOrphanImage {
	var out []RestoreOrphanImage
	for _, p := range parts {
		dirName, rel, ok := splitPartDir(p.Name)
		if !ok || dirName != ShelfPhotosDir || ignored[p.Name] {
			continue
		}
		if !photoNames[filepath.Base(rel)] {
			out = append(out, RestoreOrphanImage{Path: p.Name, Size: p.Size, Reason: "no shelf references this photo"})
		}
	}
	return out
}

// finalOrphanBooks reports the backup's books that ended the merge without a
// home: imported unlocated, they sit in the awaiting-attention Inbox. A book
// the user ignored never merges, so it is absent by construction.
func finalOrphanBooks(merged []models.Book, backupBooks []parsedBook, containers []parsedContainer) []RestoreOrphanBook {
	inBackup := make(map[string]parsedBook, len(backupBooks))
	for _, b := range backupBooks {
		if b.isbn != "" {
			inBackup[b.isbn] = b
		}
	}
	containerLabel := make(map[string]string)
	for _, c := range containers {
		if c.label != "" {
			containerLabel[c.uuid] = c.label
		}
	}
	var out []RestoreOrphanBook
	for i := range merged {
		b := &merged[i]
		src, fromBackup := inBackup[b.ISBN13]
		if !fromBackup || b.LastLocation != "" {
			continue
		}
		out = append(out, RestoreOrphanBook{
			BookUUID:       b.BookUUID,
			ISBN13:         b.ISBN13,
			Title:          b.Title,
			Authors:        b.Authors,
			SourceLocation: containerLabel[src.location],
			IsCheckedIn:    b.IsCheckedIn,
			IsMissing:      b.IsMissing,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Title != out[j].Title {
			return out[i].Title < out[j].Title
		}
		return out[i].ISBN13 < out[j].ISBN13
	})
	return out
}

// countIgnoredBooks counts the archive books the ignore list actually names
// (a stale or stray UUID is a no-op — it names no row).
func countIgnoredBooks(ignored map[string]bool, books []parsedBook) int {
	if len(ignored) == 0 {
		return 0
	}
	n := 0
	for _, b := range books {
		if b.uuid != "" && ignored[b.uuid] {
			n++
		}
	}
	return n
}

// countIgnoredImagePaths counts the archive image parts the ignore list
// actually names (a stray path is a no-op).
func countIgnoredImagePaths(ignored map[string]bool, parts []BackupPart) int {
	if len(ignored) == 0 {
		return 0
	}
	n := 0
	for _, p := range parts {
		if ignored[p.Name] {
			n++
		}
	}
	return n
}

// --- Import ---

// importConfigParts feeds the backup's config CSV through the section
// importer with the restore's row filter. The settings section is applied
// only when the target had NOT completed setup (the Commit-captured
// targetFresh): a backup restored into a fresh install (the setup-wizard
// path) takes on the source's identity — name, timezone, preferences, WLED
// settings — a true full restore; an established install keeps its own
// settings (a backup merged into a running library must not rename or
// reconfigure it). Rows belonging to a shelf the user ignored are always
// skipped (the shelf decision cascades to its containers and their LED
// mappings).
func (s *BackupService) importConfigParts(ctx context.Context, unpackDir string, settingsApplied bool, ignoredShelves, ignoredContainers map[string]bool) (*ImportConfigResult, error) {
	filter := ConfigRowFilter(func(section string, record []string, colIndex map[string]int) bool {
		switch section {
		case "settings":
			return settingsApplied
		case "shelves":
			return !ignoredShelves[colIdx(colIndex, record, "shelf_uuid")]
		case "containers":
			return !ignoredContainers[colIdx(colIndex, record, "container_uuid")]
		case "led_mappings":
			return !ignoredContainers[colIdx(colIndex, record, "belongs_to_container")]
		}
		return true // led_controllers always import
	})
	return s.csvSvc.ImportConfigFiltered(ctx, newCSVReader(filepath.Join(unpackDir, ConfigCSVName)), filter)
}

// copyImageParts copies the archive's cover + shelf-photo parts from the
// unpacked directory into the live image directories, replacing any existing
// file with the archive's byte-verbatim copy — except the parts the user
// chose not to import, which are never written. It returns how many cover
// files and shelf photos were written.
func (s *BackupService) copyImageParts(manifest *BackupManifest, unpackDir string, ignoredImages map[string]bool) (covers, photos int, err error) {
	targets := map[string]string{
		CoversDirName:  s.coversDir,
		ShelfPhotosDir: s.photosDir,
	}
	for _, p := range manifest.Parts {
		dirName, rel, ok := splitPartDir(p.Name)
		if !ok {
			continue
		}
		root, ok := targets[dirName]
		if !ok {
			continue
		}
		if ignoredImages[p.Name] {
			continue
		}
		src := filepath.Join(unpackDir, filepath.FromSlash(p.Name))
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if e := copyFileVerbatim(src, dst); e != nil {
			err = fmt.Errorf("copy %s: %w", p.Name, e)
			continue
		}
		if dirName == CoversDirName {
			covers++
		} else {
			photos++
		}
	}
	return covers, photos, err
}

// bookRowFilter skips exactly the books the user chose not to import; a row
// without a source UUID (older or hand-written CSVs) always imports.
func bookRowFilter(ignored map[string]bool) func(record []string, colIndex map[string]int) bool {
	return func(record []string, colIndex map[string]int) bool {
		if len(ignored) == 0 {
			return true
		}
		uid := colIdx(colIndex, record, "book_uuid")
		return uid == "" || !ignored[uid]
	}
}

// --- Archive row parsing ---

// parsedShelf / parsedContainer / parsedBook are the parsed backup rows the
// restore works with. Columns map by name from each section's header row, so
// column order in the file is free (the same scheme the section importers
// use).
type parsedShelf struct {
	uuid, letter, description, image string
}

type parsedContainer struct {
	uuid, shelf, label string
}

type parsedBook struct {
	uuid, isbn, location, title, authors string
	isCheckedIn                          bool
	isMissing                            bool
}

// readConfigSections parses the sectioned config CSV into its shelves and
// containers rows.
func readConfigSections(path string) ([]parsedShelf, []parsedContainer, error) {
	r := newCSVReader(path)
	var shelves []parsedShelf
	var containerRows []parsedContainer

	type section struct {
		name     string
		colIndex map[string]int
	}
	var sections []section
	var current *section

	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		if len(row) < 1 {
			continue
		}
		if len(row) >= 2 && strings.EqualFold(strings.TrimSpace(row[0]), "section") {
			sections = append(sections, section{name: strings.ToLower(strings.TrimSpace(row[1]))})
			current = &sections[len(sections)-1]
			continue
		}
		if current == nil {
			continue // the version marker row (or pre-section noise)
		}
		if current.colIndex == nil {
			current.colIndex = make(map[string]int, len(row))
			for i, col := range row {
				current.colIndex[strings.ToLower(strings.TrimSpace(col))] = i
			}
			continue
		}
		switch current.name {
		case "shelves":
			if u := colIdx(current.colIndex, row, "shelf_uuid"); u != "" {
				shelves = append(shelves, parsedShelf{
					uuid:        u,
					letter:      colIdx(current.colIndex, row, "letter"),
					description: colIdx(current.colIndex, row, "description"),
					image:       colIdx(current.colIndex, row, "image_url"),
				})
			}
		case "containers":
			if u := colIdx(current.colIndex, row, "container_uuid"); u != "" {
				containerRows = append(containerRows, parsedContainer{
					uuid:  u,
					shelf: colIdx(current.colIndex, row, "belongs_to_shelf"),
					label: colIdx(current.colIndex, row, "display_label"),
				})
			}
		}
	}
	return shelves, containerRows, nil
}

// readBooksRows parses the books CSV (header-first) into restore book rows.
// A torn tail row is tolerated (the archive already passed its checksums —
// a partially readable books CSV should still restore what it can).
func readBooksRows(path string) ([]parsedBook, error) {
	r := newCSVReader(path)
	header, err := r.Read()
	if err == io.EOF {
		return nil, nil // empty books CSV: a valid (empty) backup
	}
	if err != nil {
		return nil, err
	}
	colIndex := make(map[string]int, len(header))
	for i, col := range header {
		colIndex[strings.ToLower(strings.TrimSpace(col))] = i
	}
	var rows []parsedBook
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		if isbn := colIdx(colIndex, rec, "isbn13"); isbn != "" {
			checkedIn := true // a missing cell keeps the historical default
			if v := colIdx(colIndex, rec, "is_checked_in"); v != "" {
				checkedIn = parseBool(v)
			}
			rows = append(rows, parsedBook{
				uuid:        colIdx(colIndex, rec, "book_uuid"),
				isbn:        isbn,
				location:    colIdx(colIndex, rec, "last_location"),
				title:       colIdx(colIndex, rec, "title"),
				authors:     colIdx(colIndex, rec, "authors"),
				isCheckedIn: checkedIn,
				isMissing:   parseBool(colIdx(colIndex, rec, "is_missing")),
			})
		}
	}
	return rows, nil
}

// newCSVReader opens a CSV file with flexible field counts (the sectioned
// config CSV's sections have different column sets). A missing file yields an
// empty reader: an archive part that failed verification is already an error
// before any reader is opened, and a legitimately absent part must not abort
// the whole restore.
func newCSVReader(path string) *csv.Reader {
	f, err := os.Open(path)
	if err != nil {
		return csv.NewReader(strings.NewReader(""))
	}
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	return r
}

// colIdx returns the value of one header-named column of a raw CSV record
// ("", trimmed, when the column is absent or the row is short).
func colIdx(colIndex map[string]int, record []string, name string) string {
	if i, ok := colIndex[strings.ToLower(name)]; ok && i < len(record) {
		return strings.TrimSpace(record[i])
	}
	return ""
}

// coverISBNFromFilename derives the ISBN a cover file belongs to: the base
// name minus its extension and, when present, the size-variant suffix
// ("-L" / "-M" / "-S"). A filename that does not reduce to a plausible ISBN
// (10–13 digits) yields "" (the caller reports it as unrecognised).
func coverISBNFromFilename(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	for _, suffix := range []string{"-L", "-M", "-S"} {
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimSuffix(base, suffix)
			break
		}
	}
	if len(base) < 10 || len(base) > 13 {
		return ""
	}
	for i := 0; i < len(base); i++ {
		if base[i] < '0' || base[i] > '9' {
			return ""
		}
	}
	return base
}

// splitPartDir splits an archive part name ("covers/user-uploads/x.jpg")
// into its top-level directory and the path relative to it.
func splitPartDir(name string) (dir, rel string, ok bool) {
	i := strings.Index(name, "/")
	if i <= 0 {
		return "", "", false
	}
	return name[:i], name[i+1:], true
}

// copyFileVerbatim copies src to dst (creating parent directories), replacing
// any existing destination with src's exact bytes.
func copyFileVerbatim(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close() //nolint:errcheck
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	_ = out.Close()
	return err
}
