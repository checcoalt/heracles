#!/usr/bin/env bash
# Runs the Heracles image as the invoking user, with the home bind-mounted at the
# same path inside and outside the container, the host's network and pid
# namespaces, the Docker socket and the capabilities the binary's preflight
# requires. Daemon-side facts (the socket's group, /dev/kvm, mac80211_hwsim) are
# probed with throwaway containers, so the script works through any Docker
# context, including a daemon in a VM. docs/install.md explains every flag.
#
# Usage:
#   bash scripts/docker-run.sh [--build] [--vms] [--wireless] [--stop]
#     --build     build the image from this checkout first
#     --vms       pass /dev/kvm and /dev/net/tun through, for vm nodes
#     --wireless  let the binary load the host kernel's mac80211_hwsim
#     --stop      stop the container, letting it tear its scenarios down, and remove it
#
#   HERACLES_HOME       the data directory (default ~/.heracles)
#   HERACLES_IMAGE      the image (default heracles:dev, built from this checkout
#                       when missing); a registry image is pulled when missing
#   HERACLES_CONTAINER  the container name (default heracles)
#   HERACLES_HEALTH_ADDRESS  the API address the health check probes, when
#                       [api] address is not 127.0.0.1:8080

set -euo pipefail

# shellcheck source=scripts/utils.sh
source "$(dirname "$0")/utils.sh"
cd "$(dirname "$0")/.."

DEFAULT_IMAGE="heracles:dev"
IMAGE="${HERACLES_IMAGE:-$DEFAULT_IMAGE}"
CONTAINER="${HERACLES_CONTAINER:-heracles}"
DOCKER_SOCKET="/var/run/docker.sock"
KVM_DEVICE="/dev/kvm"
TUN_DEVICE="/dev/net/tun"
MODULES_DIR="/lib/modules"
MODULES_MOUNT="type=bind,source=${MODULES_DIR},target=${MODULES_DIR},readonly"
HWSIM_MODULE="mac80211_hwsim"
WIRELESS_ENTRYPOINT="/usr/local/bin/heracles-wireless"
# Room for [api] shutdown_timeout plus [orchestration] teardown_timeout (10 s and
# 60 s by default) before the daemon kills the process.
STOP_SECONDS=90
# How long a started server may take to answer its health check.
START_SECONDS=120
# The bounding set the binary's file grant needs: the kernel refuses to exec it
# when one is missing. NET_RAW is named because not every runtime grants it by default.
CAPS=(--cap-drop ALL --cap-add NET_ADMIN --cap-add NET_RAW --cap-add SYS_ADMIN --cap-add SYS_PTRACE)

BUILD=0
VMS=0
WIRELESS=0
STOP=0
for arg in "$@"; do
    case "$arg" in
        --build) BUILD=1 ;;
        --vms) VMS=1 ;;
        --wireless) WIRELESS=1 ;;
        --stop) STOP=1 ;;
        --help | -h) sed -n '2,21p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
        *) echo "Unknown argument: $arg. Use --help for usage." >&2; exit 2 ;;
    esac
done

# fail prints a failed step with the output that explains it, and exits.
#   fail <label> <detail> [output]
fail() {
    _log_failed "$1" "$2"
    [[ -z "${3:-}" ]] || _indent "$3"
    exit 1
}

# container_state prints the container's health, or its status when the image has
# no health check; "missing" when there is no container.
container_state() {
    local state
    state="$(docker inspect --type container --format \
        '{{if .State.Restarting}}restarting{{else if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' \
        "$CONTAINER" 2>/dev/null)" || state="missing"
    echo "$state"
}

# with_logs runs a command while the container's log is printed, from its last
# <tail> lines on ("all" for the whole log).
#   with_logs <tail> <command...>
with_logs() {
    local rc=0 logs
    docker logs --follow --tail "$1" "$CONTAINER" &
    logs=$!
    shift
    "$@" || rc=$?
    kill "$logs" 2>/dev/null || true
    wait "$logs" 2>/dev/null || true
    return "$rc"
}

