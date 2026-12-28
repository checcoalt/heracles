"""The protocol stacks with the settings a test does not look at already given."""

from functools import partial

from runner.protocols.canopen_stack import CanopenStack
from runner.protocols.dnp3_stack import Dnp3Link, Dnp3Stack
from runner.protocols.ethernet_ip import EthernetIpStack, ImplicitIo
from runner.protocols.goose import (
    EthernetMedium,
    GooseIcdStack,
    GooseStack,
    IcdMedium,
)
from runner.protocols.mms import MmsClientStack
from runner.protocols.modbus import ModbusStack
from runner.protocols.mqtt import MqttClientStack, MqttSession, SparkplugStack
from runner.protocols.opcua import OpcuaStack

canopen = partial(CanopenStack, interval=1.0)
dnp3_link = partial(Dnp3Link, outstation_address=10, master_address=1)
dnp3 = partial(Dnp3Stack, interval=1.0, integrity_interval=60.0, command_mode="direct", timeout=5.0)
ethernet_ip = partial(EthernetIpStack, interval=1.0, timeout=5.0)
implicit_io = partial(
    ImplicitIo,
    input_assembly=100,
    output_assembly=150,
    config_assembly=151,
    rpi_ms=50.0,
    timeout_multiplier=0,
)
ethernet_medium = partial(EthernetMedium, vlan_id=0, vlan_priority=4, conf_rev=1)
goose = partial(GooseStack, analog_deadband=0.0)
icd_medium = partial(IcdMedium, port=102, gocb="")
goose_icd = partial(GooseIcdStack, interval=1.0)
mms = partial(MmsClientStack, interval=1.0)
modbus = partial(ModbusStack, device_id=1, interval=1.0, byte_order="ABCD")
mqtt_session = partial(MqttSession, qos=0, retain=True, keepalive=60, version="3.1.1")
mqtt = partial(MqttClientStack, fmt="plain", interval=1.0)
sparkplug = partial(SparkplugStack, interval=1.0)
opcua = partial(OpcuaStack, interval=1.0, namespace_uri="urn:opcua:objects", mode="subscription")
