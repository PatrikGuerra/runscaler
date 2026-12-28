# Local management API v1

This modified fork is distributed under the [Sustainable Use License](../LICENSE). It adds an optional read-only HTTP API to `runner run`. It uses the existing manager and metrics providers. Each client can read all scale sets with one request. The API works with the health port disabled. The health listener continues to serve only its original routes.

## Enable local access

Create a private directory as the account that runs the manager. Set the variable in that manager's environment and restart it with its usual arguments.

```sh
install -d -m 0700 /run/runscaler-api
export RUNNER_API_SOCKET=/run/runscaler-api/runner.sock
runner run --config /etc/runner/config.toml
```

The directory must already exist, belong to the manager's effective UID and have mode 0700. Choose an absolute path in a trusted directory. The manager creates a 0600 Unix socket. Any process with access to this socket can read all three resources. Use a dedicated directory outside job workspaces and runner mounts.

For a container, create the directory on the host with the manager's UID and add these entries to its existing service. Filesystem permissions control access. Mount the directory in a trusted client running with the same UID so the client can reconnect after the manager recreates the socket.

```yaml
environment:
  RUNNER_API_SOCKET: /run/runscaler-api/runner.sock
volumes:
  - /run/runscaler-api:/run/runscaler-api
```

Run these queries from the host or a client container with access to the socket.

```sh
curl --unix-socket /run/runscaler-api/runner.sock http://localhost/api/v1/capabilities
curl --unix-socket /run/runscaler-api/runner.sock http://localhost/api/v1/status
curl --unix-socket /run/runscaler-api/runner.sock http://localhost/api/v1/config
```

An unset or empty `RUNNER_API_SOCKET` disables the API. Remove the variable and restart the manager to roll back. A missing or shared directory, an active listener, a symlink or a regular file at the socket path causes startup to fail. The manager removes its socket on normal shutdown and reclaims a stale socket after an abrupt exit.

## Read contract

The three resources accept GET and HEAD. Successful GETs return HTTP 200 with JSON and `Cache-Control: no-store`. Other methods on these resources return 405. Unknown resources and API versions return 404. Clients should ignore additional JSON properties and treat missing optional sections as unavailable.

### GET /api/v1/capabilities

Discover the contract before polling. In v1 the editable field list is empty. A client should enable controls only when the server advertises support.

```json
{
  "api_version": "v1",
  "read_only": true,
  "resources": ["status", "capabilities", "config"],
  "editable_fields": [],
  "min_runners_types": ["integer", "auto"]
}
```

### GET /api/v1/status

Poll once per client cycle. The top level includes `version`, `uptime`, `status`, `config_revision` and `scale_sets`. During startup, fewer registered controllers than configured groups yields `initializing` when the health report would otherwise be healthy. A degraded process still returns its available observations with HTTP 200.

