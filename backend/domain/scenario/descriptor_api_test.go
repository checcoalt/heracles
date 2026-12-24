package scenario

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// everyBlockScenario authors at least one value for each block the encoder
// converts, so a round trip through Descriptor exercises all of them.
const everyBlockScenario = `
id: rt
name: Round trip
description: every block
icon: factory
signals: [{id: level}, {id: valve}]
nodes:
  - name: tank
    runtime: plant
    plant: {script: plant.py, step: 100ms}
    resources: {cpu: 0.5, memory_mib: 128, cpuset: "0-1"}
    interfaces: [{name: eth1, address: 10.0.0.1/24, mac: "02:00:00:00:00:01"}]
  - name: ctl
    runtime: controller
    controller: {script: ctl.py, step: 50ms}
    protocols:
      - {protocol: modbus_tcp, role: server, config: {port: "502"}, signals: {level: "hr:0"}}
    interfaces: [{name: eth1, address: 10.0.0.2/24}]
    gateway: 10.0.0.254
  - name: plc
    runtime: openplc
    openplc: {program: prog.st, io: {level: "%ID0"}, inputs: [level], step: 20ms}
  - name: hmi
    runtime: vm
    vm: {disk: win.qcow2, disk_bus: sata, display: graphical, cpu: 2, memory_mib: 2048, firmware: uefi, nic: virtio, ready: {port: 3389}, usb_image: stick.img}
  - name: builder
    image: {build: {dockerfile: Dockerfile}}
    egress: {mode: allowlist, allow: ["example.com:443"]}
    security: {readonly_rootfs: true, pids_limit: 100, cap_add: [NET_ADMIN]}
    url: http://builder.local
    category: tools
  - name: pkgs
    image: {packages: {base: "debian:12", apt: [curl], pip: [requests]}}
    binds: ["data:/data:ro"]
    published_ports: ["8080:80/tcp"]
    seed_files: [{src: notes.txt, dst: /root/notes.txt}]
    env: [A=1]
    cmd: [sleep, infinity]
  - name: fw
    runtime: network
    image: {packages: {apt: [frr]}}
    interfaces: [{name: eth1}, {name: eth2}]
    network_device:
      router: true
      routes: [{destination: 10.2.0.0/16, via: 10.1.0.254}]
      dnat: [{port: 8080, dest_ip: 10.1.0.5, dest_port: 80}]
      forward_allow: [{in_iface: eth1, out_iface: eth2, protocol: tcp, dst_port: 502}]
      rate_limit: [{iface: eth1, rate: 1mbit}]
      vpn: {listen_port: 51820, address: 10.9.0.1/24, private_key: k, peers: [{public_key: p, allowed_ips: 10.9.0.2/32}]}
links:
  - endpoints: [{node: tank, iface: eth1}, {node: ctl, iface: eth1}]
    route_offset: 0.5
    conditioning: {a_to_b: {delay: 5ms, jitter: 1ms, loss: 1, corrupt: 0.5, rate: 64000}}
buses:
  - {name: can0, kind: can, members: [tank, ctl], can: {bitrate: 500000}}
layout:
  tank: {x: 1, y: 2, interfaces: [{name: eth1, placement: left}]}
bus_layout:
  can0: {x: 3, y: 4}
annotations:
  - {id: a1, kind: text, x: 1, y: 2, text: hi}
  - {id: a2, kind: shape, x: 0, y: 0, w: 5, h: 5, geometry: ellipse, filled: true, color: red}
  - {id: a3, kind: arrow, x1: 0, y1: 0, x2: 1, y2: 1, double_headed: true, dashed: true, bend_x: 0.5, bend_y: 0.5, protocol: modbus}
  - {id: a4, kind: arrow, x1: 0, y1: 0, x2: 1, y2: 1, start_anchor: {node: tank, side: right}, end_anchor: {node: ctl, side: left}, locked: true}
  - {id: a5, kind: zone, x: 0, y: 0, w: 5, h: 5, dashed: true, locked: true}
  - {id: a6, kind: image, x: 0, y: 0, w: 5, h: 5, path: files/photo.png, alt: the pump room, locked: true}
`

