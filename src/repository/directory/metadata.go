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
	Version    int        `json:"version"`
	Identity   string     `json:"identity"`
	CapturedAt time.Time  `json:"capturedAt"`
	Artifacts  []artifact `json:"artifacts"`
}

type artifact struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory,omitempty"`
}

func (s store) parseRecord(raw []byte) (captureRecord, error) {
	var record captureRecord
	if json.Unmarshal(raw, &record) != nil || (record.Version != 1 && record.Version != 2) ||
		record.Identity == "" || (s.identity != "" && record.Identity != s.identity) || record.CapturedAt.IsZero() {
		return record, errors.New("invalid directory backup metadata")
	}
	if record.Version == 2 {
		if record.Artifacts == nil {
			return record, errors.New("directory backup metadata is missing its artifact list")
		}
		seen := make(map[string]bool)
		for _, item := range record.Artifacts {
			_, duplicate := seen[item.Path]
			parent := filepath.Dir(item.Path)
			if !validArtifact(item.Path) || duplicate || (parent != "." && !seen[parent]) {
				return record, errors.New("invalid directory backup artifact list")
			}
			seen[item.Path] = item.Directory
		}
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

func (s store) currentRecord() (captureRecord, error) {
	raw, err := repository.ReadCaptureMetadata(s.root)
	if err != nil {
		return captureRecord{}, err
	}
	return s.parseRecord(raw)
}
