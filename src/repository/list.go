package repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"
)

func (workspace *Workspace) List(config Config, input io.Reader, output, prompts io.Writer, asJSON bool) error {
	session, err := workspace.Open(config, false, input, prompts)
	if errors.Is(err, ErrNotInitialized) {
		return writeSnapshotList(output, []SnapshotEntry{}, asJSON)
	}
	if err != nil {
		return err
	}
	defer session.Close()
	entries, err := session.Repository.Snapshots()
	if err != nil {
		return err
	}
	slices.SortStableFunc(entries, func(a, b SnapshotEntry) int {
		return b.Time.Compare(*a.Time)
	})
	return writeSnapshotList(output, entries, asJSON)
}

func writeSnapshotList(output io.Writer, entries []SnapshotEntry, asJSON bool) error {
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
