//nolint:revive // comments-density: CSV exporter is concise and self-documenting
package exporter

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"

	"github.com/y-miyazaki/arc/internal/aws/resources"
)

// EscapeCSVFormula prefixes a value that a spreadsheet would run as a formula with a single quote.
// Such a value starts with =, +, -, @, a tab, or a line break. A lone "-" and numbers stay as they are.
func EscapeCSVFormula(value string) string {
	if value == "" || value == "-" {
		return value
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		if _, err := strconv.ParseFloat(value, 64); err == nil {
			return value
		}
		return "'" + value
	default:
		return value
	}
}

// WriteCSV writes the collected resources to a CSV writer
func WriteCSV(w io.Writer, res []resources.Resource, columns []resources.Column) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()

	// Write header
	var headers []string
	for _, col := range columns {
		headers = append(headers, col.Header)
	}
	if err := cw.Write(headers); err != nil {
		return fmt.Errorf("failed to write header: %w", err)
	}

	// Write rows
	for i := range res {
		r := res[i]
		var row []string
		for _, col := range columns {
			row = append(row, EscapeCSVFormula(col.Value(r)))
		}
		if err := cw.Write(row); err != nil {
			return fmt.Errorf("failed to write row: %w", err)
		}
	}

	return nil
}
