package directory

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/mateussouzaweb/safeguard/src/repository"
)

type captureRecord struct {
	Version    int
	Identity   string
	CapturedAt time.Time
}

func (s store) parseRecord(raw []byte) (captureRecord, error) {
	var record captureRecord
	if json.Unmarshal(raw, &record) != nil || record.Version != 1 ||
		record.Identity == "" || (s.identity != "" && record.Identity != s.identity) || record.CapturedAt.IsZero() {
		return record, errors.New("invalid directory backup metadata")
	}
	return record, nil
}

func readRecord(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("directory backup metadata must be a regular file")
	}
	return os.ReadFile(path)
}

func (s store) RestoreMetadata() ([]byte, error) {
	return repository.ReadCaptureMetadata(filepath.Dir(s.root))
}

// Keep the record with the staged tree until publication is complete. If the
// process stops after installing the tree, Initialized finishes the update.
func (s store) finishMetadata() error {
	journal := filepath.Join(s.current(), captureJournal)
	raw, err := readRecord(journal)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	record, err := s.parseRecord(raw)
	if err != nil {
		return err
	}
	if err := repository.WriteCaptureMetadata(filepath.Dir(s.root), record.Identity, raw); err != nil {
		return err
	}
	return os.Remove(journal)
}
