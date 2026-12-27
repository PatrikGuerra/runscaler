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
