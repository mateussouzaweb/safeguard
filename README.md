# Safeguard

Safeguard runs service-owned backup and recovery definitions using Docker Compose and restic. It keeps an encrypted restic repository under each service's `backup/repository/` directory and retains the three most recent verified snapshots.

The runtime image is `ghcr.io/mateussouzaweb/safeguard:latest`. The host needs Docker with access to the service containers. The image contains the Safeguard Go binary, Docker Compose, and restic. To use a Linux release binary directly, install Docker Compose and restic on the host and set the same backup environment variables.

## Prepare a service

Place `backup.yml` and `recovery.yml` in the service's Compose project directory. Both files use `version: 1`, a `limitations` list, and ordered `steps`. The runner validates both files before capture. Service definitions can use these operations:

- `compose-exec`: run a command in an existing service, optionally reading an artifact from `input` or writing stdout to `output`.
- `compose-copy`: capture a directory as a tar artifact or restore it into an empty container directory. Restore requires `requireEmpty: true`.
- `compose-file`: copy a file between a container and an artifact.
- `compose-temp-file`: run an export or import command using a temporary container file, then remove it.
- `compose-run`: run a temporary Compose container during recovery.
- `compose-control`: stop or start a service during recovery.
- `project-file`: capture or restore a project file. Restoration refuses to replace an existing file unless `replace: true` is set.

Artifact and project paths must be relative and cannot contain `..`. Commands are argument arrays. Keep credentials in the service's existing secret configuration, not in these definitions.

## Run manually

Use `safeguard --help` to see the available commands and `safeguard --version` to print the build version. Local builds report `dev` by default.

Create a protected file containing the restic password, and keep an independently recoverable copy. Set the variables below to match the host. `project_root` must contain both the source project and any recovery destination; mount it at the same absolute path inside the container so Docker Compose can resolve bind mounts.

```bash
project_root=/home/ubuntu
project_dir=/home/ubuntu/minio
password_file=/secure/location/safeguard-password
namespace=routineone-production

safeguard() {
    docker run --rm \
        --mount type=bind,src=/var/run/docker.sock,dst=/var/run/docker.sock \
        --mount type=bind,src=/etc/machine-id,dst=/run/host-machine-id,readonly \
        --mount "type=bind,src=$project_root,dst=$project_root" \
        --mount "type=bind,src=$password_file,dst=/run/backup-password,readonly" \
        --env "BACKUP_NAMESPACE=$namespace" \
        --env BACKUP_PASSWORD_FILE=/run/backup-password \
        --env BACKUP_HOST_ID_FILE=/run/host-machine-id \
        ghcr.io/mateussouzaweb/safeguard:latest "$@"
}

safeguard create "$project_dir"
safeguard list "$project_dir"
```

`list` returns JSON containing the full snapshot IDs and capture times. On a separate recovery host, make the source project directory, its recovery definition, its `backup/` directory, and the same password available. Prepare an isolated Compose destination using matching container images, then select a snapshot explicitly:

```bash
safeguard restore "$project_dir" SNAPSHOT_ID /home/ubuntu/minio-recovery
```

The recovery host must have a different machine ID and Docker daemon ID from the source. The destination project must have no published ports, use isolated internal networks, and use project-local writable bind mounts or unshared local Docker volumes. Existing containers and configured images must match the snapshot. Volume-copy recovery requires an empty target volume. Verify independently that the source and destination do not share underlying storage.

Recovery definitions and container image IDs must match those recorded at capture. A failed recovery can leave the isolated destination partially restored or stopped; inspect it before retrying. Safeguard does not automatically bring the recovered project into production.

## Scheduling and storage

The infrastructure integration runs the same image through a systemd timer. Configure the backup service with enabled participants, a UTC start time, and a secret password. Backup jobs do not stop services. MinIO and Traefik volume copies are taken live and can be inconsistent if files change during capture. The MongoDB dump can reflect writes from different points in time; RabbitMQ queued messages are excluded.

These repositories reside on the same VM disk as the services. Protect them with independently retained VM snapshots or another separate copy. Monitor job failures and backup freshness independently, and rehearse recovery before relying on the backups.

## Development

From this directory, use Go 1.24 or later to test and build the runner:

```bash
go test ./...
go build -o bin/safeguard ./cmd/safeguard
go run build.go
docker build -t safeguard:local .
```

`go run build.go` builds Linux amd64 and arm64 binaries in `bin/` for the GitHub release workflow. The Docker workflow builds the image for those same architectures.
