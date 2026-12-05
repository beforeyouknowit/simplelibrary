// Package services — universal library backup / restore.
//
// BackupService builds the single-file "universal" library archive: a
// manifest (format identity, per-part SHA-256 checksums, record counts) plus
// the config CSV, the books CSV, the whole cover cache, and the shelf
// reference photos. Images are archived byte-verbatim — never recompressed.
package services

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"simplelibrary/database"
)

// ShelfPhotosDir is where shelf reference photos live, relative to the app
// working directory: backend/ locally, /app in Docker (volume-mounted). One
// source of truth shared by the shelf-photo handlers and the backup service.
const ShelfPhotosDir = "shelf-photos"

// Archive layout + manifest identity.
const (
	AppName               = "SimpleLibrary"
	BackupFormatName      = "simplelibrary-universal-backup"
	BackupManifestVersion = 1
	ManifestFileName      = "manifest.json"
	BooksCSVName          = "books.csv"
	ConfigCSVName         = "config.csv"
	CoversDirName         = "covers"
)

// BackupFormat selects the archive container.
type BackupFormat string

// Backup archive container values.
const (
	BackupFormatZip   BackupFormat = "zip"
	BackupFormatTarGz BackupFormat = "targz"
)

// ParseBackupFormat accepts the query-parameter spellings for each format.
func ParseBackupFormat(s string) (BackupFormat, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "zip":
		return BackupFormatZip, true
	case "targz", "tar.gz", "targzip", "gz":
		return BackupFormatTarGz, true
	}
	return "", false
}

var (
	zipMagic  = []byte{0x50, 0x4b, 0x03, 0x04} // "PK\003\004"
	gzipMagic = []byte{0x1f, 0x8b, 0x08}
)

// DetectBackupFormat sniffs the leading bytes of an archive. The import path
// trusts the content, not the file name extension.
func DetectBackupFormat(header []byte) (BackupFormat, error) {
	switch {
	case bytes.HasPrefix(header, zipMagic):
		return BackupFormatZip, nil
	case bytes.HasPrefix(header, gzipMagic):
		return BackupFormatTarGz, nil
	}
	return "", fmt.Errorf("unrecognized backup format (not a zip or tar.gz)")
}

// BackupPart is one archive entry with its integrity metadata.
type BackupPart struct {
	Name   string `json:"name"`   // archive path, e.g. "books.csv", "covers/9780140283297-L.jpg"
	SHA256 string `json:"sha256"` // hex checksum of the entry content
	Size   int64  `json:"size"`   // entry content length in bytes
}

// BackupCounts is the record/file census of a backup — it drives the restore
// progress meter and the post-flight summary.
type BackupCounts struct {
	Books          int `json:"books"`
	Shelves        int `json:"shelves"`
	Containers     int `json:"containers"`
	LEDMappings    int `json:"led_mappings"`
	LEDControllers int `json:"led_controllers"`
	Settings       int `json:"settings"`
	CoverFiles     int `json:"cover_files"`
	ShelfPhotos    int `json:"shelf_photos"`
}

// BackupSource identifies what produced the archive (a database-type mismatch
// between source and target surfaces a warning at restore time).
type BackupSource struct {
	AppName      string `json:"app_name"`
	DatabaseType string `json:"database_type"`
}

// BackupManifest is the first entry of every universal backup archive. It
// cannot carry the whole-file checksum (it is written before the rest of the
// archive exists) — that hash is computed by the client and verified by the
// server after upload.
type BackupManifest struct {
	Name      string       `json:"name"`
	Version   int          `json:"version"`
	Format    BackupFormat `json:"format"`
	CreatedAt string       `json:"created_at"`
	Source    BackupSource `json:"source"`
	Counts    BackupCounts `json:"counts"`
	Parts     []BackupPart `json:"parts"`
}

// partRef is a manifest part plus how to obtain its bytes at stream time:
// either in-memory data (the two CSVs) or a path on disk (image files).
type partRef struct {
	manifest BackupPart
	data     []byte // set for the CSV parts
	filePath string // set for image files
}

// BackupService builds and verifies universal backup archives.
type BackupService struct {
	store     database.Store
	csvSvc    *CSVService
	coversDir string // cover cache directory (relative or absolute)
	photosDir string // shelf reference photo directory (relative or absolute)
}

