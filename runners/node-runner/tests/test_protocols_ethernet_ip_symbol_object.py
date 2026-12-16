"""Unit tests for the EtherNet/IP Symbol Object browse encoding.

These exercise the pure, library-agnostic pieces that let an unmodified Logix
client (pycomm3, Studio 5000) browse the cpppo CIP server's tags and write to
them over a connected session: the Get_Instance_Attribute_List (service 0x55)
reply encoder, the CIP atomic type-code map, the address parser (type +
direction qualifiers), and the connected Write Tag length computation. No
cpppo, no pycomm3, no sockets -- the wire bytes are asserted against golden
records derived from pycomm3's ``_parse_instance_attribute_list`` layout.
"""

from __future__ import annotations

import struct

import pytest

from runner.protocols.ethernet_ip import (
    _CIP_WRITE_TAG_SERVICE,
    _atomic_type_code,
    _encode_symbol_instance_list,
    _external_access_for,
    _one_cip_write_request_len,
    _parse_tag,
    _wire_literal,
)


def _write_tag_request(
    tag: str,
    type_code: int = 0xCA,
    value: bytes = b"\x00\x00\x40\x40",
    elements: int = 1,
) -> bytes:
    """Build one CIP Write Tag request (symbolic path), mirroring a Logix client."""
    name = tag.encode("ascii")
    seg = bytes([0x91, len(name)]) + name
    if len(seg) % 2:
        seg += b"\x00"
    return (
        bytes([_CIP_WRITE_TAG_SERVICE, len(seg) // 2])
        + seg
        + struct.pack("<H", type_code)
        + struct.pack("<H", elements)
        + value
    )


def test_atomic_type_code_maps_known_cip_types() -> None:
    """Each supported CIP atomic type name maps to its wire code."""
    assert _atomic_type_code("REAL") == 0xCA
    assert _atomic_type_code("DINT") == 0xC4
    assert _atomic_type_code("INT") == 0xC3
    assert _atomic_type_code("SINT") == 0xC2
    assert _atomic_type_code("BOOL") == 0xC1


def test_encode_single_real_tag_matches_golden_record() -> None:
    """One Read-Only REAL tag must encode to the exact record pycomm3 parses.

    Layout (rev>=18, attrs [1,2,3,5,6,8,10]):
        UDINT instance_id | UINT len+name | UINT symbol_type | UDINT addr |
        UDINT obj_addr | UDINT software_control | UDINT dim1/2/3 | USINT access
    """
    golden = bytes.fromhex(
        "01000000"  # instance_id = 1
        "0600"  # name length = 6
        "4c4954313031"  # "LIT101"
        "ca00"  # symbol_type = REAL (0x00CA): atomic, scalar
        "00000000"  # symbol address
        "00000000"  # symbol object address
        "00000004"  # software_control = 1<<26 (BASE_TAG_BIT -> base tag)
        "00000000"  # dim1
        "00000000"  # dim2
        "00000000"  # dim3
        "02"  # external access = Read Only
    )
    assert _encode_symbol_instance_list([(1, "LIT101", "REAL", 0x02)]) == golden


def test_encode_concatenates_records_in_order() -> None:
    """Multiple tags encode as fixed-width records, concatenated in order."""
    tags = [
        (1, "LIT101", "REAL", 0x02),
        (2, "FIT102", "REAL", 0x02),
        (3, "ZSO101", "REAL", 0x02),
    ]
    out = _encode_symbol_instance_list(tags)

    single = _encode_symbol_instance_list([(1, "LIT101", "REAL", 0x02)])
    assert len(out) == 3 * len(single)  # fixed-width records (equal-length names)
    assert out.startswith(single)
    assert b"FIT102" in out
    assert b"ZSO101" in out


def test_encode_uses_per_tag_data_type() -> None:
    """A non-REAL tag's symbol_type word reflects its own CIP type."""
    out = _encode_symbol_instance_list([(7, "Count", "DINT", 0x02)])
    # symbol_type word follows UDINT instance + UINT len + 5 name bytes
    type_word = out[4 + 2 + len(b"Count") :][:2]
    assert type_word == bytes([0xC4, 0x00])  # DINT, atomic, scalar


def test_encode_uses_per_tag_external_access() -> None:
    """The access byte (last byte of the record) is whatever the caller passes."""
    read_only = _encode_symbol_instance_list([(1, "LIT101", "REAL", 0x02)])
    assert read_only[-1] == 0x02
    read_write = _encode_symbol_instance_list([(1, "HMI_System_Mode", "DINT", 0x00)])
    assert read_write[-1] == 0x00


def test_encode_odd_length_name_is_not_padded() -> None:
    """pycomm3 STRING is UINT(len)+bytes with no even padding; honor that."""
    out = _encode_symbol_instance_list([(1, "ABC", "REAL", 0x02)])
    assert out[4 : 4 + 2] == bytes([3, 0])
    assert out[6 : 6 + 3] == b"ABC"
    assert out[9 : 9 + 2] == bytes([0xCA, 0x00])


def test_external_access_for_input_is_read_only() -> None:
    """An `input` tag (backend -> wire) is advertised Read Only."""
    assert _external_access_for("input") == 0x02


def test_external_access_for_output_is_read_write() -> None:
    """An `output` tag (wire -> backend) is advertised Read/Write."""
    assert _external_access_for("output") == 0x00


def test_parse_tag_defaults_to_real_input() -> None:
    """An address with no qualifier defaults to REAL, input."""
    assert _parse_tag("Level") == ("Level", "REAL", "input")


def test_parse_tag_reads_explicit_type() -> None:
    """An explicit, case-insensitive type qualifier selects that CIP type."""
    assert _parse_tag("Mode:DINT") == ("Mode", "DINT", "input")
    assert _parse_tag("Alarm:bool") == ("Alarm", "BOOL", "input")  # case-insensitive


def test_parse_tag_reads_explicit_direction() -> None:
    """An explicit, case-insensitive direction qualifier selects that direction."""
    assert _parse_tag("Setpoint:output") == ("Setpoint", "REAL", "output")
    assert _parse_tag("Setpoint:OUTPUT") == ("Setpoint", "REAL", "output")


def test_parse_tag_reads_type_and_direction_in_either_order() -> None:
    """Type and direction qualifiers are recognised regardless of order."""
    assert _parse_tag("HMI_Setpoint:DINT:output") == ("HMI_Setpoint", "DINT", "output")
    assert _parse_tag("HMI_Setpoint:output:DINT") == ("HMI_Setpoint", "DINT", "output")


@pytest.mark.parametrize(
    "address", ["Name:STRING", "Mode:DINTX", "Mode:DINTX:output", "  ", "1Tag"]
)
def test_parse_tag_rejects_an_invalid_tag_name(address: str) -> None:
    """A typo'd qualifier stays in the head, which then fails Logix tag-name syntax."""
    with pytest.raises(ValueError, match="invalid tag name"):
        _parse_tag(address)


@pytest.mark.parametrize(
    ("address", "tag"),
    [
        ("Program:MainProgram.Level:DINT", "Program:MainProgram.Level"),
        ("Tank.Level[2]", "Tank.Level[2]"),
        ("Matrix[1,2]:output", "Matrix[1,2]"),
        ("_Hidden", "_Hidden"),
    ],
)
def test_parse_tag_accepts_logix_tag_names(address: str, tag: str) -> None:
    """Program scope, dotted members and array indexes are valid tag names."""
    assert _parse_tag(address)[0] == tag


def test_parse_tag_rejects_duplicate_type() -> None:
    """Two type qualifiers on the same address raise."""
    with pytest.raises(ValueError, match="type more than once"):
        _parse_tag("Name:DINT:REAL")


def test_parse_tag_rejects_duplicate_direction() -> None:
    """Two direction qualifiers on the same address raise."""
    with pytest.raises(ValueError, match="direction more than once"):
        _parse_tag("Name:input:output")


def test_wire_literal_formats_bool_as_int() -> None:
    """A BOOL literal is cpppo's `1`/`0`, not Python's True/False spelling."""
    assert _wire_literal(True, "BOOL") == "(BOOL)1"
    assert _wire_literal(False, "BOOL") == "(BOOL)0"


def test_wire_literal_formats_other_types_directly() -> None:
    """A non-BOOL literal is cast-prefixed with its own str() representation."""
    assert _wire_literal(7, "DINT") == "(DINT)7"
    assert _wire_literal(3.5, "REAL") == "(REAL)3.5"


# -- Connected Write Tag trim (the pure length computation) --------------------


def test_one_write_request_len_measures_a_single_real_write() -> None:
    """A lone Write Tag request measures as its own full length."""
    req = _write_tag_request("HMI_System_Mode")
    assert _one_cip_write_request_len(req) == len(req)


def test_one_write_request_len_ignores_a_duplicated_trailing_request() -> None:
    """A duplicated trailing write is excluded from the measured length.

    A Logix client (pycomm3) packs the same write twice into the connected data
    item; the length must cover exactly the first request so the duplicate is
    trimmed.
    """
    req = _write_tag_request("HMI_System_Mode")
    doubled = req + b"\x03\x00" + req  # [write][seq][write], as pycomm3 emits
    assert _one_cip_write_request_len(doubled) == len(req)


def test_one_write_request_len_handles_multi_byte_types() -> None:
    """The measured length scales with the atomic type's own byte width."""
    dint = _write_tag_request("Count", type_code=0xC4, value=b"\x05\x00\x00\x00")
    assert _one_cip_write_request_len(dint) == len(dint)
    lreal = _write_tag_request("Temp", type_code=0xCB, value=b"\x00" * 8)
    assert _one_cip_write_request_len(lreal) == len(lreal)


def test_one_write_request_len_rejects_non_write_services() -> None:
    """A non-Write-Tag service (e.g. Read Tag) is not measured."""
    read_tag = b"\x4c\x04\x91\x06LIT101\x01\x00"  # Read Tag (0x4C)
    assert _one_cip_write_request_len(read_tag) is None


def test_one_write_request_len_rejects_unknown_type_and_short_buffers() -> None:
    """An unknown atomic type or a truncated buffer is left unmeasured."""
    assert _one_cip_write_request_len(b"") is None
    assert _one_cip_write_request_len(b"\x4d") is None  # truncated before path
    unknown = _write_tag_request("X", type_code=0x00D0)  # STRING: not atomic-sized
    assert _one_cip_write_request_len(unknown) is None
