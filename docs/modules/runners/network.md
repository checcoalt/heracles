# runners/network

## Purpose

`runners/network` is a single `Dockerfile` that builds `heracles/network`, the image every `network`,
`proxy` and `dns` node runs. It holds the FRR routing suite, compiled from a pinned upstream tag, the
Debian packages of the other programs the nodes' scripts call, and the tools to look at the network
from the node itself; no Heracles code runs inside it. The backend's
[`domain/deployment`](../backend/domain/deployment.md) builds it from the context named in
`config.toml`, passing any override of `[deployment.images.network.build_args]` as a build argument. The
node's script, rendered by [`schema/render`](../backend/schema/render.md), configures and starts what
the node's settings need. The image calls nothing in Heracles.

## Image contents

The image is a two-stage build on `DEBIAN_IMAGE` (Debian 13): the builder compiles FRR, and the
runtime stage installs the tools, copies FRR's installed tree and adds the Debian packages that own the
shared libraries its binaries load. The builder finds those packages itself, from `ldd` and `dpkg -S`,
so that list follows the Debian release without being written by hand. A change of the tools leaves the
builder's layers, and so the compiled FRR, as they are.

```mermaid
flowchart LR
    subgraph builder["builder: DEBIAN_IMAGE"]
        A["apt: toolchain and -dev libraries"] --> B["git clone FRR_VERSION, check FRR_COMMIT"]
        B --> C["bootstrap.sh, configure, make"]
        C --> D["make install-strip DESTDIR=/out, no headers"]
        D --> P["ldd and dpkg -S: runtime package list"]
    end
    subgraph runtime["runtime: DEBIAN_IMAGE"]
        T["apt: the tools"] --> E["apt: the listed packages"]
        E --> F["copy /out, COPYING, rt_protos.d/frr.conf"]
        F --> G["mkdir /var/log/frr /var/run/frr, ldconfig"]
    end
    P --> E
    D --> F
```

| Path in the image | Role |
| :--- | :--- |
| `ip`, `bridge`, `tc`, `iptables`, `wg-quick` | What the script of a `network` node calls for its interfaces, bridge, mirrors, rate limits, NAT, firewall and VPN. |
| `dnsmasq`, `socat` | What the script of a `dns` and of a `proxy` node runs. |
| `ping`, `arping`, `traceroute`, `tcpdump`, `dig`, `curl` | For whoever works inside the node; the backend never calls them. |
| `/usr/lib/frr/` | The daemons (`zebra`, `mgmtd`, `staticd`, `ospfd`, `bgpd`, `ripd`, `isisd`, `vrrpd`, ...) and `frrinit.sh`, which starts them. |
| `/usr/bin/vtysh` | FRR's shell, for whoever works inside the node; the backend never calls it. |
| `/etc/frr/daemons` | Upstream's default daemon list, every protocol daemon off; the node's script turns on the ones it needs. |
| `/etc/frr/frr.conf` | Empty; the node's script replaces it. |
| `/etc/frr/vtysh.conf` | Upstream's default. |
| `/etc/iproute2/rt_protos.d/frr.conf` | FRR's route protocol names, so `ip route` shows `proto ospf` rather than a number. |
| `/var/log/frr/`, `/var/run/frr/` | Log and state directories (sockets, pid files). |
| `/usr/share/doc/frr/COPYING` | FRR's license. |

The image declares no `USER`, `CMD` or `ENTRYPOINT`: the script runs as root, and the command comes
from the node's container spec.

### Why FRR is compiled

Debian's `frr` package is built with libcap: its daemons refuse to start unless the container grants
`SYS_ADMIN`, `NET_BIND_SERVICE` and several file and identity capabilities on top of `NET_ADMIN` and
`NET_RAW`. Every node starts with all capabilities dropped, and a `network` node gets back only
`NET_ADMIN` and `NET_RAW`. Built with `--disable-capabilities` and with root as FRR's user, group and
vty group, the daemons run with those two. An attacker that compromises a router therefore gains
nothing a shell on that node would not already give.

The `configure` paths follow Debian's package (`/etc/frr`, `/var/run/frr`, daemons in
`/usr/lib/frr`), so the node's script and `vtysh` find FRR where a packaged one lives. The build
leaves out what no scenario uses: documentation, gRPC, `pim6d`, RPKI, Lua scripting and SNMP.

### Pinned inputs

Every input the build downloads by name is an `ARG` with a pinned default:

| `ARG` | Pinned value | Role |
| :--- | :--- | :--- |
| `DEBIAN_IMAGE` | `debian:13-slim@sha256:8aa5a7bf...` | Base of both stages, by index digest. |
| `FRR_VERSION` | `frr-10.7.1` | Upstream git tag cloned. |
| `FRR_COMMIT` | `f8c0b08dcb0c...` | Commit the tag must resolve to; the build fails otherwise. |

The `Dockerfile` is the source of truth. An entry in `[deployment.images.network.build_args]` overrides one
default when the backend builds the image, so a pin can be tried without editing the
`Dockerfile`; an entry naming no `ARG` fails the build. `GetConfig` reports each `ARG` with
its default. Debian's apt
packages are not pinned: apt checks their signatures, and they follow the base image's release.
A fix released upstream reaches scenarios only when these values change.

## Data flows

### A routing node comes up

```mermaid
sequenceDiagram
    participant D as domain/deployment
    participant K as Docker
    participant S as node script
    participant F as FRR daemons
    D->>K: build heracles/network from its context
    D->>K: create the container, NET_ADMIN and NET_RAW, sysctls
    K->>S: run the rendered network script
    S->>S: enable the needed daemons in /etc/frr/daemons
    S->>S: write /etc/frr/frr.conf
    S->>F: frrinit.sh start
    S->>S: tail -F /var/log/frr/frr.log onto the node's output
```

A deploy that has a node on this image builds it before any node starts; Docker's layer cache makes
the build fast while the `Dockerfile` and the build arguments are unchanged, and a changed argument
rebuilds from the first step that uses it. The first build compiles FRR and takes minutes.

A node runs FRR when its `network_device` has static routes or a `routing` block: `zebra`, `mgmtd`
and `staticd` always run, and each configured protocol or VRRP instance adds its daemon. [`domain/scenario`](../backend/domain/scenario.md) refuses a
node of these runtimes that names an image, so whatever its settings need is there.

## Boundaries

- **Configuration:** `[deployment.images.network]` (see [`[deployment]`](../../config-reference.md#deployment)):
  `image` (the tag, `heracles/network:latest`), `context` (`runners/network`) and the overrides of `build_args`. The startup diagnostics report whether
  the image is present or will be built on the next deploy.
- **Upstream sources:** the Debian base from Docker Hub (by digest), Debian's apt repositories, and
  `https://github.com/FRRouting/frr.git` at the pinned tag and commit.
- **Host resources:** none at run time beyond the node's own container. The build needs network
  access and the host's Docker daemon.
- **License:** FRR is GPL-2.0-or-later. The runtime stage carries its `COPYING`; anyone who
  distributes the built image must also offer FRR's corresponding source, which the pinned tag
  identifies.

## Invariants and errors

- The programs run with only the capabilities of the node's runtime; the image grants nothing on its
  own.
- FRR's paths match Debian's package, so configuration and tools written for a packaged FRR apply.
- A build fails when the tag does not exist upstream, resolves to another commit than
  `FRR_COMMIT`, or a build dependency is missing; the deploy then fails at its image step, before
  any node starts.
- A configuration FRR rejects is not caught at build time: it shows up in the node's log, which the
  script follows.

## Bumping FRR

1. Read the FRR release notes and security advisories between the current tag and the new one, and
   FRR's build requirements (the minimum `libyang` in particular) against the base's Debian release.
2. Find the commit the new tag points to (`git ls-remote https://github.com/FRRouting/frr.git
   'refs/tags/<tag>^{}'`) and, for a new base, its index digest.
3. To try the new pins, override them in `[deployment.images.network.build_args]` of the configuration in use,
   restart Heracles and deploy, or build by hand with `docker build --build-arg FRR_VERSION=... --build-arg
   FRR_COMMIT=... -t heracles/network:latest runners/network`.
4. To adopt them, change the `ARG` defaults in the `Dockerfile`, then run the integration tests
   below, which build them.
5. Update the values named on this page.

## Tests

T4 tests in `backend/domain/deployment` (build tag `integration`) build the image from its
`Dockerfile` defaults as `heracles/network:itest` and deploy real nodes on it: routers (`routing_integration_test.go`: OSPF, BGP,
RIP, IS-IS, authentication keys, BGP filters and maximum-prefix; `vrrp_integration_test.go`: VRRP failover),
switches and their settings (`netdevice_integration_test.go`), a firewall, a proxy and a dns node. T1 tests
there check that these runtimes run the image and need no other, and that it is built with its overrides,
refusing one that names no `ARG`; `buildargs_test.go` there checks the defaults the checkout's `config.toml` and
`docs/config-reference.md` list against the `Dockerfile`.