# remove_container stops the container within STOP_SECONDS, so the binary tears
# its scenarios down, then removes it.
remove_container() {
    with_logs 0 docker stop -t "$STOP_SECONDS" "$CONTAINER"
    docker rm "$CONTAINER"
}

# replace_container removes the container, when there is one, showing the teardown.
replace_container() {
    [[ "$(container_state)" != "missing" ]] || return 0
    _log_step "Stopping ${CONTAINER} (scenarios are torn down first)"
    _run_quiet remove_container || fail "Container ${CONTAINER}" "not stopped"
    _log_pass "Container ${CONTAINER}" "stopped and removed"
}

# wait_ready waits until the server answers; it fails when the server exits or
# START_SECONDS pass.
wait_ready() {
    local deadline=$((SECONDS + START_SECONDS))
    while ((SECONDS < deadline)); do
        case "$(container_state)" in
            healthy | running) return 0 ;;
            starting | created) sleep 0.5 ;;
            *) return 1 ;;
        esac
    done
    return 1
}

# start_container starts the image with the given docker run arguments and waits
# for the server, printing its log.
start_container() {
    docker run "$@" "$IMAGE" >/dev/null && with_logs all wait_ready
}

# build_image builds the image from this checkout.
build_image() {
    docker build --build-arg "VERSION=dev" \
        --build-arg "REVISION=$(git rev-parse HEAD 2>/dev/null || echo unknown)" -t "$IMAGE" .
}

# ensure_image builds the image on --build or when the default image is
# missing, and pulls any other image that is missing.
ensure_image() {
    local start=$SECONDS
    if [[ "$BUILD" == "0" ]] && docker image inspect "$IMAGE" &>/dev/null; then
        _log_pass "Image ${IMAGE}" "already on this host"
    elif [[ "$BUILD" == "1" || "$IMAGE" == "$DEFAULT_IMAGE" ]]; then
        _log_step "Building ${IMAGE} from this checkout"
        _run_quiet build_image || fail "Image ${IMAGE}" "the build failed"
        _log_pass "Image ${IMAGE}" "built in $((SECONDS - start)) s"
    else
        _log_step "Pulling ${IMAGE}"
        _run_quiet docker pull "$IMAGE" || fail "Image ${IMAGE}" "not pulled"
        _log_pass "Image ${IMAGE}" "pulled in $((SECONDS - start)) s"
    fi
}

# socket_gid prints the gid owning the Docker socket on the daemon's host. The
# probe mounts the socket's parent read-only: a missing bind source would make
# the daemon create it.
socket_gid() {
    docker run --rm --network none --entrypoint sh \
        -v "$(dirname "$DOCKER_SOCKET"):/probe:ro" "$IMAGE" \
        -c "stat -c '%g' '/probe/$(basename "$DOCKER_SOCKET")'" 2>&1
}

# probe_kvm checks that the daemon's host can pass /dev/kvm and /dev/net/tun through,
# and prints the group that owns /dev/kvm there, which the server joins to open it.
probe_kvm() {
    docker run --rm --network none --entrypoint stat \
        --device "${KVM_DEVICE}:${KVM_DEVICE}" --device "${TUN_DEVICE}:${TUN_DEVICE}" "$IMAGE" \
        -c '%g' "$KVM_DEVICE" 2>&1
}

# probe_hwsim checks, with the same user and capabilities as the server, that
# the host kernel's module tree has mac80211_hwsim and the wireless binary runs.
probe_hwsim() {
    docker run --rm --network none --entrypoint sh \
        --user "$(id -u):$(id -g)" "${CAPS[@]}" --cap-add SYS_MODULE \
        --mount "$MODULES_MOUNT" "$IMAGE" \
        -c "modinfo '${HWSIM_MODULE}' >/dev/null && '${WIRELESS_ENTRYPOINT}' -h >/dev/null" 2>&1
}

