# Deployment

`disco serve` is a single Go binary with an embedded web client. This guide
covers running it as an unprivileged systemd service and mounting it behind
nginx, either at the root of a host or below a URL prefix such as `/disco`.

## Serve below a URL prefix

Use the same prefix in three places:

1. the nginx `location` and `X-Forwarded-Prefix` header,
2. optionally `--base-path` on the command line,
3. nowhere in the client: the server injects the prefix into `index.html` and
   the web client prefixes API, thumbnail, subtitle, HLS, and document URLs
   automatically.

```bash
disco serve /var/lib/disco/library.db --port 5555 --no-browser --base-path /disco
```

The prefix is also accepted from `X-Forwarded-Prefix`, so `--base-path` is
optional when nginx sets the header. The header is trusted when the immediate
peer is loopback; set `--trust-forwarded-prefix` when a non-loopback proxy must
supply it. Both proxy styles work:

- `proxy_pass http://127.0.0.1:5555;` keeps `/disco/...` in the request path;
  the server strips it.
- `proxy_pass http://127.0.0.1:5555/;` strips the prefix before forwarding;
  the header still tells the server which URLs to generate.

Invalid or malformed prefixes (control characters, `..` segments) are ignored,
and a request for `/` is redirected to the configured prefix.

An example nginx configuration is in
[`contrib/nginx/disco.conf`](../contrib/nginx/disco.conf). Keep
`proxy_buffering off`: the server streams server-sent events and HLS, and
buffering breaks both.

## systemd

```bash
sudo useradd --system --home /var/lib/disco --shell /usr/sbin/nologin disco
sudo install -d -o disco -g disco /var/lib/disco
sudo install -m 0755 disco /usr/local/bin/disco
sudo install -m 0644 contrib/systemd/disco.service /etc/systemd/system/disco.service
```

