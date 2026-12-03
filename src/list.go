package safeguard

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"
)

func writeSnapshotList(output io.Writer, entries []snapshotEntry, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(output).Encode(entries)
	}

	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "Snapshots")
	fmt.Fprintln(table, "ID\tTime\tHost\tFiles\tProcessed (KB)")
	for _, entry := range entries {
		files, size := "-", "-"
		if entry.Summary != nil {
			if entry.Summary.TotalFiles != nil {
				files = strconv.FormatUint(*entry.Summary.TotalFiles, 10)
			}
			if entry.Summary.TotalBytes != nil {
				size = formatSizeKB(*entry.Summary.TotalBytes)
			}
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", entry.ID, entry.Time.Format(time.RFC3339Nano),
			formatSnapshotValues([]string{entry.Hostname}), files, size)
	}
	if len(entries) == 0 {
		fmt.Fprintln(table, "(no snapshots)")
	}
	return table.Flush()
}
