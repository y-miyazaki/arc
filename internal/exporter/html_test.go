package exporter

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateHTML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		accountID      string
		accountDisplay string
		outputFile     string
		categories     []string
		setup          func(t *testing.T, base, accountID string)
		wantErr        bool
		wantEntries    []FileManifestEntry
		wantIndex      []string
	}{
		{
			name:           "creates manifest and index from existing csv files",
			accountID:      "123456789012",
			accountDisplay: "123456789012",
			outputFile:     "files.json",
			categories:     []string{"ec2", "s3", "rds"},
			setup: func(t *testing.T, base, accountID string) {
				t.Helper()
				resourcesDir := filepath.Join(base, accountID, "resources")
				require.NoError(t, os.MkdirAll(resourcesDir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(resourcesDir, "ec2.csv"), []byte("a,b,c\n"), 0o644))
				require.NoError(t, os.WriteFile(filepath.Join(resourcesDir, "s3.csv"), []byte("x,y,z\n"), 0o644))
			},
			wantEntries: []FileManifestEntry{
				{Path: "resources/ec2.csv", DisplayName: "ec2"},
				{Path: "resources/s3.csv", DisplayName: "s3"},
			},
			wantIndex: []string{"AWS Resources (123456789012)"},
		},
		{
			name:           "account path as file returns error",
			accountID:      "acct-as-file",
			accountDisplay: "acct-as-file",
			outputFile:     "index.html",
			categories:     []string{"x"},
			setup: func(t *testing.T, base, accountID string) {
				t.Helper()
				require.NoError(t, os.WriteFile(filepath.Join(base, accountID), []byte("not a directory"), 0o644))
			},
			wantErr: true,
		},
		{
			name:           "empty categories still writes manifest and index",
			accountID:      "no-cats",
			accountDisplay: "no-cats",
			outputFile:     "index.html",
			categories:     []string{},
			setup: func(t *testing.T, base, accountID string) {
				t.Helper()
				require.NoError(t, os.MkdirAll(filepath.Join(base, accountID), 0o755))
			},
			wantEntries: nil,
			wantIndex:   []string{},
		},
		{
			name:           "custom account display is rendered",
			accountID:      "123456789012",
			accountDisplay: "my-account(123456789012)",
			outputFile:     "index.html",
			categories:     []string{},
			setup: func(t *testing.T, base, accountID string) {
				t.Helper()
				require.NoError(t, os.MkdirAll(filepath.Join(base, accountID), 0o755))
			},
			wantEntries: nil,
			wantIndex:   []string{"AWS Resources (my-account(123456789012))"},
		},
		{
			name:           "escapes html in account display",
			accountID:      "123456789012",
			accountDisplay: `<script>alert(1)</script>(123456789012)`,
			outputFile:     "index.html",
			categories:     []string{},
			setup: func(t *testing.T, base, accountID string) {
				t.Helper()
				require.NoError(t, os.MkdirAll(filepath.Join(base, accountID), 0o755))
			},
			wantEntries: nil,
			wantIndex: []string{
				html.EscapeString(`<script>alert(1)</script>(123456789012)`),
			},
		},
		{
			name:           "escapes quotes and keeps japanese in account display",
			accountID:      "123456789012",
			accountDisplay: `"開発" & 検証(123456789012)`,
			outputFile:     "index.html",
			categories:     []string{},
			setup: func(t *testing.T, base, accountID string) {
				t.Helper()
				require.NoError(t, os.MkdirAll(filepath.Join(base, accountID), 0o755))
			},
			wantEntries: nil,
			wantIndex:   []string{html.EscapeString(`"開発" & 検証(123456789012)`)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			tt.setup(t, base, tt.accountID)

			err := GenerateHTML(context.Background(), base, tt.accountID, tt.accountDisplay, tt.outputFile, tt.categories)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)

			b, readErr := os.ReadFile(filepath.Join(base, tt.accountID, "files.json"))
			require.NoError(t, readErr)
			var entries []FileManifestEntry
			require.NoError(t, json.Unmarshal(b, &entries))
			assert.Equal(t, tt.wantEntries, entries)

			indexPath := filepath.Join(base, tt.accountID, "index.html")
			_, statErr := os.Stat(indexPath)
			require.NoError(t, statErr)
			ib, indexErr := os.ReadFile(indexPath)
			require.NoError(t, indexErr)
			for _, fragment := range tt.wantIndex {
				assert.Contains(t, string(ib), fragment)
			}
			assert.NotContains(t, string(ib), "@@")
		})
	}
}

