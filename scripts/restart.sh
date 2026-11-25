#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

usage() {
    printf 'Usage: %s [--build]\n' "$0"
}

build=false
case "${1:-}" in
    "") ;;
    --build) build=true; shift ;;
    -h|--help) usage; exit 0 ;;
    *) usage >&2; exit 2 ;;
esac
if (( $# > 0 )); then
    usage >&2
    exit 2
fi

name=vrec-server
image=vrec:debian13
volume=vrec-data
bind=${VREC_BIND:-127.0.0.1}
port=${VREC_PORT:-18081}
config=$(realpath -- "${VREC_CONFIG:-config.toml}")
network=${VREC_NETWORK:-host}
run_network=()
server_args=(-path /config/config.toml)
case "$network" in
    host)
        run_network=(--network host)
        server_args+=(-listen "$bind:$port")
        ;;
    bridge)
        container_port=$(python3 - "$config" <<'PY'
import sys
import tomllib

with open(sys.argv[1], "rb") as file:
    port = int(tomllib.load(file).get("server", {}).get("port", "8080"))
if not 1 <= port <= 65535:
    sys.exit("Invalid [server].port")
print(port)
PY
        )
        run_network=(--publish "$bind:$port:$container_port")
        ;;
    *) printf 'VREC_NETWORK must be host or bridge.\n' >&2; exit 2 ;;
esac

if [[ ! $port =~ ^[0-9]{1,5}$ ]] || (( 10#$port < 1 || 10#$port > 65535 )); then
    printf 'Invalid VREC_PORT: %s\n' "$port" >&2
    exit 2
fi

mkdir -p bin
exec 9>bin/vrec-restart.lock
flock -n 9 || { printf 'A VREC restart is already in progress.\n' >&2; exit 1; }

if ! docker info --format '{{.ServerVersion}}' >/dev/null; then
    exit 1
fi

owner=$(docker container inspect --format '{{index .Config.Labels "vrec.managed-by"}}' "$name" 2>/dev/null || true)
if [[ $owner != restart-script ]] && docker container inspect "$name" >/dev/null 2>&1; then
    printf 'Container %s is not managed by this script.\n' "$name" >&2
    exit 1
fi

if "$build" || ! docker image inspect "$image" >/dev/null 2>&1; then
    args=(build -t "$image")
    if [[ -n ${VREC_BUILD_NETWORK:-} ]]; then
        args+=(--network "$VREC_BUILD_NETWORK")
    fi
    if [[ -n ${DEBIAN_MIRROR:-} ]]; then
        args+=(--build-arg "DEBIAN_MIRROR=$DEBIAN_MIRROR")
    fi
    docker "${args[@]}" .
fi

if [[ $owner == restart-script ]]; then
    docker stop "$name" >/dev/null
fi

docker run --rm --detach --name "$name" --label vrec.managed-by=restart-script \
    "${run_network[@]}" \
    --mount "type=bind,src=$config,dst=/config/config.toml,readonly" \
    --mount "type=volume,src=$volume,dst=/data" \
    "$image" "${server_args[@]}" >/dev/null

probe_host=$bind
if [[ $bind == 0.0.0.0 ]]; then
    probe_host=127.0.0.1
fi
url=http://$probe_host:$port
for ((attempt=0; attempt<45; attempt++)); do
    if ! docker container inspect --format '{{.State.Running}}' "$name" 2>/dev/null | grep -qx true; then
        printf '%s exited during startup.\n' "$name" >&2
        exit 1
    fi
    if health=$(curl --noproxy '*' -fsS --max-time 1 "$url/health" 2>/dev/null) &&
       [[ $health == '{"status":"ok"}' ]] &&
       page=$(curl --noproxy '*' -fsS --max-time 1 "$url/" 2>/dev/null) &&
       [[ $page == *'id="login-form"'* ]]; then
        printf 'VREC ready at %s/\n' "$url"
        exit 0
    fi
    sleep 1
done

printf 'VREC did not become ready. Check docker logs %s.\n' "$name" >&2
exit 1
