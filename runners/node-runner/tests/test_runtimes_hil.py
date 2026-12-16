"""Tests for the hardware-in-the-loop plant driver: protocol, handshake, step.

The board is replaced by a scripted channel, so the whole protocol -- framing,
grammar, the one-request-one-reply transaction, and every failure it must turn
into a stopped node -- is exercised without a serial port. `SerialChannel` is
the only part these cannot reach; it holds nothing but the pyserial calls.
"""

import time

import pytest

from runner.process_memory import ProcessMemory
from runner.runtimes.hil import MAX_LINE, HilError, HilLink, HilPlant, read_frame

_IDENTIFY = "I heracles-tank 1 sensors=level actuators=pump"


class FakeChannel:
    """A channel answering from a scripted list, recording what it was sent."""

    def __init__(self, replies: list[str]) -> None:
        """Answer each send with the next scripted reply, in order."""
        self.replies = replies
        self.sent: list[str] = []
        self.timeouts: list[float] = []
        self.closed = False

    def send(self, line: str) -> None:
        """Record the frame the driver wrote."""
        self.sent.append(line)

    def receive(self, timeout: float) -> str:
        """Return the next scripted reply, or "" once they run out (a timeout)."""
        self.timeouts.append(timeout)
        return self.replies.pop(0) if self.replies else ""

    def close(self) -> None:
        """Record that the driver released the channel."""
        self.closed = True


def _plant(
    replies: list[str], step_ms: int = 50, handshake_timeout_ms: int = 5000
) -> tuple[HilPlant, FakeChannel, ProcessMemory]:
    """Build a plant over a scripted channel, with the tank fixture's I/O."""
    channel = FakeChannel(replies)
    memory = ProcessMemory()
    plant = HilPlant(
        HilLink(channel, "mcu-a"),
        memory,
        device="mcu-a",
        sensors=("level",),
        actuators=("pump",),
        step_ms=step_ms,
        handshake_timeout_ms=handshake_timeout_ms,
    )
    return plant, channel, memory


def test_handshake_accepts_a_matching_board() -> None:
    """A firmware declaring the scenario's signals passes startup."""
    plant, channel, memory = _plant([_IDENTIFY])
    assert channel.sent == ["I\n"]
    assert plant.dt == pytest.approx(0.05)
    # No sample is published at construction: an exchange would apply a real
    # actuator before the node's loop has started. The simulated plant does
    # publish its initial state; this one deliberately does not.
    assert memory.snapshot() == {}


def test_handshake_uses_the_configured_window_not_the_step() -> None:
    """The startup window is the host's, wider than the step every exchange gets."""
    channel = FakeChannel([_IDENTIFY, "V level=1.0"])
    memory = ProcessMemory()
    plant = HilPlant(
        HilLink(channel, "mcu-a"),
        memory,
        device="mcu-a",
        sensors=("level",),
        actuators=("pump",),
        step_ms=50,
        handshake_timeout_ms=3000,
    )
    assert channel.timeouts[0] == pytest.approx(3.0)

    plant.step()
    assert channel.timeouts[1] == pytest.approx(0.05)


def test_rejects_a_non_positive_handshake_timeout() -> None:
    """A zero startup window would fail every board; it is refused up front."""
    with pytest.raises(ValueError, match="handshake_timeout_ms"):
        _plant([_IDENTIFY], handshake_timeout_ms=0)


def test_handshake_rejects_a_mismatched_board() -> None:
    """A board with the wrong signals stops the node instead of running."""
    with pytest.raises(HilError, match="temperature"):
        _plant(["I heracles-tank 1 sensors=temperature actuators=pump"])


def test_handshake_rejects_a_silent_board() -> None:
    """A board that never answers is a startup failure, not an empty plant."""
    with pytest.raises(HilError, match="did not answer"):
        _plant([])


def test_handshake_rejects_an_error_reply() -> None:
    """An error frame carries the firmware's own message to the operator."""
    with pytest.raises(HilError, match="sensor bus down"):
        _plant(["E sensor bus down"])


def test_handshake_rejects_an_off_protocol_reply() -> None:
    """A reply with the wrong leader is refused rather than half-parsed."""
    with pytest.raises(HilError, match="want"):
        _plant(["V level=1.0"])