// NewBackupService creates a backup service. coversDir is the cover cache
// directory (the CoverCache config path); photosDir is the shelf reference
// photo directory (ShelfPhotosDir).
func NewBackupService(store database.Store, csvSvc *CSVService, coversDir, photosDir string) *BackupService {
	return &BackupService{
		store:     store,
		csvSvc:    csvSvc,
		coversDir: coversDir,
		photosDir: photosDir,
	}
}

// SuggestedFilename returns the download file name for a format, stamped with
// the current time.
func (s *BackupService) SuggestedFilename(format BackupFormat) string {
	stamp := time.Now().Format("2006-01-02-15-04-05")
	if format == BackupFormatTarGz {
		return fmt.Sprintf("simplelibrary-backup-%s.tar.gz", stamp)
	}
	return fmt.Sprintf("simplelibrary-backup-%s.zip", stamp)
}

// BuildManifest computes the manifest for the current library state (the
// export's first pass): CSV contents from the store, image checksums from
// disk.
func (s *BackupService) BuildManifest(ctx context.Context, format BackupFormat) (*BackupManifest, error) {
	parts, err := s.buildParts(ctx)
	if err != nil {
		return nil, err
	}
	return s.makeManifest(format, parts), nil
}

// Export streams the full archive to w and returns the manifest written as
// its first entry.
func (s *BackupService) Export(ctx context.Context, w io.Writer, format BackupFormat) (*BackupManifest, error) {
	parts, err := s.buildParts(ctx)
	if err != nil {
		return nil, err
	}
	manifest := s.makeManifest(format, parts)

	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		var err error
		switch format {
		case BackupFormatTarGz:
			err = writeTarGzArchive(pw, manifest, parts)
		default:
			err = writeZipArchive(pw, manifest, parts)
		}
		pw.CloseWithError(err)
		done <- err
	}()

	if _, err := io.Copy(w, pr); err != nil {
		return manifest, err
	}
	return manifest, <-done
}

// buildParts computes every archive part with its checksum + size (the
// export's first pass). The CSV parts keep their in-memory bytes; image parts
// reference their files on disk and are streamed (not buffered) at write
// time.
func (s *BackupService) buildParts(ctx context.Context) ([]partRef, error) {
	booksCSV, err := s.csvSvc.ExportBooksCSV(ctx)
	if err != nil {
		return nil, fmt.Errorf("export books csv: %w", err)
	}
	configCSV, err := s.csvSvc.ExportConfigCSV(ctx)
	if err != nil {
		return nil, fmt.Errorf("export config csv: %w", err)
	}

	parts := []partRef{
		{manifest: BackupPart{Name: BooksCSVName, SHA256: hashBytes([]byte(booksCSV)), Size: int64(len(booksCSV))}, data: []byte(booksCSV)},
		{manifest: BackupPart{Name: ConfigCSVName, SHA256: hashBytes([]byte(configCSV)), Size: int64(len(configCSV))}, data: []byte(configCSV)},
	}

	covers, err := s.listImageParts(s.coversDir, CoversDirName)
	if err != nil {
		return nil, fmt.Errorf("scan cover cache: %w", err)
	}
	parts = append(parts, covers...)

	photos, err := s.listImageParts(s.photosDir, ShelfPhotosDir)
	if err != nil {
		return nil, fmt.Errorf("scan shelf photos: %w", err)
	}
	parts = append(parts, photos...)

	return parts, nil
}

// listImageParts turns one image directory (walked recursively, so nested
// caches such as the user-uploads subdirectory are included) into sorted,
// checksummed parts named <dirName>/<relative path>. A missing directory
// yields no parts (a fresh install with an empty cache is a valid backup).
func (s *BackupService) listImageParts(dir, archiveDir string) ([]partRef, error) {
	var parts []partRef
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// A missing root directory is a valid empty cache; any other
			// walk error is reported (the backup must not silently drop
			// images).
			if path == dir && os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			// Dot-dirs (editor cruft) are pruned from the walk entirely.
			if path != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			return nil // dotfiles (editor cruft) never belong in a backup
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil
		}
		sum, err := fileSHA256(path)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		parts = append(parts, partRef{
			manifest: BackupPart{
				Name:   archiveDir + "/" + filepath.ToSlash(rel),
				SHA256: sum,
				Size:   info.Size(),
			},
			filePath: path,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].manifest.Name < parts[j].manifest.Name })
	return parts, nil
}

