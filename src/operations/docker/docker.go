package docker

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"

	"github.com/mateussouzaweb/safeguard/src/operations/host"
)

func Exec(project, service string, command []string, input, output string) error {
	args := append([]string{"exec", "-T", service}, command...)
	return runCompose(project, args, input, output)
}

func Service(project, action, service string) error {
	return runCompose(project, []string{action, service}, "", "")
}

func Run(project, service string, options, command []string) error {
	args := append([]string{"run", "--rm", "--no-deps"}, options...)
	args = append(args, service)
	return runCompose(project, append(args, command...), "", "")
}

func Transfer(project, service, containerPath, artifact, mode string, compressed bool) error {
	stage, err := os.MkdirTemp("", "safeguard-compose-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	extraction := filepath.Join(stage, "extracted")
	if err := os.Mkdir(extraction, 0o700); err != nil {
		return err
	}

	container := service + ":" + containerPath
	archive := filepath.Join(stage, "transfer.tar")
	if mode == "capture" {
		if err := runCompose(project, []string{"cp", container, "-"}, "", archive); err != nil {
			return err
		}
		source, err := host.ExtractArchive(project, archive, extraction, false)
		if err != nil {
			return err
		}
		if compressed {
			return host.TransferCompressed(project, source, artifact, "capture")
		}
		return host.CopyPath(source, artifact)
	}

	source := artifact
	if compressed {
		source, err = host.ExtractArchive(project, artifact, extraction, true)
		if err != nil {
			return err
		}
	}
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		filename := path.Base(containerPath)
		payload := filepath.Join(stage, "payload.tar")
		files := filepath.Join(stage, "files")
		if err := os.Mkdir(files, 0o700); err != nil {
			return err
		}
		if err := host.CopyPath(source, filepath.Join(files, filename)); err != nil {
			return err
		}
		if err := host.Run(project, []string{"tar", "-cf", "-", "-C", files, "./" + filename}, "", payload); err != nil {
			return err
		}
		return runCompose(project, []string{"cp", "-", service + ":" + path.Dir(containerPath)}, payload, "")
	}

	if err := runCompose(project, []string{"cp", container + "/.", "-"}, "", archive); err != nil {
		return err
	}
	if err := host.CheckArchive(archive, true, false); err != nil {
		return err
	}
	payload := filepath.Join(stage, "payload.tar")
	if err := host.Run(project, []string{"tar", "-cf", "-", "-C", source, "."}, "", payload); err != nil {
		return err
	}
	if err := host.CheckArchive(payload, false, false); err != nil {
		return err
	}
	return runCompose(project, []string{"cp", "-", container}, payload, "")
}

func runCompose(project string, args []string, input, output string) error {
	cmd := exec.Command("docker", append([]string{"compose"}, args...)...)
	cmd.Dir = project
	if err := host.RunCommand(cmd, input, output); err != nil {
		return fmt.Errorf("Docker Compose %s failed (%w); check the service and Docker logs", args[0], err)
	}
	return nil
}
