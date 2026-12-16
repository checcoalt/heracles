# Heracles Node Library (`nodes/`)

The shared library of **reusable node types** the framework ships. A scenario node
references a type by id (`type: <id>`) instead of restating a full definition, and
the resolver merges the type with the instance before validation.

This document is the **living map** of the library: it lists every type file, what
it is, and why it belongs here. Keep it in sync with the files - when a type is
added, removed, or changes, update the table in the same change. The node and runtime model is described in
[`domain/scenario`](../docs/modules/backend/domain/scenario.md).

## What a type file is

A type file is a **node definition without `name` and `links`** - the same shape a
scenario node has, minus the two things that are inherently per-instance. In domain
terms it is a `rawNode`: `runtime`, `image`, `cmd`, `env`, `plant`, `controller`,
`vm`, `protocols`, plus the optional `ui` block below. The filename (without
`.yaml`) is the type id.

It is **not** the old editor catalog. old_heracles descriptors carried a full GUI
form schema (`config_fields`, `purdue_layers`, `category`, `sealed`, `warnings`)
that drove a wizard-only authoring flow; that is out of scope here - Heracles types
are authored as plain YAML. The one thing kept is `ui`: presentational metadata
(icon, display label) for the node config modal and the available node-library picker.
The backend validates only its shape and never reads it for deployment or
validation logic.

Minimal example - an attacker workstation defined by a public image:

```yaml
# nodes/attack/kali.yaml
runtime: image
image:
  ref: kalilinux/kali-rolling@sha256:007d88a0c53beea522372fcb259cf07e2134e1fbeb10ac5dcfdaf2b56a3ee8cd
cmd: [sleep, infinity]
ui:
  icon: Terminal
  label: "Kali Attacker"
```

A scenario then instantiates it, supplying the per-instance parts:

```yaml
nodes:
  - name: attacker
    type: kali
# Add a second node before defining a link: every link requires two endpoints.
```

## Resolution and merge

- **Local-first lookup.** A `type: <id>` resolves from `scenarios/<id>/src/nodes/`
  first, then this shared `nodes/` library (configured by `paths.node_types_dir`).
  Export inlines the referenced type into the scenario's `src/nodes/`, so the same
  scenario resolves from the library before export and from the local copy after.
- **Shallow merge.** The instance overlays the type field-by-field at the top
  level: any block the instance sets (`runtime`, `image`, `plant`, ...) replaces
  the type's. `env` is the exception - merged by `K=V` key, instance wins. To
  change one nested value, the instance restates the whole block.

## Categories

The library is organized one level deep by the node's function, not by Purdue level:
the level depends on where a node is placed, not on its type. The subfolder is the
type's **category**: the frontend groups the palette and colors the node by it, and
placing a type copies it into the scenario node's `category`. The resolver ignores
it: `type: kali` is looked up by id in every subfolder. Moving a type changes its
category, so the `category` of the scenario nodes using it must follow.

| Category | What goes there |
| :--- | :--- |
| `field/` | The physical process and field devices: plants, field buses, real devices. |
| `control/` | Controllers running the process logic. |
| `engineering/` | Supervision and process data: SCADA/HMI, historians, telemetry, brokers. |
| `network/` | Forwarding devices: switches, routers, firewalls, access points, uplinks. |
| `services/` | Network services other nodes rely on: DNS, RADIUS, time (NTP, PTP), PKI, proxies. |
| `defense/` | Defensive tooling, the counterpart of `attack/`: network IDS, log collection and storage (SIEM). |
| `attack/` | Adversary tools the experimenter drives. |
| `endpoints/` | Generic hosts. |
| `debugging/` | Instrumentation probes. |

Image references are pinned to exact tags (a digest for Kali, which has none), so a
seeded configuration keeps meeting the version it was written for.

## Type files

Each type is genuinely reusable and scenario-independent: it is defined by a public
image, or by a skeleton the user completes with the one per-scenario piece a runtime
inherently needs (a VM's disk; a plant/controller's script and signal names - the
node config modal's "Detect from script" fills the latter in from the attached
script instead of hand-typing). Signal/protocol bindings that differ per scenario
otherwise stay in the scenario, not here.

