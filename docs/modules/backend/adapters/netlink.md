# adapters/netlink

## Purpose

`backend/adapters/netlink` programs the kernel's networking for the scenario mediums through the netlink API (`vishvananda/netlink` and `vishvananda/netns`), with no external command. It creates the veth pairs that carry wired links between node namespaces and conditions each direction with netem; it lends real host ports to a node (a macvlan, a whole interface moved in and out, a bridge inside the node); it addresses and renames interfaces that other adapters placed; and it isolates the ports of a scenario's management bridge. It sits in the adapter layer and holds no domain logic: it validates its own specs and turns them into kernel calls. Its callers are `domain/medium/ethernet` (links and conditioning), `domain/medium/hardware` (host ports), `domain/medium/wifi` (radio addressing and renaming) and `domain/deployment` (management bridge isolation and the host veth of a node). It calls the kernel, and [nsthread](internal/nsthread.md) to change a device from inside its namespace. Every operation is traced at `TRACE` on the logger its context carries, with `failed=true` on error; the error goes back to the caller, which logs the outcome (see [logging](../logging.md)).


## Data model

```mermaid
classDiagram
    class Client {
        -netemLimit uint32
        +Create(ctx, LinkSpec, tapped) error
        +Remove(ctx, LinkSpec) error
        +SetConditioning(ctx, IfaceRef, Conditioning) error
        +AssignAddress(ctx, AddressSpec) error
        +Macvlan(ctx, MacvlanSpec) error
        +MoveToNetns(ctx, MoveSpec) error
        +MoveToHost(ctx, MoveSpec) error
        +Bridge(ctx, BridgeSpec) error
        +RemoveInNetns(ctx, IfaceRef) error
        +IsolatePort(ctx, port) error
        +HostVeth(ctx, netns, ip) string
    }
    class IfaceRef {
        +Netns string
        +Iface string
    }
    class AddressSpec {
        +MAC string
        +Address string
        +Gateway string
        +Routes string list
    }
    class Endpoint {
        +Bridge string
        +Egress Conditioning
    }
    class LinkSpec {
        +A Endpoint
        +B Endpoint
    }
    class Conditioning {
        <<schema>>
    }
    AddressSpec *-- IfaceRef : embeds
    Endpoint *-- AddressSpec : embeds
    Endpoint *-- Conditioning : Egress
    LinkSpec *-- "2" Endpoint
    Client ..> LinkSpec
    Client ..> AddressSpec
    Client ..> IfaceRef
```

| Type | Role |
| :--- | :--- |
| `Client` | Holds only the netem queue length (`[ethernet] netem_limit`) every conditioned direction uses. |
| `IfaceRef` | One interface in one namespace, named by the namespace's absolute path (`/proc/<pid>/ns/net`). |
| `AddressSpec` | An `IfaceRef` plus an optional MAC, CIDR address, gateway, and the destinations routed through the gateway (the default route when none). |
| `Endpoint` | One end of a veth link, or an interface with no cable: an `AddressSpec`, the `schema.Conditioning` of the frames it transmits, and the `Bridge` in its namespace it joins, when that bridge exists. |
| `LinkSpec` | A veth pair joining endpoints A and B in two different namespaces; A owns the pair. |
| `MacvlanSpec`, `MoveSpec`, `BridgeSpec` | The three ways of lending a host port: a macvlan over it, the whole interface moved into the node, a bridge inside the node joining it with the node's link veths. |

Every spec has a `Validate` that checks interface names against the kernel's rules (at most 15 characters of alphanumerics, `_`, `.` and `-`, starting with an alphanumeric), absolute namespace paths, CIDRs, and a gateway inside the interface's subnet. `ValidateIfaceName` and `TapName` are exported for scenario validation, the wireless adapter and the capture domain.

## Data flows

### Creating a link

```mermaid
flowchart TD
    v{"Validate"} -- fails --> e0["error, nothing created"]
    v -- ok --> open["open both namespaces"]
    open --> veth{"add the veth pair, each end in its namespace with its name and MAC"}
    veth -- "a name is taken" --> e0
    veth -- ok --> a{"configure A: up, address, condition"}
    a -- fails --> rb["delete A, which deletes its peer"] --> e2["error"]
    a -- ok --> b{"configure B"}
    b -- fails --> rb
    b -- ok --> done["link up"]
```

The pair is born with each end in its node's namespace, under its final name and MAC, so neither ever takes a name or an ifindex in the host namespace. For a captured link both ends then get a tap, and `Create` calls the `tapped` function it was given while they are still down, so the captures opened there miss no frame. Each end is brought up, addressed and, when its egress is conditioned, conditioned. A failure at any step leaves no interface behind. `Remove` deletes both endpoints and their taps; an interface or a namespace already gone counts as removed, and both ends are tried, because a capture socket can keep a namespace alive after its path vanished.

### An interface with no cable

`CreateUnplugged` creates an endpoint that no cable reaches: present, administratively up and addressed, without a carrier (`NO-CARRIER`), as a network card with nothing plugged in. It is a dummy device born inside the node's namespace, whose carrier is turned off before it goes up, so it is never seen with one and takes no IPv6 link-local address. ARP and multicast are on, as on a veth. It has no peer, so nothing of it exists on the host or as a second interface in the node, and it dies with the namespace. It refuses conditioning, which only a cable has. On failure it removes the device; `RemoveInNetns` removes it later, for example before a veth end takes its name.