func (s *BackupService) makeManifest(format BackupFormat, parts []partRef) *BackupManifest {
	m := &BackupManifest{
		Name:      BackupFormatName,
		Version:   BackupManifestVersion,
		Format:    format,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Source: BackupSource{
			AppName:      AppName,
			DatabaseType: s.store.BackendType(),
		},
		Parts: make([]BackupPart, 0, len(parts)+1),
	}
	m.Parts = append(m.Parts, BackupPart{Name: ManifestFileName})
	for _, p := range parts {
		m.Parts = append(m.Parts, p.manifest)
		c := countPart(p)
		m.Counts.Books += c.Books
		m.Counts.Shelves += c.Shelves
		m.Counts.Containers += c.Containers
		m.Counts.LEDMappings += c.LEDMappings
		m.Counts.LEDControllers += c.LEDControllers
		m.Counts.Settings += c.Settings
		m.Counts.CoverFiles += c.CoverFiles
		m.Counts.ShelfPhotos += c.ShelfPhotos
	}
	return m
}

// countPart folds one part's record/file count into c (CSV parts counted by
// data rows, image parts as one file each).
func countPart(p partRef) BackupCounts {
	c := BackupCounts{}
	switch p.manifest.Name {
	case BooksCSVName:
		c.Books = countCSVRecords(string(p.data)) - 1
	case ConfigCSVName:
		cfg := string(p.data)
		c.Shelves = countConfigSection(cfg, "shelves")
		c.Containers = countConfigSection(cfg, "containers")
		c.LEDMappings = countConfigSection(cfg, "led_mappings")
		c.LEDControllers = countConfigSection(cfg, "led_controllers")
		c.Settings = countConfigSection(cfg, "settings")
	default:
		switch {
		case strings.HasPrefix(p.manifest.Name, CoversDirName+"/"):
			c.CoverFiles = 1
		case strings.HasPrefix(p.manifest.Name, ShelfPhotosDir+"/"):
			c.ShelfPhotos = 1
		}
	}
	return c
}

// countCSVRecords counts the data rows (header excluded).
func countCSVRecords(data string) int {
	r := csv.NewReader(strings.NewReader(data))
	r.FieldsPerRecord = -1
	n := 0
	for {
		_, err := r.Read()
		if err == io.EOF {
			return n
		}
		if err != nil {
			return n
		}
		n++
	}
}

// countConfigSection counts the data rows of one section of the versioned
// sectioned config CSV. The leading version marker row and each section's
// column-header row are not records.
func countConfigSection(data string, section string) int {
	r := csv.NewReader(strings.NewReader(data))
	r.FieldsPerRecord = -1
	n := 0
	current := ""
	nextIsHeader := false
	for {
		row, err := r.Read()
		if err != nil {
			return n
		}
		if len(row) >= 2 && strings.TrimSpace(strings.ToLower(row[0])) == "section" {
			current = strings.TrimSpace(strings.ToLower(row[1]))
			nextIsHeader = true
			continue
		}
		if len(row) >= 2 && strings.TrimSpace(strings.ToLower(row[0])) == "simplelibrary_csv_version" {
			current = ""
			continue
		}
		if nextIsHeader {
			nextIsHeader = false
			continue
		}
		if current == section {
			n++
		}
	}
}

// --- Archive writers (export pass 2) ---

// zipEntryWriter abstracts zip/tar entry creation so the archive content is
// written identically by both formats. size is declared up front: tar
// requires an exact Size in the header, and zip stores it in the central
// directory (checksums still catch any drift).
type zipEntryWriter interface {
	create(name string, size int64, compressed bool) (io.Writer, error)
	finish() error
}

func writeZipArchive(w io.Writer, m *BackupManifest, parts []partRef) error {
	zw := zip.NewWriter(w)
	mod, _ := time.Parse(time.RFC3339, m.CreatedAt)
	z := &zipFormatWriter{zw: zw, mod: mod}
	// writeArchive finishes the writer itself on success; only close here to
	// release resources when it failed partway.
	if err := writeArchive(z, m, parts); err != nil {
		_ = zw.Close()
		return err
	}
	return nil
}

type zipFormatWriter struct {
	zw  *zip.Writer
	mod time.Time
}

