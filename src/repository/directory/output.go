package directory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/mateussouzaweb/safeguard/src/operations/host"
	"github.com/mateussouzaweb/safeguard/src/repository"
)

// Check the entire output before writing anything into the backup folder.
func (s store) checkOutput(source, old string) error {
	return s.walkOutput(source, func(relative, target string, input fs.FileInfo) error {
		existing, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if input.IsDir() && existing.IsDir() {
			return nil
		}
		if input.Mode().IsRegular() && existing.Mode().IsRegular() {
			if os.SameFile(input, existing) {
				return nil
			}
			if old != "" {
				owned, err := os.Lstat(filepath.Join(old, relative))
				if err == nil && os.SameFile(owned, existing) {
					return nil
				}
			}
		}
		return fmt.Errorf("backup artifact conflicts with existing path %q", target)
	})
}

func (s store) writeOutput(source, old string) error {
	if err := s.checkOutput(source, old); err != nil {
		return err
	}
	temporary := filepath.Join(s.root, link)
	return s.walkOutput(source, func(relative, target string, input fs.FileInfo) error {
		if existing, err := os.Lstat(target); err == nil {
			if input.IsDir() || os.SameFile(input, existing) {
				return nil
			}
		}
		if input.IsDir() {
			return os.Mkdir(target, 0o700)
		}
		// The internal tree and the visible artifact share the same file data.
		// Replace each artifact with a rename so readers never see a partial file.
		if err := os.Remove(temporary); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Link(filepath.Join(source, relative), temporary); err != nil {
			return err
		}
		return os.Rename(temporary, target)
	})
}

func (s store) walkOutput(source string, visit func(relative, target string, info fs.FileInfo) error) error {
	output := filepath.Dir(s.root)
	return host.WalkPath(source, func(path string, info fs.FileInfo) error {
		relative, err := filepath.Rel(source, path)
		if err != nil || relative == "." || relative == captureJournal {
			return err
		}
		top, _, _ := strings.Cut(relative, string(filepath.Separator))
		if strings.HasPrefix(top, ".download-") {
			return fmt.Errorf("backup artifact uses reserved path %q", relative)
		}
		switch top {
		case filepath.Base(s.root), repository.SafeguardFile, ".runner-lock", captureJournal:
			return fmt.Errorf("backup artifact uses reserved path %q", relative)
		}
		return visit(relative, filepath.Join(output, relative), info)
	})
}
