package cli

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/remote/s3"
)

func TestProjectCredentialEnvironment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SAFEGUARD_TEST_ACCESS", "process-access")
	t.Setenv("SAFEGUARD_TEST_PASSWORD", "process-password")
	testsupport.WriteFile(t, filepath.Join(root, ".env"), "SAFEGUARD_TEST_ACCESS=file-access\nSAFEGUARD_TEST_SECRET='secret: # has spaces'\n")
	testsupport.WriteFile(t, filepath.Join(root, "safeguard.yml"), `
version: 1
repository:
  path: backups
  type: restic
  namespace: example
  retention: all
  password: '${SAFEGUARD_TEST_PASSWORD}-$${literal}'
backup: {limitations: [], steps: [{id: data, action: copy, path: source.txt, artifact: data, direction: capture}]}
restore: {limitations: [], steps: [{id: data, action: copy, path: recovered.txt, artifact: data, direction: restore}]}
remotes:
  - id: primary
    type: s3
    bucket: test-bucket
    prefix: test
    accessKey: ${SAFEGUARD_TEST_ACCESS}
    secretKey: ${SAFEGUARD_TEST_SECRET}
`)
	cfg, err := readProjectConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	remote := cfg.Remotes[0].Remote.(*s3.Remote)
	if cfg.Repository.Password != "process-password-${literal}" || remote.AccessKey != "process-access" || remote.SecretKey != "secret: # has spaces" {
		t.Fatal("unexpected resolved credentials")
	}
	t.Setenv("SAFEGUARD_TEST_SECRET", "")
	_, err = readProjectConfig(root)
	testsupport.RequireError(t, err, "secretKey requires a nonempty environment variable SAFEGUARD_TEST_SECRET")
}

func TestConfigurationDocumentValidation(t *testing.T) {
	const base = "version: 1.0\nrepository: {type: borg, namespace: example, retention: all, path: backups}\n" +
		"backup: {limitations: [], steps: [{id: data, action: copy, path: source.txt, artifact: data, direction: capture}]}\n" +
		"restore: {limitations: [], steps: [{id: data, action: copy, path: recovered.txt, artifact: data, direction: restore}]}\n"
	for _, tc := range []struct{ name, source, wantError string }{
		{"registered providers", base + "remotes: [{id: disk, type: disk, path: '/mnt/backup'}]", ""},
		{"missing repository type", strings.Replace(base, "type: borg, ", "", 1), "repository.type is required"},
		{"quoted version", strings.Replace(base, "1.0", "'1'", 1), "invalid safeguard.yml"},
		{"unsupported version", strings.Replace(base, "1.0", "2", 1), "invalid safeguard.yml"},
		{"duplicate key", base + "version: 1\n", "invalid safeguard.yml"},
		{"unknown key", base + "extra: true\n", "invalid safeguard.yml"},
		{"multiple documents", base + "---\n{}", "invalid safeguard.yml"},
		{"restore uses capture direction", strings.Replace(base, "direction: restore", "direction: capture", 1), "restore:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseConfiguration(tc.source, func(string) (string, bool) { return "", false })
			if tc.wantError != "" {
				testsupport.RequireError(t, err, tc.wantError)
				return
			}
			if err != nil || got.Repository.Type != "borg" || len(got.Backup.Steps) != 1 || len(got.Restore.Steps) != 1 ||
				len(got.Remotes) != 1 || got.Remotes[0].ID != "disk" || got.Remotes[0].Remote == nil {
				t.Fatalf("config = %+v (%v)", got, err)
			}
		})
	}
}

func TestRunReportsInvalidProjectConfiguration(t *testing.T) {
	root := t.TempDir()
	testsupport.RequireError(t, Run([]string{"list", "--project", filepath.Join(root, "missing")}, io.Discard), "no such file")
	testsupport.RequireError(t, Run([]string{"list", "--project", root}, io.Discard), "safeguard.yml")

	const backup = "backup: {limitations: [], steps: [{id: data, action: copy, path: source.txt, artifact: data, direction: capture}]}\n"
	const restore = "restore: {limitations: [], steps: [{id: data, action: copy, path: recovered.txt, artifact: data, direction: restore}]}\n"
	for _, tc := range []struct{ name, source, want string }{
		{"missing repository", "version: 1\n", "repository is required"},
		{"invalid backup", "version: 1\nrepository: {type: restic, namespace: example, retention: all, path: backups}\nbackup: null\n", "backup:"},
		{"invalid remote", "version: 1\nrepository: {type: restic, namespace: example, retention: all, path: backups}\n" + backup + restore + "remotes: {}", "remotes must be a list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testsupport.WriteFile(t, filepath.Join(root, "safeguard.yml"), tc.source)
			testsupport.RequireError(t, Run([]string{"list", "--project", root}, io.Discard), tc.want)
		})
	}
}