func (z *zipFormatWriter) create(name string, size int64, compressed bool) (io.Writer, error) {
	method := zip.Store
	if compressed {
		method = zip.Deflate
	}
	// (zip records sizes itself on Close; the declared size matters for tar.)
	_ = size
	hdr := &zip.FileHeader{Name: name, Method: method, Modified: z.mod}
	return z.zw.CreateHeader(hdr)
}

func (z *zipFormatWriter) finish() error { return z.zw.Close() }

func writeTarGzArchive(w io.Writer, m *BackupManifest, parts []partRef) error {
	gw := gzip.NewWriter(w)
	tw := tar.NewWriter(gw)
	t := &tarFormatWriter{tw: tw, gw: gw}
	// writeArchive finishes the writers itself on success; only close here to
	// release resources when it failed partway.
	if err := writeArchive(t, m, parts); err != nil {
		_ = tw.Close()
		_ = gw.Close()
		return err
	}
	return nil
}

type tarFormatWriter struct {
	tw *tar.Writer
	gw *gzip.Writer
}

func (t *tarFormatWriter) create(name string, size int64, compressed bool) (io.Writer, error) {
	hdr := &tar.Header{
		Name:     name,
		Mode:     0o644,
		Size:     size,
		Typeflag: tar.TypeReg,
	}
	if err := t.tw.WriteHeader(hdr); err != nil {
		return nil, err
	}
	return t.tw, nil
}

func (t *tarFormatWriter) finish() error {
	// Flush the tar stream into the gzip stream before finishing it.
	if err := t.tw.Close(); err != nil {
		return err
	}
	return t.gw.Close()
}

// writeArchive streams the manifest first, then every part. CSV entries use
// the container's compression; image entries are stored verbatim in the zip
// (JPEGs are already compressed — deflating them again spends CPU for
// nothing) and pass through the gzip stream in the tar.gz case.
func writeArchive(w zipEntryWriter, m *BackupManifest, parts []partRef) error {
	manifestBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}

	f, err := w.create(ManifestFileName, int64(len(manifestBytes)), true)
	if err != nil {
		return fmt.Errorf("create %s: %w", ManifestFileName, err)
	}
	if _, err := f.Write(manifestBytes); err != nil {
		return fmt.Errorf("write %s: %w", ManifestFileName, err)
	}

	for _, p := range parts {
		compressed := p.filePath == ""
		f, err := w.create(p.manifest.Name, p.manifest.Size, compressed)
		if err != nil {
			return fmt.Errorf("create %s: %w", p.manifest.Name, err)
		}
		var r io.Reader
		if p.data != nil {
			r = bytes.NewReader(p.data)
		} else {
			file, err := os.Open(p.filePath)
			if err != nil {
				return fmt.Errorf("open %s: %w", p.filePath, err)
			}
			r = file
		}
		_, err = io.Copy(f, r)
		if c, ok := r.(io.Closer); ok {
			_ = c.Close()
		}
		if err != nil {
			return fmt.Errorf("write %s: %w", p.manifest.Name, err)
		}
	}
	return w.finish()
}

// --- Unpacking + verification (import side) ---

// Unpack extracts a zip or tar.gz archive (detected by magic bytes) into
// destDir and returns the decoded manifest. destDir must be fresh/empty.
func Unpack(r io.ReadSeeker, destDir string) (*BackupManifest, error) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(r, hdr); err != nil && err != io.ErrUnexpectedEOF {
		return nil, fmt.Errorf("read archive header: %w", err)
	}
	format, err := DetectBackupFormat(hdr)
	if err != nil {
		return nil, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek archive: %w", err)
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return nil, fmt.Errorf("create unpack dir: %w", err)
	}
	switch format {
	case BackupFormatZip:
		if err := unpackZip(r, destDir); err != nil {
			return nil, err
		}
	case BackupFormatTarGz:
		gz, err := gzip.NewReader(r)
		if err != nil {
			return nil, fmt.Errorf("open gzip: %w", err)
		}
		if err := unpackTar(gz, destDir); err != nil {
			_ = gz.Close()
			return nil, err
		}
		_ = gz.Close()
	}

	raw, err := os.ReadFile(filepath.Join(destDir, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("archive has no %s: %w", ManifestFileName, err)
	}
	var m BackupManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", ManifestFileName, err)
	}
	return &m, nil
}