def test_step_writes_actuators_and_publishes_sensors() -> None:
    """One step sends the actuators and stores the sample the board returns."""
    plant, channel, memory = _plant([_IDENTIFY, "V level=0.42"])
    memory.write("pump", 1.0)

    plant.step()

    assert channel.sent[1] == "S pump=1\n"
    assert memory.snapshot()["level"] == pytest.approx(0.42)


def test_step_sends_a_bare_request_without_actuators() -> None:
    """A plant with no actuators still asks for a sample each step."""
    channel = FakeChannel([f"{_IDENTIFY.split(' actuators=')[0]} actuators=", "V level=1.0"])
    memory = ProcessMemory()
    plant = HilPlant(
        HilLink(channel, "mcu-a"),
        memory,
        device="mcu-a",
        sensors=("level",),
        actuators=(),
        step_ms=50,
        handshake_timeout_ms=5000,
    )

    plant.step()

    assert channel.sent[1] == "S\n"


def test_step_reads_an_unwritten_actuator_as_zero() -> None:
    """An actuator no controller has written yet is sent as zero, not skipped."""
    plant, channel, _ = _plant([_IDENTIFY, "V level=0.1"])
    plant.step()
    assert channel.sent[1] == "S pump=0\n"


def test_step_rejects_a_missing_sensor() -> None:
    """A sample omitting a sensor stops the node instead of publishing a stale value."""
    plant, _, memory = _plant([_IDENTIFY, "V other=1.0"])
    with pytest.raises(HilError, match="level"):
        plant.step()
    with pytest.raises(KeyError):
        memory.snapshot()["level"]


def test_step_rejects_a_late_board() -> None:
    """A reply that does not arrive within the step is a fault, not a retry."""
    plant, _, _ = _plant([_IDENTIFY])
    with pytest.raises(HilError, match="did not answer"):
        plant.step()


@pytest.mark.parametrize(
    "reply",
    [
        "V level",
        "V Level=1.0",
        "V level=high",
        "V level=nan",
        "V level=inf",
    ],
)
def test_step_rejects_a_malformed_sample(reply: str) -> None:
    """A field that is not a name and a finite number never reaches memory."""
    plant, _, _ = _plant([_IDENTIFY, reply])
    with pytest.raises(HilError):
        plant.step()


def test_identify_rejects_an_invalid_signal_name() -> None:
    """A declaration naming a signal off the grammar fails the handshake."""
    with pytest.raises(HilError, match="valid signal name"):
        _plant(["I heracles-tank 1 sensors=Level actuators=pump"])


def test_close_releases_the_channel() -> None:
    """Closing the plant closes the link down to the channel."""
    plant, channel, _ = _plant([_IDENTIFY])
    plant.close()
    assert channel.closed


def test_rejects_a_non_positive_step() -> None:
    """A step of zero would spin the loop; it is refused at construction."""
    with pytest.raises(ValueError, match="step_ms"):
        _plant([_IDENTIFY], step_ms=0)


def test_read_frame_returns_a_whole_line() -> None:
    """Bytes accumulate until the terminator, which is not part of the frame."""
    stream = [b"V", b" ", b"l", b"=", b"1", b"\n", b"next"]

    def read(remaining: float) -> bytes:
        del remaining
        return stream.pop(0)

    assert read_frame(read, 1.0) == "V l=1"
    assert stream == [b"next"]


def test_read_frame_bounds_the_whole_frame_not_each_byte() -> None:
    """A board dribbling one byte per read cannot outlast the deadline.

    This is the failure the naive implementation had: pyserial's readline
    restarts the port timeout on every byte, so a node's step could be held for
    an unbounded multiple of itself. Each read here reports less time left, and
    the frame never terminates.
    """
    remaining_seen: list[float] = []

    def read(remaining: float) -> bytes:
        remaining_seen.append(remaining)
        time.sleep(0.02)
        return b"x"

    assert read_frame(read, 0.1) == ""
    assert len(remaining_seen) < MAX_LINE, "the deadline, not the line cap, ended the read"
    assert remaining_seen == sorted(remaining_seen, reverse=True), "time left must shrink"


def test_read_frame_returns_empty_when_the_board_goes_quiet() -> None:
    """A read that times out ends the frame rather than spinning."""
    assert read_frame(lambda _: b"", 1.0) == ""


def test_read_frame_rejects_a_line_past_the_cap() -> None:
    """A board that never terminates its line is an error, never a truncated frame."""
    with pytest.raises(HilError, match=f"longer than {MAX_LINE} bytes"):
        read_frame(lambda _: b"x", 5.0)
