"""Operator HMI: the tank as seen from the network.

The level and inflow reach this node through its Modbus TCP client binding,
which polls the PLC; the node's io log line shows them. The scan has nothing
to do: this HMI only displays what it reads.
"""

# The field-bus pins this controller reads and writes; Heracles reads them from here.
INPUTS = ()
OUTPUTS = ()


def scan(io, dt):
    """No control logic."""