// safeUnpackTarget guards against path traversal ("zip slip") in archive
// entry names: the resolved target must stay inside destDir.
func safeUnpackTarget(destDir, name string) (string, error) {
	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
	target := filepath.Join(destDir, name)
	if !strings.HasPrefix(target, cleanDest) {
		return "", fmt.Errorf("unsafe archive path: %q", name)
	}
	return target, nil
}

// readerAtAdapter adapts an io.ReadSeeker to io.ReaderAt (zip.NewReader's
// requirement) — every reader we receive (file, in-memory buffer) supports
// seek, so ReadAt is a seek + read.
type readerAtAdapter struct{ r io.ReadSeeker }

func (a readerAtAdapter) ReadAt(p []byte, off int64) (int, error) {
	if _, err := a.r.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return a.r.Read(p)
}

func unpackZip(r io.ReadSeeker, destDir string) error {
	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return fmt.Errorf("seek archive: %w", err)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek archive: %w", err)
	}
	zr, err := zip.NewReader(readerAtAdapter{r}, size)
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	for _, ze := range zr.File {
		target, err := safeUnpackTarget(destDir, ze.Name)
		if err != nil {
			return err
		}
		src, err := ze.Open()
		if err != nil {
			return fmt.Errorf("open entry %s: %w", ze.Name, err)
		}
		if strings.HasSuffix(ze.Name, "/") {
			_ = src.Close()
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			_ = src.Close()
			return err
		}
		out, err := os.Create(target)
		if err != nil {
			_ = src.Close()
			return fmt.Errorf("create %s: %w", ze.Name, err)
		}
		_, copyErr := io.Copy(out, src)
		_ = out.Close()
		_ = src.Close()
		if copyErr != nil {
			return fmt.Errorf("extract %s: %w", ze.Name, copyErr)
		}
	}
	return nil
}

func unpackTar(r io.Reader, destDir string) error {
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		target, err := safeUnpackTarget(destDir, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		default:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.Create(target)
			if err != nil {
				return fmt.Errorf("create %s: %w", hdr.Name, err)
			}
			_, copyErr := io.Copy(out, tr)
			_ = out.Close()
			if copyErr != nil {
				return fmt.Errorf("extract %s: %w", hdr.Name, copyErr)
			}
		}
	}
}

// Verify checks a downloaded/uploaded archive end to end: the whole-file
// checksum (when expected is non-empty), then unpack into destDir and check
// every manifest part against the unpacked files.
func (s *BackupService) Verify(archivePath, expectedWholeSHA, destDir string) (*BackupManifest, error) {
	if expectedWholeSHA != "" {
		sum, err := fileSHA256(archivePath)
		if err != nil {
			return nil, fmt.Errorf("hash archive: %w", err)
		}
		if !strings.EqualFold(sum, expectedWholeSHA) {
			return nil, fmt.Errorf("whole-file checksum mismatch: got %s, expected %s", sum, expectedWholeSHA)
		}
	}

	f, err := os.Open(archivePath)
	if err != nil {
		return nil, fmt.Errorf("open archive: %w", err)
	}
	defer f.Close() //nolint:errcheck

	manifest, err := Unpack(f, destDir)
	if err != nil {
		return nil, err
	}
	if err := s.VerifyParts(manifest, destDir); err != nil {
		return nil, err
	}
	return manifest, nil
}

// VerifyParts checks every part of the manifest against files already
// unpacked in destDir (the import flow unpacks once, then verifies in place).
func (s *BackupService) VerifyParts(manifest *BackupManifest, destDir string) error {
	for _, p := range manifest.Parts {
		if p.Name == ManifestFileName {
			continue // self-reference entry — no content to verify
		}
		target := filepath.Join(destDir, p.Name)
		info, err := os.Stat(target)
		if err != nil {
			return fmt.Errorf("part %s missing from archive: %w", p.Name, err)
		}
		if info.Size() != p.Size {
			return fmt.Errorf("part %s size mismatch: got %d, expected %d", p.Name, info.Size(), p.Size)
		}
		sum, err := fileSHA256(target)
		if err != nil {
			return fmt.Errorf("hash part %s: %w", p.Name, err)
		}
		if !strings.EqualFold(sum, p.SHA256) {
			return fmt.Errorf("part %s checksum mismatch: got %s, expected %s", p.Name, sum, p.SHA256)
		}
	}
	return nil
}

// --- checksum helpers ---

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
