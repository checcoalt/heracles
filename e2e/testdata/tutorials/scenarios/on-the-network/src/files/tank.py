"""A water tank draining through an open outlet (Torricelli's law).

State   level   water height, in metres
Input   inflow  fill rate, in metres of level per second; 0 until a node writes it
"""

import math

# The signals this plant publishes and reads; Heracles reads them from here.
SENSORS = ("level",)
ACTUATORS = ("inflow",)

# Lumped outlet coefficient: with no inflow the level falls at
# OUTLET * sqrt(level) metres per second, so a full tank drains faster.
OUTLET = 0.02


def initial():
    """Start with the tank 80 cm full."""
    return {"level": 0.8}


def derivatives(state, inputs):
    """Inflow raises the level; the outlet lowers it."""
    level = max(state["level"], 0.0)
    return {"level": inputs["inflow"] - OUTLET * math.sqrt(level)}


def outputs(state, inputs):
    """What the level transmitter on the tank measures."""
    return {"level": state["level"]}