| Type | Runtime | Image / source | Purpose |
| :--- | :--- | :--- | :--- |
| [`plant`](field/plant.yaml) | `plant` | none (runs the runner) | Physical-process skeleton; user supplies `files/plant.py`, signal names auto-detected via the node config modal's "Detect from script". |
| [`can-bus`](field/can-bus.yaml) | `bus` | none (shared kernel medium) | Controller Area Network (ISO 11898) broadcast fieldbus. Taps plant sensors/actuators and controllers onto a shared virtual CAN medium. |
| [`real-device`](field/real-device.yaml) | `hardware` | framework-pinned (`hardware.image`) | A real device or segment on one of the host's own ports, bridged onto this node's links. `port` is a logical name the deploying host resolves under `[hardware.ports]`; switch the node's Hardware tab to "Wi-Fi access point" to claim a real radio and broadcast a network instead. |
| [`plc`](control/plc.yaml) | `controller` | none (runs the runner) | Controller skeleton; user supplies `files/controller.py`, signal names auto-detected via the node config modal's "Detect from script". |
| [`openplc`](control/openplc.yaml) | `openplc` | framework-built (`deployment.openplc_image`, `runners/openplc-runner/`) | Real OpenPLC Runtime v4 with the Heracles bridge serving its protocols and field bus through the program's located variables (or a legacy `openplc.io` map); program via the OpenPLC Editor v4 desktop app, or attach an instance-level `openplc.program` to auto-provision a compiled program at deploy. |
| [`ignition`](engineering/ignition.yaml) | `image` | `ref` on `inductiveautomation/ignition:8.1.44` | Real Ignition SCADA Gateway (Inductive Automation): web-based SCADA/HMI, OPC-UA server on 62541, Gateway UI on 8088/8043. Scriptable from a plant/controller node via the `opcua` protocol binding (see `protocols/opcua.yaml`). |
| [`fuxa`](engineering/fuxa.yaml) | `image` | `build` on `frangoteam/fuxa:1.3.5` | Open-source web-based SCADA/HMI (FUXA), UI on port 1881, built with its OPC UA, Modbus and EtherNet/IP drivers (a node has no egress to fetch them at run time). FUXA is itself the protocol client: device connections to other nodes are configured from its own web UI, not via a protocol binding. A project export seeded at `/etc/fuxa/project.fuxap` is imported at the container's first start. |
| [`influxdb`](engineering/influxdb.yaml) | `image` | `ref` on `influxdb:2.7.12` | Time-series historian for process signals and telemetry. |
| [`telegraf`](engineering/telegraf.yaml) | `image` | `ref` on `telegraf:1.38.4` | Metrics collector forwarding OT/IT signals to InfluxDB; its config is bound from the scenario. |
| [`grafana`](engineering/grafana.yaml) | `image` | `ref` on `grafana/grafana:13.3.3` | Process dashboards on port 3000. |
| [`mosquitto`](engineering/mosquitto.yaml) | `image` | `build` on `eclipse-mosquitto:2.0.22` | Dedicated MQTT broker on 1883 for the `mqtt` client bindings (plain, JSON, Sparkplug B) and real MQTT devices; anonymous unless a `name:password` users file is seeded at `/mosquitto/config/users`. |
| [`switch`](network/switch.yaml) | `network` | `packages` on `debian:12.15-slim` | Layer-2 switch: bridges every data interface it terminates (one per link) into one broadcast domain; ports auto-discovered at container start. |
| [`router`](network/router.yaml) | `network` | `packages` on the framework FRR image | Layer-3 router: forwards traffic between the subnets its links attach to; optional NAT through `network_device.nat` in the Networking tab. |
| [`firewall`](network/firewall.yaml) | `network` | `packages` on the framework FRR image | Layer-3 firewall: routes like `router`, but FORWARD defaults to deny; `network_device.forward_allow` opens specific interface pairs, each optionally narrowed by protocol (`tcp`/`udp`/`icmp`), source/destination address, destination port, and source MAC. Networking tab's VPN group can also terminate a WireGuard (`wg0`) tunnel. |
| [`internet`](network/internet.yaml) | `network` | `packages` on the framework FRR image | NAT uplink to the real internet through the node's management interface, with `egress: internet` by default. |
| [`access-point`](network/access-point.yaml) | `image` | `packages` on `debian:12.15-slim` | Simulated Wi-Fi access point: one radio in role `ap` (`wlan0`), broadcasting `heracles-ap`; a station node's own radio links to it on the canvas. |
| [`dns`](services/dns.yaml) | `dns` | `packages` on `debian:12.15-slim` | The scenario's own DNS (dnsmasq): authoritative for its `dns.records` zone (name -> node, node.iface, or IPv4), NXDOMAIN for anything else, every query logged; a node uses it through its `resolver`. |
| [`radius-server`](services/radius-server.yaml) | `image` | `packages` on `debian:12.15-slim` | FreeRADIUS AAA backend for WPA2/3-Enterprise (802.1X) radios: bootstraps its own demo CA/cert at start, accepts NAS clients per instance env `RADIUS_SHARED_SECRET`/`RADIUS_CLIENTS_CIDR`, authenticates PEAP/TTLS-MSCHAPv2 stations from `RADIUS_USERS`. |
| [`proxy`](services/proxy.yaml) | `proxy` | `packages` on `debian:12.15-slim` | Service proxy: one real external service exposed on this node's own address at its real ports (socat); egress derived from the upstream, resolved once per deploy. |
| [`ntp-server`](services/ntp-server.yaml) | `image` | `packages` on `debian:12.15-slim` | chrony NTP server on UDP 123, serving the shared host clock without adjusting it. |
| [`ptp-grandmaster`](services/ptp-grandmaster.yaml) | `image` | `packages` on `debian:12.15-slim` | IEEE 1588 grandmaster (linuxptp), Ethernet L2 transport, E2E delay, software timestamps, on `PTP_IFACE`. |
| [`ptp-slave`](services/ptp-slave.yaml) | `image` | `packages` on `debian:12.15-slim` | IEEE 1588 slave-only clock, free-running: it logs master offset and path delay without steering the shared host clock. |
| [`step-ca`](services/step-ca.yaml) | `image` | `ref` on `smallstep/step-ca:0.30.2` | Private CA on HTTPS 9000 with an ACME provisioner, initialized at first start. |
| [`zeek`](defense/zeek.yaml) | `image` | `ref` on `zeek/zeek:8.0.12` | Zeek network monitor on `CAPTURE_IFACE` (default `eth1`), for example a switch's mirror port; JSON logs in `/var/log/zeek`. |
| [`suricata`](defense/suricata.yaml) | `image` | `build` on `jasonish/suricata:8.0.8` | Suricata IDS with the ET Open rules fetched at build, on `eth1`; extra rules seeded at `/opt/suricata/etc/rules/local.rules`, alerts in `/opt/suricata/log/eve.json`. |
| [`loki`](defense/loki.yaml) | `image` | `ref` on `grafana/loki:3.7.11` | Log store on HTTP 3100, queried from a `grafana` node. |
| [`vector`](defense/vector.yaml) | `image` | `ref` on `timberio/vector:0.63.0-debian` | Log collector: syslog on 514 UDP/TCP to Loki at `LOKI_URL`, or JSON lines on stdout. |
| [`fluent-bit`](defense/fluent-bit.yaml) | `image` | `ref` on `fluent/fluent-bit:5.2.1-debug` | Log collector, same pipeline as `vector`. |
| [`opensearch`](defense/opensearch.yaml) | `image` | `ref` on `opensearchproject/opensearch:3.10.1` | Single-node search and analytics store on HTTP 9200, security plugin off; heavy (2 GiB). |
| [`opensearch-dashboards`](defense/opensearch-dashboards.yaml) | `image` | `ref` on `opensearchproject/opensearch-dashboards:3.10.0` | Web UI on 5601 (published) for an `opensearch` node set in `OPENSEARCH_HOSTS`. |
| [`kali`](attack/kali.yaml) | `image` | `packages` on `kalilinux/kali-rolling` (digest) | Attacker workstation: base tools + OT client libs (pymodbus, pycomm3) preinstalled (hash-tagged build). |
| [`caldera`](attack/caldera.yaml) | `image` | `build` on `python:3.12.16-slim-bookworm` | MITRE Caldera 5.3.0 adversary-emulation server on 8888, with Magma, sandcat and Atomic Red Team. |
| [`linux`](endpoints/linux.yaml) | `image` | `packages` on `debian:12.15-slim` | Generic Linux endpoint: a reusable host to place anywhere. |
| [`wireshark`](debugging/wireshark.yaml) | `image` | `ref` on `lscr.io/linuxserver/wireshark:4.6.10-r1-ls338` | Wireshark with a full desktop GUI in the browser (port 3000), for mirror-port capture. |

## VM appliance examples

`windows`, `vyos`, `pfsense`, `opnsense`, `mikrotik_chr`, `zephyr`, and `rtems` are **not**
listed above: a `vm` type has no image to hash-tag or packages to preinstall, so unlike
every other type in this table there is nothing framework-specific about them - they are
ordinary, user-editable custom types, and living in this read-only catalog only meant a
user could see but never edit or delete them. They now ship as
`custom-node-examples/`, seeded into the writable custom
node-type directory (`$HERACLES_HOME/nodes/custom/`) the first time the backend bootstraps a
home, and from then on are ordinary My Nodes entries. Their setup rationale (why each
`firmware`/`nic`/`kind` choice, cross-referenced against a real verified boot) lives in
`docs/vm-appliance-defaults.md`; the per-guest disk
preparation procedure is unchanged, in
`docs/vm-appliance-setup.md`.
