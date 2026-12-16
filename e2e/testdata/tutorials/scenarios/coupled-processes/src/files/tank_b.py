"""The lower tank: fed by the pipe from the upper tank, it drains to the sewer.

The water arriving through the pipe is this tank's input: the flow the upper
tank's flowmeter measures.
"""

import math

# The signals this plant publishes and reads; Heracles reads them from here.
SENSORS = ("level_b",)
ACTUATORS = ("flow_ab",)

# The level falls at OUTLET * sqrt(level) metres per second.
OUTLET = 0.02


def initial():
    """Start nearly empty."""
    return {"level_b": 0.1}


def derivatives(state, inputs):
    """Water arrives through the pipe and leaves through this tank's own outlet."""
    return {"level_b": inputs["flow_ab"] - OUTLET * math.sqrt(max(state["level_b"], 0.0))}


def outputs(state, inputs):
    """What the level transmitter on the lower tank measures."""
    return {"level_b": state["level_b"]}
