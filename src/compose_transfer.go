package safeguard

import (
	"os"
	"path"
	"path/filepath"
)

func transferCompose(s step, project, artifact, mode string) error {
	stage, err := os.MkdirTemp("", "safeguard-compose-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	extraction := filepath.Join(stage, "extracted")
	if err := os.Mkdir(extraction, 0o700); err != nil {
		return err
	}

	container := s.Service + ":" + s.Path
	archive := filepath.Join(stage, "transfer.tar")
	if mode == "capture" {
		if err := runCompose(project, []string{"cp", container, "-"}, "", archive); err != nil {
			return err
		}
		source, err := extractArchive(project, archive, extraction, false)
		if err != nil {
			return err
		}
		if s.Action == "compress" {
			return transferCompressed(project, source, artifact, "capture")
		}
		return copyHostPath(source, artifact)
	}

	source := artifact
	if s.Action == "compress" {
		source, err = extractArchive(project, artifact, extraction, true)
		if err != nil {
			return err
		}
	}
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		filename := path.Base(s.Path)
		payload := filepath.Join(stage, "payload.tar")
		files := filepath.Join(stage, "files")
		if err := os.Mkdir(files, 0o700); err != nil {
			return err
		}
		if err := copyHostPath(source, filepath.Join(files, filename)); err != nil {
			return err
		}
		if err := runHost(project, []string{"tar", "-cf", "-", "-C", files, "./" + filename}, "", payload); err != nil {
			return err
		}
		return runCompose(project, []string{"cp", "-", s.Service + ":" + path.Dir(s.Path)}, payload, "")
	}

	if err := runCompose(project, []string{"cp", container + "/.", "-"}, "", archive); err != nil {
		return err
	}
	if err := checkArchive(archive, true, false); err != nil {
		return err
	}
	payload := filepath.Join(stage, "payload.tar")
	if err := runHost(project, []string{"tar", "-cf", "-", "-C", source, "."}, "", payload); err != nil {
		return err
	}
	if err := checkArchive(payload, false, false); err != nil {
		return err
	}
	return runCompose(project, []string{"cp", "-", container}, payload, "")
}
