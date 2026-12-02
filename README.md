# Safeguard

Safeguard perform consistent backup and recovery steps from YAML files.

- Can be used to perform backup and restoration for config files, databases, uploads, logs, etc.
- Each service defines the operations needed to capture and restore its data into consistent steps. 
- It uses Restic under the hood for service-owned backups and recovery.
- It keeps an encrypted Restic repository under each service's `backup/repository/` directory.

For easier usage, the provided Docker image already provides Safeguard and Restic programs inside it. Direct host usage requires Docker Engine, Docker Compose, Restic and Safeguard programs installed on host. 

## Usage

Place `backup.yml` and `restore.yml` files in the project directory.

```bash
cd project/
vim backup.yml
vim restore.yml
```

The following example for `backup.yml` captures a project-local file named `app.conf` to perform backup.

```yaml
# backup.yml
version: 1
settings:
  namespace: production
  host: project
  password: "replace-with-your-repository-password"
  retention: daily-weekly
limitations:
  - Only app.conf is captured.
steps:
  - type: project-file
    path: app.conf
    artifact: app-config
    direction: capture
```

The restore definition for `restore.yml` reads the same `app-config` artifact and writes `app.conf` into the destination project.

```yaml
# restore.yml
version: 1
limitations:
  - Start the service manually after verifying the restored configuration.
steps:
  - type: project-file
    path: app.conf
    artifact: app-config
    direction: restore
```

Service definitions can use these operations:

- `compose-exec`: run a command in an existing service, optionally reading an artifact from `input` or writing stdout to `output`.
- `compose-copy`: capture a directory as a tar artifact or restore it into an empty container directory. Restore requires `requireEmpty: true`.
- `compose-file`: copy a file between a container and an artifact.
- `compose-temp-file`: run an export or import command using a temporary container file, then remove it.
- `compose-run`: run a temporary Compose container during recovery.
- `compose-control`: stop or start a service during recovery.
- `project-file`: capture or restore a project file. Restoration refuses to replace an existing file unless `replace: true` is set.

## Running

Use `safeguard --help` to see the available commands.

```bash
# Run with docker wrapper if necessary
# Otherwise, use binaries from releases
safeguard() {
  docker run --rm -i \
    --mount "type=bind,src=/var/run/docker.sock,dst=/var/run/docker.sock" \
    --mount "type=bind,src=$PWD,dst=$PWD" \
    ghcr.io/mateussouzaweb/safeguard:latest "$@"
}

cd project/
safeguard create "$PWD"
safeguard list "$PWD"
```

For a definition without `settings.password`, supply the password as the first line of stdin:

```bash
safeguard create "$PWD" < /secure/location/safeguard-password
```

Executing `create` will perform the backup setup and writes the identity to `backup/safeguard.json` - keep that file alongside the repository when moving or recovering it. To adopt a repository created by an older version, set `settings.namespace` to the original namespace and run `safeguard list "$PWD"` once. Use the original project directory name and password. The resulting settings preserve the original snapshot identity and three-snapshot retention policy.

Executing `list` returns JSON containing the full snapshot IDs and capture times. On a separate recovery host, make the source project directory, its `backup.yml`, restore definition, `backup/` directory, and the same password available. Prepare an isolated Compose destination using matching container images, then select a snapshot explicitly:

```bash
safeguard restore "$PWD" "$SNAPSHOT_ID" /home/ubuntu/example-service-recovery
```

The recovery host must have a different host identity and Docker daemon ID from the source. If you set `settings.host`, give each host its own name. The destination project must have no published ports, use isolated internal networks, and use project-local writable bind mounts or unshared local Docker volumes. Existing containers and configured images must match the snapshot. Volume-copy recovery requires an empty target volume. Verify independently that the source and destination do not share underlying storage.

Recovery definitions and container image IDs must match those recorded at capture. A failed recovery can leave the isolated destination partially restored or stopped; inspect it before retrying. Safeguard does not automatically bring the recovered project into production.

## Scheduling and storage

Set the retention policy with `settings.retention` in `backup.yml`.

| Value | Completed snapshots kept |
| --- | --- |
| `none` | All snapshots. This is the default for new repositories. |
| `last-three` | The three most recent snapshots. This is the default for adopted legacy repositories. |
| `daily-weekly` | One snapshot per period for the seven most recent days and four most recent weeks that contain backups. |

Safeguard applies retention only after the new snapshot passes verification.

The infrastructure integration runs the same image through a systemd timer. Configure the backup service with enabled participants, a UTC start time, and a secret password. Backup jobs do not stop services. Live volume copies can be inconsistent if files change during capture. Use the `limitations` list to document consistency guarantees and any data the backup excludes.

These repositories reside on the same VM disk as the services. Protect them with independently retained VM snapshots or another separate copy. Monitor job failures and backup freshness independently, and rehearse recovery before relying on the backups.

## Development

Use Go to test and build the runner. Generated builds will be available in `bin/` folder:

```bash
go test ./...
go build -o bin/safeguard ./cmd/safeguard
go run build.go
docker build -t safeguard:local .
```
