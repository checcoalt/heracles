"""Node runtime loops and their building blocks.

A runtime loop is what a node *does* every cycle: a controller node runs a PLC
scan over a function-block program; a plant node steps its physics through its
script or FMU model. This package holds those loops and the pieces they compose
from. The function-block library (`blocks`) is pure, stateful control math with
no I/O of its own.
"""