Each group includes its name, readiness and lifecycle counters. Match groups by name within this manager. The optional `metrics` and `runtime` sections use the job counters and startup categories from [the health service](commands.md#status-dashboard). They include capacity waits, draining and failure summaries when available. Raw connection errors are excluded. A group can temporarily disappear during reconnection.

Process-wide `capacity`, `cache` and `disk` sections appear when their providers report data. Disk samples contain free space as a percentage and free and total bytes. Filesystem paths are excluded. Treat disk samples as a collection, since their order may change. The handler never scans a cache store or contacts GitHub.

### GET /api/v1/config

Read the public projection of the running configuration. The response contains `revision` and `config`. The quoted revision also appears in the ETag header. Use it to avoid fetching configuration on every status poll. It covers only the public projection loaded at startup. A credential rotation or a pending change to the TOML file can leave the public revision unchanged.

| Field | Meaning |
| --- | --- |
| `concurrent` | Effective process-wide limit after provider constraints |
| `drain_timeout` | Duration string, including an explicit zero when draining is disabled |
| `log_level`, `disk_guard` | Log threshold and disk protection setting |
| `scale_sets[]` | Resolved groups with name, provider, `min_runners` (integer or `"auto"`), effective `max_runners` and `retry` timing |
| `scale_sets[].docker` | Docker memory in MB, CPU cores and process limit. Zero means unlimited. Omitted for Tart. |

The projection excludes credentials, registration URLs, host paths, network settings, volumes and arbitrary environment values. Edit the manager configuration through the installation's existing workflow. You can enable the API and the [file exchange](../FORK.md) independently.

## HTTPS v2 read contract

Set `RUNNER_MANAGEMENT_CONFIG` to a TOML file with `enabled=true`, a literal IP
`address`, a `port`, and absolute paths for `certificate`, `key` and `database`.
Use a dedicated directory with mode 0700 for the database. Clients must trust
the server certificate and send one bearer token in the Authorization header.

| GET route | Grant | JSON response |
| --- | --- | --- |
| /api/v2/capabilities | Active client | manager_id, api_version, actions, groups, fields |
| /api/v2/status | status:read | scale_sets, totals, optional config_revision |
| /api/v2/config | config:read | config and revision |

Group names select individual scale sets. The explicit wildcard `*` covers
all groups and permits global fields when granted. Config includes group
names and granted fields only. Its revision hashes this filtered document.
Status includes ready and reconnecting groups with their visible counts.
A missing sample has only a name and a missing state. Totals sum sampled
groups. Only config readers receive a config revision.

Missing or invalid credentials return 401, denied reads return 403 and
unsupported methods on known routes return 405. Storage failures return 503.

### Native setup

Use a binary built from this revision. Issue a certificate with a subject
alternative name for the hostname or IP clients use. Supply the leaf and
intermediate certificates as a PEM chain and a matching PEM private key.
Keep the key readable only by the manager. Install the issuing CA on each
client and verify the hostname. Restart the manager after replacing the pair.

Create `/var/lib/runner/management` with mode 0700 under the service account.
Keep this directory on persistent local storage outside the runner cache.
Save the following as `/etc/runner/management.toml` with mode 0600.

```toml
enabled = true
address = "127.0.0.1"
port = 8443
certificate = "/etc/runner/tls/server.pem"
key = "/etc/runner/tls/server.key"
database = "/var/lib/runner/management/management.db"
body_bytes = 65536
concurrency = 8
requests_per_minute = 300
supervised = false
```

Set the variable in both the service and the local administration shell.
Use the same service account and database for both. Bind to a specific private
interface for remote access and restrict inbound traffic to intended clients.

```sh
export RUNNER_MANAGEMENT_CONFIG=/etc/runner/management.toml
runner api token create --name monitor --scopes status:read --groups alpha --ttl 720h
runner api token list
runner api token rotate monitor --ttl 720h
runner api token revoke monitor
```

Create and rotate print a new secret once. Save it directly to a protected
credential store. Rotation invalidates the previous key at commit. Clients
retain their identity across rotation. Revocation takes effect on the next
request. Use a fresh client name after revocation.

### Container setup

For the [isolated manager](../deploy/isolated-runners/compose.yaml), select
an image containing v2. Merge these entries into the existing service.
Keep the state directory writable by its container UID with mode 0700.
Set the management file's address to `0.0.0.0` inside the private container
network and use a certificate covering the client-facing hostname.

```yaml
services:
  runscaler:
    environment:
      RUNNER_MANAGEMENT_CONFIG: /etc/runner/management.toml
    volumes:
      - ./management.toml:/etc/runner/management.toml:ro
      - ./tls:/etc/runner/tls:ro
      - ./management-state:/var/lib/runner/management
    ports:
      - "127.0.0.1:8443:8443"
```

Recreate the service and run the CLI in the container with
`docker compose exec -T runscaler runner api token list`. For LAN access
replace the published loopback address with a reachable private host IP.
Keep the database and private key out of shared job mounts.

### Client example

For curl, prepare a private file containing one line with the Authorization
header and the bearer credential. Set its permissions to 0600. Keep the
credential out of command arguments, URLs and shell history.

```sh
base=https://localhost:8443
curl --cacert ./ca.pem -H @./private-header "$base/api/v2/capabilities"
curl --cacert ./ca.pem -H @./private-header "$base/api/v2/status"
```

Grant `settings:read` and `settings:write` with an explicit list of fields.
Single-group editing supports `min_runners` (0, 1 or `"auto"`), `max_runners`
(1 or 2), `log_level` (debug, info, warn or error) and `drain_timeout` (1m to 30m).
Check the settings ETag before each edit. The manager validates a candidate
file, backs up the original and replaces it atomically. Use `config:read`
for the effective startup configuration and `settings:read` for desired values.

Enable `supervised = true` only after verifying that the supervisor restarts
the manager after a graceful exit. Both writes and restarts require the
`restart` scope with global group access (`--groups '*'`). Obtain operator
confirmation before issuing a restart. Use a new UUID per intent.

```sh
curl --cacert ./ca.pem -H @./private-header -i "$base/api/v2/settings"
curl --cacert ./ca.pem -H @./private-header -i -X PATCH \
  -H 'Content-Type: application/json' -H "If-Match: $etag" \
  -H "Idempotency-Key: $intent" -d '{"max_runners":2}' "$base/api/v2/settings"
curl --cacert ./ca.pem -H @./private-header -i -X POST \
  -H 'Content-Type: application/json' -H "Idempotency-Key: $restart_intent" \
  -d '{}' "$base/api/v2/actions/restart"
```

Set `etag` to the quoted ETag from GET and each intent variable to a distinct
UUID. Run each change separately. A 202 returns a Location. Persist it and
poll with the same client using bounded backoff through reconnects. If the
response is lost, retry with the original body, preconditions and key.
Success requires readiness on another boot. Reconcile an indeterminate
outcome locally before attempting another change.

| HTTP status | Client action |
| --- | --- |
| 400, 413, 422 | Correct the request or field limits. |
| 401, 403 | Refresh the credential or check its grants. |
| 404, 405 | Check the route, client ownership and method. |
| 409 | Reconcile the outstanding operation and check key reuse. |
| 412, 428 | Reload settings, review the draft and submit with its current ETag. |
| 429, 503 | Honor Retry-After when present and retry with bounded backoff. |

### Rollback and contract maintenance

Revoke client keys locally, unset `RUNNER_MANAGEMENT_CONFIG` and restart the
manager. Remove the published HTTPS port. Keep the private database for
identity and operation history. For a settings rollback, stop the manager,
inspect and validate the adjacent `.bak` file, restore it and start the service.

The [OpenAPI contract](../internal/management/contract/openapi.yaml) defines
the routes and JSON types. Run `go generate ./internal/management/contract`
from the repository root and review the generated diff. The generator is
pinned in [generate.go](../internal/management/contract/generate.go).
