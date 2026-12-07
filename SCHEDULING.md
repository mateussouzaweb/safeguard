# Scheduling Safeguard

Systemd is the recommended scheduler for Safeguard backups. Set `repository.password` in each project's `safeguard.yml` for automation. The service and timer below is capable of run a daily backup. Use an account with access to the project and any services in the backup definition.

## Systemd

Save as `/etc/systemd/system/safeguard-backup.service`:

```ini
[Unit]
Description=Safeguard project backup

[Service]
Type=oneshot
User=ubuntu
ExecStart=/usr/local/bin/safeguard backup --project /path/to/project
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

## Cron

You can also use cron to perform scheduled actions. Add the following entry to the backup user's crontab:

```ini
# Back up the project daily at 02:00
0 2 * * * /usr/local/bin/safeguard backup --project /path/to/project
```

Ensure the selected repository and remote tools are on the job's `PATH`.

## Scheduling with Docker

On Systemd, update the service to match Docker commands as shown below. Set `WorkingDirectory` to the directory containing `compose.yml`:

```ini
WorkingDirectory=/path/to/compose-directory
ExecStartPre=/usr/bin/docker compose up -d safeguard
ExecStart=/usr/bin/docker compose exec -T safeguard backup --project /srv/projects/app-one
ExecStart=/usr/bin/docker compose exec -T safeguard backup --project /srv/projects/app-two
```

Cron scheduling can also run the non-interactive `exec -T` commands with the Docker container:

```ini
# Back up the project daily at 02:00
0 2 * * * /usr/bin/docker compose exec -T safeguard backup --project /path/to/project
```