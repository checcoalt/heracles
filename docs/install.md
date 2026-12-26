# Installing and running

Heracles runs on a Linux kernel: its substrate is Linux networking (network namespaces, veth pairs, nftables, SocketCAN, `mac80211_hwsim`), which the control plane programs directly. There are two ways to run it:

| | The image | From source |
| :--- | :--- | :--- |
| Host needs | Docker Engine | Docker Engine, Go, Node and npm, uv |
| Started with | `bash scripts/docker-run.sh` | `./heracles` from the checkout |
| For | running Heracles | running and developing it |

Both use the same data directory, the **home**: `$HERACLES_HOME`, or `~/.heracles` when unset. It holds the scenarios, custom node types, VM disks, `config.toml`, which holds the settings you changed, and `.env`. The [configuration reference](config-reference.md) describes how the home is created and which defaults apply. One Heracles at a time runs on a home: a second start on it stops at once and says so.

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

The script builds the image `heracles:dev` from the checkout the first time, then starts the container `heracles`, waits until the server answers and prints where the GUI is, `http://127.0.0.1:8080` by default (`[api] address`). A server that cannot start, for example because its port is in use, is stopped and its log is printed. While a step runs, the last lines of its log show under it. To run a published image instead of building one, name it:

```bash
HERACLES_IMAGE=ghcr.io/checcoalt/heracles:<version> bash scripts/docker-run.sh
```

A registry image is pulled when missing. The published image is `linux/amd64`; on an arm64 host, build it locally with the first form.

| Option | Effect |
| :--- | :--- |
| `--build` | Rebuild the image from the checkout before starting. |
| `--wireless` | Let the binary load the host kernel's `mac80211_hwsim`, for wifi scenarios. The script first checks that the module is in the host's module tree. |
| `--stop` | Stop the container and remove it. |

| Variable | Default | Meaning |
| :--- | :--- | :--- |
| `HERACLES_HOME` | `~/.heracles` | The home, created when missing. |
| `HERACLES_IMAGE` | `heracles:dev` | The image to run. |
| `HERACLES_CONTAINER` | `heracles` | The container name. Starting replaces a container of that name. |

`docker logs -f heracles` shows the startup preflight and the log. Stopping, with `--stop` or `docker stop`, gives the binary 90 seconds to tear its running scenarios down before the daemon kills it.

### What the container is given, and why

The control plane wires links into node containers and programs the host's packet filter, so it needs host-level access. Each flag of `docker run` grants one thing:

| Flag | Why |
| :--- | :--- |
| `--user <uid>:<gid>` | Runs as you, so the files written in the home are yours. |
| `--group-add <gid>` | The group owning the Docker socket on the daemon's host, read by a throwaway probe container. |
| `--network host` | Links, bridges and nftables rules live in the host's network namespace. The API listens on the host's own `[api] address`; there is no port mapping. |
| `--pid host` | Node namespaces are reached as `/proc/<pid>/ns/net`, with the host pids the daemon reports, and `/proc/<pid>/status` tells the id a node's shell has inside its container, to end it with its tab. |
| `--cap-drop ALL`, then `--cap-add NET_ADMIN NET_RAW SYS_ADMIN SYS_PTRACE` | Exactly the capabilities the binary's file grant holds and the preflight requires: wiring and capturing links, entering node namespaces. The kernel refuses to start a binary whose grant exceeds the container's bounding set. |
| `-v /var/run/docker.sock` | The binary drives the daemon: containers, networks, image builds. |
| `-v <home>:<home>`, `-e HERACLES_HOME=<home>` | The home at the same path inside and outside: node bind sources are paths the host daemon resolves. The startup `home_path` check refuses to start when they differ. |
| `--mount /lib/modules`, read-only | The kernel module checks read the host's module tree; with `--wireless`, `modprobe` loads from it. |
| `--cap-add SYS_MODULE`, entrypoint `heracles-wireless` (`--wireless`) | A copy of the binary whose grant adds `cap_sys_module`, raised into `modprobe` to load and unload `mac80211_hwsim` per wifi scenario. It can load any module, so it is opt-in. |
| `--tty` | The startup banner and checks are colored only on a terminal, so `docker logs` shows them like the log lines. |
| `--restart unless-stopped`, `--stop-timeout 90` | Restarts with the daemon, set once the server has answered; leaves time for the teardown. |

