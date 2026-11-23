// Tests for the universal backup archive (services.BackupService): manifest
// construction (checksums, record counts), zip + tar.gz round-trips,
// byte-verbatim image entries, checksum verification (whole file + per part),
// path-traversal rejection, and the empty-library edge case.
package services_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"simplelibrary/database"
	"simplelibrary/models"
	"simplelibrary/services"
)

// seedBackupLibrary seeds a small but representative library: one shelf with
// two containers and two books.
func seedBackupLibrary(t *testing.T, store database.Store) {
	t.Helper()
	ctx := context.Background()

	shelf := &models.Shelf{
		ShelfUUID:   "11111111-1111-1111-1111-111111111111",
		Letter:      "A",
		Description: "White Bekant",
		Width:       800, Height: 2000, Depth: 300,
		GridRows: 1, GridColumns: 2,
	}
	if err := store.CreateShelf(ctx, shelf); err != nil {
		t.Fatalf("CreateShelf: %v", err)
	}
	for i, label := range []string{"A-1", "A-2"} {
		c := &models.Container{
			ContainerUUID:  "22222222-2222-2222-2222-22222222222" + label[len(label)-1:],
			BelongsToShelf: shelf.ShelfUUID,
			GridRow:        0,
			GridColumn:     i,
			DisplayLabel:   label,
			Width:          300, Height: 600, Depth: 300,
		}
		if err := store.CreateContainer(ctx, c); err != nil {
			t.Fatalf("CreateContainer %s: %v", label, err)
		}
	}
	for i, isbn := range []string{"9780000000001", "9780000000002"} {
		b := &models.Book{
			BookUUID: "33333333-3333-3333-3333-33333333333" + string(rune('1'+i)),
			ISBN13:   isbn,
			Title:    "Backup Test " + isbn,
			Authors:  "Test Author",
		}
		if err := store.CreateBook(ctx, b); err != nil {
			t.Fatalf("CreateBook %s: %v", isbn, err)
		}
	}
}

// makeBackupImageDirs creates the cover cache + shelf photo directories with
// deterministic fake image bytes (plus a dotfile that must never be backed
// up).
func makeBackupImageDirs(t *testing.T) (coversDir, photosDir string) {
	t.Helper()
	coversDir = filepath.Join(t.TempDir(), "covers")
	photosDir = filepath.Join(t.TempDir(), "shelf-photos")
	for dir, files := range map[string]map[string][]byte{
		coversDir: {
			"9780000000001-L.jpg": []byte("fake-jpeg-L-9780000000001"),
			"9780000000001-S.jpg": []byte("fake-jpeg-S-9780000000001"),
			".DS_Store":           []byte("editor noise, must be excluded"),
		},
		photosDir: {
			"A-White-Bekant.png": []byte("fake-photo-A"),
		},
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		for name, data := range files {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
	}
	return coversDir, photosDir
}

func newTestBackupService(t *testing.T) (services.BackupService, *services.CSVService) {
	t.Helper()
	store := newTestStore(t)
	seedBackupLibrary(t, store)
	csvSvc := services.NewCSVService(store)
	coversDir, photosDir := makeBackupImageDirs(t)
	return *services.NewBackupService(store, csvSvc, coversDir, photosDir), csvSvc
}

func TestBackupManifestBuild(t *testing.T) {
	svc, _ := newTestBackupService(t)

	m, err := svc.BuildManifest(context.Background(), services.BackupFormatZip)
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}

	if m.Name != services.BackupFormatName {
		t.Errorf("name = %q, want %q", m.Name, services.BackupFormatName)
	}
	if m.Version != services.BackupManifestVersion {
		t.Errorf("version = %d, want %d", m.Version, services.BackupManifestVersion)
	}
	if m.Format != services.BackupFormatZip {
		t.Errorf("format = %q, want zip", m.Format)
	}
	if m.Source.AppName != services.AppName {
		t.Errorf("source app = %q", m.Source.AppName)
	}
	if m.Source.DatabaseType != "sqlite" {
		t.Errorf("database type = %q, want sqlite", m.Source.DatabaseType)
	}

	// The settings section always carries exactly one row (the library
	// settings, incl. database_type) — even on a fresh store.
	want := services.BackupCounts{Books: 2, Shelves: 1, Containers: 2, Settings: 1, CoverFiles: 2, ShelfPhotos: 1}
	if m.Counts != want {
		t.Errorf("counts = %+v, want %+v", m.Counts, want)
	}

	if m.Parts[0].Name != services.ManifestFileName {
		t.Errorf("first part = %q, want %q", m.Parts[0].Name, services.ManifestFileName)
	}
	if len(m.Parts) != 6 { // manifest + 2 csv + 2 covers + 1 photo (dotfile excluded)
		t.Errorf("parts = %d, want 6: %v", len(m.Parts), m.Parts)
	}

	byName := map[string]services.BackupPart{}
	for _, p := range m.Parts {
		byName[p.Name] = p
	}
	// Every content part must carry a checksum + size.
	for _, name := range []string{services.BooksCSVName, services.ConfigCSVName, "covers/9780000000001-L.jpg", "shelf-photos/A-White-Bekant.png"} {
		p, ok := byName[name]
		if !ok {
			t.Errorf("part %q missing", name)
			continue
		}
		if p.SHA256 == "" || len(p.SHA256) != 64 {
			t.Errorf("part %s: bad sha256 %q", name, p.SHA256)
		}
		if p.Size <= 0 {
			t.Errorf("part %s: bad size %d", name, p.Size)
		}
	}
	if _, ok := byName["covers/.DS_Store"]; ok {
		t.Errorf("dotfile was backed up — must be excluded")
	}
}

