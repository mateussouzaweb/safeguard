package safeguard

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

type restoreStatistics struct {
	Size  *uint64 `json:"size_bytes"`
	Count uint64  `json:"entries"`
}

type inspectedFile struct {
	Type        string     `json:"type"`
	Path        string     `json:"path"`
	Permissions string     `json:"permissions"`
	UID         uint32     `json:"uid"`
	GID         uint32     `json:"gid"`
	Size        *uint64    `json:"size_bytes,omitempty"`
	Modified    *time.Time `json:"modified,omitempty"`
}

type snapshotInspection struct {
	Snapshot snapshotEntry     `json:"snapshot"`
	Restore  restoreStatistics `json:"restore_statistics"`
	Files    []inspectedFile   `json:"files_and_directories"`
}

func (repo repository) inspect(id string, output io.Writer, asJSON bool) error {
	snapshot, err := repo.completeSnapshot(id)
	if err != nil {
		return err
	}

	var raw bytes.Buffer
	if err := repo.run("", &raw, "stats", "--json", "--mode", "restore-size", id); err != nil {
		return err
	}
	var stats struct {
		Size  *uint64 `json:"total_size"`
		Count uint64  `json:"total_file_count"`
	}
	if err := json.Unmarshal(raw.Bytes(), &stats); err != nil || stats.Size == nil {
		return errors.New("invalid restic restore statistics")
	}

	raw.Reset()
	if err := repo.run("", &raw, "ls", "--json", id); err != nil {
		return err
	}

	report := snapshotInspection{
		Snapshot: snapshot,
		Restore:  restoreStatistics{Size: stats.Size, Count: stats.Count},
		Files:    []inspectedFile{},
	}
	decoder := json.NewDecoder(&raw)
	hasSnapshot := false
	for {
		var node struct {
			MessageType string      `json:"message_type"`
			StructType  string      `json:"struct_type"`
			Type        string      `json:"type"`
			Path        string      `json:"path"`
			Mode        os.FileMode `json:"mode"`
			UID         uint32      `json:"uid"`
			GID         uint32      `json:"gid"`
			Size        uint64      `json:"size"`
			Modified    *time.Time  `json:"mtime"`
		}
		if err := decoder.Decode(&node); err != nil {
			if err == io.EOF {
				break
			}
			return errors.New("invalid restic file listing")
		}
		switch cmp.Or(node.MessageType, node.StructType) {
		case "snapshot":
			hasSnapshot = true
		case "node":
			if node.Path == "" || node.Type == "" {
				return errors.New("invalid restic file listing")
			}
			file := inspectedFile{
				Type: node.Type, Path: node.Path, Permissions: node.Mode.String(),
				UID: node.UID, GID: node.GID, Modified: node.Modified,
			}
			if node.Type == "file" {
				file.Size = &node.Size
			}
			report.Files = append(report.Files, file)
		}
	}
	if !hasSnapshot {
		return errors.New("invalid restic file listing")
	}
	if asJSON {
		return json.NewEncoder(output).Encode(report)
	}
	return report.writeTable(output)
}

func (report snapshotInspection) writeTable(output io.Writer) error {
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
