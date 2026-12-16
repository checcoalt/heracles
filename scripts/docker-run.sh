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

# remove_container stops the container within STOP_SECONDS, so the binary tears
# its scenarios down, then removes it. A missing container is not an error.
remove_container() {
    docker stop --time "$STOP_SECONDS" "$CONTAINER" &>/dev/null || true
    docker rm "$CONTAINER" &>/dev/null || true
}

# show_output prints a probe's output as continuation lines.
show_output() {
    local line
    while IFS= read -r line; do _log_more "$line"; done <<< "$1"
}

# ensure_image builds the image on --build or when the default image is
# missing, and pulls any other image that is missing.
ensure_image() {
    if [[ "$BUILD" == "1" ]] || { [[ "$IMAGE" == "$DEFAULT_IMAGE" ]] && ! docker image inspect "$IMAGE" &>/dev/null; }; then
        _log_step "Building ${IMAGE} from this checkout"
        docker build --build-arg "VERSION=dev" \
            --build-arg "REVISION=$(git rev-parse HEAD 2>/dev/null || echo unknown)" -t "$IMAGE" .
    elif ! docker image inspect "$IMAGE" &>/dev/null; then
        _log_step "Pulling ${IMAGE}"
        docker pull "$IMAGE"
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

_print_ascii_banner
_log_section "Heracles in Docker"

if ! _is_installed docker || ! docker info &>/dev/null; then
    _log_failed "docker" "not installed, or no daemon reachable from this user's Docker context"
    exit 1
fi

if [[ "$STOP" == "1" ]]; then
    _log_step "Stopping ${CONTAINER} (scenarios are torn down first)"
    remove_container
    _log_pass "Container ${CONTAINER}" "stopped and removed"
    exit 0
fi

# Absolute and symlink-free: the daemon resolves bind sources under this path.
HOME_DIR="${HERACLES_HOME:-$HOME/.heracles}"
mkdir -p "$HOME_DIR"
HOME_DIR="$(cd "$HOME_DIR" && pwd -P)"

ensure_image

if ! SOCKET_GID="$(socket_gid)"; then
    _log_failed "docker socket" "${DOCKER_SOCKET} not found on the daemon's host"
    show_output "$SOCKET_GID"
    exit 1
fi

args=(
    --detach --name "$CONTAINER" --restart unless-stopped --stop-timeout "$STOP_SECONDS"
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
    if ! out="$(probe_kvm)"; then
        _log_failed "vms" "${KVM_DEVICE} or ${TUN_DEVICE} not available on the daemon's host"
        show_output "$out"
        _log_more "--vms passes ${KVM_DEVICE} and ${TUN_DEVICE} through, it cannot create them."
        exit 1
    fi
    args+=(--device "${KVM_DEVICE}:${KVM_DEVICE}" --device "${TUN_DEVICE}:${TUN_DEVICE}" --group-add "$out")
fi
if [[ "$WIRELESS" == "1" ]]; then
    if ! out="$(probe_hwsim)"; then
        _log_failed "wireless" "${HWSIM_MODULE} not loadable from the daemon's host kernel"
        show_output "$out"
        _log_more "--wireless loads the host kernel's ${HWSIM_MODULE}, it cannot provide it."
        exit 1
    fi
    [[ -d "$MODULES_DIR" ]] || args+=(--mount "$MODULES_MOUNT")
    args+=(--cap-add SYS_MODULE --entrypoint "$WIRELESS_ENTRYPOINT")
fi

remove_container
docker run "${args[@]}" "$IMAGE" >/dev/null
_log_pass "Container ${CONTAINER} started" "as $(id -un), API and GUI on the [api] address (default http://127.0.0.1:8080)"
_log_info "Data directory: ${HOME_DIR}"
_log_info "Logs: docker logs -f ${CONTAINER}; stop: bash scripts/docker-run.sh --stop"
