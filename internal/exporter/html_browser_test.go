// Browser tests of the generated page. They use no extra module: headless Chromium runs the steps and prints the DOM.
package exporter

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHTMLTemplate_InBrowser(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		categories []string
		steps      string
	}{
		{
			name:       "rows, paging and untrusted values",
			categories: []string{"ec2", "s3"},
			steps: `
				check("first page", document.querySelectorAll("tbody tr").length === 300);
				document.querySelector(".message button").click();
				check("show more", document.querySelectorAll("tbody tr").length === 301);
				check("markup in a value is text", document.querySelector("td img") === null &&
					document.querySelector("td.name").textContent === "<img src=x onerror=alert(1)>");
				check("empty column is hidden", document.getElementById("columnsLabel").textContent === "Columns (1 hidden)");`,
		},
		{
			name:       "search covers every category",
			categories: []string{"ec2", "s3"},
			steps: `
				const search = document.getElementById("search");
				const type = (text) => { search.value = text; search.dispatchEvent(new Event("input")); };
				type("bucket TOKYO");
				check("message for no match here", document.getElementById("tableArea").textContent.includes("No resources in ec2 match"));
				[...document.querySelectorAll("nav button")].find((b) => b.textContent.startsWith("s3")).click();
				check("match in another category", document.querySelectorAll("tbody tr").length === 1);
				type("no-such-value");
				document.querySelector("#tableArea button").click();
				check("clear search", search.value === "" && document.querySelectorAll("tbody tr").length === 1);`,
		},
		{
			name:       "sort and detail panel",
			categories: []string{"ec2", "s3"},
			steps: `
				const header = () => [...document.querySelectorAll("th button")].find((b) => b.textContent.startsWith("Name"));
				header().click();
				header().click();
				check("descending sort", document.querySelector("td.name").textContent === "web-300");
				document.querySelector("td.name button").click();
				const detail = document.getElementById("detail");
				check("full value", !detail.hidden && detail.textContent.includes("line 1\nline 2"));
				document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
				check("escape closes", detail.hidden);`,
		},
		{
			name:       "no category",
			categories: nil,
			steps:      `check("message", document.getElementById("tableArea").textContent.includes("ARC found no resources"));`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			const accountID = "123456789012"
			base := t.TempDir()
			writeViewerCSVs(t, filepath.Join(base, accountID, "resources"))
			require.NoError(t, GenerateHTML(context.Background(), base, accountID, "", "all.csv", tt.categories))
			require.Empty(t, runInBrowser(t, filepath.Join(base, accountID, "index.html"), tt.steps))
		})
	}
}

// writeViewerCSVs writes ec2.csv with one row more than a page of the viewer, and s3.csv with one row.
func writeViewerCSVs(t *testing.T, dir string) {
	t.Helper()

	header := []string{"Category", "Name", "Region", "KmsKey", "Policy"}
	ec2 := [][]string{header, {"ec2", "<img src=x onerror=alert(1)>", "us-east-1", "N/A", ""}}
	for i := 1; i <= 300; i++ {
		ec2 = append(ec2, []string{"ec2", fmt.Sprintf("web-%d", i), "us-east-1", "N/A", "line 1\nline 2"})
	}
	files := map[string][][]string{
		"ec2.csv": ec2,
		"s3.csv":  {header, {"s3", "sample-bucket", "tokyo", "N/A", ""}},
	}
	require.NoError(t, os.MkdirAll(dir, 0o755))
	for name, rows := range files {
		var b strings.Builder
		require.NoError(t, csv.NewWriter(&b).WriteAll(rows))
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(b.String()), 0o644))
	}
}

// runInBrowser opens the page from disk in headless Chromium, runs the steps, and returns the failed checks.
// The steps call check(name, condition). Without a browser the test is skipped, except in CI.
func runInBrowser(t *testing.T, pagePath, steps string) []string {
	t.Helper()

	if _, err := exec.LookPath("chromium"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("exec.LookPath(chromium) error = %v, want a browser in CI", err)
		}
		t.Skip("chromium is not installed")
	}

	page, err := os.ReadFile(pagePath)
	if err != nil {
		t.Fatalf("os.ReadFile(%q) error = %v", pagePath, err)
	}
	const before = `<script>
const failures = [];
const check = (name, ok) => { if (!ok) failures.push(name); };
addEventListener("error", (e) => failures.push("uncaught error: " + e.message));
</script>`
	after := `<script>
addEventListener("load", () => {
	try { ` + steps + ` } catch (e) { failures.push("step error: " + e.message); }
	document.body.dataset.e2e = JSON.stringify(failures);
});
</script>`
	test := strings.Replace(string(page), "<head>", "<head>"+before, 1) + after
	testPath := filepath.Join(filepath.Dir(pagePath), "e2e.html")
	if err := os.WriteFile(testPath, []byte(test), 0o600); err != nil {
		t.Fatalf("os.WriteFile(%q) error = %v", testPath, err)
	}

	// The browser can still write to its profile while it exits, so t.TempDir() cleanup would be flaky.
	profile, err := os.MkdirTemp("", "e2e-profile-")
	if err != nil {
		t.Fatalf("os.MkdirTemp() error = %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(profile); err != nil {
			t.Logf("os.RemoveAll(%q) error = %v", profile, err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// The page is our own, and the browser sandbox does not start in most containers.
	cmd := exec.CommandContext(ctx, "chromium", "--headless", "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage",
		"--user-data-dir="+profile, "--window-size=1440,900", "--dump-dom", "file://"+testPath)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("browser error = %v", err)
	}
	_, rest, found := strings.Cut(string(out), `data-e2e="`)
	if !found {
		t.Fatal("runInBrowser() got no result from the page")
	}
	result, _, _ := strings.Cut(rest, `"`)
	var failures []string
	if err := json.Unmarshal([]byte(html.UnescapeString(result)), &failures); err != nil {
		t.Fatalf("json.Unmarshal(%q) error = %v", result, err)
	}
	return failures
}