// TestDescriptorRoundTripsEveryBlock checks a parsed scenario written back
// through SetTopology and Marshal decodes and resolves to the same value.
func TestDescriptorRoundTripsEveryBlock(t *testing.T) {
	authored, err := DecodeDescriptor([]byte(everyBlockScenario))
	if err != nil {
		t.Fatalf("DecodeDescriptor: %v", err)
	}
	want, err := authored.Scenario()
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	d := NewDescriptor(want.ID, want.Name, want.Description, want.Icon)
	d.SetTopology(schema.Topology{
		Signals: want.Signals, Nodes: want.Nodes, Links: want.Links, Buses: want.Buses,
		Layout: want.Layout, BusLayout: want.BusLayout, Annotations: want.Annotations,
	})
	out, err := d.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	back, err := DecodeDescriptor(out)
	if err != nil {
		t.Fatalf("DecodeDescriptor: %v\n%s", err, out)
	}
	got, err := back.Scenario()
	if err != nil {
		t.Fatalf("Resolve: %v\n%s", err, out)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip changed the scenario\ngot  %+v\nwant %+v\nyaml:\n%s", got, want, out)
	}
}

// TestSetTopologyDropsAnchorsOfAbsentNodes checks an arrow end anchored to a
// node the topology no longer holds is written as a free point, like the
// layout entry of such a node, while the other end keeps its anchor.
func TestSetTopologyDropsAnchorsOfAbsentNodes(t *testing.T) {
	d := NewDescriptor("s", "S", "", "")
	d.SetTopology(schema.Topology{
		Nodes: []schema.Node{{Name: "kept", Type: "box", Image: &schema.ImageSource{Ref: "img"}}},
		Annotations: []schema.Annotation{{
			ID: "a1", Kind: schema.AnnotationKindArrow, X1: 1, Y1: 2, X2: 3, Y2: 4,
			StartAnchor: &schema.AnnotationAnchor{Node: "gone", Side: schema.AnchorSideTop},
			EndAnchor:   &schema.AnnotationAnchor{Node: "kept", Side: schema.AnchorSideLeft},
		}},
	})
	sc, err := d.Scenario()
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := schema.Annotation{
		ID: "a1", Kind: schema.AnnotationKindArrow, X1: 1, Y1: 2, X2: 3, Y2: 4,
		EndAnchor: &schema.AnnotationAnchor{Node: "kept", Side: schema.AnchorSideLeft},
	}
	if len(sc.Annotations) != 1 || !reflect.DeepEqual(sc.Annotations[0], want) {
		t.Fatalf("annotations = %+v, want %+v", sc.Annotations, want)
	}
}

// TestDescriptorMetadata checks NewDescriptor, SetMetadata and SetIdentity
// set exactly the fields they name.
func TestDescriptorMetadata(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Descriptor)
		want [4]string
	}{
		{"new", func(*Descriptor) {}, [4]string{"s", "S", "d", "i"}},
		{"set metadata keeps the identity", func(d *Descriptor) { d.SetMetadata("d2", "i2") }, [4]string{"s", "S", "d2", "i2"}},
		{"set identity replaces all four", func(d *Descriptor) { d.SetIdentity("copy", "Copy", "d3", "i3") }, [4]string{"copy", "Copy", "d3", "i3"}},
		{"rename keeps the metadata", func(d *Descriptor) { d.Rename("copy", "Copy") }, [4]string{"copy", "Copy", "d", "i"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := NewDescriptor("s", "S", "d", "i")
			c.edit(d)
			sc, err := d.Scenario()
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if got := [4]string{sc.ID, sc.Name, sc.Description, sc.Icon}; got != c.want {
				t.Fatalf("id, name, description, icon = %q, want %q", got, c.want)
			}
		})
	}
}

// TestDecodeDescriptorRefusesUnknownFields checks a typo in scenario.yaml is
// an error, not a silently dropped key.
func TestDecodeDescriptorRefusesUnknownFields(t *testing.T) {
	if _, err := DecodeDescriptor([]byte("id: s\nnodez: []\n")); err == nil || !strings.Contains(err.Error(), "nodez") {
		t.Fatalf("DecodeDescriptor = %v, want an error naming the unknown field", err)
	}
}

// TestSetTopologyWritesWholeNodes checks a node is written with everything it
// has and its type's id, and reads back without the type: what the node lacks
// is absent, whatever the type sets.
func TestSetTopologyWritesWholeNodes(t *testing.T) {
	node := schema.Node{ID: "a", Name: "a", Type: "gone", Runtime: schema.RuntimeImage, Category: "attack",
		Image: &schema.ImageSource{Ref: "img"}, Env: []string{"A=1"}, Binds: []string{}}
	d := NewDescriptor("s", "", "", "")
	d.SetTopology(schema.Topology{Nodes: []schema.Node{node}})
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"type: gone", "ref: img", "A=1", "category: attack"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("scenario.yaml lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(string(out), "binds") {
		t.Errorf("scenario.yaml writes an empty list:\n%s", out)
	}
	sc, err := Parse(out)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	node.Binds = nil
	if got := sc.Nodes[0]; !reflect.DeepEqual(got, node) {
		t.Fatalf("read back\n%+v\nwant\n%+v", got, node)
	}
}

