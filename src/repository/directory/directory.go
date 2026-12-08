package directory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/mateussouzaweb/safeguard/src/operations/host"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

const (
	captureJournal = ".capture-pending"
	pending        = ".pending"
	next           = ".next"
	link           = ".link"
	previous       = ".previous"
)

type store struct {
	root, identity string
}

func New(root, _, identity string) repository.Repository {
	return store{root: root, identity: identity}
}

func (s store) Initialized() (bool, error) {
	info, err := os.Lstat(s.root)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, errors.New("directory backup storage must be a real directory")
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return false, err
	}
	var currentExists, previousExists, nextExists bool
	for _, entry := range entries {
		if entry.Name() == link && entry.Type().IsRegular() {
			continue
		}
		if !entry.IsDir() {
			return false, fmt.Errorf("unexpected entry in directory backup storage: %q", entry.Name())
		}
		switch entry.Name() {
		case repository.CurrentBackup:
			currentExists = true
		case previous:
			previousExists = true
		case next:
			nextExists = true
		case pending:
		default:
			return false, fmt.Errorf("unexpected entry in directory backup storage: %q", entry.Name())
		}
	}
	// Recover the prior backup if publication stopped between the two renames.
	if !currentExists && previousExists {
		if err := os.Rename(filepath.Join(s.root, previous), s.current()); err != nil {
			return false, err
		}
		currentExists = true
	}
	if nextExists {
		return true, s.publish(currentExists)
	}
	if currentExists {
		return true, s.finishMetadata()
	}
	return false, nil
}

func (s store) Initialize() error {
	if _, err := s.Initialized(); err != nil {
		return err
	}
	return os.MkdirAll(s.root, 0o700)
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
	raw, err := readRecord(filepath.Join(source, captureJournal))
	if err != nil {
		return err
	}
	if _, err := s.parseRecord(raw); err != nil {
		return err
	}
	initialized, err := s.Initialized()
	if err != nil {
		return err
	}
	return s.install(source, initialized)
}

func (s store) CaptureWithMetadata(source string, policy repository.RetentionPolicy, raw []byte) error {
	if source != filepath.Join(s.root, pending) {
		return errors.New("directory backup must be captured into its staging directory")
	}
	file, err := os.OpenFile(filepath.Join(source, captureJournal), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(raw)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return s.Capture(source, policy)
}

func (s store) InstallDownloaded(directory string) error {
	source := filepath.Join(directory, repository.CurrentBackup)
	raw, err := repository.ReadCaptureMetadata(filepath.Dir(directory))
	if err != nil {
		return err
	}
	if _, err := s.parseRecord(raw); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(source, captureJournal), raw, 0o600); err != nil {
		return err
	}
	if err := s.checkOutput(source, ""); err != nil {
		return err
	}
	if err := os.Mkdir(s.root, 0o700); err != nil {
		return err
	}
	return s.install(source, false)
}

func (s store) install(source string, initialized bool) error {
	old := ""
	if initialized {
		old = s.current()
	}
	if err := s.checkOutput(source, old); err != nil {
		return err
	}
	if err := os.Rename(source, filepath.Join(s.root, next)); err != nil {
		return err
	}
	return s.publish(initialized)
}

func (s store) publish(initialized bool) error {
	source := filepath.Join(s.root, next)
	old := ""
	if initialized {
		old = s.current()
	}
	if err := s.writeOutput(source, old); err != nil {
		return err
	}

	oldPath := filepath.Join(s.root, previous)
	if err := os.RemoveAll(oldPath); err != nil {
		return err
	}
	if initialized {
		if err := os.Rename(old, oldPath); err != nil {
			return err
		}
	}
	if err := os.Rename(source, s.current()); err != nil {
		if initialized {
			return errors.Join(err, os.Rename(oldPath, old))
		}
		return err
	}
	if err := s.finishMetadata(); err != nil {
		return err
	}
	return os.RemoveAll(oldPath)
}

func (s store) current() string {
	return filepath.Join(s.root, repository.CurrentBackup)
}

func (s store) Verify() error {
	_, err := s.inspect(s.current())
	return err
}

func (s store) Snapshots() ([]repository.SnapshotEntry, error) {
	info, err := s.inspect(s.current())
	if err != nil {
		return nil, err
	}
	return []repository.SnapshotEntry{info.Snapshot}, nil
}

func (s store) Inspect(id string) (repository.SnapshotInspection, error) {
	if id != repository.CurrentBackup {
		return repository.SnapshotInspection{}, errors.New("directory storage only supports the current backup")
	}
	return s.inspect(s.current())
}

func (s store) inspect(root string) (repository.SnapshotInspection, error) {
	var report repository.SnapshotInspection
	var files, size uint64
	err := host.WalkPath(root, func(path string, info fs.FileInfo) error {
		relative, err := filepath.Rel(root, path)
		if err != nil || relative == "." || relative == captureJournal {
			return err
		}
		modified := info.ModTime()
		entry := repository.InspectedFile{
			Type: "dir", Path: filepath.ToSlash(relative),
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
	raw, err := s.RestoreMetadata()
	if err != nil {
		return report, err
	}
	record, err := s.parseRecord(raw)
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
	if _, err := s.Inspect(id); err != nil {
		return err
	}
	return host.CopyPath(s.current(), destination)
}

func (s store) TransientPaths() (files, directories []string) {
	return []string{link}, []string{pending, previous, next}
}
