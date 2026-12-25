package schema

import (
	"reflect"
	"slices"
	"testing"
)

// everyFile is a node naming a file in each field that can, under files/dir/,
// beside a bind of a host path and an image of the vm library.
func everyFile() Node {
	return Node{
		Script:     "files/dir/start.sh",
		Plant:      &Plant{Script: "files/dir/plant.py", FMU: "files/dir/tank.fmu"},
		Controller: &Controller{Script: "files/dir/ctl.py"},
		OpenPLC:    &OpenPLCSource{Program: "files/dir/plc.zip"},
		VM:         &VMSource{Disk: "files/dir/disk.qcow2", USBImage: "stick.img", Initrd: "files/dir/initrd"},
		Binds:      []Bind{{"/host", "/data", BindReadWrite}, {"files/dir/web.conf", "/etc/web.conf", BindReadOnly}, {"files/dir/own.conf", "/etc/own.conf", BindCopy}},
	}
}

// TestEachFileVisitsEveryField checks each field naming a file is visited with
// its use, a host path is not, and a node that names none visits nothing.
func TestEachFileVisitsEveryField(t *testing.T) {
	n := everyFile()
	var got []string
	n.EachFile(func(use FileUse, path string) string {
		got = append(got, string(use)+" "+path)
		return path
	})
	want := []string{
		"code files/dir/start.sh", "code files/dir/plant.py", "code files/dir/tank.fmu", "code files/dir/ctl.py", "code files/dir/plc.zip",
		"vm image files/dir/disk.qcow2", "vm image stick.img", "vm image files/dir/initrd",
		"bind files/dir/web.conf", "bind files/dir/own.conf",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("visited %q, want %q", got, want)
	}
	if !reflect.DeepEqual(n, everyFile()) {
		t.Fatalf("a visit that keeps every path changed the node: %+v", n)
	}
	empty := Node{Plant: &Plant{Device: "/dev/x"}, Binds: []Bind{{"/host", "/data", BindReadOnly}}}
	empty.EachFile(func(use FileUse, path string) string {
		t.Errorf("visited %s %q of a node that names no file", use, path)
		return path
	})
}

// TestRenameFileFollowsEveryReference checks a renamed folder is followed in
// the nodes, their types and the pictures, and nothing else changes.
func TestRenameFileFollowsEveryReference(t *testing.T) {
	topology := func() *Topology {
		return &Topology{
			Nodes:       []Node{everyFile(), {Script: "files/directory/other.sh"}},
			Types:       []NodeType{{ID: "box", Node: everyFile()}},
			Annotations: []Annotation{{Path: "files/dir/panel.png"}, {Text: "a note"}},
		}
	}
	top := topology()
	if !top.RenameFile("files/dir", "files/new/place") {
		t.Fatal("RenameFile found no reference")
	}
	moved := Node{
		Script:     "files/new/place/start.sh",
		Plant:      &Plant{Script: "files/new/place/plant.py", FMU: "files/new/place/tank.fmu"},
		Controller: &Controller{Script: "files/new/place/ctl.py"},
		OpenPLC:    &OpenPLCSource{Program: "files/new/place/plc.zip"},
		VM:         &VMSource{Disk: "files/new/place/disk.qcow2", USBImage: "stick.img", Initrd: "files/new/place/initrd"},
		Binds:      []Bind{{"/host", "/data", BindReadWrite}, {"files/new/place/web.conf", "/etc/web.conf", BindReadOnly}, {"files/new/place/own.conf", "/etc/own.conf", BindCopy}},
	}
	want := &Topology{
		Nodes:       []Node{moved, {Script: "files/directory/other.sh"}},
		Types:       []NodeType{{ID: "box", Node: moved}},
		Annotations: []Annotation{{Path: "files/new/place/panel.png"}, {Text: "a note"}},
	}
	if !reflect.DeepEqual(top, want) {
		t.Fatalf("after the rename:\n%+v\nwant\n%+v", top, want)
	}
	// One file, written another way, and one nobody names
	top = &Topology{Nodes: []Node{{Script: "files/./a.sh"}}}
	if !top.RenameFile("files/a.sh", "files/b.sh") || top.Nodes[0].Script != "files/b.sh" {
		t.Fatalf("the rename of one file left %q", top.Nodes[0].Script)
	}
	top = topology()
	if top.RenameFile("files/di", "files/x") || !reflect.DeepEqual(top, topology()) {
		t.Fatal("a file nobody names was followed")
	}
}
