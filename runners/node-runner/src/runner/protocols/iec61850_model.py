"""A reader of libiec61850's ``.cfg`` model files, for GOOSE subscription.

A ``.cfg`` is libiec61850's text form of an IED's data model, generated
offline from its SCL (``.icd``/``.cid``): nested ``MODEL``, ``LD``, ``LN``,
``DO`` and ``DA`` blocks, ``DS`` data sets of ``DE`` entries, and ``GC``
GOOSE control blocks with their ``PA`` addressing. A GOOSE subscriber reads
the publisher's model to learn what a control block sends, as a real IED is
configured from the other's CID: the gocbRef, data set, APPID, destination
MAC and VLAN, and each data set member's object reference and type.
"""

from __future__ import annotations

import re
from dataclasses import dataclass, field

#: The GOOSE type of each IEC 61850 basic attribute type (libiec61850's
#: DataAttributeType); others (strings, constructed) map to none.
_ATTRIBUTE_TYPES: dict[int, str] = {
    0: "bool",  # BOOLEAN
    1: "int",  # INT8
    2: "int",  # INT16
    3: "int",  # INT32
    4: "int",  # INT64
    6: "int",  # INT8U
    7: "int",  # INT16U
    8: "int",  # INT24U
    9: "int",  # INT32U
    10: "real",  # FLOAT32
    11: "real",  # FLOAT64
    12: "int",  # ENUMERATED
    22: "timestamp",  # TIMESTAMP
    23: "quality",  # QUALITY
    25: "dbpos",  # CODEDENUM (Dbpos and its 2-bit kin)
}

_HEAD = re.compile(r"^\s*([A-Z]+)\((.*?)\)\s*(=.*)?;?\s*(\{)?\s*$")


@dataclass(frozen=True)
class GooseSubscription:
    """What a GOOSE control block publishes, as a subscriber needs it.

    ``members`` lists each data set entry in order as ``(object reference,
    GOOSE type)``; a structured entry (a whole data object) has type None.
    """

    gocbref: str
    dataset_ref: str
    go_id: str
    appid: int
    dst_mac: str
    vlan_id: int
    vlan_priority: int
    members: tuple[tuple[str, str | None], ...]


@dataclass
class _Gocb:
    """A parsed GOOSE control block."""

    ln: str
    go_id: str
    dataset: str
    vlan_priority: int = 4
    vlan_id: int = 0
    appid: int = 0
    dst_mac: str = ""


@dataclass
class _Device:
    """A parsed logical device: its data attributes' types, data sets and control blocks."""

    types: dict[str, int] = field(default_factory=dict)
    datasets: dict[str, tuple[str, list[str]]] = field(default_factory=dict)
    gocbs: dict[str, _Gocb] = field(default_factory=dict)


