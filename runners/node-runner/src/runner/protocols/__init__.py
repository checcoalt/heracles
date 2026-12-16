"""Protocol stacks over the IoBackend seam, each a thin wrapper of a mature library.

pymodbus, cpppo, asyncua, canopen, pyiec61850, paho-mqtt, pysparkplug and dnp3py, and the
mosquitto program as the MQTT broker, serve or poll a node's data table, which is a node's
process memory or, in an OpenPLC node, the PLC's image table (`runner.openplc`). `base`
holds the shared lifecycle and address helpers, `backend` the seam.
"""
