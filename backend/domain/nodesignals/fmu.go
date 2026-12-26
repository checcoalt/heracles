package nodesignals

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// ErrNotFMU reports an FMU that node-runner does not take, or whose model
// description cannot be read.
var ErrNotFMU = errors.New("not an FMU a plant can run")

// modelDescriptionFile is the FMI model description at an FMU's root.
const modelDescriptionFile = "modelDescription.xml"

// FMUVariable is one scalar variable an FMU exchanges: its name, and whether
// it is an input (an actuator the plant reads) or an output (a sensor it
// publishes); type is the FMI type element, one of fmuSignalTypes.
type FMUVariable struct {
	Name  string
	Input bool
	Type  string
}

// FMUVariables lists the input and output scalar variables of an FMI 2.0
// FMU archive, in declaration order, reading modelDescription.xml up to
// maxBytes decompressed. encoding/xml expands no external entity and reads
// no DTD, so the description cannot pull other files in. It fails with
// ErrNotFMU when the archive or its description is unreadable, of another FMI
// version, or has an input or output of a type no signal has.
func FMUVariables(data []byte, maxBytes int64) ([]FMUVariable, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotFMU, err)
	}
	var file *zip.File
	for _, f := range archive.File {
		if f.Name == modelDescriptionFile {
			file = f
			break
		}
	}
	if file == nil {
		return nil, fmt.Errorf("%w: it has no %s", ErrNotFMU, modelDescriptionFile)
	}
	rc, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotFMU, err)
	}
	defer func() { _ = rc.Close() }()
	desc, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotFMU, err)
	}
	if int64(len(desc)) > maxBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrNotFMU, modelDescriptionFile, maxBytes)
	}
	return parseModelDescription(desc)
}

// fmuSignalTypes are the FMI types a signal may have, as node-runner takes them.
var fmuSignalTypes = []string{"Real", "Integer", "Enumeration", "Boolean"}

// parseModelDescription reads the causality input and output variables of an
// FMI 2.0 description, each of one of fmuSignalTypes.
func parseModelDescription(desc []byte) ([]FMUVariable, error) {
	var doc struct {
		Version   string `xml:"fmiVersion,attr"`
		Variables []struct {
			Name      string `xml:"name,attr"`
			Causality string `xml:"causality,attr"`
			// Children holds the type element first, then any annotations
			Children []struct {
				XMLName xml.Name
			} `xml:",any"`
		} `xml:"ModelVariables>ScalarVariable"`
	}
	if err := xml.NewDecoder(bytes.NewReader(desc)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNotFMU, modelDescriptionFile, err)
	}
	if !strings.HasPrefix(doc.Version, "2.") {
		return nil, fmt.Errorf("%w: it is of FMI %q, not 2.0", ErrNotFMU, doc.Version)
	}
	var out []FMUVariable
	for _, v := range doc.Variables {
		if v.Causality != "input" && v.Causality != "output" {
			continue
		}
		if v.Name == "" {
			return nil, fmt.Errorf("%w: an %s variable has no name", ErrNotFMU, v.Causality)
		}
		if len(v.Children) == 0 {
			return nil, fmt.Errorf("%w: its %s %q has no type", ErrNotFMU, v.Causality, v.Name)
		}
		typ := v.Children[0].XMLName.Local
		if !slices.Contains(fmuSignalTypes, typ) {
			return nil, fmt.Errorf("%w: its %s %q is a %s, which no signal carries", ErrNotFMU, v.Causality, v.Name, typ)
		}
		out = append(out, FMUVariable{Name: v.Name, Input: v.Causality == "input", Type: typ})
	}
	return out, nil
}
