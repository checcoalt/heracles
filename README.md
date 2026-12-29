<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
    <img src="docs/images/logo-light.svg" alt="Heracles" width="420">
  </picture>
</h1>

<p align="center"><strong>A cyber-physical experimentation framework for operational technology.</strong></p>

<p align="center">
  <a href="https://github.com/checcoalt/heracles/actions/workflows/quality.yml"><img src="https://github.com/checcoalt/heracles/actions/workflows/quality.yml/badge.svg" alt="quality"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0--or--later-blue.svg" alt="License: AGPL v3+"></a>
  <a href="https://arxiv.org/abs/2612.01987"><img src="https://img.shields.io/badge/arXiv-2612.01987-b31b1b.svg" alt="arXiv"></a>
</p>

<p align="center"><img src="docs/images/readme-editor.gif" alt="The scenario editor: a Linux endpoint is dragged from the library, linked to the switch and deployed with the rest of a water treatment scenario, whose signals then change live" width="900"></p>

Heracles builds an OT system on one Linux host, runs it, and records what happens in it. You
draw the system as a scenario: physical processes, PLCs and controllers, industrial protocols, the
networks that join them, and the machines around them. Heracles deploys it as containers and
virtual machines wired by the host's kernel, then lets you watch, change and record it while it
runs, from the GUI, the API or Python.

It is meant for OT security research, teaching, and testing protocols and devices. Heracles ships no
attacker or defender agents: you bring your own as nodes of the scenario, and the framework records
what they do.

## What you can build

- **Processes and control.** Plant models in Python or as FMUs, OpenPLC programs, Python
  controllers, and real devices on the host's serial and network ports.
- **Industrial protocols.** Modbus/TCP, EtherNet/IP, DNP3, OPC UA, IEC 61850 MMS and GOOSE, MQTT
  and CANopen, each as client or server on any node.
- **Networks.** Switched LANs with per-link delay, jitter, loss and rate; routers with static
  routes, OSPF, BGP, RIP, IS-IS and VRRP; firewalls; WireGuard tunnels; DNS and controlled internet
  access.
- **Wireless and field buses.** Wi-Fi access points, stations and mesh, open to WPA3-Enterprise;
  CAN buses.
- **Machines.** Container nodes from a library (engineering workstations, SCADA, historians,
  monitoring, Kali, Caldera, Zeek, Suricata) or your own image, and QEMU virtual machines such as
  firewalls, routers, Windows hosts and RTOS targets.
- **Hardware in the loop.** Real ports and radios of the host joined to the emulated network.
- **Recorded runs.** Every run keeps its signals, traffic captures, logs and the scenario it ran,
  and the Python SDK drives repeatable experiment episodes.

## Quick start

On a Linux host with Docker:

```bash
git clone https://github.com/checcoalt/heracles && cd heracles
bash scripts/docker-run.sh
```

Then open <http://127.0.0.1:8080>. Windows (WSL2), macOS, the published image and building from
source are covered in [Installing and running](docs/install.md).

## How it works

```mermaid
flowchart LR
    S["Scenario<br/>(YAML and files)"] --> C["Control plane"]
    C --> N["Containers and VMs<br/>wired by the host kernel"]
    G["GUI"] --> C
    A["Connect API"] --> C
    P["Python SDK"] --> C
    N --> R["Recorded runs<br/>signals, captures, logs"]
```

A scenario is a directory of YAML and files. The control plane turns it into containers and VMs,
connects them with veth pairs, bridges, emulated radios and CAN interfaces in their own network
namespaces, and applies each node's egress and firewall rules on the host. The GUI, the
[Connect API](docs/modules/proto.md) and the [Python SDK](docs/modules/sdk/python.md) all talk to
the same control plane.

## Documentation

<https://checcoalt.github.io/heracles/>

## Citing Heracles

```bibtex
@article{altiero2026heracles,
  title   = {Heracles: An AI-Enabled Hybrid Cyber Range for OT Security},
  author  = {Altiero, Francesco and Cotroneo, Domenico},
  journal = {arXiv preprint arXiv:2612.01987},
  year    = {2026},
  doi     = {10.48550/arXiv.2612.01987}
}
```

## Contributing and license

Contributions are welcome: see [CONTRIBUTING.md](CONTRIBUTING.md), and report vulnerabilities as
described in [SECURITY.md](SECURITY.md). Heracles is released under the GNU Affero General Public
License v3.0 or later; the node images each host builds include GPL components, whose sources are
listed in [Packaging](docs/modules/packaging.md).
