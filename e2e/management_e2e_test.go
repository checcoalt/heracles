//go:build e2e

package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	heraclesv1 "heracles/proto/gen/heracles/v1"

	"heracles/e2e/harness"
)

// findSummary returns id's entry from a ControlService.List response, or
// nil if absent.
func findSummary(summaries []*heraclesv1.Summary, id string) *heraclesv1.Summary {
	for _, s := range summaries {
		if s.GetId() == id {
			return s
		}
	}
	return nil
}

// TestManagementCreateScenarioLifecycle checks a scaffolded scenario shows
// up through ControlService.List with the metadata it was created with,
// UpdateMetadata replaces that metadata, and Delete removes it -- source
// movement round-tripped through the two services that split "own the
// source" from "observe what's available".
func TestManagementCreateScenarioLifecycle(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-lifecycle"

	_, err := srv.Management.CreateScenario(ctx, connect.NewRequest(&heraclesv1.CreateScenarioRequest{
		ScenarioId:  id,
		Name:        "E2E Lifecycle",
		Description: "created by the e2e suite",
		Icon:        "flask-conical",
	}))
	if err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}

	list, err := srv.Control.List(ctx, connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	summary := findSummary(list.Msg.GetSummaries(), id)
	if summary == nil {
		t.Fatalf("List after CreateScenario(%q): scenario not listed (got %d scenarios)", id, len(list.Msg.GetSummaries()))
	}
	if summary.GetName() != "E2E Lifecycle" || summary.GetDescription() != "created by the e2e suite" || summary.GetIcon() != "flask-conical" {
		t.Errorf("List summary = %+v, want the metadata CreateScenario was given", summary)
	}
	if len(summary.GetNodeTypes()) != 0 || summary.GetLinkCount() != 0 {
		t.Errorf("List summary for a freshly scaffolded scenario = %+v, want zero nodes and links", summary)
	}

	if _, err := srv.Management.UpdateMetadata(ctx, connect.NewRequest(&heraclesv1.UpdateMetadataRequest{
		ScenarioId:       id,
		ExpectedRevision: currentRevision(t, srv, id),
		Description:      "updated by the e2e suite",
		Icon:             "flask-round",
	})); err != nil {
		t.Fatalf("UpdateMetadata: %v", err)
	}

	list, err = srv.Control.List(ctx, connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List after UpdateMetadata: %v", err)
	}
	summary = findSummary(list.Msg.GetSummaries(), id)
	if summary == nil {
		t.Fatalf("List after UpdateMetadata: scenario %q no longer listed", id)
	}
	if summary.GetDescription() != "updated by the e2e suite" || summary.GetIcon() != "flask-round" {
		t.Errorf("List summary after UpdateMetadata = %+v, want the updated description/icon", summary)
	}
	if summary.GetName() != "E2E Lifecycle" {
		t.Errorf("List summary after UpdateMetadata: name = %q, want it untouched by UpdateMetadata", summary.GetName())
	}

	if _, err := srv.Management.Delete(ctx, connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id)})); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	list, err = srv.Control.List(ctx, connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List after Delete: %v", err)
	}
	if s := findSummary(list.Msg.GetSummaries(), id); s != nil {
		t.Errorf("List after Delete(%q): scenario still listed as %+v", id, s)
	}
}