### Conditioning a direction

```mermaid
flowchart LR
    tx["frame sent on the endpoint"] --> filter["clsact egress: matchall mirror, pipe"]
    filter --> tap["tap htx-hash: records the frame as sent"]
    filter --> netem["root netem: delay, jitter, loss, corruption, rate"]
    netem --> wire["veth peer"]
```

netem acts on egress only, so each direction is conditioned on the endpoint it leaves from. A capture on the veth would see frames only after netem, so the ends of a captured link get a tap when they are created: a dummy interface named `TapName(iface)`, which starts with `schema.TapPrefix`, up, with IPv6 address generation off so it never sends frames of its own, fed by a `matchall` mirror on the egress hook. The mirror takes the last filter priority, after the rules a network node's own script adds to clsact. The tap lasts as long as the cable, whatever the conditioning. It costs one copy of each frame's descriptor: nothing measurable up to a few thousand frames per second, and up to a third of the highest rate of small frames a veth reaches.

`SetConditioning` is one request that puts all the values of the direction in its root netem, creating it when there is none. An absent corruption or rate would leave the old one in the kernel, so each is always sent, also as none. The frames already waiting in the netem keep the time they were due at: none is lost, and those sent after a delay was shortened may overtake them. A direction lifted while the link runs keeps a netem that imposes nothing. The first conditioning of a direction that has no netem is the one change that can lose a frame on the cable: the kernel holds the interface's transmission for an instant while it puts the qdisc in, and a frame sent then is dropped, after the tap has recorded it. A netem on every clean cable would avoid it, at a cost on every frame of the run (about a fifth of the highest rate of small frames), so there is none.

### Lending a host port

A macvlan is born in the node. A passthrough port is moved whole: it travels under a random name, so a name in use on either side never stops it, is renamed inside the node and brought up; if that fails, it goes back to the host under its own name, so a host port is never destroyed or stranded. While lent it carries its host name in its alias, `heracles:<name>`, which replaces any alias it had. `Bridge` joins the claimed port with the node's link veths, each member up and explicitly promiscuous, since some USB NIC drivers miss the promiscuity the bridge requests. `MoveToHost` moves the port out, then clears its promiscuous mode and its alias and restores its name. When the node's namespace is already gone, the kernel has returned the port under the name it had in the node, or an invented one, and `MoveToHost` finds it by its alias; another lent port holding the name gives it up until its own return.

### Management bridge

`IsolatePort` sets the `isolated` flag on one port of the scenario's management bridge, so the node behind it reaches the host but no other isolated port, by any kind of frame. The flag dies with the port, so the deployment domain sets it after every container start, on that container's port. `HostVeth` follows a node's management interface to its veth peer in the host namespace and returns its name, which names that port and anchors the node's egress rules against source spoofing.

## Boundaries

- **Configuration keys:** `[ethernet] netem_limit` (see the [configuration reference](../../../config-reference.md)), passed to `New` by the composition root.
- **Host resources:** network namespaces under `/proc/<pid>/ns/net` and the process's own `/proc/self/ns/net` (every host-side call goes through a handle on it, never through the calling thread's namespace); veth, dummy (tap, uncabled interface), macvlan and bridge interfaces; clsact and netem qdiscs and matchall filters; addresses and routes inside node namespaces; the `isolated` flag of the management bridge's ports.
- **Privileges:** `CAP_NET_ADMIN` for every change and `CAP_SYS_ADMIN` to open a handle in a namespace; without them every kernel operation fails with `EPERM`, after validation has run.

## Invariants and errors

- Every public method validates its input before any kernel call; the values given to `SetConditioning` are validated by its caller (`schema.Conditioning.Validate`).
- `Create`, `CreateUnplugged`, `Macvlan` and `Bridge` leave nothing behind on failure; a host port moved into a node is returned under its original name if its placement fails.
- `Remove` and `RemoveInNetns` are idempotent: an interface or namespace already gone counts as removed.
- A gateway route brings a down interface up first; an interface without a gateway keeps its state, so a radio still to be retyped is not raised early.
- Errors name the operation and the interface (`create link eth1-eth1: configure endpoint B: ...`) and wrap the kernel's error.

## Tests

- T1: `spec_test.go`, `conditioning_test.go` and `links_test.go` cover spec validation, the netlink objects conditioning installs, and the pure helpers (temporary names, address lookups, routes); `client_test.go` checks, without privileges, that every method refuses bad input and that a missing namespace fails or counts as removed.
- T4: `client_integration_test.go` (`//go:build integration`, root) runs real links with addresses and routes, nothing left behind by a name already taken, conditioning with traffic and the taps, each change replacing every value and losing no frame under way, the uncabled interface (address, MAC, no carrier, nothing left behind, replaced by a cable), joining a bridge again, hardware attachment, two lent ports coming back under each other's names, bridge port isolation, and removal after the namespace path vanished.
- `client.go` holds only kernel calls; its success paths run only in T4.
