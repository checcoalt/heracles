# Heracles Node Library (`nodes/`)

The shared library of **reusable node types** the framework ships. A scenario node
references a type by id (`type: <id>`) instead of restating a full definition, and
the resolver merges the type with the instance before validation.

This page says how the library works; each type file documents itself. The node and runtime model is described in
[`domain/scenario`](../docs/modules/backend/domain/scenario.md).

## What a type file is

A type file is a **node definition without `name` and `links`** - the same shape a
scenario node has, minus the two things that are inherently per-instance. In domain
terms it is a `rawNode`: `runtime`, `image`, `cmd`, `env`, `plant`, `controller`,
`vm`, `protocols`, plus the optional `ui` block below. The filename (without
`.yaml`) is the type id.

The `ui` block is presentational metadata (icon, label, description) for the node library and the node's
configuration. The backend validates its shape and never reads it for a deploy.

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

Each type is reusable and scenario-independent: a public image, or a skeleton the user completes with the one piece
its runtime needs (a VM's disk, a plant's or a controller's script). What a type is for is its `ui.description`, and
why it is built as it is stands in the comment at the top of its file.

## VM appliances

`windows`, `vyos`, `pfsense`, `opnsense`, `mikrotik_chr`, `zephyr` and `rtems` are in `custom-node-examples/`, not
here. They need a disk of the user's own, so they are copied into the writable custom type directory
(`$HERACLES_HOME/nodes/custom/`) when the backend first sets up a home, and from then on are ordinary entries of My
nodes.
