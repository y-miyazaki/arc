// Package exporter provides functionality to export collected resources to various formats.
package exporter

import (
	"archive/zip"
	"context"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// errFmtContextCanceled is the error format for a canceled context.
	errFmtContextCanceled = "context canceled: %w"

	// generatedAtLayout is the display format of the generation time, which is always in UTC.
	generatedAtLayout = "2006-01-02 15:04:05 UTC"
)

//go:embed html_template.html
var htmlTemplate string

// HTMLTemplateData represents the data structure for HTML template substitution
type HTMLTemplateData struct {
	Title       string
	Description string
	OutputFile  string
}

// FileManifestEntry represents a single entry in the files.json manifest
type FileManifestEntry struct {
	Path        string `json:"path"`
	DisplayName string `json:"display_name"` //nolint:tagliatelle // matches JavaScript naming convention
}

// viewerCategory is the data of one category embedded in index.html. Rows hold the same values as the CSV file.
type viewerCategory struct {
	Name    string     `json:"name"`
	Path    string     `json:"path"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

// GenerateHTML generates HTML index and manifest files for CSV outputs.
func GenerateHTML(ctx context.Context, outputDir, accountID, accountDisplay, outputFile string, categories []string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf(errFmtContextCanceled, err)
	}
	// Generate files.json manifest
	entries := listCategoryFiles(outputDir, accountID, categories)
	manifestPath := filepath.Join(outputDir, accountID, "files.json")
	if err := generateManifest(manifestPath, entries); err != nil {
		return fmt.Errorf("failed to generate manifest: %w", err)
	}

	// Create ZIP file containing all CSV resources
	resourcesDir := filepath.Join(outputDir, accountID, "resources")
	zipPath := filepath.Join(outputDir, accountID, "resources.zip")
	if err := createResourcesZip(ctx, zipPath, resourcesDir); err != nil {
		return fmt.Errorf("failed to create resources.zip: %w", err)
	}

	// Generate index.html
	payload, err := buildViewerPayload(filepath.Join(outputDir, accountID), entries)
	if err != nil {
		return fmt.Errorf("failed to build viewer data: %w", err)
	}
	indexPath := filepath.Join(outputDir, accountID, "index.html")
	if err = generateIndexHTML(ctx, indexPath, accountID, accountDisplay, outputFile, payload, time.Now()); err != nil {
		return fmt.Errorf("failed to generate index.html: %w", err)
	}

	return nil
}

func closeAndJoin(err error, c io.Closer, msg string) error {
	if c == nil {
		return err
	}
	if cerr := c.Close(); cerr != nil {
		return errors.Join(err, fmt.Errorf("%s: %w", msg, cerr))
	}
	return err
}

// listCategoryFiles returns the categories that have a CSV file, with paths relative to the account directory.
func listCategoryFiles(outputDir, accountID string, categories []string) []FileManifestEntry {
	var entries []FileManifestEntry
	for _, category := range categories {
		relPath := filepath.Join("resources", category+".csv")
		if _, err := os.Stat(filepath.Join(outputDir, accountID, relPath)); err == nil {
			entries = append(entries, FileManifestEntry{Path: relPath, DisplayName: category})
		}
	}
	return entries
}

// buildViewerPayload reads the CSV files and returns the JSON embedded in index.html.
// Embedding keeps the viewer working from file://, where browsers block fetch.
func buildViewerPayload(accountDir string, entries []FileManifestEntry) (string, error) {
	categories := make([]viewerCategory, 0, len(entries))
	for i := range entries {
		entry := &entries[i]
		records, err := readCSV(filepath.Join(accountDir, entry.Path))
		if err != nil {
			return "", fmt.Errorf("failed to read %s: %w", entry.Path, err)
		}
		if len(records) == 0 {
			continue
		}
		categories = append(categories, viewerCategory{
			Name:    entry.DisplayName,
			Path:    filepath.ToSlash(entry.Path),
			Columns: records[0],
			Rows:    records[1:],
		})
	}
	// The encoder escapes <, > and &, so a value cannot close the script element.
	var payload strings.Builder
	if err := json.NewEncoder(&payload).Encode(categories); err != nil {
		return "", fmt.Errorf("failed to encode viewer data: %w", err)
	}
	return payload.String(), nil
}

func readCSV(path string) (records [][]string, err error) {
	f, err := os.Open(path) //nolint:gosec // G304: Path is controlled and sanitized
	if err != nil {
		return nil, fmt.Errorf("failed to open CSV file: %w", err)
	}
	defer func() {
		err = closeAndJoin(err, f, "failed to close CSV file")
	}()
	records, err = csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("failed to parse CSV file: %w", err)
	}
	return records, nil
}

// generateManifest creates files.json with the list of CSV files
func generateManifest(manifestPath string, entries []FileManifestEntry) (err error) {
	// Write manifest file
	var f *os.File
	f, err = os.Create(manifestPath) //nolint:gosec // G304: Path is controlled and sanitized
	if err != nil {
		return fmt.Errorf("failed to create manifest file: %w", err)
	}
	defer func() {
		err = closeAndJoin(err, f, "failed to close manifest file")
	}()

	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if encErr := encoder.Encode(entries); encErr != nil {
		return fmt.Errorf("failed to encode manifest: %w", encErr)
	}

	return nil
}

// createResourcesZip creates a ZIP archive of all CSV files in the resources directory
func createResourcesZip(ctx context.Context, zipPath, resourcesDir string) (err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf(errFmtContextCanceled, ctxErr)
	}
	// Check if resources directory exists
	if _, statErr := os.Stat(resourcesDir); os.IsNotExist(statErr) {
		// If resources directory doesn't exist, create an empty ZIP
		var zipFile *os.File
		zipFile, err = os.Create(zipPath) //nolint:gosec // G304: Path is controlled and sanitized
		if err != nil {
			return fmt.Errorf("failed to create ZIP file: %w", err)
		}
		defer func() {
			err = closeAndJoin(err, zipFile, "failed to close ZIP file")
		}()
		zipWriter := zip.NewWriter(zipFile)
		defer func() {
			err = closeAndJoin(err, zipWriter, "failed to close ZIP writer")
		}()
		return nil
	}

	// Create ZIP file
	var zipFile *os.File
	zipFile, err = os.Create(zipPath) //nolint:gosec // G304: Path is controlled and sanitized
	if err != nil {
		return fmt.Errorf("failed to create ZIP file: %w", err)
	}
	defer func() {
		err = closeAndJoin(err, zipFile, "failed to close ZIP file")
	}()

	zipWriter := zip.NewWriter(zipFile)
	defer func() {
		err = closeAndJoin(err, zipWriter, "failed to close ZIP writer")
	}()

	// Walk through resources directory and add CSV files to ZIP
	walkDirErr := filepath.Walk(resourcesDir, func(path string, info os.FileInfo, walkErr error) (walkRet error) {
		if walkErr != nil {
			return walkErr
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf(errFmtContextCanceled, ctxErr)
		}

		// Skip directories
		if info.IsDir() {
			return nil
		}

		// Only include CSV files
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".csv") {
			return nil
		}

		// Open source file
		srcFile, openErr := os.Open(path) //nolint:gosec // G304: Path comes from controlled Walk operation
		if openErr != nil {
			return fmt.Errorf("failed to open source file %s: %w", path, openErr)
		}
		defer func() {
			walkRet = closeAndJoin(walkRet, srcFile, "failed to close source file")
		}()

		// Get relative path for ZIP entry
		relPath, relErr := filepath.Rel(resourcesDir, path)
		if relErr != nil {
			return fmt.Errorf("failed to get relative path: %w", relErr)
		}

		// Create ZIP entry
		zipEntry, createErr := zipWriter.Create(relPath)
		if createErr != nil {
			return fmt.Errorf("failed to create ZIP entry: %w", createErr)
		}

		// Copy file content to ZIP
		if _, copyErr := io.Copy(zipEntry, srcFile); copyErr != nil {
			return fmt.Errorf("failed to copy file to ZIP: %w", copyErr)
		}

		return nil
	})
	if walkDirErr != nil {
		return fmt.Errorf("failed to walk resources directory: %w", walkDirErr)
	}

	return nil
}

// generateIndexHTML creates index.html with embedded template.
func generateIndexHTML(ctx context.Context, indexPath, accountID, accountDisplay, outputFile, payload string, generatedAt time.Time) (err error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf(errFmtContextCanceled, ctxErr)
	}
	displayAccount := accountID
	if accountDisplay != "" {
		displayAccount = accountDisplay
	}

	title := html.EscapeString(fmt.Sprintf("AWS Resources (%s)", displayAccount))
	description := html.EscapeString("AWS resource inventory collected by arc")
	safeOutputFile := html.EscapeString(outputFile)
	safeAccount := html.EscapeString(displayAccount)

	// Substitute placeholders in one pass, so that a placeholder inside a value is not replaced.
	page := strings.NewReplacer(
		"@@INDEX_TITLE@@", title,
		"@@INDEX_DESCRIPTION@@", description,
		"@@OUTPUT_FILE@@", safeOutputFile,
		"@@ACCOUNT_ID@@", safeAccount,
		"@@GENERATED_AT@@", generatedAt.UTC().Format(generatedAtLayout),
		"@@PAYLOAD@@", payload,
	).Replace(htmlTemplate)

	// Write HTML file
	var f *os.File
	f, err = os.Create(indexPath) //nolint:gosec // G304: Path is controlled and sanitized
	if err != nil {
		return fmt.Errorf("failed to create index.html: %w", err)
	}
	defer func() {
		err = closeAndJoin(err, f, "failed to close index.html")
	}()

	if _, writeErr := f.WriteString(page); writeErr != nil {
		return fmt.Errorf("failed to write index.html: %w", writeErr)
	}

	return nil
}
