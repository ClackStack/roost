# Run Roost as a Linux service

Use **systemd** on Debian, Ubuntu, Fedora, Rocky Linux, Arch Linux, or other
systemd hosts. Use **OpenRC** on Alpine Linux or a Gentoo host running OpenRC.
Both services run Roost on a dedicated `roost` account, supervise it, and start
it at boot once enabled. Use only the service manager your host runs.

## If you installed the `.deb` or `.rpm`

The package already creates the service account, installs the systemd unit and
starter config, and prepares `/var/lib/roost`. On systemd, skip to
[Configure Roost](#configure-roost). A fresh install leaves the service off so
you can replace the example collections before anything is indexed. Package
updates on systemd restart Roost if it is running; they do not enable or start
an inactive service. On OpenRC, use the standalone binary instructions below
for a new install.

## If you installed the standalone binary or built from source

Use service files from the matching release source. Run the following setup
commands as root, from the source checkout, using your verified binary (or build
output) in place of `./roost`. Skip the binary copy if it is already installed
at `/usr/local/bin/roost`. Do not point a system service at a binary or config
that a regular user can replace.

```sh
install -o root -g root -m 0755 ./roost /usr/local/bin/roost
```

Create the account if it does not already exist. On Alpine:

```sh
addgroup -S roost
adduser -S -D -H -h /var/lib/roost -s /bin/false -G roost roost
```

On distributions with `groupadd` and `useradd`:

```sh
groupadd -r roost
useradd -r -g roost -d /var/lib/roost -M -s /bin/false roost
```

For a new config and state directory:

```sh
install -d -o root -g roost -m 0750 /etc/roost
install -d -o roost -g roost -m 0700 /var/lib/roost
install -o root -g roost -m 0640 roost.example.toml /etc/roost/roost.toml
```

Install the definition for your service manager:

| Service manager | Command (as root) |
|---|---|
| systemd | `install -m 0644 deploy/roost.service /etc/systemd/system/roost.service` |
| OpenRC | `install -m 0755 deploy/roost.initd /etc/init.d/roost` |

## Configure Roost

Edit `/etc/roost/roost.toml`. Use absolute paths, replace the example collections
with your own, and grant the `roost` account read access to the documents and
traverse access to their parent directories. Leave `storage.data_dir` set to
`/var/lib/roost` unless you have prepared a different private, writable directory.
The systemd unit blocks access to home directories; prefer a location such as
`/srv/documents`. Custom data or audit log paths on systemd may need a
`ReadWritePaths=` drop-in.

Create a token **as the service user**, so the database is not created as root.
Run this from a root shell and replace `docs` with a configured collection:

```sh
su -s /bin/sh roost -c 'roost token create --config /etc/roost/roost.toml --name alice --collections docs'
```

Save the token; it is shown only once.

## Start now and at boot

Run these as root, after stopping any foreground `roost serve` using the same
port.

**systemd:**

```sh
systemctl daemon-reload
systemctl enable --now roost.service
systemctl status roost.service
```

Read logs with `journalctl -u roost.service`. After editing Roost's config, use
`systemctl restart roost.service`; `reload` only reopens the JSONL audit log.
To stop now and turn off boot startup, run `systemctl disable --now roost.service`.

**OpenRC:**

```sh
rc-service roost start
rc-update add roost default
rc-service roost status
```

Logs go to the system logger with the tag `roost`. Use `rc-service roost restart`
after config changes or after replacing the standalone binary. To stop now and
turn off boot startup, run `rc-service roost stop` and `rc-update del roost default`.

With the default listener, verify either service with `curl http://127.0.0.1:8484/healthz`.

The OpenRC service does **not** apply the systemd unit's filesystem isolation or
IP filtering. Roost still makes no outbound connections by default; configure
host firewall rules separately if you need OS-level enforcement. On other init
systems or in a container without a service manager, run `roost serve --config
/etc/roost/roost.toml` as an unprivileged user under your own supervisor.
