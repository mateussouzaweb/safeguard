package repository

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type passwordTempFile interface {
	io.WriteCloser
	Name() string
}

func (config Config) passwordFile(input io.Reader, prompts io.Writer) (string, func(), error) {
	if config.Type == DirectoryType {
		return "", func() {}, nil
	}
	return PasswordFile(input, prompts, config.Password)
}

func PasswordFile(input io.Reader, prompts io.Writer, configured string) (string, func(), error) {
	return passwordFile(input, prompts, configured, func() (passwordTempFile, error) {
		return os.CreateTemp("", "safeguard-password-")
	})
}

func passwordFile(input io.Reader, prompts io.Writer, configured string, create func() (passwordTempFile, error)) (string, func(), error) {
	if configured == "" {
		if _, err := fmt.Fprint(prompts, "Enter backup repository password: "); err != nil {
			return "", nil, fmt.Errorf("write password prompt: %w", err)
		}
		line, err := bufio.NewReader(input).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", nil, fmt.Errorf("read backup password from stdin: %w", err)
		}
		configured = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if configured == "" || strings.ContainsAny(configured, "\x00\r\n") {
			return "", nil, errors.New("provide a backup password in safeguard.yml or via stdin")
		}
	}
	file, err := create()
	if err != nil {
		return "", nil, err
	}
	filename := file.Name()
	cleanup := func() { _ = os.Remove(filename) }
	if _, err := io.WriteString(file, configured+"\n"); err != nil {
		_ = file.Close()
		cleanup()
		return "", nil, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return filename, cleanup, nil
}