func TestCreateResourcesZip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		setup     func(t *testing.T, resourcesDir string)
		wantFiles []string
	}{
		{
			name:      "missing resources dir creates empty zip",
			setup:     func(t *testing.T, _ string) { t.Helper() },
			wantFiles: []string{},
		},
		{
			name: "includes only csv files",
			setup: func(t *testing.T, resourcesDir string) {
				t.Helper()
				require.NoError(t, os.MkdirAll(resourcesDir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(resourcesDir, "ec2.csv"), []byte("a,b\n"), 0o644))
				require.NoError(t, os.WriteFile(filepath.Join(resourcesDir, "readme.txt"), []byte("ignore"), 0o644))
			},
			wantFiles: []string{"ec2.csv"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			resourcesDir := filepath.Join(base, "resources")
			tt.setup(t, resourcesDir)

			zipPath := filepath.Join(base, "resources.zip")
			require.NoError(t, createResourcesZip(context.Background(), zipPath, resourcesDir))

			zr, err := zip.OpenReader(zipPath)
			require.NoError(t, err)
			defer func() {
				_ = zr.Close()
			}()

			got := make([]string, 0, len(zr.File))
			for _, f := range zr.File {
				got = append(got, f.Name)
			}
			assert.Equal(t, tt.wantFiles, got)
		})
	}
}

func TestGenerateIndexHTML_FallbackToAccountIDWhenDisplayEmpty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		accountID      string
		accountDisplay string
		wantContains   string
	}{
		{name: "empty display falls back to account id", accountID: "123456789012", accountDisplay: "", wantContains: "AWS Resources (123456789012)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			indexPath := filepath.Join(t.TempDir(), "index.html")
			require.NoError(t, generateIndexHTML(context.Background(), indexPath, tt.accountID, tt.accountDisplay, "all.csv", "[]", time.Now()))
			b, err := os.ReadFile(indexPath)
			require.NoError(t, err)
			assert.Contains(t, string(b), tt.wantContains)
		})
	}
}

func TestGenerateIndexHTML_ShowsGenerationTimeInUTC(t *testing.T) {
	t.Parallel()

	indexPath := filepath.Join(t.TempDir(), "index.html")
	generatedAt := time.Date(2026, 3, 19, 8, 30, 0, 0, time.FixedZone("JST", 9*60*60))
	require.NoError(t, generateIndexHTML(context.Background(), indexPath, "123456789012", "", "all.csv", "[]", generatedAt))
	b, err := os.ReadFile(indexPath)
	require.NoError(t, err)
	require.Contains(t, string(b), "Generated: 2026-03-18 23:30:00 UTC")
}

