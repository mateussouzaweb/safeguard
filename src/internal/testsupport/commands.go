package testsupport

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Reuse the test executable as a stand-in on PATH so tests exercise the real
// subprocess arguments, working directory, and standard streams.
func InstallCommand(t *testing.T, bin, name, mode string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(executable, filepath.Join(bin, name)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAFEGUARD_TEST_"+name, mode)
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
}

func RunCommands(m *testing.M) {
	name := filepath.Base(os.Args[0])
	mode := os.Getenv("SAFEGUARD_TEST_" + name)
	var err error
	switch {
	case name == "docker" && mode != "":
		err = fakeDocker(mode, os.Args[1:])
	case name == "restic" && mode != "":
		err = fakeRestic(mode, os.Args[1:])
	default:
		os.Exit(m.Run())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func appendCommandLog(filename, line string) error {
	f, err := os.OpenFile(filename, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, line)
	return errors.Join(err, f.Close())
}

func fakeRestic(mode string, args []string) error {
	if len(args) < 5 || args[0] != "--repo" || args[2] != "--password-file" {
		return fmt.Errorf("unexpected restic arguments: %q", args)
	}
	repo, command := args[1], args[4]
	if expected := os.Getenv("TEST_EXPECT_PASSWORD"); expected != "" {
		if raw, err := os.ReadFile(args[3]); err != nil || string(raw) != expected+"\n" {
			return errors.New("unexpected restic password")
		}
	}
	if log := os.Getenv("TEST_RESTIC_COMMANDS"); log != "" {
		if err := appendCommandLog(log, strings.Join(args[4:], " ")); err != nil {
			return err
		}
	}
	id := os.Getenv("TEST_SNAPSHOT_ID")
	snapshot := os.Getenv("TEST_SNAPSHOT")
	if mode == "retention" {
		if err := appendCommandLog(os.Getenv("RESTIC_TEST_LOG"), strings.Join(args, " ")); err != nil {
			return err
		}
		id = "abcdef0123456789"
	}
	encoder := json.NewEncoder(os.Stdout)
	switch command {
	case "init":
		if err := os.MkdirAll(repo, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(repo, "config"), nil, 0o600)
	case "snapshots":
		if mode == "retention" {
			return encoder.Encode([]any{})
		}
		var identity string
		tag := slices.Index(args, "--tag")
		if tag >= 0 && tag+1 < len(args) {
			filter, phase, ok := strings.Cut(args[tag+1], ",")
			if ok && phase == "pending" {
				return encoder.Encode([]any{})
			}
			if ok && phase == "complete" {
				identity = filter
			}
		}
		if identity != "" {
			records := []any{map[string]any{
				"id": id, "time": "2026-01-01T00:00:00Z", "tags": []string{identity, "complete"},
				"hostname": "backup-host", "paths": []string{"."},
				"summary": map[string]int{"total_files_processed": 2, "total_bytes_processed": 1024},
			}}
			if olderID := os.Getenv("TEST_OLDER_SNAPSHOT_ID"); olderID != "" {
				records = append([]any{map[string]any{
					"id": olderID, "time": "2026-01-01T01:00:00+02:00", "tags": []string{identity, "complete"},
				}}, records...)
			}
			return encoder.Encode(records)
		}
	case "backup":
		if mode == "runner" {
			if err := os.CopyFS(snapshot, os.DirFS(".")); err != nil {
				return err
			}
		}
		return encoder.Encode(map[string]string{"message_type": "summary", "snapshot_id": id})
	case "restore":
		if len(args) == 8 && args[5] == id && args[6] == "--target" && mode == "runner" {
			return os.CopyFS(args[7], os.DirFS(snapshot))
		}
	case "stats":
		if strings.Join(args[4:], " ") == "stats --json --mode restore-size "+id {
			return encoder.Encode(map[string]int{"total_size": 1024, "total_file_count": 2})
		}
	case "ls":
		if strings.Join(args[4:], " ") == "ls --json "+id {
			_, err := fmt.Fprintln(os.Stdout, `{"struct_type":"snapshot"}
{"struct_type":"node","type":"dir","path":"/artifacts","mode":2147484141,"uid":1000,"gid":1000,"mtime":"2026-01-01T00:00:00Z"}
{"message_type":"node","type":"file","path":"/artifacts/data file","mode":420,"uid":1000,"gid":1000,"size":1024,"mtime":"2026-01-01T00:00:00Z"}`)
			return err
		}
	case "check":
		if os.Getenv("RESTIC_TEST_FAIL") == "yes" {
			return errors.New("test verification failure")
		}
		return nil
	case "tag", "forget":
		return nil
	}
	return fmt.Errorf("unexpected restic arguments: %q", args)
}

func fakeDocker(mode string, args []string) error {
	command := strings.Join(args, " ")
	if command == "info --format {{.ID}}" && mode != "operations" {
		_, err := fmt.Fprintln(os.Stdout, os.Getenv("TEST_DAEMON"))
		return err
	}
	switch mode {
	case "operations":
		return fakeDockerOperations(command)
	case "recovery":
		return fakeDockerRecovery(command)
	default:
		return fmt.Errorf("unexpected Docker arguments: %q", args)
	}
}

func fakeDockerOperations(command string) error {
	if err := appendCommandLog(os.Getenv("TEST_LOG"), command); err != nil {
		return err
	}
	if os.Getenv("TEST_FAIL") == "yes" {
		return errors.New("test Docker failure")
	}
	switch command {
	case "compose stop app", "compose start app", "compose run --rm --no-deps app true":
		return nil
	case "compose cp app:/report -", "compose cp app:/data -", "compose cp app:/data/. -":
		archive := os.Getenv("TEST_VOLUME")
		if command == "compose cp app:/report -" {
			archive = os.Getenv("TEST_FILE")
		}
		if command == "compose cp app:/data/. -" && os.Getenv("TEST_MODE") == "restore" {
			archive = os.Getenv("TEST_EMPTY")
		}
		raw, err := os.ReadFile(archive)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(raw)
		return err
	case "compose cp - app:/data", "compose cp - app:/":
		reader := tar.NewReader(os.Stdin)
		for {
			entry, err := reader.Next()
			if err != nil {
				return fmt.Errorf("missing copied item: %w", err)
			}
			expected := "item"
			if command == "compose cp - app:/" {
				expected = "renamed"
			}
			if strings.TrimPrefix(entry.Name, "./") == expected {
				content, err := io.ReadAll(reader)
				if err != nil || string(content) != "xxxx" {
					return errors.New("wrong archive sent to Docker")
				}
				return nil
			}
		}
	case "compose exec -T app dump":
		_, err := io.WriteString(os.Stdout, "dump")
		return err
	case "compose exec -T app restore":
		return checkCommandInput("dump")
	default:
		return fmt.Errorf("unexpected Docker command: %s", command)
	}
}

func checkCommandInput(expected string) error {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	if string(raw) != expected {
		return fmt.Errorf("expected command input %q, got %q", expected, raw)
	}
	return nil
}
func fakeDockerRecovery(command string) error {
	flag := func(name string) bool { return os.Getenv(name) == "yes" }
	var out string
	switch command {
	case "compose config --format json":
		ports := "[]"
		if flag("TEST_PUBLISHED_PORT") {
			ports = `[{"published":"80"}]`
		}
		out = fmt.Sprintf(`{
			"name":"recovery",
			"services":{"db":{"image":"db:1","ports":%s,"volumes":[{"type":"volume","source":"db-data","target":"/data"}],"networks":{"private":{}}}},
			"volumes":{"db-data":{"name":"db-data","driver":"local"}},
			"networks":{"private":{"internal":true,"external":%t}}
		}`, ports, flag("TEST_EXTERNAL_NETWORK"))
	case "compose ps -aq --no-trunc", "compose ps -aq --no-trunc db":
		out = "container1\n"
	case "image inspect db:1":
		out = `[{"Id":"sha256:old"}]`
		if flag("TEST_CHANGED_IMAGE") {
			out = `[{"Id":"sha256:new"}]`
		}
	case "inspect container1":
		mount, mode := "db-data", "private"
		if flag("TEST_STALE_MOUNT") {
			mount = "other"
		}
		if flag("TEST_CONTAINER_NETWORK") {
			mode = "container:production"
		}
		out = fmt.Sprintf(`[{
			"Image":"sha256:old",
			"Config":{"Labels":{"com.docker.compose.project":"recovery","com.docker.compose.service":"db"}},
			"Mounts":[{"Type":"volume","Destination":"/data","Name":%q,"Driver":"local","RW":true}],
			"HostConfig":{"PortBindings":{},"NetworkMode":%q},
			"NetworkSettings":{"Networks":{"private":{}}}
		}]`, mount, mode)
	case "network inspect private":
		members := `{"container1":{}}`
		if flag("TEST_SHARED_NETWORK") {
			members = `{"container1":{},"other":{}}`
		}
		out = fmt.Sprintf(`[{"Internal":true,"Driver":"bridge","Containers":%s}]`, members)
	case "volume inspect db-data":
		out = `[{"Driver":"local","Options":{}}]`
	case "ps -aq --no-trunc --filter volume=db-data":
		out = "container1\n"
		if flag("TEST_SHARED") {
			out += "other-container\n"
		}
	case "compose exec -T db dump":
		out = "data"
	case "compose exec -T db restore":
		if err := checkCommandInput("data"); err != nil {
			return err
		}
		return appendCommandLog(os.Getenv("TEST_LOG"), "restored")
	default:
		return fmt.Errorf("unexpected Docker command: %s", command)
	}
	_, err := io.WriteString(os.Stdout, out)
	return err
}
