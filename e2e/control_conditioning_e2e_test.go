//go:build e2e

// This file covers link conditioning end to end: an authored conditioning
// applied at deploy, the observer's captures recording a conditioned
// endpoint's transmissions ahead of the conditioning, whatever changes it goes
// through, and ConditionLink changing a running link, being recorded in the run
// and outliving a restart of a node.
package e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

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

	// a pings b while its direction drops everything, then without the loss
	ipA := net.ParseIP(strings.SplitN(addrA, "/", 2)[0]).To4()
	peerIP := strings.SplitN(addrB, "/", 2)[0]
	if out := runShellCommand(t, srv, id, nodeA, "ping -c 3 -W 1 "+peerIP); !strings.Contains(out, pingLost) {
		t.Errorf("ping through the 100%% loss direction: want every probe lost, got:\n%s", out)
	}
	if _, err := srv.Control.ConditionLink(ctx, connect.NewRequest(&heraclesv1.ConditionLinkRequest{ScenarioId: id, Node: nodeA, Iface: iface, Outbound: &heraclesv1.LinkConditioning{}})); err != nil {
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

// TestControlCaptureThroughConditioningChanges changes a link's conditioning over and
// over while a pings b, and checks a's capture holds every echo request once, in order.
// The values left at the end are listed by Status, and survive a restart of b.
func TestControlCaptureThroughConditioningChanges(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-capture-changes"
	const iface, peerIP, probes = "eth1", "10.79.0.2", 500
	deployTopology(t, srv, id, &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{
			alpineNode("a", &heraclesv1.Interface{Name: iface, Address: "10.79.0.1/24"}),
			alpineNode("b", &heraclesv1.Interface{Name: iface, Address: peerIP + "/24"}),
		},
		Links: []*heraclesv1.Link{{A: &heraclesv1.Endpoint{Node: "a", Iface: iface}, B: &heraclesv1.Endpoint{Node: "b", Iface: iface}}},
	})
	runID := currentRunID(t, srv, id)
	condition := func(outbound *heraclesv1.LinkConditioning) error {
		_, err := srv.Control.ConditionLink(ctx, connect.NewRequest(&heraclesv1.ConditionLinkRequest{ScenarioId: id, Node: "a", Iface: iface, Outbound: outbound}))
		return err
	}

	// b's address is known, for longer than the test takes, before a frame is lost
	runShellCommand(t, srv, id, "a", "ping -c 1 "+peerIP)
	stop, stopped := make(chan struct{}), make(chan error, 1)
	changes := 0
	go func() {
		values := []*heraclesv1.LinkConditioning{{LossPercent: 100}, {}, {Delay: durationpb.New(30 * time.Millisecond)}, {RateBitsPerSec: 1_000_000}, {}}
		for ; ; changes++ {
			select {
			case <-stop:
				stopped <- condition(&heraclesv1.LinkConditioning{LossPercent: 100})
				return
			default:
				if err := condition(values[changes%len(values)]); err != nil {
					stopped <- err
					return
				}
			}
		}
	}()
	out := runShellCommand(t, srv, id, "a", fmt.Sprintf("ping -s 100 -c %d -i 0.02 -W 1 %s", probes, peerIP))
	close(stop)
	if err := <-stopped; err != nil {
		t.Fatalf("ConditionLink after %d changes: %v", changes, err)
	}
	t.Logf("%d changes during the ping: %s", changes, out[max(0, len(out)-200):])

	// The last values are the ones in force, before and after b starts again
	link := func() *heraclesv1.LinkState {
		st, err := srv.Control.Status(ctx, connect.NewRequest(&heraclesv1.StatusRequest{ScenarioId: id}))
		if err != nil || len(st.Msg.GetLinks()) != 1 {
			t.Fatalf("Status = %+v, %v; want the one link", st, err)
		}
		return st.Msg.GetLinks()[0]
	}
	if _, err := srv.Control.RestartNode(ctx, connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: id, Node: "b"})); err != nil {
		t.Fatalf("RestartNode: %v", err)
	}
	if got := link(); got.GetCurrent().GetAToB().GetLossPercent() != 100 || got.GetDeployed().GetAToB() != nil {
		t.Errorf("link after the restart = %+v, want it deployed clean and losing what a sends", got)
	}
	if out := runShellCommand(t, srv, id, "a", "ping -c 2 -W 1 "+peerIP); !strings.Contains(out, pingLost) {
		t.Errorf("ping after b's restart: want every probe lost, got:\n%s", out)
	}
	if err := condition(&heraclesv1.LinkConditioning{}); err != nil {
		t.Fatalf("ConditionLink: %v", err)
	}
	if got := link(); got.GetCurrent().GetAToB() != nil {
		t.Errorf("link with the scenario's values = %+v, want it clean", got)
	}
	destroy(t, srv, id)

	// The probes are the echo requests of 100 bytes, numbered from 0
	next := 0
	for _, f := range pcapFrames(t, download(t, srv, id, runID, "pcap/a/"+iface+"-000001.pcap")) {
		const icmp = 14 + 20
		if len(f.data) != icmp+8+100 || f.data[23] != 1 || f.data[icmp] != 8 {
			continue
		}
		if seq := int(binary.BigEndian.Uint16(f.data[icmp+6:])); seq != next {
			t.Fatalf("a's capture holds probe %d where %d was due", seq, next)
		}
		next++
	}
	if next != probes {
		t.Errorf("a's capture holds %d of %d probes", next, probes)
	}
}

