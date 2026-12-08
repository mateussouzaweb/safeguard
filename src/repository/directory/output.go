package directory

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateussouzaweb/safeguard/src/operations/host"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

func validArtifact(name string) bool {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name || name == "." {
		return false
	}
	top, _, _ := strings.Cut(name, string(filepath.Separator))
	if strings.HasPrefix(top, ".safeguard-") || strings.HasPrefix(top, ".download-") {
		return false
	}
	switch top {
	case repository.SafeguardFile, repository.WorkspaceLockFile, captureJournal:
		return false
	}
	return true
}

func (s store) walkArtifacts(root string, record captureRecord, visit func(artifact, string, fs.FileInfo) error) error {
	for _, item := range record.Artifacts {
		path := filepath.Join(root, item.Path)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if (item.Directory && !info.IsDir()) || (!item.Directory && !info.Mode().IsRegular()) {
			return fmt.Errorf("unexpected backup artifact type at %q", path)
		}
		if err := visit(item, path, info); err != nil {
			return err
		}
	}
	return nil
}

func (s store) checkOutput(source string, record captureRecord) error {
	return s.walkArtifacts(source, record, func(item artifact, _ string, _ fs.FileInfo) error {
		target := filepath.Join(s.root, item.Path)
		existing, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if (item.Directory && existing.IsDir()) || (!item.Directory && existing.Mode().IsRegular()) {
			return nil
		}
		return fmt.Errorf("backup artifact conflicts with existing path %q", target)
	})
}

func (s store) publish(source string, record captureRecord) error {
	if err := s.checkOutput(source, record); err != nil {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	temporary := filepath.Join(source, captureJournal+".link")
	defer os.Remove(temporary)
	err = s.walkArtifacts(source, record, func(item artifact, path string, _ fs.FileInfo) error {
		target := filepath.Join(s.root, item.Path)
		if item.Directory {
			return os.MkdirAll(target, 0o700)
		}
		if err := os.Remove(temporary); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Link(path, temporary); err != nil {
			return err
		}
		return os.Rename(temporary, target)
	})
	if err != nil {
		return err
	}
	return repository.WriteCaptureMetadata(s.root, record.Identity, raw)
}

func (s store) copyArtifacts(source, destination string, record captureRecord) error {
	return s.walkArtifacts(source, record, func(item artifact, path string, _ fs.FileInfo) error {
		target := filepath.Join(destination, item.Path)
		if item.Directory {
			return os.Mkdir(target, 0o700)
		}
		return host.CopyFile(path, target, false)
	})
}

// StageMirror exposes only the captured artifacts to the sync tools.
func (s store) StageMirror(destination string) error {
	record, err := s.currentRecord()
	if err != nil {
		return err
	}
	if err := s.walkArtifacts(s.root, record, func(item artifact, path string, _ fs.FileInfo) error {
		target := filepath.Join(destination, item.Path)
		if item.Directory {
			return os.Mkdir(target, 0o700)
		}
		return os.Link(path, target)
	}); err != nil {
		return err
	}
	return os.Link(filepath.Join(s.root, repository.SafeguardFile), filepath.Join(destination, repository.SafeguardFile))
}

// PrepareDownload recreates empty directories omitted by object storage.
func (s store) PrepareDownload() error {
	record, err := s.currentRecord()
	if err != nil {
		return err
	}
	for _, item := range record.Artifacts {
		if !item.Directory {
			continue
		}
		path := filepath.Join(s.root, item.Path)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(path, 0o700); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if !info.IsDir() {
			return fmt.Errorf("unexpected backup artifact type at %q", path)
		}
	}
	return nil
}
