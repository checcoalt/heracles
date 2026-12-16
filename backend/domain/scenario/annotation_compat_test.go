package scenario

import (
	"testing"

	"heracles/backend/domain/scenario/scenariotest"
	"heracles/backend/schema"
)

// legacyAnnotations is a descriptor as the backend wrote it before arrow
// anchors, locked and alt existed, with every annotation kind and every field
// of that format.
const legacyAnnotations = `id: legacy
name: Legacy
annotations:
    - id: a1
      kind: arrow
      x1: 1
      y1: 2
      x2: 3
      y2: 4
      color: red
      dashed: true
      double_headed: true
      protocol: Modbus
      bend_x: 12.5
      bend_y: -4
    - id: a2
      kind: boundary
      x1: 5
      y1: 6
      x2: 7
      y2: 8
      color: blue
      label: IT/OT
      bend_x: 1
      bend_y: 2
    - id: a3
      kind: zone
      x: 10
      "y": 20
      w: 100
      h: 50
      color: green
      label: DMZ
      dashed: true
    - id: a4
      kind: subnetLabel
      x: 30
      "y": 40
      w: 80
      h: 30
      color: yellow
      label: 10.0.0.0/24
      sublabel: plant floor
    - id: a5
      kind: text
      x: 50
      "y": 60
      w: 200
      h: 80
      color: white
      text: note
    - id: a6
      kind: image
      x: 70
      "y": 80
      w: 120
      h: 90
      path: files/photo.png
      aspect_ratio: 1.333
    - id: a7
      kind: shape
      x: 90
      "y": 100
      w: 60
      h: 40
      color: orange
      label: PLC cell
      dashed: true
      geometry: triangle
      filled: true
`

// TestLegacyAnnotationsAreWrittenUnchanged checks a descriptor written before
// the newer annotation fields loads, and is written back byte for byte.
func TestLegacyAnnotationsAreWrittenUnchanged(t *testing.T) {
	authored, err := DecodeDescriptor([]byte(legacyAnnotations))
	if err != nil {
		t.Fatalf("DecodeDescriptor: %v", err)
	}
	sc, err := authored.Resolve(scenariotest.Loader)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(sc.Annotations) != 7 || sc.Annotations[0].Protocol != "Modbus" || !sc.Annotations[2].Dashed {
		t.Fatalf("annotations = %+v, want the seven authored ones", sc.Annotations)
	}
	d := NewDescriptor(sc.ID, sc.Name, sc.Description, sc.Icon)
	d.SetTopology(schema.Topology{Annotations: sc.Annotations}, scenariotest.Loader)
	out, err := d.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(out) != legacyAnnotations {
		t.Fatalf("the descriptor changed on a round trip\ngot:\n%s\nwant:\n%s", out, legacyAnnotations)
	}
}
