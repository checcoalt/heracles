"""Tests for the libiec61850 model reader used by GOOSE subscription."""

import pytest

from runner.protocols.iec61850_model import parse_model

_MODEL = """MODEL(relay){
LD(PROT){
LN(LLN0){
DO(Mod 0){
DA(stVal 0 12 0 1 0)=1;
DA(q 0 23 0 2 0);
}
DS(Trips){
DE(XCBR1$ST$Pos$stVal);
DE(XCBR1$ST$Pos$q);
DE(XCBR1$ST$Pos$t);
DE(MMXU1$MX$TotW$mag$f);
DE(XCBR1$ST$Pos);
}
GC(gcbTrips trips Trips 7 0 4 2000){
PA(4 10 12289 010ccd010002);
}
}
LN(XCBR1){
DO(Pos 0){
DA(stVal 0 25 0 1 0);
DA(q 0 23 0 2 0);
DA(t 0 22 0 0 0);
DA(ctlModel 0 12 4 0 0)=1;
}
}
LN(MMXU1){
DO(TotW 0){
DA(mag 0 27 1 1 0){
DA(f 0 10 1 1 0);
}
}
}
}
}
"""


def test_subscription_resolves_a_control_block_from_the_model() -> None:
    """The gocbRef, data set, addressing and each member's reference and type come from it."""
    sub = parse_model(_MODEL).subscription("gcbTrips")
    assert sub.gocbref == "relayPROT/LLN0$GO$gcbTrips"
    assert sub.dataset_ref == "relayPROT/LLN0$Trips"
    assert (sub.go_id, sub.appid, sub.dst_mac) == ("trips", 12289, "01:0c:cd:01:00:02")
    assert (sub.vlan_priority, sub.vlan_id) == (4, 10)
    assert sub.members == (
        ("relayPROT/XCBR1.Pos.stVal", "dbpos"),
        ("relayPROT/XCBR1.Pos.q", "quality"),
        ("relayPROT/XCBR1.Pos.t", "timestamp"),
        ("relayPROT/MMXU1.TotW.mag.f", "real"),
        ("relayPROT/XCBR1.Pos", None),
    )


def test_subscription_accepts_a_full_reference_and_refuses_unknown_blocks() -> None:
    """A control block may be named by reference; an unknown one, or one in another LD, fails."""
    model = parse_model(_MODEL)
    assert model.subscription("relayPROT/LLN0$GO$gcbTrips").appid == 12289
    with pytest.raises(ValueError, match="matches 0"):
        model.subscription("gcbOther")
    with pytest.raises(ValueError, match="matches 0"):
        model.subscription("relayCTRL/LLN0$GO$gcbTrips")


@pytest.mark.parametrize("text", ["", "LD(x){\n}\n", "MODEL(a){\nnonsense\n}\n", "}\n"])
def test_parse_model_rejects_what_is_not_a_model(text: str) -> None:
    """Text without a MODEL block, with stray lines or unbalanced braces is refused."""
    with pytest.raises(ValueError):
        parse_model(text)


def test_subscription_reports_a_missing_data_set() -> None:
    """A control block naming a data set the model lacks is refused."""
    text = _MODEL.replace("GC(gcbTrips trips Trips", "GC(gcbTrips trips Missing")
    with pytest.raises(ValueError, match="data set"):
        parse_model(text).subscription("gcbTrips")


def test_parse_model_reads_libiec61850s_example_model() -> None:
    """libiec61850's own GOOSE example model parses and resolves its control block."""
    from pathlib import Path

    text = (Path(__file__).parent / "fixtures" / "simpleIO_direct_control_goose.cfg").read_text()
    sub = parse_model(text).subscription("gcbEvents")
    assert sub.gocbref == "simpleIOGenericIO/LLN0$GO$gcbEvents"
    assert sub.members[:2] == (
        ("simpleIOGenericIO/GGIO1.SPCSO1.stVal", "bool"),
        ("simpleIOGenericIO/GGIO1.SPCSO1.q", "quality"),
    )