func TestBackupExportZipRoundTrip(t *testing.T) {
	svc, _ := newTestBackupService(t)
	ctx := context.Background()

	var buf bytes.Buffer
	if _, err := svc.Export(ctx, &buf, services.BackupFormatZip); err != nil {
		t.Fatalf("Export(zip): %v", err)
	}
	if got, _ := services.DetectBackupFormat(buf.Bytes()[:4]); got != services.BackupFormatZip {
		t.Fatalf("magic = %v, want zip", got)
	}

	unpackDir := t.TempDir()
	m, err := services.Unpack(bytes.NewReader(buf.Bytes()), unpackDir)
	if err != nil {
		t.Fatalf("Unpack: %v", err)
	}
	want := services.BackupCounts{Books: 2, Shelves: 1, Containers: 2, Settings: 1, CoverFiles: 2, ShelfPhotos: 1}
	if m.Counts != want {
		t.Errorf("round-trip counts = %+v, want %+v", m.Counts, want)
	}

	// Images must be byte-verbatim.
	for path, want := range map[string][]byte{
		"covers/9780000000001-L.jpg":      []byte("fake-jpeg-L-9780000000001"),
		"covers/9780000000001-S.jpg":      []byte("fake-jpeg-S-9780000000001"),
		"shelf-photos/A-White-Bekant.png": []byte("fake-photo-A"),
	} {
		got, err := os.ReadFile(filepath.Join(unpackDir, filepath.FromSlash(path)))
		if err != nil {
			t.Errorf("read %s: %v", path, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: bytes differ after round-trip", path)
		}
	}

	// Whole-file checksum + per-part verification.
	archivePath := filepath.Join(t.TempDir(), "backup.zip")
	if err := os.WriteFile(archivePath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	if _, err := svc.Verify(archivePath, hex.EncodeToString(sum[:]), unpackDir); err != nil {
		t.Errorf("Verify (untampered): %v", err)
	}
}

func TestBackupExportTarGzRoundTrip(t *testing.T) {
	svc, _ := newTestBackupService(t)
	ctx := context.Background()

	var buf bytes.Buffer
	if _, err := svc.Export(ctx, &buf, services.BackupFormatTarGz); err != nil {
		t.Fatalf("Export(targz): %v", err)
	}
	if got, _ := services.DetectBackupFormat(buf.Bytes()[:4]); got != services.BackupFormatTarGz {
		t.Fatalf("magic = %v, want targz", got)
	}

	unpackDir := t.TempDir()
	m, err := services.Unpack(bytes.NewReader(buf.Bytes()), unpackDir)
	if err != nil {
		t.Fatalf("Unpack: %v", err)
	}
	if m.Format != services.BackupFormatTarGz {
		t.Errorf("manifest format = %v, want targz", m.Format)
	}
	if got, _ := os.ReadFile(filepath.Join(unpackDir, "covers", "9780000000001-L.jpg")); string(got) != "fake-jpeg-L-9780000000001" {
		t.Errorf("cover bytes differ after round-trip: %q", got)
	}
}

func TestBackupVerifyWholeFileMismatch(t *testing.T) {
	svc, _ := newTestBackupService(t)
	var buf bytes.Buffer
	if _, err := svc.Export(context.Background(), &buf, services.BackupFormatZip); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(t.TempDir(), "backup.zip")
	if err := os.WriteFile(archivePath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Verify(archivePath, "0000000000000000000000000000000000000000000000000000000000000000", t.TempDir()); err == nil {
		t.Fatal("Verify accepted a wrong whole-file checksum")
	}
}

func TestBackupVerifyPartTampered(t *testing.T) {
	svc, _ := newTestBackupService(t)
	var buf bytes.Buffer
	if _, err := svc.Export(context.Background(), &buf, services.BackupFormatZip); err != nil {
		t.Fatal(err)
	}
	unpackDir := t.TempDir()
	m, err := services.Unpack(bytes.NewReader(buf.Bytes()), unpackDir)
	if err != nil {
		t.Fatal(err)
	}
	// Tamper with one part after the unpack, then re-check in place.
	target := filepath.Join(unpackDir, "covers", "9780000000001-L.jpg")
	data, _ := os.ReadFile(target)
	if err := os.WriteFile(target, append(data, 'x'), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.VerifyParts(m, unpackDir); err == nil {
		t.Fatal("VerifyParts accepted a tampered part")
	}
}

func TestBackupUnpackRejectsTraversal(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("evil"))
	zw.Close()

	destDir := t.TempDir()
	if _, err := services.Unpack(bytes.NewReader(buf.Bytes()), destDir); err == nil {
		t.Fatal("Unpack accepted a path-traversal entry")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(destDir), "evil.txt")); !os.IsNotExist(err) {
		t.Fatal("traversal entry escaped the destination dir")
	}
}

func TestBackupEmptyLibrary(t *testing.T) {
	store := newTestStore(t)
	csvSvc := services.NewCSVService(store)
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	svc := services.NewBackupService(store, csvSvc, missing, missing)

	m, err := svc.BuildManifest(context.Background(), services.BackupFormatZip)
	if err != nil {
		t.Fatalf("BuildManifest on empty library: %v", err)
	}
	if m.Counts != (services.BackupCounts{Settings: 1}) { // the always-present settings row
		t.Errorf("counts = %+v, want only the settings row", m.Counts)
	}
	if len(m.Parts) != 3 { // manifest + books.csv + config.csv, no images
		t.Errorf("parts = %d, want 3: %v", len(m.Parts), m.Parts)
	}

	var buf bytes.Buffer
	if _, err := svc.Export(context.Background(), &buf, services.BackupFormatZip); err != nil {
		t.Fatalf("Export on empty library: %v", err)
	}
	if _, err := services.Unpack(bytes.NewReader(buf.Bytes()), t.TempDir()); err != nil {
		t.Errorf("Unpack of empty-library backup: %v", err)
	}
}

func TestDetectBackupFormat(t *testing.T) {
	cases := []struct {
		name    string
		header  []byte
		want    services.BackupFormat
		wantErr bool
	}{
		{"zip", []byte{0x50, 0x4b, 0x03, 0x04}, services.BackupFormatZip, false},
		{"targz", []byte{0x1f, 0x8b, 0x08, 0x00}, services.BackupFormatTarGz, false},
		{"garbage", []byte{0x00, 0x01, 0x02, 0x03}, "", true},
	}
	for _, c := range cases {
		got, err := services.DetectBackupFormat(c.header)
		if c.wantErr != (err != nil) {
			t.Errorf("%s: err = %v, wantErr = %v", c.name, err, c.wantErr)
			continue
		}
		if got != c.want {
			t.Errorf("%s: format = %v, want %v", c.name, got, c.want)
		}
	}
}
