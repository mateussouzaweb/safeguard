# Safeguard Specification

## Configuration

`safeguard.yml` defines one backup and restore project.

| Field | Required | Description |
| --- | --- | --- |
| `version` | Yes | Numeric configuration version. Use `1`. |
| `repository` | Yes | [Local repository settings](#repository). |
| `backup` | Yes | [Job](#backup-and-restore-jobs) that captures data. |
| `restore` | Yes | [Job](#backup-and-restore-jobs) that restores data. |
| `remotes` | No | [Off-site storage](#off-site-storage) destinations. |

## Repository

| Field | Required | Description |
| --- | --- | --- |
| `type` | Yes | Select `restic`, `borg`, or `directory` explicitly. |
| `path` | Yes | Local backup directory, such as `./backup`. Relative paths are resolved from the project directory. |
| `namespace` | Yes | Repository namespace. Use letters, digits, dots, underscores, and hyphens. |
| `password` | No | Password for Restic or Borg. If omitted, supply it on the first line of stdin. Accepts [environment references](#credential-references). |
| `retention` | Yes | Use `none` for directory mode or a [snapshot retention policy](#retention-and-storage) for Borg and Restic. |

```yaml
repository:
  type: restic
  path: ./backup
  namespace: production
  password: "${REPOSITORY_PASSWORD}"
  retention: last-three
```

With the `borg` provider, Safeguard creates an encrypted `repokey-blake2` repository. Use an empty backup location when changing providers. Keep the same `repository.type` in the restore project that you use for `download` and `restore`. [Borg repository encryption](https://borgbackup.readthedocs.io/en/stable/usage/init.html)

## Retention and Storage

Set `repository.retention` in `safeguard.yml`.

| Policy | Snapshots kept |
| --- | --- |
| `all` | All snapshots. |
| `last-three` | The three most recent snapshots. |
| `daily-weekly` | Seven daily and four weekly retention slots. Borg applies its native pruning rules. |

## Backup and Restore Jobs

The `backup` and `restore` sections use the same fields. Restore uses the steps configured in the restore project.

| Field | Required | Description |
| --- | --- | --- |
| `limitations` | Yes | List of strings describing job limitations. Use `[]` when there are none. |
| `steps` | Yes | Nonempty list of [actions](#actions) in execution order. |

This backup and restore pair uses the same artifact name to copy a file out of and back into the project:

```yaml
backup:
  limitations: []
  steps:
    - id: capture-config
      action: copy
      path: app.conf
      artifact: app-config
      direction: capture
restore:
  limitations: []
  steps:
    - id: restore-config
      action: copy
      path: app.conf
      artifact: app-config
      direction: restore
```

## Actions

| Field | Required | Description |
| --- | --- | --- |
| `id` | Yes | Step identifier, unique within the job. |
| `context` | No | `host` (default), `compose`, or `systemd`. |
| `action` | Yes | Action supported by the selected context. |
| `service` | Compose and systemd | Service on which the step operates. |
| `command` | For `exec` and `run` | Command and arguments as a list of strings. |
| `input` | No, for `exec` | Artifact to pass to the command on stdin. |
| `output` | No, for `exec` | Artifact in which to capture stdout. |
| `options` | No, for `run` | List of Compose run flags. |
| `path` | For `copy` and `compress` | Project-relative host path or absolute container path. |
| `artifact` | For `copy` and `compress` | Artifact to capture or restore. |
| `direction` | For `copy` and `compress` | `capture` in a backup job and `restore` in a restore job. |
| `replace` | No, for host `copy` restores | Boolean that allows replacement of the destination. |

| Context | Action | Behavior |
| --- | --- | --- |
| `host`, `compose` | `exec` | Run a `command` argument list in the project directory or in an existing Compose container. |
| `compose` | `run` | Run a `command` argument list in a temporary container. |
| `host`, `compose` | `copy` | Transfer a regular file or directory between `path` and a raw `artifact`. |
| `host`, `compose` | `compress` | Transfer a regular file or directory between `path` and a gzip-compressed tar `artifact`. |
| `systemd`, `compose` | `start`, `stop` | Start or stop the named `service`. |

## Off-site Storage

Safeguard uploads to remotes in the order listed. Omit `remotes` for local-only backups.

| Common field | Required | Description |
| --- | --- | --- |
| `id` | Yes | Unique remote identifier, such as `primary`. |
| `type` | Yes | Storage provider, either `s3` or `disk`. |

### S3-compatible Storage

| S3 field | Required | Description |
| --- | --- | --- |
| `bucket` | Yes | Name of an existing bucket. |
| `prefix` | Yes | Nonempty relative path dedicated to this mirror. |
| `endpoint` | No | HTTP or HTTPS endpoint for an S3-compatible provider. Omit for AWS S3. |
| `region` | When the provider requires it | Bucket region. |
| `profile` | No | AWS profile to use for this remote. |
| `accessKey` | With `secretKey` | S3 access key. Accepts [environment references](#credential-references). |
| `secretKey` | With `accessKey` | S3 secret key. Accepts [environment references](#credential-references). |

This mirror uses an AWS S3 bucket with a prefix dedicated to one project:

```yaml
remotes:
  - id: primary
    type: s3
    bucket: my-backups
    prefix: production/my-app
    region: us-east-1
    accessKey: "${S3_ACCESS_KEY}"
    secretKey: "${S3_SECRET_KEY}"
```

When `accessKey` and `secretKey` are omitted, rclone can use `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` (plus `AWS_SESSION_TOKEN` for temporary credentials), an AWS profile, or a workload role. [rclone S3 authentication](https://rclone.org/s3/#s3-profile)

The S3 mirror follows local retention and removes obsolete repository objects. Grant the backup job list, read, write, delete, and multipart upload permissions for the designated bucket and prefix. Enable bucket versioning where supported if you want to retain previous object versions across deletions or interrupted syncs.

### Disk or mounted NFS

| Disk field | Required | Description |
| --- | --- | --- |
| `path` | Yes | Absolute path to an existing directory dedicated to this mirror. |

```yaml
remotes:
  - id: offsite
    type: disk
    path: /mnt/backup-nfs/my-app
```

Disk mirrors use rsync and follow local retention. Use a separate directory per project or mirror. [rsync manual](https://download.samba.org/pub/rsync/rsync.1)

## Credential references

Credential values can be literal strings or `${VARIABLE}` references. Safeguard reads `.env` beside the selected `safeguard.yml` when present. Exported variables take precedence. References to missing or empty values cause a configuration error.

| Field | Location |
| --- | --- |
| `password` | `repository` |
| `accessKey`, `secretKey` | S3 entries under `remotes` |
