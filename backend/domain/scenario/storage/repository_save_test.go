package storage

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// TestSaveTopologyRoundTrip checks that signals, nodes and links written
// through SaveTopology come back unchanged through Load.
func TestSaveTopologyRoundTrip(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	signals := []schema.Signal{{ID: "level"}}
	nodes := []schema.Node{
		{
			Name:    "plc1",
			Runtime: schema.RuntimeController,
			Controller: &schema.Controller{
				Script:  "logic.py",
				Inputs:  []string{"level"},
				Outputs: []string{"valve"},
				Step:    100 * time.Millisecond,
			},
			Interfaces: []schema.Interface{{Name: "eth0", Address: "10.0.0.1/24"}},
		},
		{
			Name:    "tank",
			Runtime: schema.RuntimePlant,
			Plant: &schema.Plant{
				Script:    "tank.py",
				Sensors:   []string{"level"},
				Actuators: []string{"valve"},
				Step:      10 * time.Millisecond,
			},
			Category:   "field",
			Interfaces: []schema.Interface{{Name: "eth0", Address: "10.0.0.2/24", MAC: "02:00:00:00:00:02"}},
		},
		{
			Name:    "sw1",
			Runtime: schema.RuntimeNetwork,
			Image:   &schema.ImageSource{Packages: &schema.ImagePackages{Base: "debian:12-slim", Apt: []string{"iproute2"}}},
			Script:  "files/sw1.sh",
		},
	}
	links := []schema.Link{
		{
			A: schema.Endpoint{Node: "plc1", Iface: "eth0"},
			B: schema.Endpoint{Node: "tank", Iface: "eth0"},
			// Canvas-only route offset: saved and reloaded like Layout.
			RouteOffset: -36.5,
			// One conditioned direction, the other left clean.
			AToB: schema.Conditioning{Delay: 20 * time.Millisecond, Jitter: time.Millisecond, LossPercent: 2, RateBitsPerSec: 512_000},
		},
	}

	layout := map[string]schema.NodeLayout{"plc1": {X: 10, Y: 20}, "tank": {X: 30, Y: 40}}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Signals: signals, Nodes: nodes, Links: links, Layout: layout})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after SaveTopology: %v", err)
	}
	if len(sc.Signals) != 1 || sc.Signals[0].ID != "level" {
		t.Fatalf("Signals = %+v", sc.Signals)
	}
	if len(sc.Nodes) != 3 || sc.Nodes[0].Name != "plc1" || sc.Nodes[1].Name != "tank" || sc.Nodes[2].Name != "sw1" {
		t.Fatalf("Nodes = %+v", sc.Nodes)
	}
	if sc.Nodes[0].Controller == nil || sc.Nodes[0].Controller.Step != 100*time.Millisecond {
		t.Fatalf("Controller = %+v", sc.Nodes[0].Controller)
	}
	if sc.Nodes[1].Category != "field" {
		t.Fatalf("Category = %q, want %q", sc.Nodes[1].Category, "field")
	}
	if sc.Nodes[2].Script != "files/sw1.sh" {
		t.Fatalf("Script = %q, want files/sw1.sh", sc.Nodes[2].Script)
	}
	if len(sc.Links) != 1 || sc.Links[0] != links[0] {
		t.Fatalf("Links = %+v, want %+v", sc.Links, links)
	}
	// Each interface keeps its own address and authored MAC
	if !reflect.DeepEqual(sc.Nodes[0].Interfaces, nodes[0].Interfaces) || !reflect.DeepEqual(sc.Nodes[1].Interfaces, nodes[1].Interfaces) {
		t.Fatalf("Interfaces = %+v, %+v, want %+v, %+v", sc.Nodes[0].Interfaces, sc.Nodes[1].Interfaces, nodes[0].Interfaces, nodes[1].Interfaces)
	}
	if len(sc.Layout) != 2 || sc.Layout["plc1"].X != 10 || sc.Layout["plc1"].Y != 20 || sc.Layout["tank"].X != 30 || sc.Layout["tank"].Y != 40 {
		t.Fatalf("Layout = %+v", sc.Layout)
	}
}

