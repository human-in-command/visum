# Separate-user systemd mode (Linux)

Opt-in hardened deployment for issue #680: Visum runs as a dedicated `visum`
system user behind a systemd socket-activated `AF_UNIX` socket, instead of the
default single-user mode of `deploy/linux-systemd/`. Nothing here changes the
default mode: these are two extra files, no installer.

- `visum.socket` — creates and owns `/run/visum/visum.sock`
  (`visum:visum-clients`, mode `0660`) and starts the service on the first
  connection, passing the listening socket as fd 3 (`LISTEN_FDS`).
- `visum.service` — runs `visum serve --socket /run/visum/visum.sock` as the
  `visum` user under a strict sandbox; its only writable paths are
  `/var/lib/visum` and `/etc/visum` (mode `0700`).

Where things live: the configuration is `/etc/visum/assistant.ini`
(`ASSISTANT_CONF`), the database `/var/lib/visum/assistant.db`
(`ASSISTANT_DB`), and the downloaded attachments `/var/lib/visum/pieces`
(`ASSISTANT_PIECES`) — the service sets these three environment variables,
Visum itself has no built-in `/etc` or `/var/lib` paths. The write journal (`ecritures.log`) follows the database in use: when `ASSISTANT_ECRITURES_LOG` is set it wins; otherwise, when the database used is the default one of the system, the historical default journal is kept; otherwise it sits beside that database (`<db>/ecritures.log`). With this deployment the database is `/var/lib/visum/assistant.db`, so the journal is `/var/lib/visum/assistant.db/ecritures.log`.

Clients (agent users, members of the `visum-clients` group) set
`VISUM_SOCKET=/run/visum/visum.sock`.

`visum serve` ships with the follow-up to #679 (`internal/ipc`); until that
CLI wiring lands, `ExecStart` will fail with an unknown command — that is
expected.

## Install (dry run)

Everything below is printed for review, nothing is run by a script: copy each
line, read it, and run it yourself as root on the target machine. Adjust
`/usr/local/bin/visum` if the binary lives elsewhere.

```sh
# 1. Accounts: the service user and the client group.
useradd --system --home-dir /var/lib/visum --create-home --shell /usr/sbin/nologin visum
groupadd --system visum-clients
# Add each agent user that may talk to Visum:
usermod -aG visum-clients <agent-user>

# 2. Runtime directory: systemd creates /run/visum root-owned (DirectoryMode=0750);
#    this tmpfiles.d rule gives it the visum-clients group so members can reach
#    the socket node (re-applied at every boot, /run being tmpfs).
cat >/etc/tmpfiles.d/visum.conf <<'EOF'
d /run/visum 0750 visum visum-clients -
EOF
systemd-tmpfiles --create /etc/tmpfiles.d/visum.conf

# 2b. Config directory: ConfigurationDirectory= adjusts the mode to 0700 but
#     never the owner, so hand it to the visum user yourself (once, on disk).
install -d -o visum -g visum -m 0700 /etc/visum
#     First-run config: create assistant.ini as the visum user (or move an
#     existing one in), Visum reads it at ASSISTANT_CONF.
touch /etc/visum/assistant.ini && chown visum:visum /etc/visum/assistant.ini

# 3. Units.
cp visum.socket visum.service /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now visum.socket

# 4. First connection starts the sandboxed daemon.
systemctl status visum.socket visum.service
```

## Verify the isolation

The agent user must reach Visum only through the socket, never the database:

```sh
# As the agent user: the socket answers, the database and config do not.
sudo -u <agent-user> env VISUM_SOCKET=/run/visum/visum.sock visum state
sudo -u <agent-user> cat /var/lib/visum/assistant.db    # -> Permission denied
sudo -u <agent-user> cat /etc/visum/assistant.ini       # -> Permission denied
sudo -u <agent-user> ls /var/lib/visum                  # -> Permission denied
```

The full separate-user guide (setup, macOS, verification) is
[docs/guides/INSTALL.md — Separate-user isolation (optional)](../../docs/guides/INSTALL.md#separate-user-isolation-optional)
(tracked as #681).
