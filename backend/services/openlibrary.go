// Package services provides the OpenLibrary API client for book metadata lookup.
package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// OpenLibraryClient provides access to the OpenLibrary.org API.
type OpenLibraryClient struct {
	httpClient *http.Client
	baseURL    string
	userAgent  string
}

// OpenLibraryData holds book metadata from the OpenLibrary API.
type OpenLibraryData struct {
	Title       string `json:"title"`
	Authors     string `json:"authors"`
	Edition     string `json:"edition"`
	Publisher   string `json:"publisher"`
	Pages       int    `json:"pages"`
	ReleaseYear int    `json:"release_year,omitempty"`
	CoverURL    string `json:"cover_url"`
}

// NewOpenLibraryClient creates a new OpenLibrary API client.
func NewOpenLibraryClient() *OpenLibraryClient {
	return &OpenLibraryClient{
		httpClient: &http.Client{Timeout: 15 * time.Second},
		baseURL:    "https://openlibrary.org",
		userAgent:  "SimpleLibrary/0.1 (https://github.com/beforeyouknowit/simple-library-go)",
	}
}

// doRequest performs an HTTP GET with the required User-Agent header.
func (c *OpenLibraryClient) doRequest(url string) (*http.Response, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	return c.httpClient.Do(req)
}

// GetBookByISBN queries OpenLibrary for book metadata by ISBN-13.
// Uses the search.json API which is the recommended approach per OpenLibrary docs.
func (c *OpenLibraryClient) GetBookByISBN(isbn13 string) (*OpenLibraryData, error) {
	url := fmt.Sprintf("%s/search.json?isbn=%s&limit=1", c.baseURL, isbn13)

	resp, err := c.doRequest(url)
	if err != nil {
		return nil, fmt.Errorf("openlibrary request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openlibrary returned status: %d", resp.StatusCode)
	}

	var searchResult struct {
		NumFound int              `json:"num_found"`
		Docs     []map[string]any `json:"docs"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&searchResult); err != nil {
		return nil, fmt.Errorf("openlibrary parse: %w", err)
	}

	if searchResult.NumFound == 0 || len(searchResult.Docs) == 0 {
		return nil, fmt.Errorf("no data found for ISBN %s", isbn13)
	}

	doc := searchResult.Docs[0]
	result, err := c.parseSearchDoc(doc, isbn13)
	if err != nil {
		return nil, err
	}

	// If search results are incomplete (missing publisher or pages),
	// try the /isbn/ endpoint for full edition metadata
	if result.Publisher == "" || result.Pages == 0 {
		editionData, err := c.lookupEditionData(isbn13)
		if err == nil {
			// Fill in missing fields from edition data
			if result.Publisher == "" && editionData.Publisher != "" {
				result.Publisher = editionData.Publisher
			}
			if result.Pages == 0 && editionData.Pages > 0 {
				result.Pages = editionData.Pages
			}
			if result.Edition == "" && editionData.Edition != "" {
				result.Edition = editionData.Edition
			}
		}
	}

	return result, nil
}

// GetCoverURL checks whether a cover exists for the given ISBN using the Covers API.
// Appends ?default=false so we get a 404 instead of a blank placeholder image.
func (c *OpenLibraryClient) GetCoverURL(isbn13 string) (string, error) {
	url := fmt.Sprintf("https://covers.openlibrary.org/b/isbn/%s-M.jpg?default=false", isbn13)

	resp, err := c.doRequest(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode == http.StatusOK {
		// Return the URL without ?default=false for actual display
		return strings.ReplaceAll(url, "?default=false", ""), nil
	}

	return "", fmt.Errorf("no cover found for ISBN %s", isbn13)
}

// lookupEditionData queries the /works/{key}/editions.json endpoint for full edition metadata.
// This provides more complete data (publisher, pages, etc.) than search.json.
func (c *OpenLibraryClient) lookupEditionData(isbn13 string) (*OpenLibraryData, error) {
	// First get the work key from search.json
	searchURL := fmt.Sprintf("%s/search.json?isbn=%s&limit=1", c.baseURL, isbn13)
	resp, err := c.doRequest(searchURL)
	if err != nil {
		return nil, fmt.Errorf("search request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search returned status: %d", resp.StatusCode)
	}

	var searchResult struct {
		Docs []map[string]any `json:"docs"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&searchResult); err != nil {
		return nil, fmt.Errorf("search parse: %w", err)
	}

	if len(searchResult.Docs) == 0 {
		return nil, fmt.Errorf("no work found for ISBN %s", isbn13)
	}

	// Get the work key (e.g., "/works/OL28177835W")
	workKey, ok := searchResult.Docs[0]["key"].(string)
	if !ok {
		return nil, fmt.Errorf("no work key in search results")
	}

	// Query the editions endpoint for full metadata
	editionsURL := fmt.Sprintf("%s%s/editions.json?limit=1", c.baseURL, workKey)
	resp2, err := c.doRequest(editionsURL)
	if err != nil {
		return nil, fmt.Errorf("editions request: %w", err)
	}
	defer resp2.Body.Close() //nolint:errcheck

	if resp2.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("editions returned status: %d", resp2.StatusCode)
	}

	var editionsResult struct {
		Entries []map[string]any `json:"entries"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&editionsResult); err != nil {
		return nil, fmt.Errorf("editions parse: %w", err)
	}

	if len(editionsResult.Entries) == 0 {
		return nil, fmt.Errorf("no editions found")
	}

	doc := editionsResult.Entries[0]
	result := &OpenLibraryData{}

	// Title
	if title, ok := doc["title"].(string); ok {
		result.Title = title
	}

	// Publisher — editions data has "publishers" array
	if publishers, ok := doc["publishers"].([]any); ok && len(publishers) > 0 {
		if pub, ok := publishers[0].(string); ok {
			result.Publisher = pub
		}
	} else if publisher, ok := doc["publisher"].(string); ok {
		result.Publisher = publisher
	}

	// Pages — editions data has "number_of_pages" as float64 or string
	if pages, ok := doc["number_of_pages"].(float64); ok {
		result.Pages = int(pages)
	} else if pages, ok := doc["number_of_pages"].(string); ok {
		if p, err := strconv.Atoi(pages); err == nil {
			result.Pages = p
		}
	} else if pages, ok := doc["pagination"].(string); ok {
		// pagination might be "x pages" — extract the number
		parts := strings.FieldsFunc(pages, func(r rune) bool {
			return r < '0' || r > '9'
		})
		if len(parts) > 0 {
			if p, err := strconv.Atoi(parts[0]); err == nil && p > 0 {
				result.Pages = p
			}
		}
	}

	// Edition — use publish_date or physical_format
	if publishDate, ok := doc["publish_date"].(string); ok {
		result.Edition = publishDate
	} else if format, ok := doc["physical_format"].(string); ok {
		result.Edition = format
	}

	return result, nil
}

// parseSearchDoc extracts structured data from a search.json document.
func (c *OpenLibraryClient) parseSearchDoc(doc map[string]any, isbn13 string) (*OpenLibraryData, error) {
	result := &OpenLibraryData{}

	// Title (always present in search results)
	if title, ok := doc["title"].(string); ok {
		result.Title = title
	}

	// Authors — search.json returns author_name as an array of strings
	if authorNames, ok := doc["author_name"].([]any); ok {
		var names []string
		for _, a := range authorNames {
			if name, ok := a.(string); ok {
				names = append(names, name)
			}
		}
		result.Authors = strings.Join(names, ", ")
	}

	// Publisher — may be present as publisher array
	if publishers, ok := doc["publisher"].([]any); ok && len(publishers) > 0 {
		if pub, ok := publishers[0].(string); ok {
			result.Publisher = pub
		}
	}

	// Pages — search.json uses number_of_pages_key or pagination_sortable
	if pages, ok := doc["number_of_pages_key"].(float64); ok {
		result.Pages = int(pages)
	} else if pages, ok := doc["pagination_sortable"].(float64); ok {
		result.Pages = int(pages)
	} else if pages, ok := doc["number_of_pages"].(float64); ok {
		result.Pages = int(pages)
	}

	// ReleaseYear — from first_publish_year
	if year, ok := doc["first_publish_year"].(float64); ok {
		result.ReleaseYear = int(year)
	} else if year, ok := doc["first_publish_year"].(string); ok {
		y, err := strconv.Atoi(year)
		if err == nil {
			result.ReleaseYear = y
		}
	}

	// Edition — use first_publish_year as edition info if not already set
	if result.Edition == "" && result.ReleaseYear > 0 {
		result.Edition = strconv.Itoa(result.ReleaseYear)
	}

	// Cover URL — use ISBN-based lookup per OpenLibrary Covers API docs
	if coverURL, err := c.GetCoverURL(isbn13); err == nil {
		result.CoverURL = coverURL
	}

	return result, nil
}

// convertISBN10to13 converts an ISBN-10 to ISBN-13.
func convertISBN10to13(isbn10 string) string { //nolint:unused // ISBN-10→13 conversion not yet called; kept for the scanner fallback
	isbn10 = strings.ReplaceAll(isbn10, "-", "")
	if len(isbn10) != 10 {
		return ""
	}

	prefix := "978" + isbn10[:9]
	sum := 0
	for i, ch := range prefix {
		digit := int(ch - '0')
		if i%2 == 0 {
			sum += digit
		} else {
			sum += digit * 3
		}
	}

	checkDigit := (10 - (sum % 10)) % 10
	return prefix + strconv.Itoa(checkDigit)
}