// TestSaveTopologyRoundTripsAnnotations checks that every one of the seven
// drawing-layer annotation kinds -- and every field each one carries --
// survives a Save+Load, the same canvas-only persistence Layout already has.
func TestSaveTopologyRoundTripsAnnotations(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	bendX, bendY := 12.5, -4.0
	annotations := []schema.Annotation{
		{ID: "a1", Kind: schema.AnnotationKindArrow, X1: 1, Y1: 2, X2: 3, Y2: 4, Color: "red", Dashed: true, DoubleHeaded: true, Protocol: "Modbus", BendX: &bendX, BendY: &bendY},
		{ID: "a2", Kind: schema.AnnotationKindBoundary, X1: 5, Y1: 6, X2: 7, Y2: 8, Color: "blue", Label: "IT/OT"},
		{ID: "a3", Kind: schema.AnnotationKindZone, X: 10, Y: 20, W: 100, H: 50, Color: "green", Label: "DMZ"},
		{ID: "a4", Kind: schema.AnnotationKindSubnetLabel, X: 30, Y: 40, W: 80, H: 30, Color: "yellow", Label: "10.0.0.0/24", Sublabel: "plant floor"},
		{ID: "a5", Kind: schema.AnnotationKindText, X: 50, Y: 60, W: 200, H: 80, Color: "white", Text: "remember to check the firewall rules"},
		{ID: "a6", Kind: schema.AnnotationKindImage, X: 70, Y: 80, W: 120, H: 90, Path: "files/photo.png", AspectRatio: 1.333},
		{ID: "a7", Kind: schema.AnnotationKindShape, X: 90, Y: 100, W: 60, H: 40, Color: "orange", Geometry: schema.ShapeGeometryTriangle, Filled: true, Dashed: true, Label: "PLC cell"},
	}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Annotations: annotations})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after SaveTopology: %v", err)
	}
	if len(sc.Annotations) != len(annotations) {
		t.Fatalf("Annotations = %+v, want %d entries", sc.Annotations, len(annotations))
	}
	for i, want := range annotations {
		got := sc.Annotations[i]
		if got != want {
			// Compare bend pointers by value, not address: a fresh Load
			// never returns the same *float64 the test constructed.
			if got.BendX == nil || want.BendX == nil || *got.BendX != *want.BendX ||
				got.BendY == nil || want.BendY == nil || *got.BendY != *want.BendY {
				t.Fatalf("Annotations[%d] = %+v, want %+v", i, got, want)
			}
			gotCopy, wantCopy := got, want
			gotCopy.BendX, gotCopy.BendY, wantCopy.BendX, wantCopy.BendY = nil, nil, nil, nil
			if gotCopy != wantCopy {
				t.Fatalf("Annotations[%d] = %+v, want %+v", i, got, want)
			}
		}
	}
}

// TestSaveTopologyRoundTripsEveryNodeField checks a node setting every Node
// field survives SaveTopology and Load.
func TestSaveTopologyRoundTripsEveryNodeField(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	nodes := []schema.Node{
		{
			Name:      "telegraf1",
			Runtime:   schema.RuntimeImage,
			Image:     &schema.ImageSource{Ref: "telegraf:latest"},
			Binds:     []string{"files/telegraf.conf:/etc/telegraf/telegraf.conf"},
			URL:       "http://10.0.0.30:8086",
			UI:        &schema.NodeUI{Icon: "activity", Label: "Telegraf", Description: "metrics collector"},
			Resources: &schema.Resources{CPU: 1.5, MemoryMiB: 512, CPUSet: "0-1"},
		},
		{
			Name:    "plc1",
			Runtime: schema.RuntimeOpenPLC,
			OpenPLC: &schema.OpenPLCSource{Program: "files/program.zip"},
		},
		{
			Name:    "tank1",
			Runtime: schema.RuntimePlant,
			Plant: &schema.Plant{
				Device:    "mcu-a",
				Sensors:   []string{"level"},
				Actuators: []string{"pump"},
				Step:      50 * time.Millisecond,
			},
		},
	}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Nodes: nodes})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after SaveTopology: %v", err)
	}
	if len(sc.Nodes) != 3 {
		t.Fatalf("got %d nodes, want 3", len(sc.Nodes))
	}
	tg := sc.Nodes[0]
	if len(tg.Binds) != 1 || tg.Binds[0] != "files/telegraf.conf:/etc/telegraf/telegraf.conf" {
		t.Fatalf("Binds = %v, want the saved relative bind", tg.Binds)
	}
	if tg.URL != "http://10.0.0.30:8086" {
		t.Fatalf("URL = %q, want the saved dashboard URL", tg.URL)
	}
	// A node's ui is its type's: one sent with the topology is never written
	if tg.UI != nil {
		t.Fatalf("UI = %+v, want none: an untyped node has no ui of its own", tg.UI)
	}
	if tg.Resources == nil || tg.Resources.CPU != 1.5 || tg.Resources.MemoryMiB != 512 || tg.Resources.CPUSet != "0-1" {
		t.Fatalf("Resources = %+v, want the saved constraints", tg.Resources)
	}
	plc := sc.Nodes[1]
	if plc.OpenPLC == nil || plc.OpenPLC.Program != "files/program.zip" {
		t.Fatalf("OpenPLC = %+v, want the saved program", plc.OpenPLC)
	}
	tank := sc.Nodes[2]
	if tank.Plant == nil || tank.Plant.Device != "mcu-a" {
		t.Fatalf("Plant = %+v, want the saved hardware-in-the-loop device", tank.Plant)
	}
}

