# Installing and running

Heracles runs on a Linux kernel: its substrate is Linux networking (network namespaces, veth pairs, nftables, SocketCAN, `mac80211_hwsim`), which the control plane programs directly. There are two ways to run it:

| | The image | From source |
| :--- | :--- | :--- |
| Host needs | Docker Engine | Docker Engine, Go, Node and npm, uv |
| Started with | `bash scripts/docker-run.sh` | `./heracles` from the checkout |
| For | running Heracles | running and developing it |

Both use the same data directory, the **home**: `$HERACLES_HOME`, or `~/.heracles` when unset. It holds the scenarios, custom node types, VM disks, the live `config.toml` and `.env`. The [configuration reference](config-reference.md) describes how the home is created and migrated.

## Supported platforms

| Platform | Where Heracles runs | Node kinds |
| :--- | :--- | :--- |
| Linux | the machine itself | all, as the kernel and hardware allow |
| Windows | a WSL2 distribution with Docker Engine installed inside it | wired and CAN; vm nodes only where WSL2 exposes `/dev/kvm`; no wifi (the WSL2 kernel has no `mac80211_hwsim`) |
| macOS | an OrbStack Linux machine with Docker Engine inside it, or the image on OrbStack's own engine | wired and CAN; no wifi, no vm nodes on Apple Silicon |

The GUI opens from the host's browser: WSL2 and OrbStack forward the Linux environment's ports. Real hardware follows the Linux environment: a scenario can claim only the ports, radios and serial lines its kernel sees.

## Running the image

From a checkout of a release tag:

```bash
bash scripts/docker-run.sh
```

The script builds the image `heracles:dev` from the checkout the first time, then starts the container `heracles`, waits until the server answers and prints where the GUI is: the `[api] address` of the configuration, `http://127.0.0.1:8080` by default. While a step runs, the last lines of its log show under it. To run a published image instead of building one, name it:

```bash
HERACLES_IMAGE=ghcr.io/checcoalt/heracles:<version> bash scripts/docker-run.sh
```

A registry image is pulled when missing. The published image is `linux/amd64`; on an arm64 host, build it locally with the first form.

| Option | Effect |
| :--- | :--- |
| `--build` | Rebuild the image from the checkout before starting. |
| `--vms` | Pass `/dev/kvm` and `/dev/net/tun` through, for vm nodes. The script first checks, on the daemon's host, that both devices exist. |
| `--wireless` | Let the binary load the host kernel's `mac80211_hwsim`, for wifi scenarios. The script first checks that the module is in the host's module tree. |
| `--stop` | Stop the container and remove it. |

| Variable | Default | Meaning |
| :--- | :--- | :--- |
| `HERACLES_HOME` | `~/.heracles` | The home, created when missing. |
| `HERACLES_IMAGE` | `heracles:dev` | The image to run. |
| `HERACLES_CONTAINER` | `heracles` | The container name. Starting replaces a container of that name. |
| `HERACLES_HEALTH_ADDRESS` | `127.0.0.1:8080` | The address the image's health check connects to; set it when `[api] address` differs. |

`docker logs -f heracles` shows the startup preflight and the log. Stopping, with `--stop` or `docker stop`, gives the binary 90 seconds to tear its running scenarios down before the daemon kills it.

### What the container is given, and why

The control plane wires links into node containers and programs the host's packet filter, so it needs host-level access. Each flag of `docker run` grants one thing:

| Flag | Why |
| :--- | :--- |
| `--user <uid>:<gid>` | Runs as you, so the files written in the home are yours. |
| `--group-add <gid>` | The group owning the Docker socket on the daemon's host, read by a throwaway probe container. |
| `--network host` | Links, bridges and nftables rules live in the host's network namespace. The API listens on the host's own `[api] address`; there is no port mapping. |
| `--pid host` | Node namespaces are reached as `/proc/<pid>/ns/net`, with the host pids the daemon reports. |
| `--cap-drop ALL`, then `--cap-add NET_ADMIN NET_RAW SYS_ADMIN SYS_PTRACE` | Exactly the capabilities the binary's file grant holds and the preflight requires: wiring and capturing links, entering node namespaces. The kernel refuses to start a binary whose grant exceeds the container's bounding set. |
| `-v /var/run/docker.sock` | The binary drives the daemon: containers, networks, image builds. |
| `-v <home>:<home>`, `-e HERACLES_HOME=<home>` | The home at the same path inside and outside: node bind sources are paths the host daemon resolves. The startup `home_path` check refuses to start when they differ. |
| `--mount /lib/modules`, read-only | The kernel module checks read the host's module tree; with `--wireless`, `modprobe` loads from it. |
| `--device /dev/kvm`, `--device /dev/net/tun` and `--group-add` with `/dev/kvm`'s group (`--vms`) | The virtualization check opens `/dev/kvm`, which only its group may; vm nodes get both devices from the daemon. |
| `--cap-add SYS_MODULE`, entrypoint `heracles-wireless` (`--wireless`) | A copy of the binary whose grant adds `cap_sys_module`, raised into `modprobe` to load and unload `mac80211_hwsim` per wifi scenario. It can load any module, so it is opt-in. |
| `--tty` | The startup banner and checks are colored only on a terminal, so `docker logs` shows them like the log lines. |
| `--restart unless-stopped`, `--stop-timeout 90` | Restarts with the daemon; leaves time for the teardown. |

The Docker socket is root-equivalent: the container is the trusted control plane, not a sandbox. Do not add `--security-opt no-new-privileges`: it makes the kernel ignore the binary's file capabilities, and the preflight then fails.

