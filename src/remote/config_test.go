package remote_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/mateussouzaweb/safeguard/src/internal/testsupport"
	"github.com/mateussouzaweb/safeguard/src/remote"
	"github.com/mateussouzaweb/safeguard/src/remote/s3"
	"go.yaml.in/yaml/v3"
)

func TestRemoteIDs(t *testing.T) {
	const first = "- {id: secondary, type: s3, bucket: backups, prefix: second}\n"
	const second = "- {id: primary, type: s3, bucket: backups, prefix: first}\n"
	parse := func(source string) ([]remote.Entry, error) {
		var config yaml.Node
		if err := yaml.Unmarshal([]byte(source), &config); err != nil {
			return nil, err
		}
		return remote.ParseConfig(config.Content[0], map[string]remote.Factory{"s3": s3.ParseConfig})
	}
	remotes, err := parse(first + second)
	if err != nil || len(remotes) != 2 || remotes[0].ID != "secondary" || remotes[1].ID != "primary" {
		t.Fatalf("expected remotes in configuration order: %v, %v", remotes, err)
	}
	_, err = parse(first + first)
	testsupport.RequireError(t, err, `duplicate remote ID "secondary"`)
	_, err = parse(strings.Replace(first, "id: secondary, ", "", 1))
	testsupport.RequireError(t, err, "remote requires a valid id")
}

func TestRemoteProviderComesFromCatalog(t *testing.T) {
	var config yaml.Node
	if err := yaml.Unmarshal([]byte("- {id: archive, type: custom}\n"), &config); err != nil {
		t.Fatal(err)
	}
	node := config.Content[0]
	_, err := remote.ParseConfig(node, nil)
	testsupport.RequireError(t, err, `unsupported type "custom"`)

	backend, err := s3.New(s3.Config{Type: "s3", Bucket: "test-backups", Prefix: "archive"})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := remote.ParseConfig(node, map[string]remote.Factory{
		"custom": func(*yaml.Node) (remote.Remote, error) { return backend, nil },
	})
	if err != nil || len(entries) != 1 || entries[0].Remote != backend {
		t.Fatalf("registered provider not selected: %v, %v", entries, err)
	}
}

func TestRemoteConfigReportsInvalidEntries(t *testing.T) {
	rejected := errors.New("invalid provider settings")
	for _, tc := range []struct{ name, yaml, want string }{
		{"not a sequence", "{}", "remotes must be a list"},
		{"entry not a mapping", "[primary]", "expected a remote provider mapping"},
		{"missing type", "[{id: primary}]", "requires a valid type"},
		{"invalid provider", "[{id: primary, type: fixture}]", "invalid provider settings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(tc.yaml), &doc); err != nil {
				t.Fatal(err)
			}
			_, err := remote.ParseConfig(doc.Content[0], map[string]remote.Factory{"fixture": func(*yaml.Node) (remote.Remote, error) { return nil, rejected }})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("parse error = %v, want %q", err, tc.want)
			}
		})
	}
}
