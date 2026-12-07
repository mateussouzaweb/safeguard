package borg

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mateussouzaweb/safeguard/src/repository"
)

var archiveIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var archiveSuffixPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[A-Z2-7]{26,}$`)
var checkpointSuffixPattern = regexp.MustCompile(`\.checkpoint(\.[0-9]+)?$`)

const (
	borgTime    = "2006-01-02T15:04:05"
	archiveTime = "20060102T150405.000000000Z"
)

type archiveRecord struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
	Stats    *struct {
		Files *uint64 `json:"nfiles"`
		Size  *uint64 `json:"original_size"`
	} `json:"stats"`
}

func (repo borgRepository) archives(pending, withStats bool) ([]archiveRecord, error) {
	prefix := repo.archivePrefix(pending)
	args := []string{"list", "--json", "--glob-archives", prefix + "*"}
	switch {
	case pending:
		args = append(args, "--consider-checkpoints")
	case withStats:
		args[0] = "info"
	default:
		args = append(args, "--format", "{hostname}")
	}
	var output bytes.Buffer
	if err := repo.run("", &output, append(args, repo.directory)...); err != nil {
		return nil, err
	}
	var response struct {
		Archives   []archiveRecord `json:"archives"`
		Encryption struct {
			Mode string `json:"mode"`
		} `json:"encryption"`
	}
	if err := json.Unmarshal(output.Bytes(), &response); err != nil || response.Archives == nil {
		return nil, errors.New("invalid Borg archive inventory")
	}
	switch response.Encryption.Mode {
	case "repokey", "repokey-blake2":
	default:
		return nil, errors.New("Borg requires a repository encrypted with repokey or repokey-blake2")
	}
	for _, archive := range response.Archives {
		suffix, matches := strings.CutPrefix(archive.Name, prefix)
		if pending {
			suffix = checkpointSuffixPattern.ReplaceAllString(suffix, "")
		}
		if !matches || !archiveSuffixPattern.MatchString(suffix) || !archiveIDPattern.MatchString(archive.ID) {
			return nil, errors.New("invalid Borg archive inventory")
		}
	}
	return response.Archives, nil
}

func (repo borgRepository) clearPending() error {
	archives, err := repo.archives(true, false)
	if err != nil {
		return err
	}
	return repo.deleteArchives(archives)
}

func (repo borgRepository) deleteArchives(archives []archiveRecord) error {
	for _, archive := range archives {
		if err := repo.run("", nil, "delete", repo.location(archive.Name)); err != nil {
			return err
		}
	}
	return nil
}

func (repo borgRepository) retain(policy repository.RetentionPolicy) error {
	switch policy {
	case repository.RetainAll:
		return nil
	case repository.RetainLastThree:
		archives, err := repo.archives(false, false)
		if err != nil || len(archives) <= 3 {
			return err
		}
		// Archive names encode the UTC start time at nanosecond resolution.
		slices.SortFunc(archives, func(a, b archiveRecord) int {
			return strings.Compare(b.Name, a.Name)
		})
		if err := repo.deleteArchives(archives[3:]); err != nil {
			return err
		}
	case repository.RetainDailyWeekly:
		if err := repo.run("", nil, "prune", "--glob-archives", repo.archivePrefix(false)+"*",
			"--keep-daily", "7", "--keep-weekly", "4", repo.directory); err != nil {
			return err
		}
	}
	return repo.run("", nil, "compact", repo.directory)
}

func (repo borgRepository) snapshot(archive archiveRecord) (repository.SnapshotEntry, error) {
	suffix := strings.TrimPrefix(archive.Name, repo.archivePrefix(false))
	timestamp, _, _ := strings.Cut(suffix, "-")
	started, err := time.Parse(archiveTime, timestamp)
	if err != nil {
		return repository.SnapshotEntry{}, errors.New("invalid Borg archive timestamp")
	}
	entry := repository.SnapshotEntry{
		ID: archive.ID, Time: &started, Hostname: archive.Hostname, Paths: []string{"."}, Tags: []string{repo.identity, "complete"},
	}
	if archive.Stats != nil {
		entry.Summary = &repository.SnapshotSummary{TotalFiles: archive.Stats.Files, TotalBytes: archive.Stats.Size}
	}
	return entry, nil
}

func (repo borgRepository) Snapshots() ([]repository.SnapshotEntry, error) {
	archives, err := repo.archives(false, true)
	if err != nil {
		return nil, err
	}
	entries := make([]repository.SnapshotEntry, 0, len(archives))
	for _, archive := range archives {
		entry, err := repo.snapshot(archive)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (repo borgRepository) completeArchive(id string) (archiveRecord, error) {
	const invalid = "snapshot does not belong to this participant"
	if !archiveIDPattern.MatchString(id) {
		return archiveRecord{}, errors.New(invalid)
	}
	archives, err := repo.archives(false, false)
	if err != nil {
		return archiveRecord{}, err
	}
	for _, archive := range archives {
		if archive.ID == id {
			return archive, nil
		}
	}
	return archiveRecord{}, errors.New(invalid)
}

func (repo borgRepository) Inspect(id string) (repository.SnapshotInspection, error) {
	archive, err := repo.completeArchive(id)
	if err != nil {
		return repository.SnapshotInspection{}, err
	}
	snapshot, err := repo.snapshot(archive)
	if err != nil {
		return repository.SnapshotInspection{}, err
	}
	var output bytes.Buffer
	if err := repo.run("", &output, "list", "--json-lines", "--format", "{type}{mode}{uid}{gid}{size}{isomtime}", repo.location(archive.Name)); err != nil {
		return repository.SnapshotInspection{}, err
	}
	decoder := json.NewDecoder(&output)
	report := repository.SnapshotInspection{Snapshot: snapshot, Files: []repository.InspectedFile{}}
	var size, count uint64
	for {
		var item struct {
			Type, Mode, Path string
			UID, GID         uint32
			Size             uint64
			Modified         string `json:"isomtime"`
		}
		if err := decoder.Decode(&item); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return repository.SnapshotInspection{}, fmt.Errorf("invalid Borg file listing: %w", err)
		}
		modified, err := time.Parse(borgTime, item.Modified)
		if err != nil || item.Path == "" || item.Type == "" {
			return repository.SnapshotInspection{}, errors.New("invalid Borg file listing")
		}
		file := repository.InspectedFile{
			Type: item.Type, Path: item.Path, Permissions: item.Mode, UID: item.UID, GID: item.GID, Modified: &modified,
		}
		switch item.Type {
		case "-":
			file.Type, file.Size = "file", &item.Size
			count++
			size += item.Size
		case "d":
			file.Type = "dir"
		case "l":
			file.Type = "symlink"
		}
		report.Files = append(report.Files, file)
	}
	report.Snapshot.Summary = &repository.SnapshotSummary{TotalFiles: &count, TotalBytes: &size}
	report.Restore = repository.RestoreStatistics{Size: &size, Count: uint64(len(report.Files))}
	return report, nil
}
