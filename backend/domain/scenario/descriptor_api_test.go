package scenario

import (
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// noTypes is a TypeLoader for a library holding no node type.
func noTypes(string) ([]byte, bool, error) { return nil, false, nil }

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
	authored, err := DecodeDescriptor([]byte(scenariotest.TypedYAML(everyBlockScenario)))
	if err != nil {
		t.Fatalf("DecodeDescriptor: %v", err)
	}
	want, err := authored.Resolve(scenariotest.Loader)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	d := NewDescriptor(want.ID, want.Name, want.Description, want.Icon)
	d.SetTopology(schema.Topology{
		Signals: want.Signals, Nodes: want.Nodes, Links: want.Links, Buses: want.Buses,
		Layout: want.Layout, BusLayout: want.BusLayout, Annotations: want.Annotations,
	}, scenariotest.Loader)
	out, err := d.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	back, err := DecodeDescriptor(out)
	if err != nil {
		t.Fatalf("DecodeDescriptor: %v\n%s", err, out)
	}
	got, err := back.Resolve(scenariotest.Loader)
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
		Nodes: []schema.Node{{Name: "kept", Type: scenariotest.TypeID}},
		Annotations: []schema.Annotation{{
			ID: "a1", Kind: schema.AnnotationKindArrow, X1: 1, Y1: 2, X2: 3, Y2: 4,
			StartAnchor: &schema.AnnotationAnchor{Node: "gone", Side: schema.AnchorSideTop},
			EndAnchor:   &schema.AnnotationAnchor{Node: "kept", Side: schema.AnchorSideLeft},
		}},
	}, scenariotest.Loader)
	sc, err := d.Resolve(scenariotest.Loader)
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
			sc, err := d.Resolve(noTypes)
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

// TestDescriptorTypeRefs checks the referenced type ids come back once each,
// in first-seen order, skipping untyped nodes.
func TestDescriptorTypeRefs(t *testing.T) {
	d, err := DecodeDescriptor([]byte(`
id: s
nodes:
  - {name: a, type: kali}
  - {name: b, image: img}
  - {name: c, type: plc}
  - {name: e, type: kali}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := d.TypeRefs(), []string{"kali", "plc"}; !slices.Equal(got, want) {
		t.Fatalf("TypeRefs = %v, want %v", got, want)
	}
	if got := NewDescriptor("s", "", "", "").TypeRefs(); got != nil {
		t.Fatalf("TypeRefs of an empty scenario = %v, want nil", got)
	}
}

// TestDescriptorResolveLoadsEachTypeOnce checks two nodes of one type cost
// one load, and a type id that is not a path element is refused unread.
func TestDescriptorResolveLoadsEachTypeOnce(t *testing.T) {
	calls := 0
	load := func(string) ([]byte, bool, error) {
		calls++
		return []byte("image: img\n"), true, nil
	}
	d, err := DecodeDescriptor([]byte("id: s\nnodes: [{name: a, type: box}, {name: b, type: box}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(load); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if calls != 1 {
		t.Fatalf("loaded the type %d times, want 1", calls)
	}

	calls = 0
	d, err = DecodeDescriptor([]byte("id: s\nnodes: [{name: a, type: ..}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(load); err == nil || !strings.Contains(err.Error(), "invalid node type id") || calls != 0 {
		t.Fatalf("Resolve = %v after %d loads, want an invalid id error and no load", err, calls)
	}
}

// TestDescriptorResolveTypeErrors checks a type that fails to load or
// decode fails the whole resolution, naming the node.
func TestDescriptorResolveTypeErrors(t *testing.T) {
	cases := []struct {
		name string
		load TypeLoader
		want string
	}{
		{"read error", func(string) ([]byte, bool, error) { return nil, false, errors.New("disk on fire") }, "disk on fire"},
		{"undecodable type", func(string) ([]byte, bool, error) { return []byte("bogus: 1\n"), true, nil }, `node type "box"`},
		{"missing type", noTypes, `unknown type "box"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, err := DecodeDescriptor([]byte("id: s\nnodes: [{name: a, type: box}]\n"))
			if err != nil {
				t.Fatal(err)
			}
			_, err = d.Resolve(c.load)
			if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), `node "a"`) {
				t.Fatalf("Resolve = %v, want an error naming node a and %q", err, c.want)
			}
		})
	}
}

