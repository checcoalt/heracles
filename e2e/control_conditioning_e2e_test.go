//go:build e2e

// This file covers link conditioning end to end: an authored conditioning
// applied at deploy, the observer's captures recording a conditioned
// endpoint's transmissions ahead of the conditioning, and ConditionLink
// changing a running link and being recorded in the run.
package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// TestControlConditionLinkEndToEnd deploys two nodes whose link drops
// everything a sends to b, checks a's capture still holds what a
// transmitted while b's holds none of it, lifts the conditioning with
// ConditionLink, and checks traffic then crosses and the run records the
// change.
func TestControlConditionLinkEndToEnd(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-conditioning"
	const nodeA, nodeB, iface = "a", "b", "eth1"
	const addrA, addrB = "10.78.0.1/24", "10.78.0.2/24"

	// Two nodes, everything a sends to b lost
	deployTopology(t, srv, id, &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{
			alpineNode(nodeA, &heraclesv1.Interface{Name: iface, Address: addrA}),
			alpineNode(nodeB, &heraclesv1.Interface{Name: iface, Address: addrB}),
		},
		Links: []*heraclesv1.Link{{
			A:    &heraclesv1.Endpoint{Node: nodeA, Iface: iface},
			B:    &heraclesv1.Endpoint{Node: nodeB, Iface: iface},
			AToB: &heraclesv1.LinkConditioning{LossPercent: 100},
		}},
	})
	runID := currentRunID(t, srv, id)

	// The link is wired; the backend's output tells why when it is not
	if _, err := srv.Control.LinkDiagnostics(ctx, connect.NewRequest(&heraclesv1.LinkDiagnosticsRequest{ScenarioId: id, Node: nodeA, Iface: iface})); err != nil {
		t.Fatalf("LinkDiagnostics: %v", err)
	}

	// a pings b while its direction drops everything, then without the loss
	ipA := net.ParseIP(strings.SplitN(addrA, "/", 2)[0]).To4()
	peerIP := strings.SplitN(addrB, "/", 2)[0]
	if out := runShellCommand(t, srv, id, nodeA, "ping -c 3 -W 1 "+peerIP); !strings.Contains(out, pingLost) {
		t.Errorf("ping through the 100%% loss direction: want every probe lost, got:\n%s", out)
	}
	if _, err := srv.Control.ConditionLink(ctx, connect.NewRequest(&heraclesv1.ConditionLinkRequest{ScenarioId: id, Node: nodeA, Iface: iface})); err != nil {
		t.Fatalf("ConditionLink: %v", err)
	}
	if out := runShellCommand(t, srv, id, nodeA, "ping -c 3 -W 1 "+peerIP); !strings.Contains(out, pingOK) {
		t.Errorf("ping after the conditioning was lifted: want no loss, got:\n%s", out)
	}

	// Close the run, so its captures are complete
	destroy(t, srv, id)

	// The run records the change, made through a with both directions clean
	list, err := srv.Control.ListObservedRuns(ctx, connect.NewRequest(&heraclesv1.ListObservedRunsRequest{ScenarioId: id}))
	if err != nil || len(list.Msg.GetRuns()) != 1 {
		t.Fatalf("ListObservedRuns = %+v, %v; want the one run", list, err)
	}
	changes := list.Msg.GetRuns()[0].GetConditioningChanges()
	if len(changes) != 1 || changes[0].GetNode() != nodeA || changes[0].GetIface() != iface || changes[0].GetOutbound() != nil {
		t.Fatalf("conditioning changes = %+v, want one from a lifting it", changes)
	}
	liftedAt := changes[0].GetAt().AsTime()

	// Before the change, a's capture holds what a sent and b's none of it
	sentByA := func(path string) (before, after int) {
		for _, f := range pcapFrames(t, download(t, srv, id, runID, path)) {
			if !sentFrom(f.data, ipA) {
				continue
			}
			if f.at.Before(liftedAt) {
				before++
			} else {
				after++
			}
		}
		return before, after
	}
	atA, _ := sentByA("pcap/" + nodeA + "/" + iface + "-000001.pcap")
	atB, afterAtB := sentByA("pcap/" + nodeB + "/" + iface + "-000001.pcap")
	t.Logf("frames from a before the change: %d captured at a, %d at b; after it, %d at b", atA, atB, afterAtB)
	if atA == 0 {
		t.Error("a's capture holds nothing a sent while its direction was conditioned: the tap did not record it")
	}
	if atB != 0 {
		t.Errorf("b's capture holds %d frames from a sent through a 100%% loss direction", atB)
	}
	if afterAtB == 0 {
		t.Error("b's capture holds nothing from a after the conditioning was lifted")
	}
}

// sentFrom reports whether an Ethernet frame carries an IPv4 packet or an
// ARP message from ip.
func sentFrom(frame []byte, ip net.IP) bool {
	const ethHeader = 14
	if len(frame) < ethHeader+20 {
		return false
	}
	switch binary.BigEndian.Uint16(frame[12:14]) {
	case 0x0800: // IPv4: source address at offset 12 of the header
		return bytes.Equal(frame[ethHeader+12:ethHeader+16], ip)
	case 0x0806: // ARP: sender protocol address at offset 14
		return len(frame) >= ethHeader+18 && bytes.Equal(frame[ethHeader+14:ethHeader+18], ip)
	}
	return false
}

// pcapFrame is one record of a pcap file.
type pcapFrame struct {
	at   time.Time
	data []byte
}

// pcapFrames decodes a nanosecond-resolution, little-endian pcap: the
// observer's format.
func pcapFrames(t *testing.T, file []byte) []pcapFrame {
	t.Helper()
	const globalHeader, recordHeader = 24, 16
	if len(file) < globalHeader || binary.LittleEndian.Uint32(file) != 0xa1b23c4d {
		t.Fatalf("not a nanosecond pcap: %d bytes", len(file))
	}
	var frames []pcapFrame
	for off := globalHeader; off+recordHeader <= len(file); {
		sec := binary.LittleEndian.Uint32(file[off:])
		nsec := binary.LittleEndian.Uint32(file[off+4:])
		size := int(binary.LittleEndian.Uint32(file[off+8:]))
		off += recordHeader
		if off+size > len(file) {
			t.Fatalf("truncated pcap record at %d", off)
		}
		frames = append(frames, pcapFrame{at: time.Unix(int64(sec), int64(nsec)), data: file[off : off+size]})
		off += size
	}
	return frames
}
