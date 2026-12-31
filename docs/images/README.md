# Screenshots

## html-viewer-overview.png

Screenshot requirements:

- Capture the HTML viewer with one category selected in the sidebar and its table shown
- **Redact the AWS account ID and account name**, and resource names and ARNs in the table
- Include the following visible elements:
  - Sidebar with the category search box and several categories
  - Toolbar (design selector, Lock Columns, Reload, Download all csv, Download resource csv)
  - Table with the page-length selector and pagination
- Recommended size: ~1200px width or more for good visibility
- Format: PNG with reasonable compression

### How to capture:

1. Start the application and generate HTML output:

   ```bash
   go run ./cmd/arc --html
   ```

2. Open the generated HTML in a browser:

   ```bash
   cd output/{account-id}/
   python3 -m http.server 8080
   # Open http://localhost:8080/index.html
   ```

3. Select a category in the sidebar

4. Take a screenshot

5. Edit the image to redact the values listed above

6. Save as `html-viewer-overview.png` in this directory