// TestSetTopologyWritesTypedNodes checks a typed node is written as its
// reference plus overrides while its type loads, and in full, keeping the
// reference, once the type is gone or unreadable, so Resolve reports it.
func TestSetTopologyWritesTypedNodes(t *testing.T) {
	typed := schema.Node{Name: "a", Type: "box", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Env: []string{"A=1", "B=2"}}
	cases := []struct {
		name       string
		load       TypeLoader
		want, lose []string
	}{
		{"type loads", func(string) ([]byte, bool, error) { return []byte("image: img\nenv: [A=1]\n"), true, nil },
			[]string{"type: box", "B=2"}, []string{"image:", "A=1"}},
		{"type gone", noTypes, []string{"type: box", "ref: img", "A=1", "B=2"}, nil},
		{"type unreadable", func(string) ([]byte, bool, error) { return nil, false, errors.New("eio") },
			[]string{"type: box", "ref: img", "A=1"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := NewDescriptor("s", "", "", "")
			d.SetTopology(schema.Topology{Nodes: []schema.Node{typed}}, c.load)
			out, err := d.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range c.want {
				if !strings.Contains(string(out), s) {
					t.Errorf("scenario.yaml lacks %q:\n%s", s, out)
				}
			}
			for _, s := range c.lose {
				if strings.Contains(string(out), s) {
					t.Errorf("scenario.yaml carries %q:\n%s", s, out)
				}
			}
		})
	}
}