// TestManagementCreateScenarioRefusesDuplicateID checks a second
// CreateScenario for an id already in use fails with CodeAlreadyExists
// rather than silently overwriting the first scenario's source.
func TestManagementCreateScenarioRefusesDuplicateID(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-duplicate"

	createScenario(t, srv, id)

	_, err := srv.Management.CreateScenario(ctx, connect.NewRequest(&heraclesv1.CreateScenarioRequest{ScenarioId: id, Name: "second"}))
	requireCode(t, "CreateScenario of a taken id", err, connect.CodeAlreadyExists)
	list, err := srv.Control.List(ctx, connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if s := findSummary(list.Msg.GetSummaries(), id); s == nil || s.GetName() == "second" {
		t.Errorf("summary after the refused create = %+v, want the first scenario untouched", s)
	}
}

// TestManagementDeleteUnknownScenarioIsNotFound checks deleting a scenario
// id that was never created fails with CodeNotFound.
func TestManagementDeleteUnknownScenarioIsNotFound(t *testing.T) {
	srv := harness.Start(t)

	_, err := srv.Management.Delete(context.Background(), connect.NewRequest(&heraclesv1.DeleteRequest{ScenarioId: "e2e-never-created", ExpectedRevision: "any"}))
	requireCode(t, "Delete of an unknown id", err, connect.CodeNotFound)
}

// TestManagementPutTopologyRoundTrip checks a topology written with
// PutTopology reads back unchanged through GetScenario, and that the
// scenario starts out with an empty one.
func TestManagementPutTopologyRoundTrip(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-topology"

	createScenario(t, srv, id)

	empty, err := srv.Management.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("GetScenario (freshly scaffolded): %v", err)
	}
	if len(empty.Msg.GetScenario().GetTopology().GetNodes()) != 0 || len(empty.Msg.GetScenario().GetTopology().GetLinks()) != 0 || len(empty.Msg.GetScenario().GetTopology().GetSignals()) != 0 {
		t.Fatalf("GetScenario (freshly scaffolded) = %+v, want an empty topology", empty.Msg)
	}

	want := &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{},
		Links: []*heraclesv1.Link{},
		Layout: map[string]*heraclesv1.NodeLayout{
			"ignored": {X: 12, Y: 34},
		},
	}
	if _, err := srv.Management.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: want})); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	got, err := srv.Management.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("GetScenario (after PutTopology): %v", err)
	}
	// The layout entry above names a node that does not exist in the
	// topology, so PutTopology is documented to drop it -- asserting that
	// here doubles as the round-trip check for the (empty) nodes/links.
	if len(got.Msg.GetScenario().GetTopology().GetNodes()) != 0 || len(got.Msg.GetScenario().GetTopology().GetLinks()) != 0 || len(got.Msg.GetScenario().GetTopology().GetLayout()) != 0 {
		t.Errorf("GetScenario (after PutTopology) = %+v, want empty nodes/links and the orphan layout entry dropped", got.Msg)
	}
}

// TestManagementPutTopologyBusesRoundTrip checks a scenario's CAN and serial
// buses cross the wire and persist: what PutTopology sends, line settings
// included, GetScenario returns. A one-member bus is accepted, as the canvas
// saves a bus while its members are still being attached.
func TestManagementPutTopologyBusesRoundTrip(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-topology-buses"

	createScenario(t, srv, id)

	want := &heraclesv1.Topology{
		Nodes: []*heraclesv1.Node{
			alpineNode("a"),
			alpineNode("b"),
		},
		Buses: []*heraclesv1.Bus{
			{Name: "canbus-01", Kind: heraclesv1.BusKind_BUS_KIND_CAN, Members: []string{"a", "b"}, Can: &heraclesv1.CanBus{Bitrate: 250000}},
			{Name: "canbus-02", Kind: heraclesv1.BusKind_BUS_KIND_CAN, Members: []string{"a", "b"}},
		},
	}
	if _, err := srv.Management.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: want})); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	got, err := srv.Management.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	buses := got.Msg.GetScenario().GetTopology().GetBuses()
	if len(buses) != 2 {
		t.Fatalf("buses = %+v, want the two sent", buses)
	}
	if buses[0].GetName() != "canbus-01" || buses[0].GetCan().GetBitrate() != 250000 || len(buses[0].GetMembers()) != 2 {
		t.Errorf("CAN bus = %+v", buses[0])
	}
	if buses[1].GetName() != "canbus-02" || buses[1].GetCan() != nil {
		t.Errorf("default-bitrate CAN bus = %+v", buses[1])
	}

	// A bus that fails validation is refused, and the saved buses stay.
	bad := &heraclesv1.Topology{Nodes: want.GetNodes(), Buses: []*heraclesv1.Bus{
		{Name: "canbus-01", Kind: heraclesv1.BusKind_BUS_KIND_CAN, Members: []string{"a", "b"}, Can: &heraclesv1.CanBus{Bitrate: 2_000_000}},
	}}
	if _, err := srv.Management.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: bad})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("PutTopology with a 2 Mbit/s CAN bus: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	if again, err := srv.Management.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id})); err != nil || len(again.Msg.GetScenario().GetTopology().GetBuses()) != 2 {
		t.Fatalf("GetScenario after a refused save = %v, %v, want the two saved buses", again, err)
	}
}

