# Dedicated rootless Docker engine for runners

The primary engine runs the manager and other host services. The manager connects to the job engine through its Unix socket. Any process with socket access can control every resource in the job engine. Reserve it for one manager and trusted repositories. Both engines share the kernel, physical memory and storage.

## Prepare the host

1. Create a dedicated account with its own UID and GID, a locked password, no sudo permissions and no membership in the primary Docker group. Check `/etc/subuid` and `/etc/subgid`. Deny access to the primary socket, manager data, keys and other services' private directories. The daemon can mount files readable by its account.
2. Follow the [rootless Docker instructions](https://docs.docker.com/engine/security/rootless/) alongside the primary engine. Check user systemd, lingering, cgroup v2 and delegation of CPU, memory and process limits. On a 2 GB Orange Pi the user slice used 150% CPU, 640 MiB memory high, 800 MiB memory maximum, 128 MiB swap and 448 tasks. Check effective limits and free space before accepting jobs.
3. Restrict outbound traffic before starting the dedicated service. The Pi uses an nftables output chain matching the UID of the rootless networking process. Block local, LAN, private and management destinations. Block IPv6 until it has equivalent rules. Allow DNS to approved resolvers and HTTPS to public destinations. Check filter counters during a job. The primary engine's bridge rules alone cannot enforce this policy for slirp4netns.
4. Create `/opt/runscaler/runner-engine` with mode `0710` and the dedicated account's owner and group. Allow traversal of parent directories. Use the settings below to disable host loopback access and port publishing. The root group inside the user namespace maps to the account's primary GID on the host.
5. Verify the socket has mode `0660` and belongs to the dedicated account and group. Set `RUNNER_ENGINE_GID` in `/opt/runscaler/.env` to the numeric output of `stat -c %g /opt/runscaler/runner-engine/docker.sock`. Keep existing variables. Compose mounts the directory read-only so the manager sees a recreated socket. Socket permissions still allow Docker commands.

### Example user service

For an account named `rsjobs`, administer the service with `systemctl --user -M rsjobs@.host` from an administrative session. Verify delegation and network filtering before activation. Replace the DNS placeholders with permitted resolver addresses.

```ini
[Service]
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_NET=slirp4netns
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_DISABLE_HOST_LOOPBACK=true
Environment=DOCKERD_ROOTLESS_ROOTLESSKIT_PORT_DRIVER=none
ExecStart=
ExecStart=/usr/bin/dockerd-rootless.sh --host=unix:///opt/runscaler/runner-engine/docker.sock --group=root --dns=PRIMARY_DNS --dns=SECONDARY_DNS --log-opt max-size=5m --log-opt max-file=2
```

Use private permissions or ACLs for service data. Recheck parent directories after restoring backups. Verify that `sudo -u rsjobs test ! -r /opt/runscaler/data/config.toml` succeeds and the manager can read its configuration.

Load the network policy before starting the user service. The Pi uses a separate inet table with a UID-specific output chain ending in rejection. The user unit depends on the firewall service. The account memory budget covers the daemon and all job containers. The primary engine accounts for the manager separately.

## Prepare the switch

Use the host CLI with an explicit endpoint for every job engine operation. Run these commands with administrative access. Create the example network once.

```sh
engine=unix:///opt/runscaler/runner-engine/docker.sock
docker -H "$engine" info --format '{{.ID}} {{.SecurityOptions}} {{.CgroupDriver}}'
docker -H "$engine" network create --driver bridge -o com.docker.network.bridge.enable_icc=false runners
```

Keep private backups of the manager configuration and Compose file. Wait until capacity in use is zero, the queue is empty and the inbox has no pending request. Apply the Docker settings in the [installation guide](README.md) to each scale set. Start with one slot. The Pi initially used one core, 448 MiB and 128 processes per job. Measure the actual workload against those limits.

```sh
cd /opt/runscaler
docker compose config --quiet
docker compose run --rm --no-deps --entrypoint runner runscaler validate --config /data/config.toml --preflight
docker compose up -d --no-deps runscaler
docker exec runscaler runner validate --config /data/config.toml --preflight
curl -fsS http://127.0.0.1:8089/readyz
```

## Acceptance and recovery

- Run `sudo ./verify-isolation.sh` from this directory. The daemon IDs must differ. The manager should have only `/runner-engine/docker.sock` for Docker access. Looking up the manager container ID on the job engine must fail.
- Run an ephemeral job. Verify GitHub access and test that local services, SSH and the router are unreachable. Check that the job has no engine sockets, exchange directories or manager credentials. Watch memory, process count, disk space, host service latency and cleanup after completion and cancellation.
- Test socket recreation during maintenance. Check the user service, network rules and manager mount before resuming jobs. Pause job intake if isolation fails and repair the dedicated service.
- To roll back an image update, keep the dedicated socket and GID. Restore the previous compatible image and configuration. The file exchange, health checks and read-only API each have independent settings.

See [rootless Docker limits](https://docs.docker.com/engine/security/rootless/tips/) and [secure use of self-hosted runners](https://docs.github.com/en/actions/reference/security/secure-use).
