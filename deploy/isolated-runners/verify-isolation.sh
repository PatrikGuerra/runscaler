#!/bin/sh
# Read-only checks from the Docker host. The job daemon is always explicit.
set -eu
dir=/opt/runscaler/runner-engine
socket=$dir/docker.sock
[ -S "$socket" ] || { echo "Dedicated socket is missing" >&2; exit 1; }
primary() { docker --host unix:///var/run/docker.sock "$@"; }
jobs() { docker --host "unix://$socket" "$@"; }
fail() { echo "$1" >&2; exit 1; }

test "$(stat -c %a "$dir")" = 710 || fail "Unexpected directory permissions"
test "$(stat -c %a "$socket")" = 660 || fail "Unexpected socket permissions"
test "$(stat -c %u "$socket")" != 0 || fail "The job daemon must run as a non-root user"
jobs info --format '{{.SecurityOptions}}' | grep -q rootless || fail "Rootless mode is inactive"
main_id=$(primary info --format '{{.ID}}')
job_id=$(jobs info --format '{{.ID}}')
[ -n "$main_id" ] && [ -n "$job_id" ] && [ "$job_id" != "$main_id" ] || fail "Docker daemon IDs are missing or identical"

mounts=$(primary inspect runscaler --format '{{range .Mounts}}{{.Source}} {{.Destination}} {{.RW}}{{println}}{{end}}')
printf '%s\n' "$mounts" | grep -Fxq "$dir /runner-engine false" || fail "Incorrect runner engine mount"
if printf '%s\n' "$mounts" | grep -Eq 'docker[.]sock|^/(var/)?run/? '; then
    fail "Unexpected host mount"
fi

# Use an actual known ID, then confirm the daemon is still responsive.
manager_id=$(primary inspect --type container runscaler --format '{{.Id}}')
[ -n "$manager_id" ] || fail "Manager container ID is missing"
visible=$(jobs ps --all --quiet --no-trunc --filter "id=$manager_id") || fail "Cannot list job containers"
[ -z "$visible" ] || fail "The job daemon can see the manager container"
test "$(jobs info --format '{{.ID}}')" = "$job_id" || fail "Job daemon is unavailable"
test "$(primary inspect -f '{{.State.Running}}' runscaler)" = true || fail "Manager is not running"
grep -Eq "^socket[[:space:]]*=[[:space:]]*['\"]/runner-engine/docker.sock['\"]" /opt/runscaler/data/config.toml || fail "Incorrect socket in the configuration file"
curl -fsS --max-time 5 http://127.0.0.1:8089/readyz
echo "Dedicated Docker engine is ready. The job daemon cannot see the manager container."