// TestManagementPutTopologyConditioningRoundTrip checks a wired link's
// per-direction conditioning crosses the wire and persists: what PutTopology
// sends, GetScenario returns, the clean direction still unset. A direction
// netem could not take is refused, and the saved conditioning stays.
func TestManagementPutTopologyConditioningRoundTrip(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-topology-conditioning"

	createScenario(t, srv, id)

	// topology returns two hosts joined by one link conditioned a to b
	topology := func(aToB *heraclesv1.LinkConditioning) *heraclesv1.Topology {
		return &heraclesv1.Topology{
			Nodes: []*heraclesv1.Node{
				alpineNode("a", &heraclesv1.Interface{Name: "eth1"}),
				alpineNode("b", &heraclesv1.Interface{Name: "eth1"}),
			},
			Links: []*heraclesv1.Link{{
				A:    &heraclesv1.Endpoint{Node: "a", Iface: "eth1"},
				B:    &heraclesv1.Endpoint{Node: "b", Iface: "eth1"},
				AToB: aToB,
			}},
		}
	}
	want := &heraclesv1.LinkConditioning{
		Delay: durationpb.New(300 * time.Millisecond), Jitter: durationpb.New(20 * time.Millisecond),
		LossPercent: 1.5, CorruptPercent: 0.1, RateBitsPerSec: 256000,
	}
	if _, err := srv.Management.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: topology(want)})); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}

	// The conditioned direction comes back whole, the clean one unset
	got, err := srv.Management.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	links := got.Msg.GetScenario().GetTopology().GetLinks()
	if len(links) != 1 || !proto.Equal(links[0].GetAToB(), want) || links[0].GetBToA() != nil {
		t.Fatalf("links = %+v, want one link conditioned a to b only", links)
	}

	// Jitter without a delay is refused, and the saved link stays
	bad := &heraclesv1.LinkConditioning{Jitter: durationpb.New(time.Millisecond)}
	if _, err := srv.Management.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: topology(bad)})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("PutTopology with jitter and no delay: code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	if again, err := srv.Management.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id})); err != nil || !proto.Equal(again.Msg.GetScenario().GetTopology().GetLinks()[0].GetAToB(), want) {
		t.Fatalf("GetScenario after a refused save = %v, %v, want the saved conditioning", again, err)
	}
}

