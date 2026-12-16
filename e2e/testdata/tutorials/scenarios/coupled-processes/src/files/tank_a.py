"""The upper tank: filled by the inflow valve, it drains into the lower tank.

A flowmeter on the pipe between the tanks measures what leaves it.
"""

import math

# The signals this plant publishes and reads; Heracles reads them from here.
SENSORS = ("level_a", "flow_ab")
ACTUATORS = ("inflow",)

# The level falls at OUTLET * sqrt(level) metres per second.
OUTLET = 0.02


def initial():
    """Start 60 cm full."""
    return {"level_a": 0.6}


def derivatives(state, inputs):
    """The inflow raises the level; the outlet to the lower tank lowers it."""
    return {"level_a": inputs["inflow"] - OUTLET * math.sqrt(max(state["level_a"], 0.0))}


def outputs(state, inputs):
    """What the level transmitter and the flowmeter on the outlet pipe measure."""
    return {
        "level_a": state["level_a"],
        "flow_ab": OUTLET * math.sqrt(max(state["level_a"], 0.0)),
    }