// TestSaveTopologyRoundTripsVMBuildAndProtocols checks a vm source, an image
// build and protocol bindings survive SaveTopology and Load.
func TestSaveTopologyRoundTripsVMBuildAndProtocols(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	nodes := []schema.Node{
		{
			Name:    "ws1",
			Runtime: schema.RuntimeVM,
			VM: &schema.VMSource{
				Disk:      "win10.qcow2",
				DiskBus:   schema.VMDiskBusSATA,
				Display:   schema.VMDisplayGraphical,
				CPU:       2,
				MemoryMiB: 4096,
				Firmware:  schema.FirmwareUEFI,
				NIC:       "e1000",
				Ready:     schema.VMReady{Port: 3389},
			},
			Interfaces: []schema.Interface{{Name: "eth0"}},
		},
		{
			Name:    "proxy",
			Runtime: schema.RuntimeImage,
			Image: &schema.ImageSource{
				Build: &schema.ImageBuild{
					Dockerfile: "FROM alpine:3.20\nRUN apk add --no-cache socat\n",
				},
			},
			Interfaces: []schema.Interface{{Name: "eth0"}},
		},
		{
			Name:       "plc",
			Runtime:    schema.RuntimeController,
			Controller: &schema.Controller{Script: "files/c.py", Step: 10 * time.Millisecond},
			Protocols: []schema.ProtocolBinding{
				{Protocol: "modbus_tcp", Role: "client", Config: map[string]string{"port": "502"}, Signals: map[string]string{"level": "hr:0"}},
				{Protocol: "goose", Role: "publisher", Config: map[string]string{"iface": "eth0"}, Signals: map[string]string{"trip": "goose:0:bool"}},
			},
		},
	}
	links := []schema.Link{
		{
			A: schema.Endpoint{Node: "ws1", Iface: "eth0"},
			B: schema.Endpoint{Node: "proxy", Iface: "eth0"},
		},
	}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Nodes: nodes, Links: links})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after SaveTopology: %v", err)
	}
	ws := sc.Nodes[0]
	if ws.VM == nil || ws.VM.Disk != "win10.qcow2" || ws.VM.DiskBus != schema.VMDiskBusSATA ||
		ws.VM.Display != schema.VMDisplayGraphical ||
		ws.VM.CPU != 2 || ws.VM.MemoryMiB != 4096 || ws.VM.Firmware != schema.FirmwareUEFI ||
		ws.VM.NIC != "e1000" || ws.VM.Ready.Port != 3389 {
		t.Fatalf("VM = %+v, want the saved vm spec", ws.VM)
	}
	proxy := sc.Nodes[1]
	if proxy.Image == nil || proxy.Image.Build == nil ||
		proxy.Image.Build.Dockerfile != "FROM alpine:3.20\nRUN apk add --no-cache socat\n" {
		t.Fatalf("Image.Build = %+v, want the saved build source", proxy.Image)
	}
	plc := sc.Nodes[2]
	if len(plc.Protocols) != 2 || plc.Protocols[0].Protocol != "modbus_tcp" ||
		plc.Protocols[0].Config["port"] != "502" || plc.Protocols[0].Signals["level"] != "hr:0" {
		t.Fatalf("Protocols = %+v, want the saved modbus_tcp binding", plc.Protocols)
	}
	if plc.Protocols[1].Protocol != "goose" || plc.Protocols[1].Role != "publisher" ||
		plc.Protocols[1].Config["iface"] != "eth0" || plc.Protocols[1].Signals["trip"] != "goose:0:bool" {
		t.Fatalf("Protocols = %+v, want the saved goose binding", plc.Protocols)
	}
	if len(sc.Links) != 1 || sc.Links[0].A.Node != "ws1" {
		t.Fatalf("Links = %+v", sc.Links)
	}
}

