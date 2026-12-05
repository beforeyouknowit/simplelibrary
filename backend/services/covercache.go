// Package services provides the cover image caching service.
package services

import (
	"fmt"
	"image"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	simplelib "simplelibrary/config"
)

// CoverCacheService handles downloading, storing, and serving cached book cover images.
// Downloads the large (L) variant from OpenLibrary Covers API and generates S/M variants
// for responsive display.
type CoverCacheService struct {
	Cfg    simplelib.CoverCacheConfig
	mu     sync.RWMutex
	cache  map[string]string // ISBN13 -> local file path (large variant)
	client *http.Client

	// spineInflight tracks ISBNs whose spine colour computation is currently
	// running, so concurrent requests don't queue duplicate decodes.
	spineInflight map[string]bool
}

// NewCoverCacheService creates a new cover cache service.
func NewCoverCacheService(cfg simplelib.CoverCacheConfig) *CoverCacheService {
	svc := &CoverCacheService{
		Cfg:           cfg,
		cache:         make(map[string]string),
		client:        &http.Client{Timeout: 30 * time.Second},
		spineInflight: make(map[string]bool),
	}

	if cfg.Enabled {
		svc.initCache()
	}

	return svc
}

// initCache ensures the cache directory exists and indexes existing files.
// Scans ALL variant files (L, M, S) to build a complete index on startup.
func (s *CoverCacheService) initCache() {
	if err := os.MkdirAll(s.Cfg.Path, 0755); err != nil {
		log.Printf("Cover cache: failed to create directory %s: %v", s.Cfg.Path, err)
		return
	}

	// Index existing cached files (all variants: L, M, S)
	entries, err := os.ReadDir(s.Cfg.Path)
	if err != nil {
		log.Printf("Cover cache: failed to read directory %s: %v", s.Cfg.Path, err)
		return
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".jpg" && ext != ".jpeg" {
			continue
		}

		// Match variant files: "9780140283297-L.jpg", "...-M.jpg", "...-S.jpg"
		nameNoExt := strings.TrimSuffix(name, ext)
		parts := strings.Split(nameNoExt, "-")
		if len(parts) >= 2 {
			variant := parts[len(parts)-1]
			isbn := strings.Join(parts[:len(parts)-1], "-")
			if variant == "L" {
				// L is the canonical source — store in index
				s.cache[isbn] = filepath.Join(s.Cfg.Path, name)
			}
			// M and S variants exist on disk — no need to index separately,
			// GetCachedURL will find them via os.Stat
		}
	}

	log.Printf("Cover cache initialized at %s (%d cached covers)", s.Cfg.Path, len(s.cache))
}

