# Runscaler fork guide

This [fork](https://github.com/PatrikGuerra/runscaler) extends [Runscaler](https://github.com/ysya/runscaler) with optional management features. The manager can run on its own with the usual TOML configuration. Choose the features you need when you start it.

| Goal | How to enable it |
| --- | --- |
| Monitor health and readiness | Configure the existing health listener and query `/healthz` or `/readyz`. |
| Submit changes from a script or another process | Set `RUNNER_EXCHANGE_DIR` to a private directory shared with the client. |
| Connect a remote client with a dedicated credential | Set [RUNNER_MANAGEMENT_CONFIG](docs/management-api.md#https-v2-read-contract) and configure the HTTPS listener. |
| Read status and effective settings across scale sets | Set `RUNNER_API_SOCKET` to an absolute path in a private directory. |
| Keep jobs separate from other containers on the host | Use the [isolated deployment](deploy/isolated-runners/README.md) with a dedicated rootless Docker engine. |

## File exchange

A client submits one request at a time. Write the complete JSON to a temporary file in `inbox/` and rename it to `request.json`. Match the result to the request ID before submitting another request. See the [contract fixtures](internal/inbox/testdata/contract/) for examples.

| Path relative to `RUNNER_EXCHANGE_DIR` | Purpose |
| --- | --- |
| `inbox/request.json` | A `config`, `key` or `action` request. Actions include `restart` and `stop-now`. |
| `inbox/app.pem` | Replacement GitHub App private key for a `key` request. |
| `outbox/current-config.json` | Editable values and read-only information published at startup. |
| `outbox/result.json` | The most recent result, including the original request ID. |
| `logs/runner.log` | Manager log shared by the example Compose deployment. |

For a single scale set, the manager accepts [eleven editable fields](internal/inbox/fields.go), including runner limits, CPU, memory, image, log level and drain timeout. The socket, network and volumes stay under host control. Edit configurations with `[[scaleset]]` entries directly in TOML. The file projection displays `min-runners = "auto"` as zero and preserves automatic mode when other fields change. Set it to one for a warm runner. Edit TOML to restore automatic mode or explicitly set zero.

The manager validates a proposed configuration and saves the previous file as `config.toml.bak` before applying it. It publishes the result before draining jobs. Wait for `/readyz` and check the loaded configuration after restart. A drain waits for active jobs until the configured deadline. `stop-now` can interrupt jobs, and Compose may start the manager again under `restart: unless-stopped`.

Only trusted clients should have write access to the inbox. They can rotate the GitHub App key and request administrative actions. Keep the exchange directory and credentials outside job mounts.

## Local read-only API

The [management API](docs/management-api.md) accepts `GET` and `HEAD` over a Unix socket. The manager owns the parent directory (mode `0700`) and the socket (mode `0600`). The API and file exchange work independently and can run together.

| Resource | Response |
| --- | --- |
| `/api/v1/capabilities` | Contract version, supported features and read-only status. |
| `/api/v1/status` | Scale set state, capacity, metrics and available disk and cache data. |
| `/api/v1/config` | Public settings, effective limits and revision. Credentials and private paths are excluded. |

Compare `config_revision` from status with the last config response's `revision` to decide when to refresh. The revision covers public settings loaded by the running process.

## Runner isolation

The primary engine runs the manager. The [Compose service](deploy/isolated-runners/compose.yaml) mounts only the dedicated engine directory for Docker access. The manager controls the entire dedicated engine. Reserve it for this manager and its ephemeral runners. With `daemon-mode = "none"` and `dind = false`, jobs run without a Docker socket.

Both engines share the kernel, physical memory and disk. Set resource limits and test network restrictions from a job. Follow the [isolation guide](deploy/isolated-runners/isolation.md) and run the [host checks](deploy/isolated-runners/verify-isolation.sh).

## Image and release tags

Compose pins the [verified Linux AMD64 and ARM64 image](https://github.com/PatrikGuerra/runscaler/actions/runs/52149683652) by digest. It includes both the file exchange and the local API. The preceding image supported only the file exchange. Both deployments require a dedicated daemon for isolation. The [image workflow](.github/workflows/images.yml) publishes tags matching `v*-fork.*`. Update the digest and recreate the manager to upgrade.

## The first nine commits

The [upstream base](https://github.com/ysya/runscaler/commit/cab1c99) and [consolidation commit](https://github.com/PatrikGuerra/runscaler/commit/6f2e123) differ by nine commits, including two merges. The initial changes touched 25 files, adding 1,943 lines and removing 9. Later changes fall outside this comparison.

| Commit | Change |
| --- | --- |
| [`724881f`](https://github.com/PatrikGuerra/runscaler/commit/724881f) | Added the inbox and validation for configuration, key rotation and lifecycle requests. |
| [`5b7ea8b`](https://github.com/PatrikGuerra/runscaler/commit/5b7ea8b) | Added Compose, JSON examples and a minimal multi-platform image built from scratch. |
| [`b0e57a2`](https://github.com/PatrikGuerra/runscaler/commit/b0e57a2) | Kept the TOML extension on `config.new.toml` so validation recognizes the temporary file. |
| [`f7cd72f`](https://github.com/PatrikGuerra/runscaler/commit/f7cd72f) | Pinned the manager image in Compose for reproducible deployments. |
| [`c2f57d4`](https://github.com/PatrikGuerra/runscaler/commit/c2f57d4) | Moved the shared log to `/var/log/runner` inside the container. |
| [`6c98dbf`](https://github.com/PatrikGuerra/runscaler/commit/6c98dbf) | Merged 26 upstream commits, fixed build compatibility and preserved automatic minimum capacity on edits. |
| [`d46af2c`](https://github.com/PatrikGuerra/runscaler/commit/d46af2c) | Added the optional v1 API and tests for the contract and Unix socket. |
| [`31a1b1d`](https://github.com/PatrikGuerra/runscaler/commit/31a1b1d) | Mounted the dedicated Docker socket directory and added isolation instructions and checks. |
| [`6f2e123`](https://github.com/PatrikGuerra/runscaler/commit/6f2e123) | Combined the API, file exchange and isolated deployment on `main`. |

To reproduce the comparison, run these commands from the fork.

```sh
git log --reverse --date-order --oneline cab1c99..6f2e123
git diff --stat cab1c99 6f2e123
```

See the [main README](README.md) for general scaling behavior and the [license](LICENSE) for distribution terms.
