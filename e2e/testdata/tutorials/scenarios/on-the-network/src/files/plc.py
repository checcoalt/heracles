"""Level control: a PID that holds the tank at its setpoint through the inflow valve."""

# The field-bus pins this controller reads and writes; Heracles reads them from here.
INPUTS = ("level",)
OUTPUTS = ("inflow",)

# Target water level, in metres.
SETPOINT = 0.5

# Created once, so its integral and last error carry over from scan to scan.
# The output is the inflow, clamped to what the valve can deliver.
pid = Pid(0.3, 0.03, 0.0, out_min=0.0, out_max=0.05)


def scan(io, dt):
    """Read the level, compute the inflow that brings it to the setpoint, write it."""
    level = io.bus.read("level")
    io.bus.write("inflow", pid.update(SETPOINT, level, dt))