// TestControlSwitchCaptureCountsBroadcasts sends numbered broadcasts through a switch and
// checks the capture of each of its ports holds each of them once: the frames that
// crossed that port's cable, and no copy the switch floods anywhere else.
func TestControlSwitchCaptureCountsBroadcasts(t *testing.T) {
	srv := harness.Start(t)
	const id, probes = "e2e-switch-capture", 10
	end := func(node, iface string) *heraclesv1.Endpoint {
		return &heraclesv1.Endpoint{Node: node, Iface: iface}
	}
	// The image of the library's switch: the script needs iproute2's bridge
	image := &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Packages{Packages: &heraclesv1.ImagePackages{Base: "debian:12.15-slim", Apt: []string{"iproute2"}}}}
	deployTopology(t, srv, id, &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{
			alpineNode("a", &heraclesv1.Interface{Name: "eth1", Address: "10.80.0.1/24"}),
			alpineNode("b", &heraclesv1.Interface{Name: "eth1", Address: "10.80.0.2/24"}),
			{Name: "sw", Runtime: "network", Image: image, NetworkDevice: &heraclesv1.NetworkDeviceConfig{Mode: "switch"}, Interfaces: []*heraclesv1.Interface{{Name: "eth1"}, {Name: "eth2"}}},
		},
		Links: []*heraclesv1.Link{{A: end("a", "eth1"), B: end("sw", "eth1")}, {A: end("b", "eth1"), B: end("sw", "eth2")}},
	})
	runID := currentRunID(t, srv, id)

	// The switch bridges its ports within a tick of its loop; then come the probes
	if !waitFor(20*time.Second, time.Second, func() bool {
		return strings.Contains(runShellCommand(t, srv, id, "a", "ping -c 1 -W 1 10.80.0.2"), pingOK)
	}) {
		t.Fatal("the switch never joined a and b")
	}
	time.Sleep(3 * time.Second)
	runShellCommand(t, srv, id, "a", fmt.Sprintf("ping -s 100 -c %d -i 0.2 -W 1 10.80.0.255", probes))
	destroy(t, srv, id)

	for _, port := range []string{"eth1", "eth2"} {
		seen := 0
		for _, f := range pcapFrames(t, download(t, srv, id, runID, "pcap/sw/"+port+"-000001.pcap")) {
			const icmp = 14 + 20
			if len(f.data) == icmp+8+100 && f.data[23] == 1 && f.data[icmp] == 8 && f.data[33] == 255 {
				seen++
			}
		}
		if seen != probes {
			t.Errorf("the capture of sw's %s holds %d broadcasts, want the %d that crossed it", port, seen, probes)
		}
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
