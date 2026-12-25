package api

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/domain/scenario" //nolint:depguard // checks the wire against the real grammar
	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// TestAPlacedNodeKeepsItsTypesValues checks a node placed from each shipped
// type, as a client sends both over the wire, is saved as its name and type
// alone and read back with every value its type gives.
func TestAPlacedNodeKeepsItsTypesValues(t *testing.T) {
	files, err := filepath.Glob("../../nodes/*/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("shipped types = %v, %v", files, err)
	}
	for _, file := range files {
		id := strings.TrimSuffix(filepath.Base(file), ".yaml")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		node, err := scenario.DecodeType(data, id, "")
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if node.Runtime == schema.RuntimeBus {
			continue
		}
		sent, err := fromProtoTopology(toProtoTopology(schema.Topology{Types: []schema.NodeType{{ID: id, Node: node}}}))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		d := scenario.NewDescriptor("s", "", "", "")
		d.SetTopology(schema.Topology{Types: sent.Types, Nodes: []schema.Node{{Name: "a", Type: id}}})
		out, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		files, err := d.TypeFiles()
		if err != nil {
			t.Fatal(err)
		}
		types, err := scenario.DecodeTypes(files)
		if err != nil {
			t.Fatal(err)
		}
		back, err := scenario.DecodeDescriptor(out, types)
		if err != nil {
			t.Fatal(err)
		}
		sc, err := back.Scenario()
		if err != nil {
			t.Fatalf("%s: %v\n%s", id, err, out)
		}
		// What GetScenario answers is what a PutTopology takes back
		read, err := fromProtoTopology(toProtoTopology(sc.Topology))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if err := scenario.CheckDefaults(read.Nodes, sc.Types); err != nil {
			t.Errorf("%s sent back: %v", id, err)
		}
		want := node
		want.ID, want.Name, want.Type = "a", "a", id
		if got := sc.Nodes[0]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s reads back as\n%+v\nwant\n%+v", id, got, want)
		}
	}
}

// TestUnknownWireValuesAreRefused checks a value outside its closed set, or
// left out where it has no default, is refused by the validation of the
// converted topology, naming it: never stored as another value.
func TestUnknownWireValuesAreRefused(t *testing.T) {
	image := func(n *heraclesv1.Node) *heraclesv1.Topology {
		n.Name, n.Image = "n", &heraclesv1.ImageSource{Source: &heraclesv1.ImageSource_Ref{Ref: "img"}}
		return &heraclesv1.Topology{Nodes: []*heraclesv1.Node{n}}
	}
	radio := func(r *heraclesv1.Radio) *heraclesv1.Topology {
		r.Ssid, r.FrequencyMhz = "net", 2412
		return image(&heraclesv1.Node{Interfaces: []*heraclesv1.Interface{{Name: "wlan0", Radio: r}}})
	}
	vm := func(edit func(*heraclesv1.VmSource)) *heraclesv1.Topology {
		v := &heraclesv1.VmSource{Disk: "d.qcow2", Cpu: 1, MemoryMib: 64, Firmware: "bios"}
		edit(v)
		return &heraclesv1.Topology{Nodes: []*heraclesv1.Node{{Name: "n", Runtime: "vm", Vm: v}}}
	}
	hardware := func(h *heraclesv1.HardwareSpec) *heraclesv1.Topology {
		h.Port = "p"
		return &heraclesv1.Topology{Nodes: []*heraclesv1.Node{{Name: "n", Runtime: "hardware", Hardware: h}}}
	}
	for want, wire := range map[string]*heraclesv1.Topology{
		`unknown runtime "x"`:            image(&heraclesv1.Node{Runtime: "x"}),
		`egress mode "x"`:                image(&heraclesv1.Node{Egress: &heraclesv1.Egress{Mode: "x"}}),
		`"x" is not a known Linux`:       image(&heraclesv1.Node{Security: &heraclesv1.ContainerSecurity{CapAdd: []string{"x"}}}),
		`unknown role "x"`:               radio(&heraclesv1.Radio{Role: "x"}),
		`unknown role ""`:                radio(&heraclesv1.Radio{}),
		`unknown mode "x"; want open`:    radio(&heraclesv1.Radio{Role: "ap", Security: &heraclesv1.RadioSecurity{Mode: "x", Passphrase: "labpass1"}}),
		`must not set a passphrase`:      radio(&heraclesv1.Radio{Role: "ap", Security: &heraclesv1.RadioSecurity{Passphrase: "labpass1"}}),
		`unknown eap_method "x"`:         radio(&heraclesv1.Radio{Role: "station", Security: &heraclesv1.RadioSecurity{Mode: "wpa2-enterprise", Enterprise: &heraclesv1.EnterpriseSecurity{Identity: "i", EapMethod: "x"}}}),
		`unknown firmware "x"`:           vm(func(v *heraclesv1.VmSource) { v.Firmware = "x" }),
		`unknown boot "x"`:               vm(func(v *heraclesv1.VmSource) { v.Boot = "x" }),
		`unknown disk_bus "x"`:           vm(func(v *heraclesv1.VmSource) { v.DiskBus = "x" }),
		`unknown display "x"`:            vm(func(v *heraclesv1.VmSource) { v.Display = "x" }),
		`unknown accel "x"`:              vm(func(v *heraclesv1.VmSource) { v.Accel = "x" }),
		`unknown arch "x"`:               vm(func(v *heraclesv1.VmSource) { v.Arch = "x" }),
		`unknown nic "x"`:                vm(func(v *heraclesv1.VmSource) { v.Nic = "x" }),
		`unknown kind ""; want ethernet`: hardware(&heraclesv1.HardwareSpec{}),
		`unknown mode "x"; want macvlan`: hardware(&heraclesv1.HardwareSpec{Kind: "ethernet", Mode: "x"}),
		`unknown bus kind "x"`:           {Buses: []*heraclesv1.Bus{{Name: "b", Kind: "x"}}},
		`unknown shape geometry ""`:      {Annotations: []*heraclesv1.Annotation{{Shape: &heraclesv1.Annotation_BasicShape{BasicShape: &heraclesv1.ShapeAnnotation{Id: "s"}}}}},
		`start_anchor: unknown side ""`:  {Nodes: image(&heraclesv1.Node{}).Nodes, Annotations: []*heraclesv1.Annotation{{Shape: &heraclesv1.Annotation_Arrow{Arrow: &heraclesv1.ArrowAnnotation{Id: "a", StartAnchor: &heraclesv1.AnnotationAnchor{Node: "n"}}}}}},
	} {
		topology, err := fromProtoTopology(wire)
		if err != nil {
			t.Fatalf("%s: fromProtoTopology: %v", want, err)
		}
		d := scenario.NewDescriptor("s", "", "", "")
		d.SetTopology(topology)
		if _, err := d.Scenario(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q", err, want)
		}
	}
}
