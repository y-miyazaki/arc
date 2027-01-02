# Screenshots

## html-viewer-overview.png

Screenshot requirements:

- Capture the HTML viewer with one category selected in the sidebar and its table shown
- **Redact the AWS account ID and account name**, and resource names and ARNs in the table
- Include the following visible elements:
  - Search box, and sidebar with several categories and their counts
  - Toolbar (design selector, Columns, Download all CSV, Download this CSV)
  - Table with one row selected, and the detail panel
- Recommended size: ~1200px width or more for good visibility
- Format: PNG with reasonable compression

### How to capture:

1. Start the application and generate HTML output:

   ```bash
   go run ./cmd/arc --html
   ```

2. Open `output/{account-id}/index.html` in a browser

3. Select a category in the sidebar, and select a row

4. Take a screenshot

5. Edit the image to redact the values listed above

6. Save as `html-viewer-overview.png` in this directory
