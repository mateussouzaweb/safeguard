# Safeguard

Safeguard perform consistent backup and recovery steps from YAML files.

- Can be used to perform backup and restoration for config files, databases, uploads, logs, etc.
- Each service defines the operations needed to capture and restore its data into consistent steps. 
- It uses Restic under the hood for service-owned backups and recovery.
- It keeps an encrypted Restic repository under each service's `backup/repository/` directory.

Install Safeguard and Restic to run directly on Linux. Install Docker Engine and Docker Compose. The Safeguard container image bundles Restic and the Docker and Compose clients.

## Usage

Create `backup.yml` and `recovery.yml` files in your project directory. This example backs up and restores `app.conf`.

```yaml
# backup.yml
version: 1
settings:
  namespace: production
  password: "replace-with-your-repository-password"
  retention: daily-weekly
limitations:
  - Only app.conf is captured.
steps:
  - id: capture-app-config
    context: host
    action: copy
    path: app.conf
    artifact: app-config
    direction: capture
```

```yaml
# recovery.yml
version: 1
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

Run these commands from the project directory, or use `--project <path>`.

```bash
# Enter the project directory
cd /path/to/project

# Create and verify a backup snapshot
safeguard backup

# List completed snapshots and their IDs
safeguard list

# Restore the selected snapshot into a separate directory
safeguard restore --snapshot "$SNAPSHOT_ID" --destination /path/to/recovery-project
```

Set `settings.password` or supply the password as the first line of stdin.

Omit `--destination` to restore into the project directory. In-place recovery can overwrite files or change live services, and an interrupted restore can leave partial changes. For a separate Compose destination, use an isolated project with matching images. Confirm recovery and each step at the terminal.

If using the Docker image, mount the project and destination and set the container working directory to the project. Mount the Docker socket for Compose and use `-it` for recovery.

## Specifications

### Configuration

Both YAML files use `version: 1`. Set `namespace`, `password`, and `retention` under `settings` in `backup.yml`. Keep the contents of `recovery.yml` consistent with the snapshot you restore.

### Actions

Each step needs a unique `id` within its file. The default context is `host`. Compose and systemd steps require a `service`.

| Context | Action | Fields and behavior |
| --- | --- | --- |
| `host`, `compose` | `exec` | Run a `command` argument list in the project directory or in an existing Compose container. Use `input` for stdin and `output` to capture stdout as artifacts. |
| `compose` | `run` | Run a `command` argument list in a temporary container. Use the optional `options` list for Compose run flags. |
| `host`, `compose` | `copy` | Transfer a regular file or directory between `path` and a raw `artifact`. Set `direction` to `capture` or `restore`. |
| `host`, `compose` | `compress` | Transfer a regular file or directory between `path` and a gzip-compressed tar `artifact`. Set `direction` to `capture` or `restore`. |
| `systemd`, `compose` | `start`, `stop` | Start or stop the named `service`. |

### Retention and storage

Set `settings.retention` in `backup.yml`.

| Policy | Snapshots kept |
| --- | --- |
| `none` | All snapshots (default). |
| `last-three` | The three most recent snapshots. |
| `daily-weekly` | The latest snapshot per day for seven days and per week for four weeks with backups. |

Keep a separate copy of `backup/`, including `backup/safeguard.json`.

## Scheduling

Systemd is the recommended scheduler for Safeguard backups. The service and timer below run a daily backup. Replace the example user and paths, and give that user access to the project, password file, and any services in the backup definition.

Save as `/etc/systemd/system/safeguard-backup.service`:

```ini
[Unit]
Description=Safeguard project backup

[Service]
Type=oneshot
User=ubuntu
ExecStart=/usr/local/bin/safeguard backup --project /path/to/project
StandardInput=file:/secure/location/safeguard-password
```

Save as `/etc/systemd/system/safeguard-backup.timer`:

```ini
[Unit]
Description=Run the Safeguard backup daily

[Timer]
OnCalendar=*-*-* 02:00:00
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
# Reload the unit files
sudo systemctl daemon-reload

# Enable and start the timer
sudo systemctl enable --now safeguard-backup.timer

# View backup logs
sudo journalctl -u safeguard-backup.service
```

As an alternative, add this entry to the backup user's crontab:

```cron
# Back up the project daily at 02:00.
0 2 * * * /usr/local/bin/safeguard backup --project /path/to/project < /secure/location/safeguard-password
```

Ensure Restic is on the job's `PATH`. If `settings.password` is set in `backup.yml`, omit the `StandardInput` line or the cron input redirection.

## Development

Use Go to test and build the runner. Generated builds will be available in `bin/` folder:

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
