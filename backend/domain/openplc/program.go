package openplc

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

// ErrNotProgram reports an archive an openplc node cannot run: not a zip, or
// neither an OpenPLC Editor v4.3 project nor a program it compiled.
var ErrNotProgram = errors.New("neither an OpenPLC Editor v4.3 project nor a program it compiled for the OpenPLC Runtime v4")

// ErrCompile reports an OpenPLC Editor project that does not compile, with the
// Editor's own messages, or that gave no result in the time a compile has.
var ErrCompile = errors.New("the OpenPLC project does not compile")

// ArchiveKind is what an openplc node's program archive holds.
type ArchiveKind int

// The program archives an openplc node runs.
const (
	// Compiled is a program the Editor compiled: the runtime takes it as it is.
	Compiled ArchiveKind = iota + 1
	// Project is an Editor project, compiled by the framework first.
	Project
)

// The files that mark an archive's kind, and the two a compiled program's
// variables are read from: the located-variable table and the debug map.
const (
	projectFile       = "project.json"
	configurationFile = "configuration.cpp"
	debugMapFile      = "debug-map.json"
)

// locatedComment matches the comment the compiler writes beside each entry of
// configuration.cpp's located-variable table: "// LEVEL AT %ID0".
var locatedComment = regexp.MustCompile(`//\s*([A-Za-z_][A-Za-z0-9_]*)\s+AT\s+(%[A-Za-z]+[0-9]+(?:\.[0-9]+)?)\s*$`)

// Variable is one located variable an OpenPLC program declares.
type Variable struct {
	// Name is the variable's name as the compiler records it.
	Name string
	// Address is its located address, such as %ID0.
	Address string
	// Type is its IEC type in upper case, such as REAL; empty when the program
	// does not say.
	Type string
	// Reason says why the Heracles bridge cannot map the variable into an
	// openplc node's io map; empty when it can.
	Reason string
}

// Supported reports whether the bridge can map v into an io map.
func (v Variable) Supported() bool {
	return v.Reason == ""
}

// ClassifyArchive tells a compiled program (configuration.cpp) from an Editor
// project (project.json), each at the archive root or under one top folder; a
// compiled program wins when both are present. It fails with ErrNotProgram
// when data is not a zip or holds neither file.
func ClassifyArchive(data []byte) (ArchiveKind, error) {
	archive, err := openArchive(data)
	if err != nil {
		return 0, err
	}
	switch {
	case findProgramFile(archive, configurationFile) != nil:
		return Compiled, nil
	case findProgramFile(archive, projectFile) != nil:
		return Project, nil
	}
	return 0, ErrNotProgram
}

// ProgramVariables lists the located variables a compiled program archive
// declares, in declaration order, typed from its debug map when it has one.
// Each file is read up to maxFileBytes once decompressed. It fails with
// ErrNotProgram when the archive is not a zip, has no configuration.cpp, or a
// file is unreadable, oversized or malformed.
func ProgramVariables(data []byte, maxFileBytes int64) ([]Variable, error) {
	archive, err := openArchive(data)
	if err != nil {
		return nil, err
	}
	configuration, err := readProgramFile(archive, configurationFile, maxFileBytes)
	if err != nil {
		return nil, err
	}
	if configuration == nil {
		return nil, fmt.Errorf("%w: it has no %s", ErrNotProgram, configurationFile)
	}
	debugMap, err := readProgramFile(archive, debugMapFile, maxFileBytes)
	if err != nil {
		return nil, err
	}
	types, err := programTypes(debugMap)
	if err != nil {
		return nil, err
	}
	return locatedVariables(configuration, types), nil
}

// openArchive reads data as a zip archive, wrapping any failure in
// ErrNotProgram.
func openArchive(data []byte) (*zip.Reader, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotProgram, err)
	}
	return archive, nil
}

// findProgramFile returns the archive's regular file named name at its root
// or one folder down; nil when it has none.
func findProgramFile(archive *zip.Reader, name string) *zip.File {
	for _, f := range archive.File {
		depth := strings.Count(strings.TrimPrefix(f.Name, "/"), "/")
		if !f.FileInfo().IsDir() && path.Base(f.Name) == name && depth <= 1 {
			return f
		}
	}
	return nil
}

// readProgramFile reads the archive's file named name, as findProgramFile
// locates it, refusing one over maxBytes decompressed; nil when it has none.
func readProgramFile(archive *zip.Reader, name string, maxBytes int64) ([]byte, error) {
	f := findProgramFile(archive, name)
	if f == nil {
		return nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", ErrNotProgram, f.Name, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read %s: %w", ErrNotProgram, f.Name, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrNotProgram, f.Name, maxBytes)
	}
	return data, nil
}

// programTypes maps each variable name the debug map types (the last segment
// of its path, upper case) to its IEC type in upper case, the first leaf
// winning; empty without a map. It fails with ErrNotProgram on malformed JSON.
func programTypes(debugMap []byte) (map[string]string, error) {
	types := map[string]string{}
	if debugMap == nil {
		return types, nil
	}
	var doc struct {
		Leaves []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"leaves"`
	}
	if err := json.Unmarshal(debugMap, &doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNotProgram, debugMapFile, err)
	}
	for _, leaf := range doc.Leaves {
		name := strings.ToUpper(leaf.Path[strings.LastIndexByte(leaf.Path, '.')+1:])
		if _, seen := types[name]; !seen {
			types[name] = strings.ToUpper(leaf.Type)
		}
	}
	return types, nil
}

// locatedVariables lists the variables configuration.cpp's located-variable
// comments declare, in order, each typed from types and checked against the
// bridge.
func locatedVariables(configuration []byte, types map[string]string) []Variable {
	var vars []Variable
	for line := range strings.SplitSeq(string(configuration), "\n") {
		m := locatedComment.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if m == nil {
			continue
		}
		v := Variable{Name: m[1], Address: m[2], Type: types[strings.ToUpper(m[1])]}
		v.Reason = bridgeReason(v)
		vars = append(vars, v)
	}
	return vars
}

// bridgeReason says why the bridge cannot read v as its own type, that is
// why v's address typed with it is not one an io map takes; empty when it can.
func bridgeReason(v Variable) string {
	if v.Type == "" {
		return "the program does not state the variable's type"
	}
	if _, err := ValidateAddress(v.Address + ":" + v.Type); err != nil {
		return "the bridge cannot map it: " + err.Error()
	}
	return ""
}