// GetCachedURL returns the local URL path for a cached cover variant, or empty string if not cached.
// Variant is "S", "M", or "L" (default). Returns a URL like "/covers/9780140283297-M.jpg".
// Reconciles the cache index with disk: if an ISBN isn't in the index, scans disk for its L variant.
func (s *CoverCacheService) GetCachedURL(isbn13, variant string) string {
	if variant == "" {
		variant = "L" // Default to large
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Check cache index first (fast path)
	basePath, ok := s.cache[isbn13]

	// If not in index, scan disk for the L variant and add to index
	if !ok {
		for _, ext := range []string{".jpg", ".jpeg"} {
			candidate := filepath.Join(s.Cfg.Path, isbn13+"-L"+ext)
			if _, err := os.Stat(candidate); err == nil {
				s.cache[isbn13] = candidate
				basePath = candidate
				ok = true
				log.Printf("GetCachedURL: found %s-L%s on disk, added to index", isbn13, ext)
				break
			}
		}
	}

	if !ok {
		return ""
	}

	// Verify the large variant exists on disk (it's the source for generating others)
	if _, err := os.Stat(basePath); err != nil {
		// File was deleted — remove from index
		delete(s.cache, isbn13)
		return ""
	}

	// Construct the variant filename using ISBN directly
	ext := filepath.Ext(basePath)
	variantFile := isbn13 + "-" + variant + ext
	variantPath := filepath.Join(s.Cfg.Path, variantFile)

	// Check if the variant already exists on disk
	if _, err := os.Stat(variantPath); err == nil {
		return "/covers/" + variantFile
	}

	// Variant doesn't exist — generate it synchronously (lock already held)
	s.generateVariantInline(isbn13, basePath, variantFile, variantPath, ext)
	// Verify it was created successfully
	if _, err := os.Stat(variantPath); err == nil {
		return "/covers/" + variantFile
	}
	// Generation failed — return empty so enrichment falls through to fallback
	log.Printf("GetCachedURL: %s-%s generation failed, returning empty", isbn13, variant)
	return ""
}

// GetUserUploadURL returns the local URL path for a user-uploaded cover, or empty string if not found.
func (s *CoverCacheService) GetUserUploadURL(isbn13 string) string {
	userDir := filepath.Join(s.Cfg.Path, "user-uploads")
	filename := isbn13 + ".jpg"
	userPath := filepath.Join(userDir, filename)

	if _, err := os.Stat(userPath); err == nil {
		return "/covers/user-uploads/" + filename
	}
	return ""
}

// generateVariant creates a resized variant (S or M) from the cached large image.
// Caller must NOT hold s.mu; this method acquires its own lock.
func (s *CoverCacheService) generateVariant(isbn13, variant string) { //nolint:unused // variant generation not yet wired into the request path
	s.mu.Lock()
	defer s.mu.Unlock()

	basePath, ok := s.cache[isbn13]
	if !ok {
		return
	}
	ext := filepath.Ext(basePath)
	variantFile := isbn13 + "-" + variant + ext
	variantPath := filepath.Join(s.Cfg.Path, variantFile)
	s.generateVariantInline(isbn13, basePath, variantFile, variantPath, ext)
}

// generateVariantInline creates a resized variant without acquiring the lock.
// Caller MUST already hold s.mu.Lock().
func (s *CoverCacheService) generateVariantInline(isbn13, basePath, variantFile, variantPath, ext string) {
	// Already exists — no need to generate
	if _, err := os.Stat(variantPath); err == nil {
		return
	}

	// Open the large source image
	srcFile, err := os.Open(basePath)
	if err != nil {
		log.Printf("Cover cache: failed to open source for %s variant: %v", isbn13, err)
		return
	}
	defer srcFile.Close() //nolint:errcheck

	srcImg, _, err := image.Decode(srcFile)
	if err != nil {
		log.Printf("Cover cache: failed to decode source for %s variant: %v", isbn13, err)
		return
	}

	// Determine variant from filename (e.g., "9780140283297-M.jpg" → "M")
	nameNoExt := strings.TrimSuffix(variantFile, ext)
	parts := strings.Split(nameNoExt, "-")
	variant := parts[len(parts)-1]

	// Resize based on variant
	var resized image.Image
	switch variant {
	case "S": // Small thumbnail: 100px wide, maintain aspect ratio
		resized = imaging.Fit(srcImg, 100, 150, imaging.Lanczos)
	case "M": // Medium: 200px wide, maintain aspect ratio
		resized = imaging.Fit(srcImg, 200, 300, imaging.Lanczos)
	default: // Large — just use the source as-is
		return
	}

	// Save the resized variant as JPEG with 85% quality
	outFile, err := os.Create(variantPath)
	if err != nil {
		log.Printf("Cover cache: failed to create variant file %s: %v", variantFile, err)
		return
	}

	if err := imaging.Encode(outFile, resized, imaging.JPEG, imaging.JPEGQuality(85)); err != nil {
		_ = outFile.Close()
		_ = os.Remove(variantPath) // Clean up partial file
		log.Printf("Cover cache: failed to encode variant %s: %v", variantFile, err)
		return
	}

	_ = outFile.Close()
	log.Printf("Cover variant generated: %s (%d bytes)", variantFile, fileSize(variantPath))
}

// CacheCover downloads a cover image from OpenLibrary and stores it locally.
// Downloads the large (L) variant and generates S/M variants for responsive display.
// Returns the local URL path on success, or an error if caching failed.
func (s *CoverCacheService) CacheCover(isbn13 string, url string) (string, error) {
	log.Printf("CacheCover: isbn13=%s url=%q", isbn13, url)

	if !s.Cfg.Enabled {
		log.Printf("CacheCover: cache disabled")
		return "", fmt.Errorf("cover cache is disabled")
	}

	s.mu.Lock()

	// Check if already cached (large variant is the source of truth)
	if path, ok := s.cache[isbn13]; ok {
		if _, err := os.Stat(path); err == nil {
			s.mu.Unlock()
			result := "/covers/" + filepath.Base(path)
			log.Printf("CacheCover: already cached at %s", result)
			return result, nil
		}
		log.Printf("CacheCover: in cache index but file missing on disk")
	}

	// If URL is already a local path, don't try to download it — just ensure variants exist
	if strings.HasPrefix(url, "/covers/") {
		log.Printf("CacheCover: URL is already local (%s), skipping download", url)
		// Find the L variant in cache or on disk
		basePath, ok := s.cache[isbn13]
		if !ok {
			for _, ext := range []string{".jpg", ".jpeg"} {
				candidate := filepath.Join(s.Cfg.Path, isbn13+"-L"+ext)
				if _, err := os.Stat(candidate); err == nil {
					s.cache[isbn13] = candidate
					basePath = candidate
					ok = true
					break
				}
			}
		}
		if ok {
			ext := filepath.Ext(basePath)
			s.generateVariantInline(isbn13, basePath, isbn13+"-S"+ext, filepath.Join(s.Cfg.Path, isbn13+"-S"+ext), ext)
			s.generateVariantInline(isbn13, basePath, isbn13+"-M"+ext, filepath.Join(s.Cfg.Path, isbn13+"-M"+ext), ext)
		}
		s.mu.Unlock()
		return url, nil
	}

	// Ensure cache directory exists
	if err := os.MkdirAll(s.Cfg.Path, 0755); err != nil {
		s.mu.Unlock()
		return "", fmt.Errorf("create cache directory: %w", err)
	}

	// Download the cover image (should be large variant from OpenLibrary)
	log.Printf("CacheCover: downloading from %s", url)
	resp, err := s.client.Get(url)
	if err != nil {
		s.mu.Unlock()
		log.Printf("CacheCover: download failed: %v", err)
		return "", fmt.Errorf("download cover: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		s.mu.Unlock()
		return "", fmt.Errorf("download cover: HTTP %d", resp.StatusCode)
	}

	// Determine file extension from Content-Type or URL
	ext := ".jpg" // Default fallback
	contentType := resp.Header.Get("Content-Type")
	if strings.Contains(contentType, "png") {
		ext = ".png"
	} else if strings.Contains(contentType, "webp") {
		ext = ".webp"
	} else if strings.Contains(url, ".png") {
		ext = ".png"
	}

	// Create the local file path: ISBN13-L.ext (large variant)
	filename := isbn13 + "-L" + ext
	localPath := filepath.Join(s.Cfg.Path, filename)

	// Ensure cache directory exists (may have been cleared)
	if err := os.MkdirAll(s.Cfg.Path, 0755); err != nil {
		s.mu.Unlock()
		return "", fmt.Errorf("create cache directory: %w", err)
	}

	// Create the file
	outFile, err := os.Create(localPath)
	if err != nil {
		s.mu.Unlock()
		return "", fmt.Errorf("create cache file: %w", err)
	}

	// Copy the response body to the file
	written, err := io.Copy(outFile, resp.Body)
	_ = outFile.Close()

	if err != nil {
		_ = os.Remove(localPath) // Clean up partial download
		s.mu.Unlock()
		return "", fmt.Errorf("write cache file: %w", err)
	}

	if written == 0 {
		_ = os.Remove(localPath)
		s.mu.Unlock()
		return "", fmt.Errorf("download cover: empty response")
	}

	// Update the cache index (large variant is the source)
	s.cache[isbn13] = localPath

	log.Printf("Cover cached: %s (%d bytes) from %s", isbn13, written, url)

	// Generate S and M variants synchronously while still holding the lock
	s.generateVariantInline(isbn13, localPath, isbn13+"-S"+ext, filepath.Join(s.Cfg.Path, isbn13+"-S"+ext), ext)
	s.generateVariantInline(isbn13, localPath, isbn13+"-M"+ext, filepath.Join(s.Cfg.Path, isbn13+"-M"+ext), ext)

	s.mu.Unlock()

	return "/covers/" + filename, nil
}

// CacheStats returns statistics about the cover cache, separated by type.
func (s *CoverCacheService) CacheStats() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var olCount, userCount int
	var totalSize int64

	if entries, err := os.ReadDir(s.Cfg.Path); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			totalSize += info.Size()
			// User uploads are in the user-uploads subdirectory
			if strings.HasPrefix(entry.Name(), "user-uploads/") ||
				strings.Contains(filepath.Dir(entry.Name()), "user-uploads") {
				userCount++
			} else {
				olCount++
			}
		}
	}

	// Also count user uploads and their sizes in subdirectory
	userDir := filepath.Join(s.Cfg.Path, "user-uploads")
	if userEntries, err := os.ReadDir(userDir); err == nil {
		for _, entry := range userEntries {
			if !entry.IsDir() {
				userCount++
				info, err := entry.Info()
				if err == nil {
					totalSize += info.Size()
				}
			}
		}
	}

	return map[string]any{
		"enabled":             s.Cfg.Enabled,
		"path":                s.Cfg.Path,
		"cached_count":        olCount + userCount,
		"ol_cached_count":     olCount,
		"user_uploaded_count": userCount,
		"total_size_bytes":    totalSize,
	}
}

