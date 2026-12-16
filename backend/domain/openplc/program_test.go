package openplc

import (
	"archive/zip"
	"bytes"
	"errors"
	"hash/crc32"
	"reflect"
	"strings"
	"testing"
)

// programZip builds an OpenPLC program archive holding files, each under
// root (the single top folder an export may carry, or none). A name ending
// in "/" is written as a folder entry.
func programZip(t *testing.T, root string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := w.Create(root + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// rawContent is the one-byte content rawZip stores.
const rawContent = "x"

// rawZip builds an archive holding configuration.cpp as a raw entry whose
// header carries method and crc, so a reader can be made to fail on it.
func rawZip(t *testing.T, method uint16, crc uint32) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.CreateRaw(&zip.FileHeader{
		Name: configurationFile, Method: method, CRC32: crc,
		CompressedSize64: 1, UncompressedSize64: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(rawContent)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tankConfiguration is configuration.cpp as STruC++ 0.7 emits it, with CRLF
// line ends on the first two lines.
const tankConfiguration = "LocatedVar locatedVars[7] = {\r\n" +
	"    { LocatedArea::Input, LocatedSize::DWord, 0, 0, {0, 0, 0}, nullptr },  // LEVEL AT %ID0\r\n" + `
    { LocatedArea::Output, LocatedSize::DWord, 0, 0, {0, 0, 0}, nullptr },  // INFLOW AT %QD0
    { LocatedArea::Output, LocatedSize::Bit, 0, 0, {0, 0, 0}, nullptr },  // PUMP_ON AT %QX0.0
    { LocatedArea::Memory, LocatedSize::DWord, 1, 0, {0, 0, 0}, nullptr },  // COUNT AT %MD1
    { LocatedArea::Input, LocatedSize::Byte, 2, 0, {0, 0, 0}, nullptr },  // RAW AT %IB2
    { LocatedArea::Memory, LocatedSize::Byte, 0, 0, {0, 0, 0}, nullptr },  // STATE AT %MB0
    { LocatedArea::Memory, LocatedSize::DWord, 2, 0, {0, 0, 0}, nullptr }  // ELAPSED AT %MD2
};
`

// tankDebugMap is debug-map.json's leaves for the same program; one type is
// lower case, and a later leaf repeats a name with another type.
const tankDebugMap = `{"version": 2, "leaves": [
  {"path": "INSTANCE0.LEVEL", "type": "REAL"},
  {"path": "INSTANCE0.INFLOW", "type": "REAL"},
  {"path": "INSTANCE0.PUMP_ON", "type": "bool"},
  {"path": "COUNT", "type": "DINT"},
  {"path": "INSTANCE0.RAW", "type": "BYTE"},
  {"path": "INSTANCE0.STATE", "type": "SINT"},
  {"path": "INSTANCE0.ELAPSED", "type": "TIME"},
  {"path": "INSTANCE0.FB0.LEVEL", "type": "INT"}
]}`

// TestProgramVariables checks every located variable a STruC++ program
// declares is listed in declaration order with its address, its upper-case
// type from the first matching debug-map leaf and the bridge's verdict, with
// or without the single top folder an export may wrap the files in.
func TestProgramVariables(t *testing.T) {
	want := []Variable{
		{Name: "LEVEL", Address: "%ID0", Type: "REAL"},
		{Name: "INFLOW", Address: "%QD0", Type: "REAL"},
		{Name: "PUMP_ON", Address: "%QX0.0", Type: "BOOL"},
		{Name: "COUNT", Address: "%MD1", Type: "DINT"},
		{Name: "RAW", Address: "%IB2", Type: "BYTE"},
		{Name: "STATE", Address: "%MB0", Type: "SINT", Reason: `the bridge cannot map it: "%MB0:SINT": the runtime has no memory bytes; use %MW, %MD or %ML`},
		{Name: "ELAPSED", Address: "%MD2", Type: "TIME", Reason: `the bridge cannot map it: "%MD2:TIME": a D variable holds [REAL DINT UDINT DWORD], not TIME`},
	}
	for _, root := range []string{"", "tank_control/", "/"} {
		t.Run("root "+root, func(t *testing.T) {
			data := programZip(t, root, map[string]string{"configuration.cpp": tankConfiguration, "debug-map.json": tankDebugMap})
			got, err := ProgramVariables(data, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("variables = %+v, want %+v", got, want)
			}
		})
	}
}

// TestProgramVariablesEdgeCases checks a program without a debug map lists
// its variables untyped and unsupported rather than guessing, and one without
// located variables lists none.
func TestProgramVariablesEdgeCases(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  []Variable
	}{
		{"no debug map", map[string]string{"configuration.cpp": "x, nullptr }  // LEVEL AT %ID0\n"},
			[]Variable{{Name: "LEVEL", Address: "%ID0", Reason: "the program does not state the variable's type"}}},
		{"debug map without the variable", map[string]string{"configuration.cpp": "// LEVEL AT %ID0", "debug-map.json": `{"leaves": []}`},
			[]Variable{{Name: "LEVEL", Address: "%ID0", Reason: "the program does not state the variable's type"}}},
		{"no located variables", map[string]string{"configuration.cpp": "int main() {}\n"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ProgramVariables(programZip(t, "", c.files), 1<<20)
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ProgramVariables = %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

// TestProgramVariablesRefuses checks every archive the runtime cannot run, or
// whose files cannot be read within the limit, is ErrNotProgram naming why.
func TestProgramVariablesRefuses(t *testing.T) {
	big := strings.Repeat(" ", 4096)
	cases := []struct {
		name, reason string
		data         []byte
	}{
		{"not a zip", "not a valid zip", []byte("not a zip")},
		{"MatIEC program", "no configuration.cpp", programZip(t, "", map[string]string{"Config0.c": "", "glueVars.c": ""})},
		{"configuration two folders down", "no configuration.cpp", programZip(t, "a/b/", map[string]string{"configuration.cpp": ""})},
		{"folder named configuration.cpp", "no configuration.cpp", programZip(t, "", map[string]string{"configuration.cpp/": ""})},
		{"oversized configuration", "larger than 1024 bytes", programZip(t, "", map[string]string{"configuration.cpp": big})},
		{"oversized debug map", "larger than 1024 bytes", programZip(t, "", map[string]string{"configuration.cpp": "", "debug-map.json": big})},
		{"malformed debug map", "debug-map.json", programZip(t, "", map[string]string{"configuration.cpp": "", "debug-map.json": "{"})},
		{"unsupported compression", "read configuration.cpp", rawZip(t, 99, crc32.ChecksumIEEE([]byte(rawContent)))},
		{"corrupt checksum", "read configuration.cpp", rawZip(t, zip.Store, crc32.ChecksumIEEE([]byte(rawContent))+1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ProgramVariables(c.data, 1024)
			if !errors.Is(err, ErrNotProgram) || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("err = %v, want ErrNotProgram saying %q", err, c.reason)
			}
		})
	}
}

// TestClassifyArchive tells a compiled program from an Editor project, at
// the root or under one folder, preferring the compiled program when both are
// present.
func TestClassifyArchive(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  ArchiveKind
	}{
		{"compiled", map[string]string{"configuration.cpp": "", "debug-map.json": "{}"}, Compiled},
		{"project", map[string]string{"project.json": "{}", "pous/programs/main.st": ""}, Project},
		{"both", map[string]string{"project.json": "{}", "configuration.cpp": ""}, Compiled},
	}
	for _, c := range cases {
		for _, root := range []string{"", "tank/"} {
			t.Run(c.name+" under "+root, func(t *testing.T) {
				got, err := ClassifyArchive(programZip(t, root, c.files))
				if err != nil || got != c.want {
					t.Fatalf("ClassifyArchive = %v, %v; want %v", got, err, c.want)
				}
			})
		}
	}
}

// TestClassifyArchiveRefuses checks an archive holding neither marker file
// where it belongs, or no archive at all, is ErrNotProgram.
func TestClassifyArchiveRefuses(t *testing.T) {
	cases := map[string][]byte{
		"MatIEC program":      programZip(t, "", map[string]string{"Config0.c": "", "glueVars.c": ""}),
		"two folders down":    programZip(t, "a/b/", map[string]string{"project.json": "{}"}),
		"folder named marker": programZip(t, "", map[string]string{"project.json/": "", "project.json/readme.txt": ""}),
		"empty archive":       programZip(t, "", nil),
		"not a zip":           []byte("x"),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ClassifyArchive(data); !errors.Is(err, ErrNotProgram) {
				t.Fatalf("err = %v, want ErrNotProgram", err)
			}
		})
	}
}

// TestVariableSupported checks a variable is supported exactly when it has
// no reason.
func TestVariableSupported(t *testing.T) {
	if !(Variable{Name: "LEVEL"}).Supported() {
		t.Fatal("a variable without a reason is unsupported")
	}
	if (Variable{Name: "LEVEL", Reason: "no type"}).Supported() {
		t.Fatal("a variable with a reason is supported")
	}
}