class IedModel:
    """An IED's model as a ``.cfg`` describes it, enough to subscribe to its GOOSE."""

    def __init__(self, ied: str, devices: dict[str, _Device]) -> None:
        """Hold the IED name and its logical devices by instance name."""
        self.ied = ied
        self._devices = devices

    def subscription(self, gocb: str) -> GooseSubscription:
        """Resolve a GOOSE control block, by name (``gcbEvents``) or reference.

        A reference names its logical device (``simpleIOGenericIO/LLN0$GO$gcbEvents``);
        a bare name must be unique across the model.

        Raises:
            ValueError: if no (or more than one) control block matches, or its
                data set is not in the model.
        """
        name = gocb.rsplit("$", 1)[-1]
        ld_prefix = gocb.split("/", 1)[0] if "/" in gocb else None
        found = [
            (inst, device.gocbs[name])
            for inst, device in self._devices.items()
            if name in device.gocbs and (ld_prefix is None or self.ied + inst == ld_prefix)
        ]
        if len(found) != 1:
            raise ValueError(
                f"GOOSE control block {gocb!r} matches {len(found)} in the model of {self.ied!r}"
            )
        inst, block = found[0]
        device = self._devices[inst]
        if block.dataset not in device.datasets:
            raise ValueError(f"data set {block.dataset!r} of {gocb!r} is not in the model")
        ds_ln, entries = device.datasets[block.dataset]
        ld = self.ied + inst
        members = tuple(self._member(ld, inst, entry) for entry in entries)
        return GooseSubscription(
            gocbref=f"{ld}/{block.ln}$GO${name}",
            dataset_ref=f"{ld}/{ds_ln}${block.dataset}",
            go_id=block.go_id,
            appid=block.appid,
            dst_mac=block.dst_mac,
            vlan_id=block.vlan_id,
            vlan_priority=block.vlan_priority,
            members=members,
        )

    def _member(self, ld: str, inst: str, entry: str) -> tuple[str, str | None]:
        """Turn a data set entry (``GGIO1$ST$SPCSO1$stVal``) into its reference and type."""
        target_ld, _, local = entry.rpartition("/")
        if target_ld:
            ld, inst = target_ld, target_ld.removeprefix(self.ied)
        parts = local.split("$")
        # The second part is the functional constraint, which a reference omits
        path = [parts[0], *parts[2:]] if len(parts) > 2 else parts
        reference = f"{ld}/{path[0]}." + ".".join(path[1:]) if len(path) > 1 else f"{ld}/{path[0]}"
        attribute = self._devices.get(inst, _Device()).types.get(".".join(path))
        return reference, _ATTRIBUTE_TYPES.get(attribute) if attribute is not None else None


def parse_model(text: str) -> IedModel:
    """Parse a libiec61850 ``.cfg`` model.

    Raises:
        ValueError: if the text is not a model, or a block is malformed.
    """
    ied = ""
    devices: dict[str, _Device] = {}
    # The open blocks, innermost last: (kind, name)
    stack: list[tuple[str, str]] = []
    device: _Device | None = None
    current_ds: list[str] | None = None
    current_gocb: _Gocb | None = None
    for number, raw in enumerate(text.splitlines(), start=1):
        line = raw.strip()
        if not line:
            continue
        if line.startswith("}"):
            if not stack:
                raise ValueError(f"line {number}: closing brace with no open block")
            kind, _ = stack.pop()
            if kind == "DS":
                current_ds = None
            elif kind == "GC":
                current_gocb = None
            continue
        match = _HEAD.match(line)
        if match is None:
            raise ValueError(f"line {number}: {line!r} is not a model element")
        kind, args, _value, opens = match.groups()
        fields = args.split()
        if kind == "MODEL":
            ied = fields[0] if fields else ""
        elif kind == "LD":
            device = devices.setdefault(fields[0], _Device())
        elif kind in ("DO", "DA") and device is not None:
            path = [n for k, n in stack if k in ("LN", "DO", "DA")] + [fields[0]]
            if kind == "DA" and len(fields) >= 3:
                device.types[".".join(path)] = int(fields[2])
        elif kind == "DS" and device is not None:
            ln = next((n for k, n in reversed(stack) if k == "LN"), "LLN0")
            current_ds = []
            device.datasets[fields[0]] = (ln, current_ds)
        elif kind == "DE" and current_ds is not None:
            current_ds.append(fields[0])
        elif kind == "GC" and device is not None and len(fields) >= 3:
            ln = next((n for k, n in reversed(stack) if k == "LN"), "LLN0")
            current_gocb = _Gocb(ln=ln, go_id=fields[1], dataset=fields[2])
            device.gocbs[fields[0]] = current_gocb
        elif kind == "PA" and current_gocb is not None and len(fields) == 4:
            current_gocb.vlan_priority = int(fields[0])
            current_gocb.vlan_id = int(fields[1])
            current_gocb.appid = int(fields[2])
            mac = fields[3].lower()
            current_gocb.dst_mac = ":".join(mac[i : i + 2] for i in range(0, 12, 2))
        if opens:
            stack.append((kind, fields[0] if fields else ""))
    if not ied:
        raise ValueError("not a libiec61850 model: no MODEL block")
    return IedModel(ied, devices)