The Docker socket is root-equivalent: the container is the trusted control plane, not a sandbox. Do not add `--security-opt no-new-privileges`: it makes the kernel ignore the binary's file capabilities, and the preflight then fails.

Two consequences of the host network: `[api] address` defaults to loopback, so the GUI is reachable only from the host until you change it, and the model proxy, when enabled, listens on `[observer.model_proxy] listen`, all interfaces by default.

On macOS, the image can run on OrbStack's own engine: run the script from the Mac with the home under `/Users`, which OrbStack shows inside its VM at the same path. The socket and its group are read on the daemon's side, so nothing else changes.

## First start

The binary prints a banner and its startup stages ([CLI output conventions](cli-output.md)). On first start it creates the home, then checks the host: Docker, the capabilities, the kernel modules, the devices of vm nodes, the wireless stack, free disk space. A check that fails stops the startup, since no scenario could be deployed, and prints its remedy; a warning concerns only the node kinds the check names. The same checks are on the GUI's Diagnostics page ([diagnostics](modules/backend/orchestration/diagnostics.md)).

| Node kind | Host needs |
| :--- | :--- |
| every scenario | the kernel modules `veth`, `bridge`, `macvlan`, `dummy`, `sch_netem`, `sch_ingress`, `cls_matchall`, `act_mirred`, `nf_tables`, `nft_ct` |
| CAN | `vcan`, `can_raw` |
| wifi | `mac80211_hwsim`; natively also `iw`, `hostapd`, `wpa_supplicant` on `PATH` |
| vm | `/dev/net/tun`, and a working `/dev/kvm` (VT-x or AMD-V, nested virtualization inside a VM) unless the node sets `accel: emulated`, which is much slower. Docker hands both to the node, so the control plane's container needs neither. |

Modules need only be available: the kernel or the binary loads them when a scenario uses them. On Ubuntu, `mac80211_hwsim` and `vcan` come with `linux-modules-extra-$(uname -r)`.

The first deploy of a scenario builds the node images it needs (`heracles/node-runner`, `heracles/network`, `heracles/openplc-runner`, `heracles/qemu-runner`) from the framework's `runners/` directory, through the host's daemon. It takes several minutes and needs network access.

## Several instances on one host

Each home is one instance. Two instances with different homes share a host and a Docker daemon without touching each other's scenarios: every container, network and firewall table carries the home's id, and the startup sweep removes only its own ([configuration reference](config-reference.md#several-instances-on-one-host)). With the image, give each its own home, container name and API address:

```bash
mkdir -p ~/lab-b && printf '[api]\naddress = "127.0.0.1:8081"\n' > ~/lab-b/config.toml
HERACLES_HOME=~/lab-b HERACLES_CONTAINER=heracles-b bash scripts/docker-run.sh
```

Both share the host network, so their API and model proxy addresses must differ.

## Upgrading

Check out the new release tag, then start again: `bash scripts/docker-run.sh --build`, or `HERACLES_IMAGE=ghcr.io/checcoalt/heracles:<new version>`. The old container is stopped first, so its scenarios are torn down. The home's `config.toml` is kept as it is, and every key it does not set has the default of the new version. A key the new version does not have stops the start, which names it. A deploy rebuilds the node images whose build context changed.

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

For the GUI with live reload, run `npm run dev` in `frontend/` next to the running binary. Its page, `http://127.0.0.1:5174`, reaches the API through the development server, which passes on only the requests of that page and needs no `allowed_origins`. It calls the `[api] address` of the checkout's `config.toml`; when your home sets another address, write the same one there while you develop, and restart `npm run dev`.

The binary's exit codes are on the [cmd/heracles](modules/backend/cmd/heracles.md) page.
