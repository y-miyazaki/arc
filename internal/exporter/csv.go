//nolint:revive // comments-density: CSV exporter is concise and self-documenting
package exporter

import (
	"encoding/csv"
	"fmt"
	"io"

	"github.com/y-miyazaki/arc/internal/aws/resources"
	"github.com/y-miyazaki/go-common/pkg/utils"
)

// WriteCSV writes the collected resources to a CSV writer
func WriteCSV(w io.Writer, res []resources.Resource, columns []resources.Column) error {
	cw := csv.NewWriter(w)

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
			row = append(row, utils.EscapeCSVFormula(col.Value(r)))
		}
		if err := cw.Write(row); err != nil {
			return fmt.Errorf("failed to write row: %w", err)
		}
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("failed to flush: %w", err)
	}
	return nil
}