// TestResolveRefusesNodesWithoutALoadableType checks every node must come
// from a library type: a node without one, and a node whose type is gone
// after a save, are refused by Resolve with the node named.
func TestResolveRefusesNodesWithoutALoadableType(t *testing.T) {
	untyped := schema.Node{Name: "a", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}
	gone := schema.Node{Name: "b", Type: "box", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}
	cases := []struct {
		name string
		node schema.Node
		want string
	}{
		{"no type", untyped, `node "a" has no type: every node comes from a library node type, built-in or custom`},
		{"type gone", gone, `node "b" references unknown type "box"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := NewDescriptor("s", "", "", "")
			d.SetTopology(schema.Topology{Nodes: []schema.Node{c.node}}, noTypes)
			out, err := d.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			back, err := DecodeDescriptor(out)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := back.Resolve(noTypes); err == nil || err.Error() != c.want {
				t.Fatalf("Resolve = %v, want %q", err, c.want)
			}
		})
	}
}

// TestSetTopologyDropsLayoutOfAbsentNodes checks the canvas position of a
// node no longer in the topology is not written.
func TestSetTopologyDropsLayoutOfAbsentNodes(t *testing.T) {
	d := NewDescriptor("s", "", "", "")
	d.SetTopology(schema.Topology{Layout: map[string]schema.NodeLayout{"gone": {X: 1}}}, noTypes)
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "gone") || strings.Contains(string(out), "layout") {
		t.Fatalf("scenario.yaml keeps the layout of an absent node:\n%s", out)
	}
}

// TestSetTopologyClearsAnEmptyList checks a typed node whose list is a
// non-nil empty one writes an explicit clear, which resolves back to the
// cleared list instead of the type's, while its empty url inherits the type's.
func TestSetTopologyClearsAnEmptyList(t *testing.T) {
	load := func(string) ([]byte, bool, error) {
		return []byte("image: img\nbinds: [\"data:/data:ro\"]\nurl: http://x\n"), true, nil
	}
	node := schema.Node{Name: "a", Type: "box", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}, Binds: []string{}}
	d := NewDescriptor("s", "", "", "")
	d.SetTopology(schema.Topology{Nodes: []schema.Node{node}}, load)
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "binds: []") || strings.Contains(string(out), "url:") {
		t.Fatalf("scenario.yaml must clear binds and leave url out:\n%s", out)
	}
	sc, err := d.Resolve(load)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := sc.Nodes[0]; len(got.Binds) != 0 || got.URL != "http://x" {
		t.Fatalf("resolved node binds %v url %q, want binds cleared and the type's url", got.Binds, got.URL)
	}
}

// TestResolveHandWrittenEmptyURLClears checks a hand-written `url: ""` in a
// descriptor clears the type's url, the YAML way to drop it.
func TestResolveHandWrittenEmptyURLClears(t *testing.T) {
	load := func(string) ([]byte, bool, error) { return []byte("image: img\nurl: http://x\n"), true, nil }
	d, err := DecodeDescriptor([]byte("id: s\nnodes:\n  - name: a\n    type: box\n    url: \"\"\n"))
	if err != nil {
		t.Fatalf("DecodeDescriptor: %v", err)
	}
	sc, err := d.Resolve(load)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := sc.Nodes[0].URL; got != "" {
		t.Fatalf("url = %q, want the type's cleared", got)
	}
}

// TestSetTopologyNilListsInheritTheType checks a typed node whose lists are
// nil (unset, as a repeated field without presence arrives from the API)
// writes no key for them and resolves to the type's lists: an explicit empty
// cmd would override the type's and the container would run the image's
// default command instead.
func TestSetTopologyNilListsInheritTheType(t *testing.T) {
	const typeYAML = "runtime: image\nimage: img\ncmd: [sleep, infinity]\nenv: [A=1]\nbinds: [\"data:/data:ro\"]\n" +
		"published_ports: [\"8080:80\"]\nseed_files:\n  - {src: files/a, dst: /a}\n"
	load := func(string) ([]byte, bool, error) { return []byte(typeYAML), true, nil }
	node := schema.Node{Name: "box", Type: "linux", Runtime: schema.RuntimeImage, Image: &schema.ImageSource{Ref: "img"}}
	d := NewDescriptor("s", "", "", "")
	d.SetTopology(schema.Topology{Nodes: []schema.Node{node}}, load)
	out, err := d.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"cmd:", "env:", "binds:", "published_ports:", "seed_files:", "interfaces:", "protocols:"} {
		if strings.Contains(string(out), key) {
			t.Fatalf("scenario.yaml writes %q for an unset list:\n%s", key, out)
		}
	}
	sc, err := d.Resolve(load)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	got := sc.Nodes[0]
	if !reflect.DeepEqual(got.Cmd, []string{"sleep", "infinity"}) || !reflect.DeepEqual(got.Env, []string{"A=1"}) ||
		len(got.Binds) != 1 || len(got.PublishedPorts) != 1 || len(got.SeedFiles) != 1 {
		t.Fatalf("resolved node = cmd %v env %v binds %v ports %v seeds %v, want the type's lists",
			got.Cmd, got.Env, got.Binds, got.PublishedPorts, got.SeedFiles)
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
// its category and flattened package catalog, and every refusal.
func TestDecodeType(t *testing.T) {
	body := `
runtime: image
image: {packages: {base: "debian:12", apt: [curl]}}
package_catalog:
  version: 2
  categories:
    - id: net
      label: Network
      apt: [nmap, {name: tcpdump, default: true, requires_cap: [NET_RAW]}]
      pip: [scapy]
`
	got, err := DecodeType([]byte(body), "box", "tools")
	if err != nil {
		t.Fatalf("DecodeType: %v", err)
	}
	if got.ID != "box" || got.Category != "tools" || got.Node.Name != "box" || got.Node.ID != "" || got.Node.Runtime != schema.RuntimeImage {
		t.Fatalf("DecodeType = %+v, want box in tools", got)
	}
	want := &schema.PackageCatalog{
		Version:    2,
		Categories: []schema.PackageCategory{{ID: "net", Label: "Network"}},
		Entries: []schema.PackageEntry{
			{Name: "nmap", Category: "net", Ecosystem: schema.PackageEcosystemApt},
			{Name: "tcpdump", Category: "net", Ecosystem: schema.PackageEcosystemApt, Default: true, RequiresCap: []schema.Capability{"NET_RAW"}},
			{Name: "scapy", Category: "net", Ecosystem: schema.PackageEcosystemPip},
		},
	}
	if !reflect.DeepEqual(got.Catalog, want) {
		t.Fatalf("Catalog = %+v, want %+v", got.Catalog, want)
	}

	refusals := []struct {
		name, body, want string
	}{
		{"undecodable", "runtime: [image\n", "parse node type"},
		{"carries a name", "name: x\nimage: img\n", "must not set name"},
		{"carries a node id", "id: x\nimage: img\n", "must not set name or id"},
		{"provider API key", "image: img\nactor: true\nmodel_providers: [{name: p, base_url: \"https://api.example.invalid/v1\", model: m, api_key: k}]\n", "set it on each node"},
		{"invalid node", "runtime: nope\n", "unknown runtime"},
		{"category without id", "image: img\npackage_catalog: {categories: [{label: L, apt: [a]}]}\n", "id is required"},
		{"duplicate category", "image: img\npackage_catalog: {categories: [{id: c, label: L, apt: [a]}, {id: c, label: M, apt: [b]}]}\n", "duplicate category"},
		{"category without label", "image: img\npackage_catalog: {categories: [{id: c, apt: [a]}]}\n", "label is required"},
		{"empty category", "image: img\npackage_catalog: {categories: [{id: c, label: L}]}\n", "at least one apt or pip"},
		{"unnamed apt entry", "image: img\npackage_catalog: {categories: [{id: c, label: L, apt: [{default: true}]}]}\n", "name is required"},
		{"unnamed pip entry", "image: img\npackage_catalog: {categories: [{id: c, label: L, pip: [{default: true}]}]}\n", "name is required"},
		{"unknown capability", "image: img\npackage_catalog: {categories: [{id: c, label: L, apt: [{name: a, requires_cap: [NOPE]}]}]}\n", "not a known Linux capability"},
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

// TestKeepCatalog checks the stored catalog is carried into a body that has
// none, and every case where the body is kept as is.
func TestKeepCatalog(t *testing.T) {
	const withCatalog = "image: img\npackage_catalog: {categories: [{id: c, label: L, apt: [a]}]}\n"
	cases := []struct {
		name, current, body string
		wantCatalog         bool
		wantErr             bool
	}{
		{"carried", withCatalog, "image: other\n", true, false},
		{"body has its own", withCatalog, "image: other\npackage_catalog: {categories: [{id: d, label: M, pip: [b]}]}\n", true, false},
		{"current has none", "image: img\n", "image: other\n", false, false},
		{"current undecodable", "image: [img\n", "image: other\n", false, false},
		{"body undecodable", withCatalog, "image: [other\n", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := KeepCatalog([]byte(c.current), []byte(c.body))
			if c.wantErr {
				if err == nil {
					t.Fatalf("KeepCatalog = %q, want an error", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("KeepCatalog: %v", err)
			}
			if got := strings.Contains(string(out), "package_catalog"); got != c.wantCatalog {
				t.Fatalf("KeepCatalog = %q, catalog present %v, want %v", out, got, c.wantCatalog)
			}
			if !strings.Contains(string(out), "other") {
				t.Fatalf("KeepCatalog = %q, lost the new body", out)
			}
			if c.name == "body has its own" && strings.Contains(string(out), "id: c") {
				t.Fatalf("KeepCatalog = %q, replaced the body's own catalog", out)
			}
		})
	}
}
