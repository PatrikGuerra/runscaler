#!/bin/sh
# Read-only checks from the Docker host. The job daemon is always explicit.
set -eu
dir=/opt/runscaler/runner-engine
socket=$dir/docker.sock
[ -S "$socket" ] || { echo "Socket exclusivo ausente" >&2; exit 1; }
primary() { docker --host unix:///var/run/docker.sock "$@"; }
jobs() { docker --host "unix://$socket" "$@"; }
fail() { echo "$1" >&2; exit 1; }

test "$(stat -c %a "$dir")" = 710 || fail "Permissões do diretório divergentes"
test "$(stat -c %a "$socket")" = 660 || fail "Permissões do socket divergentes"
test "$(stat -c %u "$socket")" != 0 || fail "O daemon de jobs precisa rodar sem root"
jobs info --format '{{.SecurityOptions}}' | grep -q rootless || fail "Rootless inativo"
main_id=$(primary info --format '{{.ID}}')
job_id=$(jobs info --format '{{.ID}}')
[ -n "$job_id" ] && [ "$job_id" != "$main_id" ] || fail "Instâncias do Docker coincidem"

mounts=$(primary inspect runscaler --format '{{range .Mounts}}{{.Source}} {{.Destination}} {{.RW}}{{println}}{{end}}')
printf '%s\n' "$mounts" | grep -Fxq "$dir /runner-engine false" || fail "Montagem exclusiva incorreta"
if printf '%s\n' "$mounts" | grep -Eq 'docker[.]sock|^/(var/)?run/? '; then
    fail "Montagem do host indevida"
fi

# Use an actual known ID, then confirm the daemon is still responsive.
ha_id=$(primary inspect --type container homeassistant --format '{{.Id}}')
[ -n "$ha_id" ] || fail "ID do HA ausente"
if jobs inspect --type container "$ha_id" >/dev/null 2>&1; then
    fail "Contêiner do HA visível no Docker de jobs"
fi
test "$(jobs info --format '{{.ID}}')" = "$job_id" || fail "Serviço indisponível"
test "$(primary inspect -f '{{.State.Running}}' runscaler)" = true || fail "Gerenciador inativo"
grep -Eq "^socket[[:space:]]*=[[:space:]]*['\"]/runner-engine/docker.sock['\"]" /opt/runscaler/data/config.toml || fail "Socket incorreto no arquivo de configuração"
curl -fsS --max-time 5 http://127.0.0.1:8089/readyz
echo "Docker exclusivo ativo. HA invisível pela instância de jobs."
