# Heracles Node Library (`nodes/`)

The shared library of **reusable node types** the framework ships. A type gives a node its look
and its defaults: placing a node copies the type file into the scenario, and the node keeps there only what it changes.

This page says how the library works; each type file documents itself. The node and runtime model is described in
[`domain/scenario`](../docs/modules/backend/domain/scenario.md).

## What a type file is

A type file is a **node definition without what each placed node has of its own**: its `id`, its `name` and its
`type`. It has the fields of a scenario's node (`runtime`, `image`, `cmd`, `env`, `plant`, `interfaces`...), plus the
optional `category` (see [Categories](#categories)) and the `ui` below. The filename (without
`.yaml`) is the type id: a lowercase letter, then lowercase letters, digits, `_` and `-`, at most 63 characters.

The `ui` block is presentational metadata (icon, label, description) for the node library and the node's
configuration. The backend validates its shape and never reads it for a deploy.

Minimal example, a dashboard server defined by a public image:

```yaml
# nodes/engineering/grafana.yaml
runtime: image
image:
  ref: grafana/grafana:13.3.3
published_ports:
  - 3000:3000/tcp
ui:
  icon: layout-dashboard
  label: Grafana
```

A node of this type names it and holds only what it configures; here its variables, the rest being the type's:

```yaml
nodes:
  - name: dashboards
    type: grafana
    env: [GF_SECURITY_ADMIN_PASSWORD=lab]
```

## Types and placed nodes

- **A scenario carries its types.** The first node of a type copies its file to the scenario's `src/nodes/`, so the
  scenario runs the same over time and on another host. Changing or deleting the library's type does not reach it.
- **A field has one owner.** What a node configures is the node's, whole and even when empty; any other field is the
  type's default. In the editor, *Reset to default* gives a field back to the type. `env` is one field: a node that
  sets one variable repeats the others it needs. The `env` of a type lists every variable its script reads, and the
  script stops, naming it, when one it needs is empty (`${VAR:?message}`).
- **An imported type can be kept.** *Save to My nodes*, on a node whose type the library lacks, adds it to the library.

## Categories

The library is organized one level deep by the node's function, not by Purdue level:
the level depends on where a node is placed, not on its type. The subfolder is the
type's **category**: the frontend groups the palette and colors the node by it.
A type of the user's own, in the custom type directory, names its category in the file (`category: network`) and
shows with the built-in types of that category; one without a category shows under *My nodes*.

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
configuration file bound into a node keeps meeting the version it was written for.

## The user's own types

They are `<id>.yaml` files in the writable custom type directory (`$HERACLES_HOME/nodes/custom/`), written by the *My
nodes* page or by hand. The page writes a file whole, so a save there loses the comments put in it by hand. An id is
unique in the library: a file with the id of a built-in type is listed in *My nodes* with the reason, cannot be placed,
and can be renamed or deleted.

## Type files

Each type is reusable and scenario-independent: a public image, or a skeleton the user completes with the one piece
its runtime needs (a VM's disk, a plant's or a controller's script). What a type is for is its `ui.description`, and
why it is built as it is stands in the comment at the top of its file.

## VM appliances

`windows`, `vyos`, `pfsense`, `opnsense`, `mikrotik_chr`, `zephyr` and `rtems` are in `custom-node-examples/`, not
here. They need a disk of the user's own, so they are copied into the custom type directory when the backend first sets
up a home, and from then on are ordinary entries of My nodes.
