# runners/frr

## Purpose

`runners/frr` is a single `Dockerfile` that builds `heracles/frr`, the framework image routing
`network` nodes run on. It holds the FRR routing suite, compiled from a pinned upstream tag, and
nothing else: no Heracles code runs inside it. The backend's
[`domain/deployment`](../backend/domain/deployment.md) builds it from the context named in
`config.toml` and uses it as the base of every `network` node whose `image.packages` names no
`base`, passing any override of `[deployment.build_args.frr]` as a build argument. The node's
script, rendered by [`schema/render`](../backend/schema/render.md), writes the
FRR configuration and starts the daemons. The image calls nothing in Heracles.

## Image contents

The image is a two-stage build on `FRR_BASE_IMAGE` (Debian 13): the builder compiles FRR, and the
runtime stage copies the installed tree and adds only the Debian packages that own the shared
libraries the binaries load. The builder finds those packages itself, from `ldd` and `dpkg -S`, so
the runtime list follows the Debian release without being written by hand.

```mermaid
flowchart LR
    subgraph builder["builder: FRR_BASE_IMAGE"]
        A["apt: toolchain and -dev libraries"] --> B["git clone FRR_VERSION, check FRR_COMMIT"]
        B --> C["bootstrap.sh, configure, make"]
        C --> D["make install-strip DESTDIR=/out, no headers"]
        D --> P["ldd and dpkg -S: runtime package list"]
    end
    subgraph runtime["runtime: FRR_BASE_IMAGE"]
        E["apt: the listed packages"] --> F["copy /out, COPYING, rt_protos.d/frr.conf"]
        F --> G["mkdir /var/log/frr /var/run/frr, ldconfig"]
    end
    P --> E
    D --> F
```

| Path in the image | Role |
| :--- | :--- |
| `/usr/lib/frr/` | The daemons (`zebra`, `mgmtd`, `staticd`, `ospfd`, `ospf6d`, `bgpd`, `ripd`, `ripngd`, `isisd`, `vrrpd`, ...) and `frrinit.sh`, which starts them. |
| `/usr/bin/vtysh` | FRR's shell, for whoever works inside the node; the backend never calls it. |
| `/etc/frr/daemons` | Upstream's default daemon list, every protocol daemon off; the node's script turns on the ones it needs. |
| `/etc/frr/frr.conf` | Empty; the node's script replaces it. |
| `/etc/frr/vtysh.conf` | Upstream's default. |
| `/etc/iproute2/rt_protos.d/frr.conf` | FRR's route protocol names, so `ip route` shows `proto ospf` rather than a number. |
| `/var/log/frr/`, `/var/run/frr/` | Log and state directories (sockets, pid files). |
| `/usr/share/doc/frr/COPYING` | FRR's license. |

The image declares no `USER`, `CMD` or `ENTRYPOINT`: the daemons run as root, and the command comes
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
| `FRR_BASE_IMAGE` | `debian:13-slim@sha256:8aa5a7bf...` | Base of both stages, by index digest. |
| `FRR_VERSION` | `frr-10.7.1` | Upstream git tag cloned. |
| `FRR_COMMIT` | `f8c0b08dcb0c...` | Commit the tag must resolve to; the build fails otherwise. |

The `Dockerfile` is the source of truth. An entry in `[deployment.build_args.frr]` overrides one
default when the backend builds the image, so a pin can be tried without editing the
`Dockerfile`; an entry naming no `ARG` is refused. `GetConfig` reports each `ARG` with its default
and effective value. The checkout's `config.toml` lists the defaults as comments, and a backend
test checks them against the `Dockerfile`. Debian's apt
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
    D->>K: build heracles/frr from frr_context
    D->>K: build the node's packages layer FROM heracles/frr
    D->>K: create the container, NET_ADMIN and NET_RAW, forwarding sysctls
    K->>S: run the rendered network script
    S->>S: check /usr/lib/frr/frrinit.sh exists
    S->>S: enable the needed daemons in /etc/frr/daemons
    S->>S: write /etc/frr/frr.conf
    S->>F: frrinit.sh start
    S->>S: tail -F /var/log/frr/frr.log onto the node's output
```

A deploy that has a node on this image builds it before any node layer; Docker's layer cache makes
the build fast while the `Dockerfile` and the build arguments are unchanged, and a changed argument
rebuilds from the first step that uses it. The first build compiles FRR and takes minutes. The node's packages layer adds the tools listed in its type, such as
`iproute2`, `iptables` and `tcpdump` for the library's `router`; those packages come from the
base's Debian release.

A node runs FRR when its `network_device` has static routes or a `routing` block: `zebra`, `mgmtd`
and `staticd` always run, and each configured protocol or VRRP instance adds its daemon. When the image
has no `frrinit.sh`, the script prints an error and exits, so the node fails visibly. Validation in
[`domain/scenario`](../backend/domain/scenario.md) refuses such a node unless it builds on this
image (`image.packages` without a `base`).

## Boundaries

- **Configuration:** `frr_image` (the tag, `heracles/frr:latest`), `frr_context` (the build
  context, `runners/frr`) and the overrides of `[deployment.build_args.frr]` in
  [`[deployment]`](../../config-reference.md#deployment). The startup diagnostics report whether
  the image is present or will be built on the next deploy.
- **Upstream sources:** the Debian base from Docker Hub (by digest), Debian's apt repositories, and
  `https://github.com/FRRouting/frr.git` at the pinned tag and commit.
- **Host resources:** none at run time beyond the node's own container. The build needs network
  access and the host's Docker daemon.
- **License:** FRR is GPL-2.0-or-later. The runtime stage carries its `COPYING`; anyone who
  distributes the built image must also offer FRR's corresponding source, which the pinned tag
  identifies.

## Invariants and errors

- The daemons run as root with only the capabilities of the `network` runtime; the image grants
  nothing on its own.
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
3. To try the new pins, override them in `[deployment.build_args.frr]` of the configuration in use
   and deploy, or build by hand with `docker build --build-arg FRR_VERSION=... --build-arg
   FRR_COMMIT=... -t heracles/frr:latest runners/frr`.
4. To adopt them, change the `ARG` defaults in the `Dockerfile` and the commented defaults in the
   checkout's `config.toml` (a backend test checks the two agree), then run the integration tests
   below, which build the `Dockerfile` defaults.
5. Update the values named on this page.

## Tests

T4 tests in `backend/domain/deployment` (build tag `integration`) build the image from its
`Dockerfile` defaults as `heracles/frr:itest` and deploy real routers: `routing_integration_test.go`
(OSPFv2, OSPFv3, BGP, RIP, RIPng, IS-IS, authentication keys, BGP filters and maximum-prefix) and
`vrrp_integration_test.go` (VRRP failover). T1 tests there check that a `network` packages layer
builds on the image and that the image is built first, with its overrides, refusing one that
names no `ARG`; `buildargs_test.go` there checks the defaults the checkout's `config.toml` and
`docs/config-reference.md` list against the `Dockerfile`.