Two consequences of the host network: `[api] address` defaults to loopback, so the GUI is reachable only from the host until you change it, and the model proxy, when enabled, listens on `[observer.model_proxy] listen`, all interfaces by default.

On macOS, the image can run on OrbStack's own engine: run the script from the Mac with the home under `/Users`, which OrbStack shows inside its VM at the same path. The socket and its group are read on the daemon's side, so nothing else changes.

## First start

The binary prints a banner and its startup stages ([CLI output conventions](cli-output.md)). On first start it creates the home from the framework's `config.toml`, then checks the host: Docker, the capabilities, the kernel modules, the KVM device, the wireless stack, free disk space. Only a core check stops startup; the others disable the node kinds that need them. The same checks, with their remedies, are on the GUI's Diagnostics page ([diagnostics](modules/backend/orchestration/diagnostics.md)).

| Node kind | Host needs |
| :--- | :--- |
| every scenario | the modules in `[diagnostics] network_modules`: `veth`, `bridge`, `macvlan`, `dummy`, `sch_netem`, `sch_ingress`, `cls_matchall`, `act_mirred`, `nf_tables`, `nft_ct` |
| CAN | `vcan`, `can_raw` |
| wifi | `mac80211_hwsim`; natively also `iw`, `hostapd`, `wpa_supplicant` on `PATH` |
| vm | a working `/dev/kvm` (VT-x or AMD-V, nested virtualization inside a VM) and `/dev/net/tun` |

Modules need only be available: the kernel or the binary loads them when a scenario uses them. On Ubuntu, `mac80211_hwsim` and `vcan` come with `linux-modules-extra-$(uname -r)`.

The first deploy of a scenario builds the node images it needs (`heracles/node-runner`, `heracles/frr`, `heracles/openplc-runner`, `heracles/qemu-runner`) from the framework's `runners/` directory, through the host's daemon. It takes several minutes and needs network access.

## Several instances on one host

Each home is one instance. Two instances with different homes share a host and a Docker daemon without touching each other's scenarios: every container, network and firewall table carries the home's id, and the startup sweep removes only its own ([configuration reference](config-reference.md#several-instances-on-one-host)). With the image, give each its own home, container name and API address:

```bash
HERACLES_HOME=~/lab-b HERACLES_CONTAINER=heracles-b HERACLES_HEALTH_ADDRESS=127.0.0.1:8081 \
    bash scripts/docker-run.sh
```

with `address = "127.0.0.1:8081"` under `[api]` in `~/lab-b/config.toml` (start once to create it, edit, then start again). Both share the host network, so their API and model proxy addresses must differ. Two instances must never share one home.

## Upgrading

Check out the new release tag, then start again: `bash scripts/docker-run.sh --build`, or `HERACLES_IMAGE=ghcr.io/checcoalt/heracles:<new version>`. The old container is stopped first, so its scenarios are torn down. At startup the binary migrates the home's `config.toml`: it adds the keys the new version introduced, keeps every value already set, and leaves a backup next to the file. A deploy rebuilds the node images whose build context changed.

## Developing from source

### Prerequisites

Everything runs inside the Linux environment.

| Tool | Version | Used for |
| :--- | :--- | :--- |
| Docker Engine | any current release, usable by your user (the `docker` group) | node containers, image builds |
| Go | the toolchain `backend/go.mod` names; any Go from 1.21 on downloads it on first use, unless the distribution sets `GOTOOLCHAIN=local` | the backend and its gate |
| C compiler | any | `go test -race` in the Go gate |
| Node | the release of the `Dockerfile`'s `NODE_IMAGE` | the GUI |
| npm | the version `frontend/package.json` names under `devEngines`; npm refuses to run in `frontend/` under any other | the GUI's dependencies and the documentation check |
| uv | any current release | the Python gate, the runners' and SDK's tests |
| shellcheck | `[tools] shellcheck` in `quality.toml` | the repo-wide gate |
| mosquitto | optional | the node-runner's MQTT broker tests, skipped without it |

The Go tools of the gates (golangci-lint, govulncheck, gitleaks, buf and the protoc plugins) need no installation: the scripts run each at the version pinned in `tools/<name>/go.mod`. The [quality gate](quality.md) page describes the gates.

### Build and run

```bash
(cd frontend && npm ci && npm run build)
(cd backend && go build -o ../heracles ./cmd/heracles)
sudo setcap cap_net_admin,cap_net_raw,cap_sys_ptrace,cap_sys_admin+eip ./heracles
./heracles
```

The working directory is the framework root: the binary reads `config.toml`, `nodes/`, `protocols/`, `tutorials/`, `runners/` and `frontend/dist/` from it. Every build writes a new file without the grant, so apply `setcap` after each one. For wifi scenarios, add `cap_sys_module` to the grant and install `iw`, `hostapd` and `wpa_supplicant`. Running under `sudo` works but is not the intended mode: `sudo` usually switches the home to `/root/.heracles`, and files written in your own home become root's; the binary warns when it runs as root. File capabilities are ignored on a `nosuid` mount and absent on virtiofs (a checkout under `/Users` seen from an OrbStack machine): build on the Linux environment's own filesystem.

For the GUI with live reload, run `npm run dev` in `frontend/` next to the running binary. The development server proxies the API to `[api] address`; its own origin must be in `[api] allowed_origins`.

The binary's flags (`-config`, `-migrate-config`) and exit codes are on the [cmd/heracles](modules/backend/cmd/heracles.md) page.
