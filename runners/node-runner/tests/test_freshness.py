"""Acquisition age survives caching, retransmission and retained MQTT delivery."""

import json
import time
from types import SimpleNamespace
from unittest.mock import Mock

import pytest

from runner.process_memory import ProcessMemory
from runner.protocols.backend import ProcessMemoryBackend
from runner.protocols.base import IpMedium
from runner.protocols.mqtt import MqttClientStack, MqttSession
from runner.runtimes.plc import ScanIo


def test_missing_constant_and_expired_samples() -> None:
    """A constant acquired again is fresh; a retransmitted old value is not."""
    memory = ProcessMemory()
    io = ScanIo(memory, inputs=(), outputs=()).data
    assert not io.valid("sensor", 5)
    memory.write("sensor", 1)
    assert io.valid("sensor", 5)
    memory.write_sample("sensor", 1, timestamp_ms=int(time.time() * 1000) - 20_000)
    assert not io.valid("sensor", 5)
    memory.write("sensor", float("nan"))
    assert not io.valid("sensor", 5)


def stack(memory: ProcessMemory, direction: str = "input", refresh: float = 0) -> MqttClientStack:
    """A JSON stack with no network worker for deterministic wire tests."""
    return MqttClientStack(
        IpMedium("client", "localhost", 1883),
        ProcessMemoryBackend(memory),
        {"sensor": "test/sensor:double:" + direction},
        session=MqttSession("test"),
        fmt="json",
        refresh_interval=refresh,
    )


def test_refresh_does_not_rejuvenate_the_original_acquisition() -> None:
    """Repeated publishing keeps the source timestamp, rather than caching age away."""
    memory = ProcessMemory()
    acquired = int(time.time() * 1000) - 20_000
    memory.write_sample("sensor", 1, timestamp_ms=acquired)
    publisher = stack(memory, refresh=1)
    client = Mock()
    client.publish.return_value.rc = 0
    publisher._client = client
    publisher._connected.set()
    publisher._sync()
    publisher._published_at["sensor"] -= 2
    publisher._sync()
    assert client.publish.call_count == 2
    assert json.loads(client.publish.call_args.args[1])["timestamp"] == acquired


def test_retained_data_keeps_its_age() -> None:
    """A late receiver must not turn retained old data into fresh measurements."""
    memory = ProcessMemory()
    subscriber = stack(memory, "output")
    timestamp = int(time.time() * 1000) - 20_000
    message = SimpleNamespace(
        topic="test/sensor",
        payload=json.dumps({"value": 7, "timestamp": timestamp}).encode(),
    )
    subscriber._on_message(None, None, message)
    assert memory.get("sensor") == 7
    assert not ScanIo(memory, inputs=(), outputs=()).data.valid("sensor", 5)


@pytest.mark.parametrize("refresh", [-1, float("inf"), float("nan")])
def test_refresh_interval_validation(refresh: float) -> None:
    """Invalid refresh periods cannot create an unbounded publisher."""
    with pytest.raises(ValueError, match="refresh_interval"):
        stack(ProcessMemory(), refresh=refresh)