func TestGenerateHTML_EmbedsCSVRows(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		csv     string
		want    []viewerCategory
		wantErr bool
	}{
		{name: "header only", csv: "Category,Name\n", want: []viewerCategory{{Name: "ec2", Path: "resources/ec2.csv", Columns: []string{"Category", "Name"}, Rows: [][]string{}}}},
		{name: "empty file is left out", csv: "", want: []viewerCategory{}},
		{
			name: "special values",
			csv:  "Category,Name\nec2,</script><img src=x onerror=alert(1)>\nec2,\"開発 \"\"a\"\"\nline 2\"\nec2,@@GENERATED_AT@@\n",
			want: []viewerCategory{{Name: "ec2", Path: "resources/ec2.csv", Columns: []string{"Category", "Name"}, Rows: [][]string{
				{"ec2", "</script><img src=x onerror=alert(1)>"},
				{"ec2", "開発 \"a\"\nline 2"},
				{"ec2", "@@GENERATED_AT@@"},
			}}},
		},
		{name: "broken csv returns error", csv: "Category,Name\nec2\n", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			resourcesDir := filepath.Join(base, "123456789012", "resources")
			require.NoError(t, os.MkdirAll(resourcesDir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(resourcesDir, "ec2.csv"), []byte(tt.csv), 0o644))

			err := GenerateHTML(context.Background(), base, "123456789012", "", "all.csv", []string{"ec2"})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			b, err := os.ReadFile(filepath.Join(base, "123456789012", "index.html"))
			require.NoError(t, err)
			_, rest, found := strings.Cut(string(b), `<script id="payload" type="application/json">`)
			require.True(t, found)
			payload, _, found := strings.Cut(rest, "</script>")
			require.True(t, found)
			var got []viewerCategory
			require.NoError(t, json.Unmarshal([]byte(payload), &got))
			require.Equal(t, tt.want, got)
		})
	}
}

// The viewer must work from file:// and offline, so the page may not load anything.
func TestHTMLTemplate_LoadsNoExternalFiles(t *testing.T) {
	t.Parallel()

	require.NotContains(t, htmlTemplate, "fetch(")
	require.NotContains(t, htmlTemplate, "<script src")
	require.NotContains(t, htmlTemplate, `rel="stylesheet"`)
	require.NotContains(t, htmlTemplate, "innerHTML")
}

// Walk permission failure needs a chmod'd directory; keep dedicated setup (TBL-05).
func TestCreateResourcesZip_ReturnsErrorWhenWalkFails(t *testing.T) {
	base := t.TempDir()
	resourcesDir := filepath.Join(base, "resources")
	blockedDir := filepath.Join(resourcesDir, "blocked")
	if err := os.MkdirAll(blockedDir, 0o755); err != nil {
		t.Fatalf("failed to create blocked dir: %v", err)
	}
	if err := os.Chmod(blockedDir, 0o000); err != nil {
		t.Fatalf("failed to chmod blocked dir: %v", err)
	}
	defer func() {
		_ = os.Chmod(blockedDir, 0o755)
	}()

	zipPath := filepath.Join(base, "resources.zip")
	err := createResourcesZip(context.Background(), zipPath, resourcesDir)
	assert.Error(t, err)
}

func TestGenerateHTML_CanceledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := GenerateHTML(ctx, t.TempDir(), "123456789012", "123456789012", "all.csv", nil)
	assert.Error(t, err)
}

type stubCloser struct {
	err error
}

func (s stubCloser) Close() error {
	return s.err
}

func TestCloseAndJoin(t *testing.T) {
	t.Parallel()

	errPrimary := errors.New("primary")
	errClose := errors.New("close failed")

	tests := []struct {
		name    string
		err     error
		closer  io.Closer
		wantIs  []error
		wantNil bool
	}{
		{
			name:   "nil closer keeps original error",
			err:    errPrimary,
			closer: nil,
			wantIs: []error{errPrimary},
		},
		{
			name:   "successful close keeps original error",
			err:    errPrimary,
			closer: stubCloser{},
			wantIs: []error{errPrimary},
		},
		{
			name:    "successful close with nil original is nil",
			closer:  stubCloser{},
			wantNil: true,
		},
		{
			name:   "close error joins original",
			err:    errPrimary,
			closer: stubCloser{err: errClose},
			wantIs: []error{errPrimary, errClose},
		},
		{
			name:   "close error with nil original",
			closer: stubCloser{err: errClose},
			wantIs: []error{errClose},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := closeAndJoin(tt.err, tt.closer, "failed to close x")
			if tt.wantNil {
				require.NoError(t, got)
				return
			}
			require.Error(t, got)
			for _, target := range tt.wantIs {
				assert.ErrorIs(t, got, target)
			}
		})
	}
}