Edit `ExecStart` to list the databases you want to serve, then:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now disco
```

The unit in [`contrib/systemd/disco.service`](../contrib/systemd/disco.service):

- runs as the unprivileged `disco` user;
- caps the service cgroup with `MemoryHigh=70%` / `MemoryMax=80%`, so a
  memory-hungry transcode is OOM-killed instead of taking down the device;
- stops retrying after three failed starts in ten minutes;
- makes the filesystem read-only except the database directory, while media
  libraries stay readable;
- leaves namespace creation enabled because external parsers are sandboxed
  per-child (see below).

`ReadWritePaths` must contain every directory that holds a database, not just
the database file: SQLite keeps `-wal` and `-shm` files beside it. Media
directories do not need write access.

If you use hardware transcoding, add the device nodes your GPU needs; do not
enable `PrivateDevices` for that setup.

### Per-tool sandboxing

Systemd hardening applies to the whole service and still leaves child tools such
as ImageMagick, Ghostscript, poppler, ffmpeg, ebook-convert, and archive
extractors able to read readable host files and open network connections.
Discoteca therefore wraps those external commands in a narrower per-child
sandbox:

- With [`bubblewrap`](https://github.com/containers/bubblewrap) installed, each
  tool gets a fresh filesystem view containing read-only system runtime
  directories (`/usr`, `/etc`, and similar), the specific input files, its
  output directory, minimal `/dev`, and private `/tmp`. It runs in new user,
  mount, network, PID, IPC, and UTS namespaces with a cleared environment, so
  it cannot reach the network, inspect other processes, read the library
  database or other media, or write outside its output directory.
- Without `bubblewrap`, Discoteca falls back to `unshare` for network and
  process-namespace isolation. Its filesystem remains the host view, so this
  fallback relies more heavily on the systemd profile above.
- If neither is usable, commands run directly; the service logs a warning when
  it detects that sandboxing is unavailable.

Install the `bubblewrap` package on Debian/Ubuntu or Fedora/RHEL.
Unprivileged user namespaces must be permitted (the default on most hosts).
The sandbox works inside the supplied systemd unit; do not restore
`RestrictNamespaces=yes` unless you also accept disabling external-tool
isolation. Extra device nodes for ffmpeg hardware transcoding, such as NVIDIA
devices, can be exposed with the colon-separated `DISCO_SANDBOX_DEVICES`
environment variable; `/dev/dri` is exposed automatically when present.
`DISCO_SANDBOX=off` disables the wrapper for debugging, and
`DISCO_SANDBOX=bwrap` or `unshare` forces a specific backend.

## Tuning

All flags apply to the `serve` subcommand.

| Flag | Default | Purpose |
|---|---|---|
| `--host` | `127.0.0.1` | Listen address. Use `0.0.0.0` to accept connections from other hosts. |
| `--port` | `5555` | Listen port. |
| `--media-roots` | off | Restrict served files to these directories (repeatable). Resolved symlinks and hard links escaping the roots are rejected. |
| `--allowed-hosts` | off | Additional hostnames accepted in the `Host` header (repeatable). Loopback names and IP literals are always accepted. |
| `--upload-dir` | off | Enable one-file multipart uploads into this directory; uploaded files are imported automatically. |
| `--search-timeout` | `15s` | Upper bound for one `/api/query` request, including waiting for a search slot. |
| `--max-concurrent-searches` | `4` | Concurrent `/api/query` searches. Extra requests wait, then receive `503` when the timeout expires. Use `0` to disable the limit. |
| `--max-concurrent-ffmpeg` | `2` | Concurrent ffmpeg transcode, HLS segment, thumbnail, and RSVP jobs. Use `0` to disable the limit. |
| `--max-limit` | `1000` | Largest `limit` a client may request per database. Negative limits and offsets are ignored. |
| `--db-cache-mb` | `256` | SQLite page cache per connection. Lower it to roughly `32`-`64` on a 1 GB host. |
| `--rate-limit-per-minute` | `6000` | Per-IP limit for API/UI requests. Use `0` to disable. |
| `--stream-rate-limit-per-minute` | `6000` | Per-IP limit for streaming, subtitle, thumbnail, and document endpoints. Use `0` to disable. |
| `--health-rate-limit-per-minute` | `120` | Per-IP limit for `/health`. Use `0` to disable. |
| `--behind-proxy` | off | Trust `X-Forwarded-For`/`X-Forwarded-Proto` from a reverse proxy; requires `--trusted-proxy`. |
| `--trusted-proxy` | off | Required companion flag for `--behind-proxy`. |
| `--validate` | off | Validate configuration and exit without listening. |
| `--read-only` | off | Disable progress updates, playlist changes, and deletions. |
| `--no-browser` | off | Required for headless deployments. |
| `--kiwix-host` | `127.0.0.1` | Host of the externally managed `kiwix-serve`. |
| `--kiwix-port` | `8181` | Port of the externally managed `kiwix-serve`. `0` disables `kiwix-serve`. |
| `--zimantic-host` | `127.0.0.1` | Host of the externally managed `zimantic`. |
| `--zimantic-port` | `0` | Port of the externally managed `zimantic`. A positive value selects `zimantic` and overrides `kiwix-serve`. |
| `--trust-forwarded-prefix` | off | Trust `X-Forwarded-Prefix` even when the peer is not loopback. |

Run `disco serve library.db --validate` as a preflight check before restarting a
service. `serve` refuses invalid hosts, ports, rate limits, search/ffmpeg
concurrency bounds, proxy flag combinations, missing database/media-root
directories, and invalid Kiwix/Zimantic ports.

Memory is dominated by the databases, the unbounded thumbnail cache, and any
`ffmpeg` transcodes. Measure the service rather than guessing:

```bash
systemctl status disco          # MemoryCurrent
systemd-cgtop                   # live per-unit memory
journalctl -u disco -f
```

On a small host, lower `--db-cache-mb`, keep `--max-concurrent-searches` at 1
or 2, and avoid serving multiple large databases at once.

Uploads are disabled unless `--upload-dir` is set. The upload endpoint accepts
one multipart file at a time, writes it to the configured directory with
bounded memory, and imports it asynchronously. One upload runs at a time and
each file is limited to 50 GiB. There is no upload format allowlist; files
unsupported by metadata extraction remain in the upload directory with an
import count of zero. Discoteca has no application-level authentication, so
keep the default loopback bind or put authentication in a trusted reverse
proxy before enabling uploads remotely.

## Multiple databases

Pass every database after `serve`. Queries fan out across all of them unless a
request filters with `--db` query parameters.

```ini
ExecStart=/usr/local/bin/disco serve \
    /var/lib/disco/library.db \
    /var/lib/disco/audio.db \
    /var/lib/disco/books.db \
    --port 5555 --no-browser --base-path /disco