// TestSaveTopologyRoundTripsLayoutInterfaces checks a NodeLayout's own
// Interfaces slice (per-interface canvas placement) round trips through
// SaveTopology, not just the node's X/Y position.
func TestSaveTopologyRoundTripsLayoutInterfaces(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	nodes := []schema.Node{{Name: "n1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}}
	layout := map[string]schema.NodeLayout{
		"n1": {
			X: 5, Y: 6,
			Interfaces: []schema.InterfaceLayout{
				{Name: "eth0", Placement: "top"},
			},
		},
	}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Nodes: nodes, Layout: layout})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after SaveTopology: %v", err)
	}
	got := sc.Layout["n1"]
	if len(got.Interfaces) != 1 || got.Interfaces[0].Name != "eth0" || got.Interfaces[0].Placement != "top" {
		t.Fatalf("Layout[n1].Interfaces = %+v, want the saved interface layout", got.Interfaces)
	}
}

// TestSaveTopologyPrunesOrphanedLayout checks that a layout entry naming a
// node absent from the saved node list is dropped rather than lingering
// forever.
func TestSaveTopologyPrunesOrphanedLayout(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	nodes := []schema.Node{{Name: "n1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}}
	layout := map[string]schema.NodeLayout{"n1": {X: 1, Y: 2}, "ghost": {X: 3, Y: 4}}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Nodes: nodes, Layout: layout})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(sc.Layout) != 1 || sc.Layout["n1"].X != 1 || sc.Layout["n1"].Y != 2 {
		t.Fatalf("Layout = %+v, want only n1's entry to survive", sc.Layout)
	}

	// A layout naming only nodes absent from the topology prunes to nothing.
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Nodes: nodes, Layout: map[string]schema.NodeLayout{"ghost": {X: 9, Y: 9}}})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	sc, err = r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(sc.Layout) != 0 {
		t.Fatalf("Layout = %+v, want empty after pruning every entry", sc.Layout)
	}
}

// TestSaveTopologyPreservesID checks that PutTopology replaces signals, nodes
// and links wholesale but leaves the scenario's id untouched.
func TestSaveTopologyPreservesID(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo") // writes one signal "s" and id "demo"
	r := NewRepository(root, t.TempDir(), t.TempDir())

	newSignals := []schema.Signal{{ID: "level"}}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Signals: newSignals, Nodes: []schema.Node{{Name: "n1", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "alpine:3.20"}}}})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if sc.ID != "demo" {
		t.Fatalf("ID = %q, want demo", sc.ID)
	}
	if len(sc.Signals) != 1 || sc.Signals[0].ID != "level" {
		t.Fatalf("Signals = %+v, want the new signal to have replaced the original", sc.Signals)
	}
}

// TestSaveTopologyRejectsInvalid checks that an invalid topology is rejected
// and never partially written: the descriptor on disk must be unchanged.
func TestSaveTopologyRejectsInvalid(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	before, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load before: %v", err)
	}

	// Two links joining a node to itself is invalid.
	invalid := []schema.Link{{A: schema.Endpoint{Node: "solo", Iface: "eth0"}, B: schema.Endpoint{Node: "solo", Iface: "eth1"}}}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Links: invalid})); err == nil {
		t.Fatal("SaveTopology with a self-joining link should be rejected")
	}

	after, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after: %v", err)
	}
	if len(after.Signals) != len(before.Signals) || len(after.Nodes) != len(before.Nodes) || len(after.Links) != len(before.Links) {
		t.Fatalf("descriptor changed after a rejected SaveTopology: before=%+v after=%+v", before, after)
	}
}

// TestSaveTopologyMissingScenario checks that saving to a non-existent
// scenario surfaces an error rather than creating one: SaveTopology edits an
// existing descriptor, it does not author a new one.
func TestSaveTopologyMissingScenario(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.SaveTopology(t.Context(), "absent", scenariotest.Typed(schema.Topology{})); err == nil {
		t.Fatal("SaveTopology on a missing scenario should error")
	}
}

// TestSaveMetadataRoundTrip checks that description and icon written
// through SaveMetadata come back unchanged through Load.
func TestSaveMetadataRoundTrip(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())

	if err := r.SaveMetadata(t.Context(), "demo", "a two-PLC plant", "flask-conical"); err != nil {
		t.Fatalf("SaveMetadata: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after SaveMetadata: %v", err)
	}
	if sc.Description != "a two-PLC plant" || sc.Icon != "flask-conical" {
		t.Fatalf("metadata = %+v, want description/icon set", sc)
	}
}

