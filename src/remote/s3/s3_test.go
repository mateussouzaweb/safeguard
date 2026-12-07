package s3

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/repository"
	"go.yaml.in/yaml/v3"
)

func TestParseS3Config(t *testing.T) {
	for _, tc := range []struct{ name, fields, wantError string }{
		{"valid", "bucket: valid-bucket\nprefix: tenant/backups\nendpoint: https://example.test:9000\nregion: test-region\nprofile: example", ""},
		{"unknown field", "extra: setting", "invalid remote"},
		{"wrong scalar", "bucket: 123", "invalid remote.bucket"},
		{"incomplete credentials", "accessKey: example", "remote.accessKey and remote.secretKey must be provided together"},
		{"whitespace", "region: ' extra '", "invalid remote.region"},
		{"bad bucket", "bucket: Invalid", "remote.bucket"},
		{"missing prefix", "bucket: valid-bucket", "remote.prefix"},
		{"parent prefix", "bucket: valid-bucket\nprefix: a/../b", "remote.prefix"},
		{"absolute prefix", "bucket: valid-bucket\nprefix: /backup", "remote.prefix"},
		{"invalid prefix characters", "bucket: valid-bucket\nprefix: 'wild*'", "remote.prefix"},
		{"credentials in endpoint", "bucket: valid-bucket\nprefix: backup\nendpoint: https://secret@example.test", "remote.endpoint"},
		{"query in endpoint", "bucket: valid-bucket\nprefix: backup\nendpoint: https://example.test?debug=1", "remote.endpoint"},
		{"wrong endpoint scheme", "bucket: valid-bucket\nprefix: backup\nendpoint: ftp://example.test", "remote.endpoint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte("id: primary\ntype: s3\n"+tc.fields), &doc); err != nil {
				t.Fatal(err)
			}
			got, err := ParseConfig(doc.Content[0])
			if tc.wantError != "" {
				testsupport.RequireError(t, err, tc.wantError)
				return
			}
			want := Config{Type: "s3", Bucket: "valid-bucket", Prefix: "tenant/backups", Endpoint: "https://example.test:9000", Region: "test-region", Profile: "example"}
			if r, ok := got.(*Remote); err != nil || !ok || r.Config != want {
				t.Fatalf("config: %+v (%v)", got, err)
			}
		})
	}
}

func TestS3TransferCommand(t *testing.T) {
	root := t.TempDir()
	script := `#!/bin/sh
printf '%s\n' "${RCLONE_CONFIG-unset}" "$AWS_PROFILE" "${RCLONE_S3_ACCESS_KEY_ID-unset}" "${RCLONE_S3_SECRET_ACCESS_KEY-unset}" "$@" > "$SAFEGUARD_TEST_ARGS"
printf '%s\n' 'rclone output'
exit "$SAFEGUARD_TEST_EXIT"
`
	if err := os.WriteFile(filepath.Join(root, "rclone"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "args")
	t.Setenv("PATH", root)
	t.Setenv("SAFEGUARD_TEST_ARGS", log)
	t.Setenv("RCLONE_CONFIG", "ignore-this")
	t.Setenv("RCLONE_S3_ACCESS_KEY_ID", "ignore-this")
	t.Setenv("AWS_PROFILE", "ambient")
	mirror := repository.Mirror{Root: "/local backup", Files: []string{"safeguard.json"}, Directories: []string{"repository"}, ExcludedFiles: []string{"repository/lock"}, ExcludedDirectories: []string{"repository/cache"}}
	for _, tc := range []struct {
		name, endpoint, provider, profile, exit string
		download                                bool
	}{
		{"upload", "https://s3.example.test", "Other", "configured", "0", false},
		{"download", "", "AWS", "", "0", true},
		{"explicit credentials", "", "AWS", "ignored-profile", "0", false},
		{"failure", "", "AWS", "", "7", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SAFEGUARD_TEST_EXIT", tc.exit)
			remote := Remote{Config{Type: "s3", Bucket: "valid-bucket", Prefix: "tenant/backup", Endpoint: tc.endpoint, Region: "region", Profile: tc.profile}}
			var output bytes.Buffer
			uri := ":s3:valid-bucket/tenant/backup"
			want := []string{"unset", "ambient", "unset", "unset"}
			envAuth := "--s3-env-auth"
			if tc.name == "explicit credentials" {
				remote.AccessKey, remote.SecretKey = "test-access", "test-secret"
				want[2], want[3] = remote.AccessKey, remote.SecretKey
				envAuth = "--s3-env-auth=false"
			}
			action := "sync"
			var err error
			if tc.download {
				action = "download"
				want = append(want, "copy", uri, mirror.Root)
				err = remote.Download(mirror, &output)
			} else {
				want = append(want, "sync", mirror.Root, uri, "--delete-after")
				err = remote.Upload(mirror, &output)
			}
			want = append(want, "--config", os.DevNull,
				"--filter", "- /repository/lock", "--filter", "- /repository/cache/**",
				"--filter", "+ /repository/**", "--filter", "+ /safeguard.json", "--filter", "- **",
				"--s3-provider", tc.provider, envAuth, "--s3-no-check-bucket", "--s3-region", "region", "--s3-endpoint", tc.endpoint)
			if tc.profile != "" && remote.AccessKey == "" {
				want = append(want, "--s3-profile", tc.profile)
			}
			raw, readErr := os.ReadFile(log)
			if got := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"); readErr != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("rclone args: %q (%v), want %q", got, readErr, want)
			}
			if tc.exit != "0" {
				testsupport.RequireError(t, err, "S3 "+action+" failed")
			} else if err != nil {
				t.Fatal(err)
			}
			completed := strings.Contains(output.String(), "transfer completed")
			if completed != (tc.exit == "0") || !strings.Contains(output.String(), "rclone output") {
				t.Fatalf("unexpected log: %s", &output)
			}
		})
	}
}

func TestS3RejectsAnotherRemoteType(t *testing.T) {
	_, err := New(Config{Type: "disk", Bucket: "valid-bucket", Prefix: "backup"})
	testsupport.RequireError(t, err, "remote.type must be s3")
}