// ClearCache removes all cached cover images (both OL and user uploads).
func (s *CoverCacheService) ClearCache() error {
	_ = s.ClearOLCache()
	_ = s.ClearUserUploads()
	return nil
}

// ClearOLCache removes only OpenLibrary cached covers.
func (s *CoverCacheService) ClearOLCache() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.Cfg.Enabled {
		return nil
	}

	// Remove all non-directory files in the cache directory (OL variants)
	if entries, err := os.ReadDir(s.Cfg.Path); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				path := filepath.Join(s.Cfg.Path, entry.Name())
				if err := os.Remove(path); err != nil {
					log.Printf("Cover cache: failed to remove %s: %v", path, err)
				}
			}
		}
	}

	// Clear the in-memory index (OL cache)
	s.cache = make(map[string]string)

	log.Printf("OpenLibrary cover cache cleared.")
	return nil
}

// ClearUserUploads removes only user-uploaded covers.
func (s *CoverCacheService) ClearUserUploads() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.Cfg.Enabled {
		return nil
	}

	userDir := filepath.Join(s.Cfg.Path, "user-uploads")
	// Remove all files in the user-uploads subdirectory
	if entries, err := os.ReadDir(userDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				path := filepath.Join(userDir, entry.Name())
				if err := os.Remove(path); err != nil {
					log.Printf("Cover cache: failed to remove user upload %s: %v", path, err)
				}
			}
		}
	}

	log.Printf("User-uploaded covers cleared.")
	return nil
}

