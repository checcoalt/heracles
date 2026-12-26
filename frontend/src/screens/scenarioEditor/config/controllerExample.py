"""On-off control: it keeps a level between two thresholds with a valve."""

# The signals this controller reads and writes.
INPUTS = ("level",)
OUTPUTS = ("valve",)

LOW = 0.8  # open the valve below this level
HIGH = 1.2  # close it above this one

valve = 0.0


def scan(io, dt):
    """Runs once per step, dt seconds after the one before."""
    global valve
    level = io.bus.read("level")
    if level < LOW:
        valve = 1.0
    elif level > HIGH:
        valve = 0.0
    io.bus.write("valve", valve)
