package repository

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

func (workspace *Workspace) Inspect(config Config, id string, input io.Reader, output, prompts io.Writer, asJSON bool) error {
	session, err := workspace.Open(config, false, input, prompts)
	if err != nil {
		return err
	}
	defer session.Close()
	report, err := session.Repository.Inspect(id)
	if err != nil {
		return err
	}
	return writeSnapshotInspection(output, report, asJSON)
}

func writeSnapshotInspection(output io.Writer, report SnapshotInspection, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(output).Encode(report)
	}
	return writeInspectionTable(output, report)
}

func writeInspectionTable(output io.Writer, report SnapshotInspection) error {
	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "Snapshot metadata")
	fmt.Fprintln(table, "Field\tValue")
	fmt.Fprintf(table, "ID\t%s\n", report.Snapshot.ID)
	fmt.Fprintf(table, "Time\t%s\n", report.Snapshot.Time.Format(time.RFC3339Nano))
	fmt.Fprintf(table, "Host\t%s\n", formatSnapshotValues([]string{report.Snapshot.Hostname}))
	fmt.Fprintf(table, "Paths\t%s\n", formatSnapshotValues(report.Snapshot.Paths))
	fmt.Fprintf(table, "Tags\t%s\n", formatSnapshotValues(report.Snapshot.Tags))
	fmt.Fprintln(table, "\nRestore statistics")
	fmt.Fprintln(table, "Field\tValue")
	fmt.Fprintf(table, "Entries\t%d\n", report.Restore.Count)
	fmt.Fprintf(table, "Size (KB)\t%s\n", formatSizeKB(*report.Restore.Size))
	fmt.Fprintln(table, "\nFiles and directories")
	fmt.Fprintln(table, "Type\tPermissions\tUID\tGID\tSize (KB)\tModified\tPath")

	for _, file := range report.Files {
		size, modified := "-", "-"
		if file.Size != nil {
			size = formatSizeKB(*file.Size)
		}
		if file.Modified != nil {
			modified = file.Modified.Format(time.RFC3339Nano)
		}
		fmt.Fprintf(table, "%s\t%s\t%d\t%d\t%s\t%s\t%s\n",
			formatSnapshotValues([]string{file.Type}), file.Permissions, file.UID, file.GID, size, modified, strconv.Quote(file.Path))
	}
	if len(report.Files) == 0 {
		fmt.Fprintln(table, "(empty snapshot)")
	}
	return table.Flush()
}

func formatSnapshotValues(values []string) string {
	if len(values) == 0 || (len(values) == 1 && values[0] == "") {
		return "-"
	}
	escaped := make([]string, len(values))
	for i, value := range values {
		quoted := strconv.Quote(value)
		escaped[i] = quoted[1 : len(quoted)-1]
	}
	return strings.Join(escaped, ", ")
}

func formatSizeKB(bytes uint64) string {
	return fmt.Sprintf("%d.%03d", bytes/1000, bytes%1000)
}