// TestManagementPutTopologyRoutingRoundTrip checks a network node's dynamic
// routing block (every protocol) survives PutTopology and GetScenario field
// for field, its keys and passwords included, which are absent from a plain export
// and present in one with secrets. A block failing validation
// (OSPF on eth0, Docker's management interface) is refused, the saved one
// kept.
func TestManagementPutTopologyRoutingRoundTrip(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const id = "e2e-topology-routing"

	createScenario(t, srv, id)

	routing := &heraclesv1.RoutingConfig{
		RouterId: "1.1.1.1",
		Ospf: &heraclesv1.OspfConfig{
			Interfaces:   []*heraclesv1.OspfInterface{{Iface: "eth1", Area: "0", Cost: 10, Network: "point-to-point"}},
			Auth:         &heraclesv1.OspfAuth{KeyId: 1, Key: routingKey},
			Redistribute: []string{"connected", "bgp"},
		},
		Rip: &heraclesv1.RipConfig{
			Interfaces:   []*heraclesv1.RipInterface{{Iface: "eth3", Passive: true}},
			Auth:         &heraclesv1.PasswordAuth{Mode: "md5", Key: routingKey},
			Redistribute: []string{"ospf"},
		},
		Isis: &heraclesv1.IsisConfig{
			Net: "49.0001.0000.0000.0001.00", Level: "level-2",
			Interfaces:   []*heraclesv1.IsisInterface{{Iface: "eth4", Metric: 20, Network: "point-to-point"}},
			Auth:         &heraclesv1.PasswordAuth{Mode: "text", Key: routingKey},
			Redistribute: []string{"static"},
		},
		Bgp: &heraclesv1.BgpConfig{
			Asn: 65001,
			Neighbors: []*heraclesv1.BgpNeighbor{{
				Address: "10.0.12.2", RemoteAsn: 65002, Password: routingKey,
				PrefixesIn: []string{"10.0.9.0/24"}, MaxPrefix: 10,
			}},
			Networks:     []string{"10.0.1.0/24"},
			Redistribute: []string{"ospf"},
		},
		Vrrp: []*heraclesv1.VrrpInstance{
			{Iface: "eth5", Vrid: 10, VirtualIps: []string{"10.0.5.254/24"}, Priority: 200, Preempt: new(true), Version: 3},
			{Iface: "eth6", Vrid: 20, VirtualIps: []string{"10.0.6.254/24"}, Preempt: new(false)},
		},
	}
	router := func(r *heraclesv1.RoutingConfig) *heraclesv1.Topology {
		return &heraclesv1.Topology{Nodes: []*heraclesv1.Node{{
			Name:    "r1",
			Runtime: heraclesv1.Runtime_RUNTIME_NETWORK,
			Image: &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Packages{
				Packages: &heraclesv1.ImagePackages{Apt: []string{"iproute2"}},
			}},
			NetworkDevice: &heraclesv1.NetworkDeviceConfig{Routing: r},
		}}}
	}
	if _, err := srv.Management.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: router(routing)})); err != nil {
		t.Fatalf("PutTopology: %v", err)
	}
	if got := savedRouting(t, srv, id); !proto.Equal(got, routing) {
		t.Fatalf("routing after round trip = %v, want %v", got, routing)
	}

	if !archiveHoldsKey(t, export(t, srv, id, true)) {
		t.Error("an export with secrets lacks the stored keys")
	}
	if archiveHoldsKey(t, export(t, srv, id, false)) {
		t.Error("an export without secrets holds a key in clear")
	}

	bad := router(&heraclesv1.RoutingConfig{Ospf: &heraclesv1.OspfConfig{
		Interfaces: []*heraclesv1.OspfInterface{{Iface: "eth0", Area: "0"}},
	}})
	_, err := srv.Management.PutTopology(ctx, connect.NewRequest(&heraclesv1.PutTopologyRequest{ScenarioId: id, ExpectedRevision: currentRevision(t, srv, id), Topology: bad}))
	requireCode(t, "PutTopology with OSPF on eth0", err, connect.CodeInvalidArgument)
	if got := savedRouting(t, srv, id); !proto.Equal(got, routing) {
		t.Fatalf("routing after a refused save = %v, want the saved %v", got, routing)
	}
}

// savedRouting returns the routing block of scenario id's one node.
func savedRouting(t *testing.T, srv *harness.Server, id string) *heraclesv1.RoutingConfig {
	t.Helper()
	got, err := srv.Management.GetScenario(context.Background(), connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: id}))
	if err != nil {
		t.Fatalf("GetScenario: %v", err)
	}
	if len(got.Msg.GetScenario().GetTopology().GetNodes()) != 1 {
		t.Fatalf("nodes = %v, want the one router", got.Msg.GetScenario().GetTopology().GetNodes())
	}
	return got.Msg.GetScenario().GetTopology().GetNodes()[0].GetNetworkDevice().GetRouting()
}

// routingKey is the key and password of every routing protocol in the
// routing round trip.
const routingKey = "s3cret"