// TestSaveMetadataPreservesTopologyAndID checks that SaveMetadata leaves the
// scenario's id, name and topology untouched.
func TestSaveMetadataPreservesTopologyAndID(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo") // writes id "demo" and one signal "s"
	r := NewRepository(root, t.TempDir(), t.TempDir())

	if err := r.SaveMetadata(t.Context(), "demo", "new description", ""); err != nil {
		t.Fatalf("SaveMetadata: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if sc.ID != "demo" {
		t.Fatalf("ID = %q, want demo", sc.ID)
	}
	if len(sc.Signals) != 1 || sc.Signals[0].ID != "s" {
		t.Fatalf("Signals = %+v, want the original topology to survive", sc.Signals)
	}
}

// TestSaveMetadataMissingScenario checks that saving metadata to a
// non-existent scenario surfaces an error rather than creating one.
func TestSaveMetadataMissingScenario(t *testing.T) {
	r := NewRepository(t.TempDir(), t.TempDir(), t.TempDir())
	if err := r.SaveMetadata(t.Context(), "absent", "d", "i"); err == nil {
		t.Fatal("SaveMetadata on a missing scenario should error")
	}
}

// TestSaveMetadataResolvesLibraryTypes checks SaveMetadata resolves library
// types before validating, so a scenario with a typed node saves.
func TestSaveMetadataResolvesLibraryTypes(t *testing.T) {
	root := t.TempDir()
	shared := t.TempDir()
	srcDir := filepath.Join(root, "demo", "src")
	mustMkdir(t, srcDir)
	writeFile(t, filepath.Join(shared, "box.yaml"), "runtime: image\nimage: {ref: shared:latest}\n")
	writeFile(t, filepath.Join(srcDir, "scenario.yaml"), "id: demo\nnodes:\n  - {name: n, type: box}\n")
	r := NewRepository(root, shared, t.TempDir())

	if err := r.SaveMetadata(t.Context(), "demo", "a two-PLC plant", "flask-conical"); err != nil {
		t.Fatalf("SaveMetadata: %v", err)
	}

	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load after SaveMetadata: %v", err)
	}
	if sc.Description != "a two-PLC plant" {
		t.Fatalf("Description = %q, want %q", sc.Description, "a two-PLC plant")
	}
	if sc.Nodes[0].Image == nil || sc.Nodes[0].Image.Ref != "shared:latest" {
		t.Fatalf("node's library type did not survive: %+v", sc.Nodes[0])
	}
}

// TestSaveTopologyWritesBuses checks the buses SaveTopology is given replace
// the descriptor's own: an authored bus comes back through Load with its
// line settings, and a bus the caller dropped is gone.
func TestSaveTopologyWritesBuses(t *testing.T) {
	root := t.TempDir()
	writeScenarioDir(t, root, "demo")
	r := NewRepository(root, t.TempDir(), t.TempDir())
	nodes := []schema.Node{{Name: "a", Image: &schema.ImageSource{Ref: "img"}}, {Name: "b", Image: &schema.ImageSource{Ref: "img"}}}

	buses := []schema.Bus{
		{Name: "canbus-01", Kind: schema.BusKindCAN, Members: []string{"a", "b"}, CAN: &schema.CANBus{Bitrate: 250000}},
		{Name: "canbus-02", Kind: schema.BusKindCAN, Members: []string{"a", "b"}},
	}
	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Nodes: nodes, Buses: buses})); err != nil {
		t.Fatalf("SaveTopology: %v", err)
	}
	sc, err := r.Load(t.Context(), "demo")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(sc.Buses) != 2 || sc.Buses[0].CAN == nil || sc.Buses[0].CAN.Bitrate != 250000 || sc.Buses[1].Name != "canbus-02" || sc.Buses[1].CAN != nil {
		t.Fatalf("Buses = %+v, want both authored buses back", sc.Buses)
	}

	if err := r.SaveTopology(t.Context(), "demo", scenariotest.Typed(schema.Topology{Nodes: nodes, Buses: buses[:1]})); err != nil {
		t.Fatalf("SaveTopology without canbus-02: %v", err)
	}
	if sc, err = r.Load(t.Context(), "demo"); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(sc.Buses) != 1 || sc.Buses[0].Name != "canbus-01" {
		t.Fatalf("Buses = %+v, want only canbus-01 after it was the only one saved", sc.Buses)
	}
}
