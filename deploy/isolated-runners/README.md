# Runscaler with a dedicated runner engine

The primary Docker daemon starts the manager. A dedicated rootless daemon runs jobs. The manager reads `/data/config.toml` at startup and connects to `/runner-engine/docker.sock`. You can manage Runscaler directly from the host.

The [Compose example](compose.yaml) enables a private file exchange and publishes health checks on host loopback. The local API is optional.

## Install on Linux

1. Prepare the [dedicated engine](isolation.md) and its `runners` network. Set `RUNNER_ENGINE_GID` in `/opt/runscaler/.env`. Copy [compose.yaml](compose.yaml) to `/opt/runscaler/compose.yaml`.
2. Create the private exchange directories. The manager runs as UID 0 in this example. Grant access only to trusted clients.

   ```bash
   sudo install -d -o root -g root -m 0700 \
     /opt/runscaler/exchange /opt/runscaler/exchange/inbox \
     /opt/runscaler/exchange/outbox /opt/runscaler/exchange/logs
   ```

3. Start with a [complete configuration](../../docs/configuration.md) in `/opt/runscaler/data/config.toml`. Keep credentials and state private. Put global keys before TOML tables and update the existing Docker table for each scale set.

   ```toml
   log-file = "/var/log/runner/runner.log"   # root only logs under /var/log; compose maps it to exchange/logs
   health-address = "0.0.0.0"   # inside the container; compose publishes it only on 127.0.0.1
   health-port = 8089

   # Update the existing Docker table in each scale set.
   [docker]
   socket = "/runner-engine/docker.sock"
   daemon-mode = "none"
   dind = false
   network = "runners"
   shared-volume = ""
   ```

4. Run the [preflight checks](isolation.md) before accepting jobs. Start the manager and check its health from the host.

   ```bash
   cd /opt/runscaler
   sudo docker compose config --quiet
   sudo docker compose pull
   sudo docker compose up -d --no-deps runscaler
   curl -s http://127.0.0.1:8089/healthz
   ```

## Optional file exchange

The host directory `/opt/runscaler/exchange` maps to `/exchange`. Clients can read `outbox/current-config.json`, submit `inbox/request.json` and match the request ID in `outbox/result.json`. The manager validates [editable settings](../../internal/inbox/fields.go). The [fork guide](../../FORK.md) covers requests, restart behavior and automatic standby.

For TOML alone, remove `RUNNER_EXCHANGE_DIR` and the `./exchange:/exchange` mount. Keep the log mount for the example log path. Recreate the manager once jobs drain.

## Optional local API

The [read-only API](../../docs/management-api.md) serves three resources through a Unix socket. Create a private directory owned by the manager's UID. Keep it outside the exchange directory and job mounts.

```bash
sudo install -d -o root -g root -m 0700 /opt/runscaler/api-v1
```

Merge these entries into the existing `environment` and `volumes` sections of the `runscaler` service.

```yaml
    environment:
      RUNNER_API_SOCKET: /run/runscaler-api/runner.sock
    volumes:
      - type: bind
        source: /opt/runscaler/api-v1
        target: /run/runscaler-api
        bind:
          create_host_path: false
```

Wait for the queue, active jobs and inbox to clear before recreating the manager. Run the requests as the socket owner. The socket uses mode `0600`.

```bash
cd /opt/runscaler
sudo docker compose config --quiet
sudo docker compose up -d --no-deps runscaler
curl -fsS --retry 30 --retry-delay 2 --retry-connrefused --max-time 5 http://127.0.0.1:8089/readyz
for resource in capabilities status config; do
  sudo curl -fsS --unix-socket /opt/runscaler/api-v1/runner.sock "http://localhost/api/v1/$resource"
  echo
done
```

To disable the API, remove `RUNNER_API_SOCKET` and its dedicated bind mount, then recreate the manager. The health listener and file exchange work independently.

## Verify isolation

Run `sudo ./verify-isolation.sh` from this directory on the host while the manager is running. The script compares daemon IDs, checks mounts and readiness, and verifies that the job daemon cannot see the manager. The [isolation guide](isolation.md) covers network and load tests.

## Recover a configuration

If an inbox change prevents startup, restore the previous configuration and restart the service.

```bash
cd /opt/runscaler
sudo cp /opt/runscaler/data/config.toml.bak /opt/runscaler/data/config.toml
sudo docker compose restart runscaler
```

## Image

The [image workflow](../../.github/workflows/images.yml) publishes `ghcr.io/patrikguerra/runscaler:<tag>` for Linux AMD64 and ARM64 on tags matching `v*-fork.*`. The Dockerfile cross-compiles on the build host and packages the binary in `scratch`. Compose pins the image by digest. To roll back, restore the previous working digest and compatible configuration while keeping the dedicated engine mount.
