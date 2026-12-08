package directory

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mateussouzaweb/safeguard/src/operations/host"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

const (
	pending        = ".safeguard-pending"
	next           = ".safeguard-next"
	captureJournal = ".capture-pending"
)

type store struct {
	root, identity string
}

func New(root, _, identity string) repository.Repository {
	return store{root: root, identity: identity}
}

func (s store) Initialized() (bool, error) {
	source := filepath.Join(s.root, next)
	raw, err := readRecord(filepath.Join(source, captureJournal))
	if err == nil {
		record, err := s.parseRecord(raw)
		if err != nil {
			return false, err
		}
		if err := s.publish(source, record); err != nil {
			return false, err
		}
		if err := os.RemoveAll(source); err != nil {
			return false, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	raw, err = repository.ReadCaptureMetadata(s.root)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(raw) == 0) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	record, err := s.parseRecord(raw)
	if err != nil {
		return false, err
	}
	if record.Version == 1 {
		parent := filepath.Join(s.root, "repository")
		legacy := filepath.Join(parent, repository.CurrentBackup)
		for _, path := range []string{parent, legacy} {
			info, err := os.Lstat(path)
			if err != nil {
				return false, err
			}
			if !info.IsDir() {
				return false, fmt.Errorf("legacy directory backup path %q must be a real directory", path)
			}
		}
		if err := s.install(legacy, record); err != nil {
			return false, err
		}
		if err := os.RemoveAll(legacy); err != nil {
			return false, err
		}
		if entries, err := os.ReadDir(parent); err == nil && len(entries) == 0 {
			if err := os.Remove(parent); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

func (s store) Initialize() error {
	_, err := s.Initialized()
	return err
}

func (s store) StageCapture() (string, error) {
	if err := s.Initialize(); err != nil {
		return "", err
	}
	path := filepath.Join(s.root, pending)
	if err := os.RemoveAll(path); err != nil {
		return "", err
	}
	return path, os.Mkdir(path, 0o700)
}

func (s store) Capture(source string, policy repository.RetentionPolicy) error {
	if policy != repository.RetainNone {
		return errors.New("directory storage requires retention: none")
	}
	if source != filepath.Join(s.root, pending) {
		return errors.New("directory backup must be captured into its staging directory")
	}
	return s.install(source, captureRecord{Identity: s.identity, CapturedAt: time.Now().UTC()})
}

func (s store) InstallDownloaded(source string) error {
	raw, err := repository.ReadCaptureMetadata(source)
	if err != nil {
		return err
	}
	record, err := s.parseRecord(raw)
	if err != nil {
		return err
	}
	if err := s.checkOutput(source, record); err != nil {
		return err
	}
	stage, err := s.StageCapture()
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := s.copyArtifacts(source, stage, record); err != nil {
		return err
	}
	return s.install(stage, record)
}

func (s store) install(source string, record captureRecord) error {
	record.Version = 2
	record.Artifacts = make([]artifact, 0)
	err := host.WalkPath(source, func(path string, info fs.FileInfo) error {
		name, err := filepath.Rel(source, path)
		if err != nil || name == "." {
			return err
		}
		if !validArtifact(name) {
			return fmt.Errorf("backup artifact uses reserved path %q", name)
		}
		record.Artifacts = append(record.Artifacts, artifact{Path: name, Directory: info.IsDir()})
		return nil
	})
	if err != nil {
		return err
	}
	if err := s.checkOutput(source, record); err != nil {
		return err
	}
	if source != filepath.Join(s.root, pending) {
		return s.publish(source, record)
	}

	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(source, captureJournal), raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(source, filepath.Join(s.root, next)); err != nil {
		return err
	}
	return s.Initialize()
}

func (s store) Verify() error {
	_, err := s.Inspect(repository.CurrentBackup)
	return err
}

func (s store) Snapshots() ([]repository.SnapshotEntry, error) {
	info, err := s.Inspect(repository.CurrentBackup)
	if err != nil {
		return nil, err
	}
	return []repository.SnapshotEntry{info.Snapshot}, nil
}

func (s store) Inspect(id string) (repository.SnapshotInspection, error) {
	var report repository.SnapshotInspection
	if id != repository.CurrentBackup {
		return report, errors.New("directory storage only supports the current backup")
	}
	record, err := s.currentRecord()
	if err != nil {
		return report, err
	}
	var files, size uint64
	err = s.walkArtifacts(s.root, record, func(item artifact, path string, info fs.FileInfo) error {
		modified := info.ModTime()
		entry := repository.InspectedFile{
			Type: "dir", Path: filepath.ToSlash(item.Path),
			Permissions: info.Mode().String(), Modified: &modified,
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			entry.UID, entry.GID = stat.Uid, stat.Gid
		}
		if !info.IsDir() {
			entry.Type = "file"
			bytes := uint64(info.Size())
			entry.Size = &bytes
			size += bytes
			files++
		}
		report.Files = append(report.Files, entry)
		return nil
	})
	if err != nil {
		return report, err
	}
	report.Snapshot = repository.SnapshotEntry{
		ID: repository.CurrentBackup, Time: &record.CapturedAt,
		Summary: &repository.SnapshotSummary{TotalFiles: &files, TotalBytes: &size},
	}
	report.Restore = repository.RestoreStatistics{Count: uint64(len(report.Files)), Size: &size}
	return report, nil
}

func (s store) Restore(id, destination string) error {
	if id != repository.CurrentBackup {
		return errors.New("directory storage only supports the current backup")
	}
	record, err := s.currentRecord()
	if err != nil {
		return err
	}
	return s.copyArtifacts(s.root, destination, record)
}

func (s store) TransientPaths() ([]string, []string) {
	return nil, nil
}
