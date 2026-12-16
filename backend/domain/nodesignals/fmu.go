package nodesignals

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrNotFMU reports an FMU whose model description cannot be read.
var ErrNotFMU = errors.New("not a readable FMU")

// modelDescriptionFile is the FMI model description at an FMU's root.
const modelDescriptionFile = "modelDescription.xml"

// FMUVariable is one scalar variable an FMU exchanges: its name, and whether
// it is an input (an actuator the plant reads) or an output (a sensor it
// publishes); type is the FMI type element (Real, Integer, Boolean, ...).
type FMUVariable struct {
	Name  string
	Input bool
	Type  string
}

// FMUVariables lists the input and output scalar variables of an FMI 2.0 or
// 3.0 FMU archive, in declaration order, reading modelDescription.xml up to
// maxBytes decompressed. encoding/xml expands no external entity and reads
// no DTD, so the description cannot pull other files in. It fails with
// ErrNotFMU when the archive or its description is unreadable.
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

// parseModelDescription reads the causality input and output variables of
// an FMI 2.0 description (ModelVariables/ScalarVariable with a type child)
// or an FMI 3.0 one (ModelVariables with one element per type).
func parseModelDescription(desc []byte) ([]FMUVariable, error) {
	var doc struct {
		Version   string `xml:"fmiVersion,attr"`
		Variables struct {
			Items []struct {
				XMLName   xml.Name
				Name      string `xml:"name,attr"`
				Causality string `xml:"causality,attr"`
				Types     []struct {
					XMLName xml.Name
				} `xml:",any"`
			} `xml:",any"`
		} `xml:"ModelVariables"`
	}
	dec := xml.NewDecoder(bytes.NewReader(desc))
	dec.Strict = true
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrNotFMU, modelDescriptionFile, err)
	}
	if !strings.HasPrefix(doc.Version, "2.") && !strings.HasPrefix(doc.Version, "3.") {
		return nil, fmt.Errorf("%w: FMI version %q is neither 2 nor 3", ErrNotFMU, doc.Version)
	}
	var out []FMUVariable
	for _, v := range doc.Variables.Items {
		if v.Causality != "input" && v.Causality != "output" {
			continue
		}
		if v.Name == "" {
			return nil, fmt.Errorf("%w: an %s variable has no name", ErrNotFMU, v.Causality)
		}
		typ := v.XMLName.Local
		// FMI 2.0 wraps the type in a child of ScalarVariable
		if typ == "ScalarVariable" {
			typ = ""
			if len(v.Types) > 0 {
				typ = v.Types[0].XMLName.Local
			}
		}
		out = append(out, FMUVariable{Name: v.Name, Input: v.Causality == "input", Type: typ})
	}
	return out, nil
}