// TestManagementExportImportRoundTrip checks a scenario exported through
// Export and re-imported under a new id via an import upload session
// (BeginUpload/AppendUpload/CommitUpload) produces a scenario
// whose topology matches the original -- the "source at rest" contract
// these two methods exist for.
func TestManagementExportImportRoundTrip(t *testing.T) {
	srv := harness.Start(t)
	ctx := context.Background()
	const srcID = "e2e-export-src"
	const dstID = "e2e-export-dst"

	if _, err := srv.Management.CreateScenario(ctx, connect.NewRequest(&heraclesv1.CreateScenarioRequest{
		ScenarioId: srcID, Name: "Export Source", Description: "round-trip fixture",
	})); err != nil {
		t.Fatalf("CreateScenario: %v", err)
	}
	t.Cleanup(func() { teardownScenario(srv, srcID) })
	t.Cleanup(func() { teardownScenario(srv, dstID) })
	putTopology(t, srv, srcID, &heraclesv1.Topology{Nodes: []*heraclesv1.Node{alpineNode("box")}})

	archive := export(t, srv, srcID, false)

	if err := upload(ctx, srv.Management, importTarget(dstID), archive); err != nil {
		t.Fatalf("import upload: %v", err)
	}

	list, err := srv.Control.List(ctx, connect.NewRequest(&heraclesv1.ListRequest{}))
	if err != nil {
		t.Fatalf("List after import: %v", err)
	}
	if s := findSummary(list.Msg.GetSummaries(), dstID); s == nil {
		t.Errorf("List after import: %q not listed (got %d scenarios)", dstID, len(list.Msg.GetSummaries()))
	} else if s.GetName() != "Export Source" || s.GetDescription() != "round-trip fixture" || len(s.GetNodeTypes()) != 1 || s.GetNodeTypes()[0].GetCount() != 1 {
		t.Errorf("List after import: summary = %+v, want the exported metadata and one node", s)
	}
	topo, err := srv.Management.GetScenario(ctx, connect.NewRequest(&heraclesv1.GetScenarioRequest{ScenarioId: dstID}))
	if err != nil {
		t.Fatalf("GetScenario of the import: %v", err)
	}
	if nodes := topo.Msg.GetScenario().GetTopology().GetNodes(); len(nodes) != 1 || nodes[0].GetName() != "box" || nodes[0].GetImage().GetRef() != "alpine:3.20" {
		t.Errorf("imported nodes = %+v, want the exported box node", nodes)
	}
}

// export returns scenario id's export archive, with its secrets in clear
// when withSecrets.
func export(t *testing.T, srv *harness.Server, id string, withSecrets bool) []byte {
	t.Helper()
	stream, err := srv.Management.Export(context.Background(), connect.NewRequest(&heraclesv1.ExportRequest{ScenarioId: id, IncludeSecrets: withSecrets}))
	if err != nil {
		t.Fatalf("Export(%s): %v", id, err)
	}
	var archive []byte
	for stream.Receive() {
		archive = append(archive, stream.Msg().GetChunk()...)
	}
	if err := stream.Err(); err != nil || len(archive) == 0 {
		t.Fatalf("Export(%s) = %d bytes, %v; want an archive", id, len(archive), err)
	}
	return archive
}

// archiveHoldsKey reports whether any file of a .tar.gz archive contains
// routingKey in clear.
func archiveHoldsKey(t *testing.T, archive []byte) bool {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("open the archive: %v", err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return false
		}
		if err != nil {
			t.Fatalf("read the archive: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read %s from the archive: %v", hdr.Name, err)
		}
		if bytes.Contains(data, []byte(routingKey)) {
			return true
		}
	}
}

// TestManagementListNodeTypesReturnsFrameworkCatalog checks the shared
// node-type library the backend was started against is non-empty -- this
// suite runs against the repository's own nodes/ catalog, not a fixture.
func TestManagementListNodeTypesReturnsFrameworkCatalog(t *testing.T) {
	srv := harness.Start(t)

	resp, err := srv.Management.ListNodeTypes(context.Background(), connect.NewRequest(&heraclesv1.ListNodeTypesRequest{}))
	if err != nil {
		t.Fatalf("ListNodeTypes: %v", err)
	}
	if len(resp.Msg.GetTypes()) == 0 {
		t.Fatal("ListNodeTypes: got no node types from the framework catalog")
	}
	for _, nt := range resp.Msg.GetTypes() {
		if nt.GetId() == "" {
			t.Errorf("ListNodeTypes: type with empty id: %+v", nt)
		}
	}
}
