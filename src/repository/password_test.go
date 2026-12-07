package repository

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
)

type brokenPasswordStream struct{ err error }

func (s brokenPasswordStream) Read([]byte) (int, error)  { return 0, s.err }
func (s brokenPasswordStream) Write([]byte) (int, error) { return 0, s.err }

type failingPasswordFile struct {
	file               *os.File
	writeErr, closeErr error
	closed             bool
}

func (f *failingPasswordFile) Name() string { return f.file.Name() }

func (f *failingPasswordFile) Write(data []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return f.file.Write(data)
}

func (f *failingPasswordFile) Close() error {
	f.closed = true
	return errors.Join(f.file.Close(), f.closeErr)
}

func TestPasswordFileIOErrors(t *testing.T) {
	failure := errors.New("input/output failure")
	broken := brokenPasswordStream{failure}
	for _, tc := range []struct {
		name, want string
		input      io.Reader
		prompts    io.Writer
	}{
		{"prompt", "write password prompt", strings.NewReader("password"), broken},
		{"input", "read backup password", broken, io.Discard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, cleanup, err := PasswordFile(tc.input, tc.prompts, "")
			if path != "" || cleanup != nil || !errors.Is(err, failure) {
				t.Fatalf("PasswordFile = %q, cleanup=%t, %v", path, cleanup != nil, err)
			}
			testsupport.RequireError(t, err, tc.want)
		})
	}

	for _, phase := range []string{"create", "write", "close"} {
		t.Run(phase, func(t *testing.T) {
			var file *failingPasswordFile
			create := func() (passwordTempFile, error) {
				if phase == "create" {
					return nil, failure
				}
				temp, err := os.CreateTemp(t.TempDir(), "password-")
				if err != nil {
					t.Fatal(err)
				}
				file = &failingPasswordFile{file: temp}
				if phase == "write" {
					file.writeErr = failure
				} else {
					file.closeErr = failure
				}
				return file, nil
			}
			path, cleanup, err := passwordFile(nil, io.Discard, "password", create)
			if path != "" || cleanup != nil || !errors.Is(err, failure) {
				t.Fatalf("passwordFile = %q, cleanup=%t, %v", path, cleanup != nil, err)
			}
			if file != nil {
				if !file.closed {
					t.Fatal("password file was not closed")
				}
				testsupport.RequireMissing(t, file.file.Name())
			}
		})
	}
}
