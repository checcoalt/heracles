package schema

import (
	"path"
	"strings"
)

// FileUse is what a file is to the node that names it.
type FileUse string

// The uses of a node's files.
const (
	// FileCode is a script, an FMU or an OpenPLC program.
	FileCode FileUse = "code"
	// FileSeed is the source of a seed file.
	FileSeed FileUse = "seed file"
	// FileBind is the host side of a relative bind.
	FileBind FileUse = "bind"
	// FileVMImage is a disk, a USB image or an initrd; one outside files/ is an
	// image of the shared vm library.
	FileVMImage FileUse = "vm image"
)

// EachFile calls visit with every file n names, relative to the scenario's src/,
// and stores the path it returns in the field that names it. It is the one list
// of those fields.
func (n *Node) EachFile(visit func(use FileUse, path string) string) {
	field := func(use FileUse, p *string) {
		if *p == "" {
			return
		}
		// A node may share its value with its type: written only when it changes
		if to := visit(use, *p); to != *p {
			*p = to
		}
	}
	field(FileCode, &n.Script)
	if n.Plant != nil {
		field(FileCode, &n.Plant.Script)
		field(FileCode, &n.Plant.FMU)
	}
	if n.Controller != nil {
		field(FileCode, &n.Controller.Script)
	}
	if n.OpenPLC != nil {
		field(FileCode, &n.OpenPLC.Program)
	}
	if n.VM != nil {
		field(FileVMImage, &n.VM.Disk)
		field(FileVMImage, &n.VM.USBImage)
		field(FileVMImage, &n.VM.Initrd)
	}
	for i := range n.SeedFiles {
		field(FileSeed, &n.SeedFiles[i].Src)
	}
	for i, bind := range n.Binds {
		host, _, _ := strings.Cut(bind, ":")
		if path.IsAbs(host) {
			continue
		}
		if to := visit(FileBind, host); to != host {
			n.Binds[i] = to + bind[len(host):]
		}
	}
}

// RenameFile points every field of t that names the file or folder from, or a
// file under it, at to, and reports whether there was any: those of the nodes
// and of their types (EachFile), and the pictures of the drawing layer.
func (t *Topology) RenameFile(from, to string) bool {
	renamed := false
	follow := func(_ FileUse, p string) string {
		rest, ok := strings.CutPrefix(path.Clean(p)+"/", from+"/")
		if !ok {
			return p
		}
		renamed = true
		return path.Join(to, rest)
	}
	for i := range t.Nodes {
		t.Nodes[i].EachFile(follow)
	}
	for i := range t.Types {
		t.Types[i].Node.EachFile(follow)
	}
	for i := range t.Annotations {
		t.Annotations[i].Path = follow("", t.Annotations[i].Path)
	}
	return renamed
}