# Keys pressed while a step runs are not echoed: they would break its lines.
if [[ -t 0 ]]; then
    TTY_STATE="$(stty -g)"
    trap 'stty "$TTY_STATE"' EXIT
    stty -echo
fi

_log_section "Heracles container" "$CONTAINER"
_log_check "Docker"
if ! _is_installed docker || ! docker info &>/dev/null; then
    fail "Docker" "not installed, or no daemon reachable from this user's Docker context"
fi
_log_pass "Docker" "daemon $(docker version --format '{{.Server.Version}}')"

if [[ "$STOP" == "1" ]]; then
    [[ "$(container_state)" != "missing" ]] || _log_info "No container named ${CONTAINER}."
    replace_container
    exit 0
fi

# Absolute and symlink-free: the daemon resolves bind sources under this path.
HOME_DIR="${HERACLES_HOME:-$HOME/.heracles}"
mkdir -p "$HOME_DIR"
HOME_DIR="$(cd "$HOME_DIR" && pwd -P)"

ensure_image

_log_check "the daemon's host"
SOCKET_GID="$(socket_gid)" ||
    fail "Docker socket" "${DOCKER_SOCKET} not found on the daemon's host" "$SOCKET_GID"
_log_pass "Docker socket" "${DOCKER_SOCKET}, group ${SOCKET_GID}"

# A terminal, so that docker logs shows the startup in color like the log lines.
args=(
    --detach --tty --name "$CONTAINER" --restart unless-stopped --stop-timeout "$STOP_SECONDS"
    --user "$(id -u):$(id -g)" --group-add "$SOCKET_GID"
    --network host --pid host
    "${CAPS[@]}"
    -v "${DOCKER_SOCKET}:${DOCKER_SOCKET}"
    -e "HERACLES_HOME=${HOME_DIR}" -v "${HOME_DIR}:${HOME_DIR}"
)
[[ -n "${HERACLES_HEALTH_ADDRESS:-}" ]] && args+=(-e "HERACLES_HEALTH_ADDRESS=${HERACLES_HEALTH_ADDRESS}")
# The host's module tree, read-only, for the kernel module checks; --mount never
# creates a missing source as -v would.
[[ -d "$MODULES_DIR" ]] && args+=(--mount "$MODULES_MOUNT")

# Probed before the running container is replaced, so a failed probe keeps it.
if [[ "$VMS" == "1" ]]; then
    out="$(probe_kvm)" ||
        fail "Virtual machines" "${KVM_DEVICE} or ${TUN_DEVICE} not available on the daemon's host" "$out"
    _log_pass "Virtual machines" "${KVM_DEVICE} and ${TUN_DEVICE}"
    args+=(--device "${KVM_DEVICE}:${KVM_DEVICE}" --device "${TUN_DEVICE}:${TUN_DEVICE}" --group-add "$out")
fi
if [[ "$WIRELESS" == "1" ]]; then
    out="$(probe_hwsim)" ||
        fail "Wireless" "${HWSIM_MODULE} not loadable from the daemon's host kernel" "$out"
    _log_pass "Wireless" "${HWSIM_MODULE}"
    [[ -d "$MODULES_DIR" ]] || args+=(--mount "$MODULES_MOUNT")
    args+=(--cap-add SYS_MODULE --entrypoint "$WIRELESS_ENTRYPOINT")
fi

replace_container
_log_step "Starting ${CONTAINER}"
_run_quiet start_container "${args[@]}" ||
    fail "Container ${CONTAINER}" "the server does not answer" \
        "With an [api] address other than 127.0.0.1:8080, set HERACLES_HEALTH_ADDRESS to it.
The container is kept: docker logs ${CONTAINER}, or bash scripts/docker-run.sh --stop to remove it."
_log_pass "Container ${CONTAINER}" "ready, API and GUI on the [api] address (default http://127.0.0.1:8080)"
_log_info "Data directory: ${HOME_DIR}"
_log_info "Logs: docker logs -f ${CONTAINER}"
_log_info "Stop: bash scripts/docker-run.sh --stop"