```

## HTTPS and access

`disco` does not terminate TLS. Put it behind nginx or Caddy on the same host,
and keep the listen address at the default `127.0.0.1` (or another private
interface). A reverse proxy is the recommended remote deployment.

There is no application-level authentication. The listen address is the access
control: the default loopback bind accepts only local clients, and binding to
`0.0.0.0` exposes the UI to every reachable client. If the server is reachable
from an untrusted network, authenticate at the reverse proxy.

Browser state-changing requests are protected against cross-site requests:
mutating API calls require the `X-CSRF-Token` header matching the `disco_csrf`
cookie, and cross-origin `Origin`/`Sec-Fetch-Site`/`Referer` headers are
rejected. Responses include CSP, nosniff, frame, COOP/CORP, and referrer
headers. Mutating JSON bodies are capped at 1 MiB, URLs at 8 KiB, and subtitle
responses at 10 MiB; subtitle content is sanitized before delivery. Served
files are resolved before opening, opened once and identity-checked to avoid
TOCTOU swaps, and sensitive paths remain blocklisted even through symlinks.
Per-IP rate limits, ffmpeg concurrency limits, and request IDs are applied by
the server middleware. Use `--media-roots` when serving library files to
confine file access to explicit directories. External media and document
parsers are additionally confined per process with bubblewrap or unshare (see
[Per-tool sandboxing](#per-tool-sandboxing)).

## External ZIM server

discoteca does not start, stop, wait for, or clean up the ZIM server. Run
`kiwix-serve` or `zimantic` as a separate service and tell discoteca which host
and port to proxy to. A positive `--zimantic-port` selects `zimantic` and takes
precedence over `--kiwix-port`.

The ZIM file must also appear in a discoteca database; `/api/zim/view` rejects
files that are not listed. When neither server is configured, ZIM routes return
`503`.

### zimantic

`zimantic` serves local ZIM files directly, so it does not need `kiwix-serve`.
Configure a ZIM collection and set `web_base_path` to the discoteca proxy route
in `~/.config/zimantic/config.toml`:

```toml
web_base_path = "/api/zim/proxy"

[[collections]]
type = "zim"
name = "library"
path = "/var/lib/disco/zims"
```

Then run both services:

```bash
# Terminal 1
zimantic serve --port 8090

# Terminal 2
disco serve --zimantic-port 8090 /var/lib/disco/library.db
```

discoteca strips the `/api/zim/proxy` prefix before forwarding to `zimantic`,
which serves its routes at the root. `web_base_path` makes `zimantic` generate
links that point back through the proxy. If discoteca is mounted below a prefix,
include it, for example `web_base_path = "/disco/api/zim/proxy"` with
`--base-path /disco`.

`/api/zim/view` matches a ZIM file to its `zimantic` source by the ZIM UUID, then
by title and source key. A ZIM that `zimantic` has not discovered returns `404`;
an unreachable `zimantic` returns `503`.

### kiwix-serve

```bash
# Terminal 1: one or more ZIM files
kiwix-serve --port=8181 \
  --urlRootLocation=/api/zim/proxy/ \
  /var/lib/disco/library.zim

# Terminal 2
disco serve --kiwix-host 127.0.0.1 --kiwix-port 8181 /var/lib/disco/library.db
```

`kiwix-serve` must use the same `--urlRootLocation` as the proxy route. If
discoteca is mounted below a prefix, include it, for example
`--urlRootLocation=/disco/api/zim/proxy/` with `--base-path /disco`.

## Upgrades and reversibility

The binary is self-contained; an upgrade is replacing the file and restarting
the unit:

```bash
sudo install -m 0755 disco /usr/local/bin/disco
sudo systemctl restart disco
```

Downgrading the binary is safe for the web client because assets are embedded
in the binary. Database migrations are not automatically reversible, so back up
the database files (including the `-wal` file) before a major upgrade.