// TestSetTopologyDropsLayoutOfAbsentNodes checks the canvas position of a
// node no longer in the topology is not written.
func TestSetTopologyDropsLayoutOfAbsentNodes(t *testing.T) {
	d := NewDescriptor("s", "", "", "")
	d.SetTopology(schema.Topology{Layout: map[string]schema.NodeLayout{"gone": {X: 1}}})
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "gone") || strings.Contains(string(out), "layout") {
		t.Fatalf("scenario.yaml keeps the layout of an absent node:\n%s", out)
	}
}

// TestValidTypeID covers the authored node-type id rule.
func TestValidTypeID(t *testing.T) {
	for id, want := range map[string]bool{
		"plc":                         true,
		"plc_2":                       true,
		"a" + strings.Repeat("b", 62): true,
		"a" + strings.Repeat("b", 63): false,
		"":                            false,
		"2plc":                        false,
		"Plc":                         false,
		"plc-2":                       false,
	} {
		if got := ValidTypeID(id); got != want {
			t.Errorf("ValidTypeID(%q) = %v, want %v", id, got, want)
		}
	}
}

// TestValidateTypeBody checks an authored type is refused for a bad id or a
// body that would not load.
func TestValidateTypeBody(t *testing.T) {
	cases := []struct {
		name, id, body, want string
	}{
		{"valid", "plc", "image: img\n", ""},
		{"bad id", "Plc", "image: img\n", "invalid node type id"},
		{"unknown field", "plc", "imag: img\n", "imag"},
		{"invalid node", "plc", "runtime: nope\n", "unknown runtime"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidateTypeBody(c.id, []byte(c.body))
			if c.want == "" {
				if err != nil {
					t.Fatalf("ValidateTypeBody = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("ValidateTypeBody = %v, want %q", err, c.want)
			}
		})
	}
}

// TestDecodeType checks a type file becomes a NodeType named by its id, with
// its category, which its node takes when the file names none, and every
// refusal.
func TestDecodeType(t *testing.T) {
	body := `
runtime: image
image: {packages: {base: "debian:12", apt: [curl]}}
`
	got, err := DecodeType([]byte(body), "box", "tools")
	if err != nil {
		t.Fatalf("DecodeType: %v", err)
	}
	if got.ID != "box" || got.Category != "tools" || got.Node.Name != "box" || got.Node.ID != "" || got.Node.Runtime != schema.RuntimeImage {
		t.Fatalf("DecodeType = %+v, want box in tools", got)
	}
	if got.Node.Category != "tools" {
		t.Fatalf("node category = %q, want the folder's", got.Node.Category)
	}
	if own, err := DecodeType([]byte(body+"category: attack\n"), "box", "custom"); err != nil || own.Category != "custom" || own.Node.Category != "attack" {
		t.Fatalf("DecodeType with a category = %+v, %v, want the file's on the node", own, err)
	}
	refusals := []struct {
		name, body, want string
	}{
		{"undecodable", "runtime: [image\n", "parse node type"},
		{"carries a name", "name: x\nimage: img\n", "must not set name"},
		{"carries a node id", "id: x\nimage: img\n", "must not set name or id"},
		{"provider API key", "image: img\nactor: true\nmodel_providers: [{name: p, base_url: \"https://api.example.invalid/v1\", model: m, api_key: k}]\n", "set it on each node"},
		{"invalid node", "runtime: nope\n", "unknown runtime"},
	}
	for _, c := range refusals {
		t.Run(c.name, func(t *testing.T) {
			if _, err := DecodeType([]byte(c.body), "box", ""); err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), `node type "box"`) {
				t.Fatalf("DecodeType = %v, want an error naming the type and %q", err, c.want)
			}
		})
	}
}

// TestEncodeTypeRoundTrips checks a node encoded as a type body drops its
// id, name and type reference and decodes back to the same node, without an
// id.
func TestEncodeTypeRoundTrips(t *testing.T) {
	sc, err := Parse([]byte(everyBlockScenario))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range sc.Nodes {
		t.Run(n.Name, func(t *testing.T) {
			body, err := EncodeType(n)
			if err != nil {
				t.Fatalf("EncodeType: %v", err)
			}
			if strings.Contains(string(body), "name: "+n.Name) || regexp.MustCompile(`(?m)^id:`).Match(body) {
				t.Fatalf("type body carries the node name or id:\n%s", body)
			}
			got, err := DecodeType(body, n.Name, "")
			if err != nil {
				t.Fatalf("DecodeType: %v\n%s", err, body)
			}
			n.ID = ""
			if !reflect.DeepEqual(got.Node, n) {
				t.Fatalf("round trip changed the node\ngot  %+v\nwant %+v", got.Node, n)
			}
		})
	}
}