// DeleteCover removes all cached variants for a given ISBN (both OL and user uploads).
func (s *CoverCacheService) DeleteCover(isbn13 string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.Cfg.Enabled {
		return nil
	}

	path, ok := s.cache[isbn13]
	if !ok {
		// Even if not in OL cache, check for user upload
		userPath := filepath.Join(s.Cfg.Path, "user-uploads", isbn13+".jpg")
		_ = os.Remove(userPath)
		return nil
	}

	ext := filepath.Ext(path)
	nameWithoutExt := strings.TrimSuffix(filepath.Base(path), ext)

	// Remove all OL variants: L, S, M
	for _, variant := range []string{"L", "S", "M"} {
		variantFile := nameWithoutExt + "-" + variant + ext
		variantPath := filepath.Join(s.Cfg.Path, variantFile)
		if err := os.Remove(variantPath); err != nil && !os.IsNotExist(err) {
			log.Printf("Cover cache: failed to remove %s: %v", variantFile, err)
		}
	}

	// Also remove user upload if it exists
	userPath := filepath.Join(s.Cfg.Path, "user-uploads", isbn13+".jpg")
	_ = os.Remove(userPath)

	delete(s.cache, isbn13)
	log.Printf("Cover deleted: %s", isbn13)
	return nil
}

// UploadCover stores a user-uploaded image as the cover for an ISBN.
// Stores in the user-uploads subdirectory so it can be distinguished from OL cached covers.
func (s *CoverCacheService) UploadCover(isbn13 string, reader io.Reader) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.Cfg.Enabled {
		return "", fmt.Errorf("cover cache is disabled")
	}

	// Ensure user-uploads subdirectory exists
	userDir := filepath.Join(s.Cfg.Path, "user-uploads")
	if err := os.MkdirAll(userDir, 0755); err != nil {
		return "", fmt.Errorf("create user-uploads directory: %w", err)
	}

	// Decode the uploaded image to validate it
	srcImg, _, err := image.Decode(reader)
	if err != nil {
		return "", fmt.Errorf("decode uploaded image: %w", err)
	}

	// Store in user-uploads subdirectory — coexists alongside OL variants
	filename := isbn13 + ".jpg"
	localPath := filepath.Join(userDir, filename)

	// Save the uploaded image as JPEG
	outFile, err := os.Create(localPath)
	if err != nil {
		return "", fmt.Errorf("create upload file: %w", err)
	}

	if err := imaging.Encode(outFile, srcImg, imaging.JPEG, imaging.JPEGQuality(90)); err != nil {
		_ = outFile.Close()
		_ = os.Remove(localPath)
		return "", fmt.Errorf("encode uploaded image: %w", err)
	}
	_ = outFile.Close()

	log.Printf("Cover uploaded: %s (%d bytes)", isbn13, fileSize(localPath))
	return "/covers/user-uploads/" + filename, nil
}

// deleteCoverLocked removes all cached variants for an ISBN. Caller must hold s.mu.
func (s *CoverCacheService) deleteCoverLocked(isbn13 string) { //nolint:unused // delete path not yet exposed; kept for the purge endpoint
	path, ok := s.cache[isbn13]
	if !ok {
		return
	}

	ext := filepath.Ext(path)
	nameWithoutExt := strings.TrimSuffix(filepath.Base(path), ext)

	for _, variant := range []string{"L", "S", "M"} {
		variantFile := nameWithoutExt + "-" + variant + ext
		variantPath := filepath.Join(s.Cfg.Path, variantFile)
		_ = os.Remove(variantPath)
	}

	customPath := filepath.Join(s.Cfg.Path, isbn13+"-custom.jpg")
	_ = os.Remove(customPath)

	delete(s.cache, isbn13)
}

// IsEnabled returns whether the cover cache is enabled.
func (s *CoverCacheService) IsEnabled() bool {
	return s.Cfg.Enabled
}

// fileSize returns the size of a file in bytes.
func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
