// Spine colour computation on top of the cover cache service.
//
// The spine colour is the raw average colour of a book's cover, computed on the
// backend so every client sees the same value. The Konva canvas applies the
// per-theme brightness adjustment on the frontend.
package services

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"os"
	"path/filepath"

	"github.com/disintegration/imaging"
)

// resolveSpineSourcePath returns the on-disk path of the canonical cover file
// for an ISBN — the user upload if present, otherwise the cached OpenLibrary
// L variant — or "" when no cover file is available.
func (s *CoverCacheService) resolveSpineSourcePath(isbn13 string) string {
	if !s.Cfg.Enabled || isbn13 == "" {
		return ""
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	userPath := filepath.Join(s.Cfg.Path, "user-uploads", isbn13+".jpg")
	if _, err := os.Stat(userPath); err == nil {
		return userPath
	}

	if base, ok := s.cache[isbn13]; ok {
		if _, err := os.Stat(base); err == nil {
			return base
		}
	}
	for _, ext := range []string{".jpg", ".jpeg"} {
		candidate := filepath.Join(s.Cfg.Path, isbn13+"-L"+ext)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// HasCoverFile reports whether a cover image file is currently available on
// disk for an ISBN (user upload or cached OpenLibrary variant).
func (s *CoverCacheService) HasCoverFile(isbn13 string) bool {
	return s.resolveSpineSourcePath(isbn13) != ""
}

// AverageCoverColour computes the average colour of an ISBN's cover image and
// returns it as a hex string like "#a1b2c3". It returns "" when no cover file
// is available or the image cannot be decoded.
func (s *CoverCacheService) AverageCoverColour(isbn13 string) (string, error) {
	path := s.resolveSpineSourcePath(isbn13)
	if path == "" {
		return "", fmt.Errorf("no cover file available for %s", isbn13)
	}

	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open cover file %s: %w", path, err)
	}
	defer file.Close() //nolint:errcheck

	src, _, err := image.Decode(file)
	if err != nil {
		return "", fmt.Errorf("decode cover %s: %w", path, err)
	}

	// Downscale first: the average of a 32x32 sample grid is visually
	// indistinguishable from the full image and far cheaper to compute.
	small := imaging.Resize(src, 32, 32, imaging.NearestNeighbor)

	// Composite over white so transparent pixels contribute their real colour
	// instead of dragging the average towards black.
	bounds := small.Bounds()
	flat := image.NewRGBA(bounds)
	draw.Draw(flat, bounds, image.NewUniform(color.White), bounds.Min, draw.Over)
	draw.Draw(flat, bounds, small, bounds.Min, draw.Over)

	var r, g, b int64
	var n int64
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			cr, cg, cb, _ := flat.At(x, y).RGBA()
			r += int64(cr >> 8)
			g += int64(cg >> 8)
			b += int64(cb >> 8)
			n++
		}
	}
	if n == 0 {
		return "", fmt.Errorf("empty cover image %s", path)
	}

	return fmt.Sprintf("#%02x%02x%02x", r/n, g/n, b/n), nil
}

// ComputeSpineColourAsync starts a background average-colour computation for
// an ISBN and calls onDone with the resulting hex (or "" when no usable cover
// exists). Only one computation runs per ISBN at a time; further calls while
// one is in flight are ignored, so a large list response cannot queue a storm
// of duplicate decodes.
func (s *CoverCacheService) ComputeSpineColourAsync(isbn13 string, onDone func(hex string)) {
	if !s.Cfg.Enabled || isbn13 == "" || onDone == nil {
		return
	}

	s.mu.Lock()
	if s.spineInflight[isbn13] {
		s.mu.Unlock()
		return
	}
	s.spineInflight[isbn13] = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.spineInflight, isbn13)
			s.mu.Unlock()
		}()

		hex, err := s.AverageCoverColour(isbn13)
		if err != nil {
			log.Printf("Spine colour: %v", err)
			onDone("")
			return
		}
		onDone(hex)
	}()
}
