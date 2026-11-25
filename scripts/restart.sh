#!/usr/bin/env bash
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

if [[ ${1:-} == -h || ${1:-} == --help ]]; then
    printf 'Usage: %s\nEnvironment: VREC_CONFIG, VREC_BIND, VREC_PORT\n' "$0"
    exit 0
fi
if (( $# > 0 )); then
    printf 'Usage: %s\n' "$0" >&2
    exit 2
fi

config=$(realpath -- "${VREC_CONFIG:-config.toml}")
bind=${VREC_BIND:-127.0.0.1}
port=${VREC_PORT:-18081}
if [[ ! $port =~ ^[0-9]{1,5}$ ]] || (( 10#$port < 1 || 10#$port > 65535 )); then
    printf 'Invalid VREC_PORT: %s\n' "$port" >&2
    exit 2
fi
port=$((10#$port))
probe_host=$bind
case "$bind" in
    0.0.0.0) probe_host=127.0.0.1 ;;
    '[::]') probe_host='[::1]' ;;
esac
url=http://$probe_host:$port

test -f "$config"
mkdir -p bin
binary="$PWD/bin/vrec-dev"
pid_file="$binary.pid"
log_file="$binary.log"
exec 9>bin/vrec-restart.lock
flock -n 9 || { printf 'A VREC restart is already in progress.\n' >&2; exit 1; }

is_vrec() {
    [[ $1 =~ ^[1-9][0-9]*$ ]] && [[ $(readlink "/proc/$1/exe" 2>/dev/null) == "$binary" ]]
}

probe_address=${probe_host#\[}
probe_address=${probe_address%\]}
old_pid=
if [[ -f $pid_file ]]; then
    read -r old_pid < "$pid_file" || true
fi
if ! is_vrec "$old_pid" && (exec 3<>"/dev/tcp/$probe_address/$port") 2>/dev/null; then
    printf 'Port %s is already in use. Set VREC_PORT to a free port.\n' "$port" >&2
    exit 1
fi

staged=$(mktemp "$binary.new.XXXXXX")
trap 'rm -f -- "$staged"' EXIT
go build -o "$staged" ./cmd

if is_vrec "$old_pid"; then
    kill -TERM "$old_pid"
    for ((attempt=0; attempt<15; attempt++)); do
        if ! is_vrec "$old_pid"; then break; fi
        sleep 1
    done
    if is_vrec "$old_pid"; then
        printf 'VREC did not stop within 15 seconds.\n' >&2
        exit 1
    fi
fi

mv -- "$staged" "$binary"
nohup "$binary" -path "$config" -listen "$bind:$port" </dev/null >>"$log_file" 2>&1 9>&- &
pid=$!
printf '%s\n' "$pid" > "$pid_file"

for ((attempt=0; attempt<45; attempt++)); do
    if ! kill -0 "$pid" 2>/dev/null; then
        printf 'VREC exited during startup. Check %s.\n' "$log_file" >&2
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

if is_vrec "$pid"; then kill -TERM "$pid"; fi
printf 'VREC did not become ready. Check %s.\n' "$log_file" >&2
exit 1
