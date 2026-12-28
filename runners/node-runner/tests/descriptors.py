"""Bindings as the backend sends them: every default of the shipped protocols/ written in."""

import re
from collections.abc import Mapping
from pathlib import Path

from runner.node import _at_node_step
from runner.spec import ProtocolBinding

_LIBRARY = Path(__file__).resolve().parents[3] / "protocols"


def with_defaults(protocol: str, role: str, config: Mapping[str, str]) -> dict[str, str]:
    """Return config with the default of each setting it leaves unset, of those role has."""
    filled = dict(config)
    for field in (_LIBRARY / f"{protocol}.yaml").read_text().split("\n  - key: ")[1:]:
        default = re.search(r'^    default: "?(.*?)"?$', field, re.MULTILINE)
        roles = re.search(r"^    roles: \[(.*)\]$", field, re.MULTILINE)
        if default and (roles is None or role in roles[1].split(", ")):
            filled.setdefault(field.partition("\n")[0], default[1])
    return filled


def bind(
    protocol: str, role: str, config: Mapping[str, str], signals: Mapping[str, str]
) -> ProtocolBinding:
    """Return a binding with its protocol's defaults in config, of a node that steps at 100 ms."""
    config = with_defaults(protocol, role, config)
    return _at_node_step(ProtocolBinding(protocol, role, config, dict(signals)), 0.1)
