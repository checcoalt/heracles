"""A tank: the inlet valve fills it, and it drains through its outlet."""

# The signals this plant publishes and reads.
SENSORS = ("level",)
ACTUATORS = ("valve",)

INFLOW = 0.05  # metres per second with the valve fully open
OUTFLOW = 0.02  # share of the level lost each second


def initial():
    """The state at the start: a value for each state variable."""
    return {"level": 0.5}


def derivatives(state, inputs):
    """How fast each state variable changes, per second."""
    return {"level": INFLOW * inputs["valve"] - OUTFLOW * state["level"]}


def outputs(state, inputs):
    """What the sensors measure: a value for each name in SENSORS."""
    return {"level": state["level"]}
