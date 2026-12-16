"""Cascade control: hold the lower tank at its setpoint through the upper tank.

The outer PID turns the lower tank's error into a setpoint for the upper tank;
the inner PID turns the upper tank's error into the inflow. The inner loop
corrects the upper tank quickly, before its error reaches the lower one.
"""

# The field-bus pins this controller reads and writes; Heracles reads them from here.
INPUTS = ("level_a", "level_b")
OUTPUTS = ("inflow", "setpoint_a")

SETPOINT_B = 0.4  # target level of the lower tank, metres

outer = Pid(3.0, 0.05, 0.0, out_min=0.05, out_max=1.5)  # level_b -> setpoint for level_a
inner = Pid(0.5, 0.05, 0.0, out_min=0.0, out_max=0.05)  # level_a -> inflow


def scan(io, dt):
    """Run the outer loop, then the inner loop on the setpoint it produced."""
    setpoint_a = outer.update(SETPOINT_B, io.bus.read("level_b"), dt)
    io.bus.write("setpoint_a", setpoint_a)
    io.bus.write("inflow", inner.update(setpoint_a, io.bus.read("level_a"), dt))
