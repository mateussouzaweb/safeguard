# Safeguard

Safeguard helps you define what a project needs to preserve and how to restore it. Safeguard makes those steps repeatable, verifies each backup, and lets you restore a snapshot you choose.

Safeguard runs the backup steps you define in `safeguard.yml` and stores snapshots in an encrypted Restic or BorgBackup repository, or keeps one backup as ordinary files in directory mode. It can mirror the repository to S3-compatible storage with rclone or to a filesystem directory with rsync. Restore from the local backup or download a copy from a mirror first. Restore runs the steps configured in the restore project.

## Get started

- **Docker.** Use the Safeguard container image, which bundles the backup and sync tools. [Docker setup](#docker-usage)
- **Native Linux.** Install Safeguard and the repository tool you plan to use, Restic or BorgBackup. Add rclone for S3-compatible mirrors or rsync for disk mirrors. Steps that interact with Compose services require Docker Engine and the Compose plugin.

## Usage

### Configure the project

Create `safeguard.yml` in your project directory. This example backs up and restores `app.conf` and mirrors the encrypted repository to an S3-compatible bucket.

```yaml
version: 1
repository:
  path: ./backup
  type: restic
  namespace: production
  password: password
  retention: daily-weekly
remotes:
  - id: primary
    type: s3
    bucket: my-backups
    prefix: production/my-app
    region: us-east-1
    endpoint: https://s3.example.com
    accessKey: access-key
    secretKey: secret-key
backup:
  limitations:
    - Only app.conf is captured.
  steps:
    - id: capture-app-config
      context: host
      action: copy
      path: app.conf
      artifact: app-config
      direction: capture
restore:
  limitations:
    - Only app.conf is restored.
  steps:
    - id: restore-app-config
      context: host
      action: copy
      path: app.conf
      artifact: app-config
      direction: restore
```

See the [configuration reference](SPECIFICATION.md) for fields and supported actions, and the [sample configuration](samples/safeguard.yml) for more examples.

### Back up and inspect a snapshot

Run the commands from the project directory or pass `--project <path>`.

```bash
# Enter the project directory
cd /path/to/project

# Create and verify a backup snapshot
safeguard backup

# List completed snapshots and their IDs
safeguard list

# Show metadata, restore statistics, and files for a completed snapshot
safeguard inspect --snapshot "$SNAPSHOT_ID"
```

### Restore a snapshot

Use a snapshot ID from `safeguard list`.

```bash
# Restore into a separate directory
safeguard restore --snapshot "$SNAPSHOT_ID" --destination /path/to/restore-project
```

Omit `--destination` to restore into the project directory. An in-place restore can overwrite files or change live services, and an interrupted restore can leave partial changes. For a separate Compose destination, use an isolated project (give it its own volumes and networks, keep bind mounts inside the restore directory, and avoid publishing ports or using host networking).

Confirm the restore, then reply `yes` to run a step, `skip` to omit it, or `no` to cancel the restore. All prompts are answered before execution begins.

## Sync and Restore

### Sync remote mirrors

After a local backup passes verification and retention completes, Safeguard mirrors the encrypted repository and `safeguard.json` to every configured remote. It attempts all remotes and reports each failed upload while keeping the local snapshot available. Run `safeguard sync` to verify the local repository and retry the uploads without capturing new data.

### Restore from a remote

To restore on a replacement host, keep a separate copy of `safeguard.yml` and the repository password. Put the configuration in a restore project and run:

```bash
safeguard download --project /path/to/restore-project --remote primary
safeguard list --project /path/to/restore-project
safeguard restore --project /path/to/restore-project --snapshot "$SNAPSHOT_ID"
```

`download` selects the sole configured remote automatically. With multiple remotes, pass `--remote <id>`. For S3, it can use read-only credentials with list and read access. It verifies the downloaded repository with the repository password before installing it, and requires the configured backup directory to have no existing `repository/`. The downloaded `safeguard.json` preserves the original identity even if the restore project has a different directory name.

### Command flags

| Command flag | Applies to | Description |
| --- | --- | --- |
| `--project` | All commands | Project directory. Defaults to the current directory. |
| `--remote` | `download` | Remote ID. Required when multiple remotes are configured. |
| `--snapshot` | `inspect`, `restore` | Snapshot ID. Optional for directory mode, which defaults to `current`. |

## Scheduling

See [scheduling Safeguard backups](SCHEDULING.md) for systemd and cron examples.

## Docker Usage

Use the `compose.yml` below to run Safeguard for projects under a shared parent directory. Keep each project's configuration and backup repository in its own directory.

```yaml
services:
  safeguard:
    image: ghcr.io/mateussouzaweb/safeguard:latest
    init: true
    entrypoint: ["/bin/sleep", "infinity"]
    restart: unless-stopped
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - /srv/projects:/srv/projects
```

```bash
# Start the Safeguard container
cd /path/to/safeguard
docker compose up -d

# Back up each project
docker compose exec safeguard backup --project /srv/projects/app-one
docker compose exec safeguard backup --project /srv/projects/app-two

# List snapshots and restore one into the first project
docker compose exec safeguard list --project /srv/projects/app-one
docker compose exec safeguard restore --project /srv/projects/app-one --snapshot "$SNAPSHOT_ID"
```

Add a bind mount and pass `--destination` to restore into a separate directory.

See [scheduling Docker backups](SCHEDULING.md#scheduling-with-docker) to run backups automatically.

## Development

Use Go to test the project and build binaries in `bin/`.

```bash
# Run all Go tests
go test ./...

# Build the local Safeguard binary
go build -o bin/safeguard ./cmd/safeguard

# Build Linux release binaries
go run build.go

# Build and tag the local Docker image
docker build -t safeguard:local .
```
