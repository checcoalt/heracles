package api

import (
	"errors"
	"fmt"

	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// toProtoScenario converts a scenario, but its id, to the wire message.
func toProtoScenario(sc *schema.Scenario) *heraclesv1.Scenario {
	return &heraclesv1.Scenario{Name: sc.Name, Description: sc.Description, Icon: sc.Icon, Topology: toProtoTopology(sc.Topology)}
}

// toProtoTopology converts a domain topology to the wire message; it never
// fails.
func toProtoTopology(topo schema.Topology) *heraclesv1.Topology {
	return &heraclesv1.Topology{
		Types:       mapSlice(topo.Types, toProtoNodeType),
		Signals:     mapSlice(topo.Signals, toProtoSignal),
		Nodes:       mapSlice(topo.Nodes, toProtoNode),
		Links:       mapSlice(topo.Links, toProtoLink),
		Buses:       mapSlice(topo.Buses, toProtoBus),
		Layout:      mapValues(topo.Layout, toProtoNodeLayout),
		BusLayout:   mapValues(topo.BusLayout, toProtoBusLayout),
		Annotations: mapSlice(topo.Annotations, toProtoAnnotation),
	}
}

// fromProtoTopology converts a wire Topology to the domain, for scenario
// validation to check; it fails on what the domain cannot hold: a malformed
// published port or an annotation of no shape.
func fromProtoTopology(t *heraclesv1.Topology) (schema.Topology, error) {
	topo := schema.Topology{
		Types:       make([]schema.NodeType, len(t.GetTypes())),
		Signals:     mapSlice(t.GetSignals(), fromProtoSignal),
		Nodes:       make([]schema.Node, len(t.GetNodes())),
		Links:       mapSlice(t.GetLinks(), fromProtoLink),
		Buses:       mapSlice(t.GetBuses(), fromProtoBus),
		Layout:      mapValues(t.GetLayout(), fromProtoNodeLayout),
		BusLayout:   mapValues(t.GetBusLayout(), fromProtoBusLayout),
		Annotations: make([]schema.Annotation, len(t.GetAnnotations())),
	}
	var err error
	for i, nt := range t.GetTypes() {
		topo.Types[i] = schema.NodeType{ID: nt.GetId()}
		if topo.Types[i].Node, err = fromProtoNode(nt.GetNode()); err != nil {
			return schema.Topology{}, fmt.Errorf("node type %q: %w", nt.GetId(), err)
		}
	}
	for i, n := range t.GetNodes() {
		if topo.Nodes[i], err = fromProtoNode(n); err != nil {
			return schema.Topology{}, fmt.Errorf("node %q: %w", n.GetName(), err)
		}
	}
	for i, a := range t.GetAnnotations() {
		if topo.Annotations[i], err = fromProtoAnnotation(a); err != nil {
			return schema.Topology{}, fmt.Errorf("annotation %d: %w", i, err)
		}
	}
	return topo, nil
}

// toProtoNodeType converts a node type to its wire shape; one that cannot be
// used has no node.
func toProtoNodeType(t schema.NodeType) *heraclesv1.NodeType {
	out := &heraclesv1.NodeType{Id: t.ID, Custom: t.Custom, Revision: t.Revision, LoadError: t.LoadError}
	if t.LoadError == "" {
		out.Node = toProtoNode(t.Node)
	}
	return out
}

// toProtoBusLayout converts a bus's canvas position.
func toProtoBusLayout(l schema.BusLayout) *heraclesv1.BusLayout {
	return &heraclesv1.BusLayout{X: l.X, Y: l.Y}
}

// fromProtoBusLayout is the inverse of toProtoBusLayout.
func fromProtoBusLayout(l *heraclesv1.BusLayout) schema.BusLayout {
	return schema.BusLayout{X: l.GetX(), Y: l.GetY()}
}

// toProtoNodeLayout converts a node's canvas position.
func toProtoNodeLayout(l schema.NodeLayout) *heraclesv1.NodeLayout {
	ifaces := mapSlice(l.Interfaces, func(il schema.InterfaceLayout) *heraclesv1.InterfaceLayout {
		return &heraclesv1.InterfaceLayout{Name: il.Name, Placement: il.Placement, Bus: il.Bus}
	})
	return &heraclesv1.NodeLayout{X: l.X, Y: l.Y, Interfaces: ifaces}
}

// fromProtoNodeLayout is the inverse of toProtoNodeLayout.
func fromProtoNodeLayout(l *heraclesv1.NodeLayout) schema.NodeLayout {
	ifaces := mapSlice(l.GetInterfaces(), func(il *heraclesv1.InterfaceLayout) schema.InterfaceLayout {
		return schema.InterfaceLayout{Name: il.GetName(), Placement: il.GetPlacement(), Bus: il.GetBus()}
	})
	return schema.NodeLayout{X: l.GetX(), Y: l.GetY(), Interfaces: ifaces}
}

// toProtoAnnotationBend converts a line-shaped annotation's optional bend
// offset; nil in, nil out.
func toProtoAnnotationBend(x, y *float64) *heraclesv1.AnnotationBend {
	if x == nil || y == nil {
		return nil
	}
	return &heraclesv1.AnnotationBend{X: *x, Y: *y}
}

// fromProtoAnnotationBend converts a wire bend back to its domain x/y pair;
// nil in, nil, nil out.
func fromProtoAnnotationBend(b *heraclesv1.AnnotationBend) (x, y *float64) {
	if b == nil {
		return nil, nil
	}
	bx, by := b.GetX(), b.GetY()
	return &bx, &by
}

// toProtoAnnotationAnchor converts an arrow end's optional anchor; nil in,
// nil out.
func toProtoAnnotationAnchor(a *schema.AnnotationAnchor) *heraclesv1.AnnotationAnchor {
	if a == nil {
		return nil
	}
	return &heraclesv1.AnnotationAnchor{Node: a.Node, Side: string(a.Side)}
}

// fromProtoAnnotationAnchor is the inverse of toProtoAnnotationAnchor.
func fromProtoAnnotationAnchor(a *heraclesv1.AnnotationAnchor) *schema.AnnotationAnchor {
	if a == nil {
		return nil
	}
	return &schema.AnnotationAnchor{Node: a.GetNode(), Side: schema.AnchorSide(a.GetSide())}
}

// toProtoAnnotation converts one domain annotation to its wire oneof, one
// case per orchestration.AnnotationKind. Never fails: every domain value has
// a wire representation.
func toProtoAnnotation(a schema.Annotation) *heraclesv1.Annotation {
	switch a.Kind {
	case schema.AnnotationKindArrow:
		return &heraclesv1.Annotation{Shape: &heraclesv1.Annotation_Arrow{Arrow: &heraclesv1.ArrowAnnotation{
			Id: a.ID, X1: a.X1, Y1: a.Y1, X2: a.X2, Y2: a.Y2, Color: a.Color,
			Dashed: a.Dashed, DoubleHeaded: a.DoubleHeaded, Protocol: a.Protocol,
			Bend:        toProtoAnnotationBend(a.BendX, a.BendY),
			StartAnchor: toProtoAnnotationAnchor(a.StartAnchor), EndAnchor: toProtoAnnotationAnchor(a.EndAnchor),
			Locked: a.Locked,
		}}}
	case schema.AnnotationKindBoundary:
		return &heraclesv1.Annotation{Shape: &heraclesv1.Annotation_Boundary{Boundary: &heraclesv1.BoundaryAnnotation{
			Id: a.ID, X1: a.X1, Y1: a.Y1, X2: a.X2, Y2: a.Y2, Color: a.Color, Label: a.Label,
			Bend: toProtoAnnotationBend(a.BendX, a.BendY), Locked: a.Locked,
		}}}
	case schema.AnnotationKindZone:
		return &heraclesv1.Annotation{Shape: &heraclesv1.Annotation_Zone{Zone: &heraclesv1.ZoneAnnotation{
			Id: a.ID, X: a.X, Y: a.Y, W: a.W, H: a.H, Color: a.Color, Label: a.Label,
			Dashed: a.Dashed, Locked: a.Locked,
		}}}
	case schema.AnnotationKindSubnetLabel:
		return &heraclesv1.Annotation{Shape: &heraclesv1.Annotation_SubnetLabel{SubnetLabel: &heraclesv1.SubnetLabelAnnotation{
			Id: a.ID, X: a.X, Y: a.Y, W: a.W, H: a.H, Color: a.Color, Label: a.Label, Sublabel: a.Sublabel,
			Locked: a.Locked,
		}}}
	case schema.AnnotationKindText:
		return &heraclesv1.Annotation{Shape: &heraclesv1.Annotation_Text{Text: &heraclesv1.TextAnnotation{
			Id: a.ID, X: a.X, Y: a.Y, W: a.W, H: a.H, Color: a.Color, Text: a.Text, Locked: a.Locked,
		}}}
	case schema.AnnotationKindImage:
		return &heraclesv1.Annotation{Shape: &heraclesv1.Annotation_Image{Image: &heraclesv1.ImageAnnotation{
			Id: a.ID, X: a.X, Y: a.Y, W: a.W, H: a.H, Path: a.Path,
			Alt: a.Alt, Locked: a.Locked,
		}}}
	case schema.AnnotationKindShape:
		return &heraclesv1.Annotation{Shape: &heraclesv1.Annotation_BasicShape{BasicShape: &heraclesv1.ShapeAnnotation{
			Id: a.ID, X: a.X, Y: a.Y, W: a.W, H: a.H, Color: a.Color,
			Geometry: string(a.Geometry), Filled: a.Filled, Dashed: a.Dashed, Label: a.Label,
			Locked: a.Locked,
		}}}
	default:
		// Unreachable: validation refuses an unknown Kind.
		return &heraclesv1.Annotation{}
	}
}

// fromProtoAnnotation converts a wire annotation back to its domain shape. It
// fails when the message leaves every oneof case unset.
func fromProtoAnnotation(a *heraclesv1.Annotation) (schema.Annotation, error) {
	switch shape := a.GetShape().(type) {
	case *heraclesv1.Annotation_Arrow:
		x, y := fromProtoAnnotationBend(shape.Arrow.GetBend())
		return schema.Annotation{
			ID: shape.Arrow.GetId(), Kind: schema.AnnotationKindArrow,
			X1: shape.Arrow.GetX1(), Y1: shape.Arrow.GetY1(), X2: shape.Arrow.GetX2(), Y2: shape.Arrow.GetY2(),
			Color: shape.Arrow.GetColor(), Dashed: shape.Arrow.GetDashed(),
			DoubleHeaded: shape.Arrow.GetDoubleHeaded(), Protocol: shape.Arrow.GetProtocol(),
			BendX: x, BendY: y, Locked: shape.Arrow.GetLocked(),
			StartAnchor: fromProtoAnnotationAnchor(shape.Arrow.GetStartAnchor()), EndAnchor: fromProtoAnnotationAnchor(shape.Arrow.GetEndAnchor()),
		}, nil
	case *heraclesv1.Annotation_Boundary:
		x, y := fromProtoAnnotationBend(shape.Boundary.GetBend())
		return schema.Annotation{
			ID: shape.Boundary.GetId(), Kind: schema.AnnotationKindBoundary,
			X1: shape.Boundary.GetX1(), Y1: shape.Boundary.GetY1(), X2: shape.Boundary.GetX2(), Y2: shape.Boundary.GetY2(),
			Color: shape.Boundary.GetColor(), Label: shape.Boundary.GetLabel(),
			BendX: x, BendY: y, Locked: shape.Boundary.GetLocked(),
		}, nil
	case *heraclesv1.Annotation_Zone:
		return schema.Annotation{
			ID: shape.Zone.GetId(), Kind: schema.AnnotationKindZone,
			X: shape.Zone.GetX(), Y: shape.Zone.GetY(), W: shape.Zone.GetW(), H: shape.Zone.GetH(),
			Color: shape.Zone.GetColor(), Label: shape.Zone.GetLabel(),
			Dashed: shape.Zone.GetDashed(), Locked: shape.Zone.GetLocked(),
		}, nil
	case *heraclesv1.Annotation_SubnetLabel:
		return schema.Annotation{
			ID: shape.SubnetLabel.GetId(), Kind: schema.AnnotationKindSubnetLabel,
			X: shape.SubnetLabel.GetX(), Y: shape.SubnetLabel.GetY(), W: shape.SubnetLabel.GetW(), H: shape.SubnetLabel.GetH(),
			Color: shape.SubnetLabel.GetColor(), Label: shape.SubnetLabel.GetLabel(), Sublabel: shape.SubnetLabel.GetSublabel(),
			Locked: shape.SubnetLabel.GetLocked(),
		}, nil
	case *heraclesv1.Annotation_Text:
		return schema.Annotation{
			ID: shape.Text.GetId(), Kind: schema.AnnotationKindText,
			X: shape.Text.GetX(), Y: shape.Text.GetY(), W: shape.Text.GetW(), H: shape.Text.GetH(),
			Color: shape.Text.GetColor(), Text: shape.Text.GetText(), Locked: shape.Text.GetLocked(),
		}, nil
	case *heraclesv1.Annotation_Image:
		return schema.Annotation{
			ID: shape.Image.GetId(), Kind: schema.AnnotationKindImage,
			X: shape.Image.GetX(), Y: shape.Image.GetY(), W: shape.Image.GetW(), H: shape.Image.GetH(),
			Path: shape.Image.GetPath(),
			Alt:  shape.Image.GetAlt(), Locked: shape.Image.GetLocked(),
		}, nil
	case *heraclesv1.Annotation_BasicShape:
		s := shape.BasicShape
		return schema.Annotation{
			ID: s.GetId(), Kind: schema.AnnotationKindShape,
			X: s.GetX(), Y: s.GetY(), W: s.GetW(), H: s.GetH(), Color: s.GetColor(),
			Geometry: schema.ShapeGeometry(s.GetGeometry()), Filled: s.GetFilled(), Dashed: s.GetDashed(), Label: s.GetLabel(),
			Locked: s.GetLocked(),
		}, nil
	default:
		return schema.Annotation{}, errors.New("no shape set")
	}
}

// toProtoSignal converts a signal definition to its wire form.
func toProtoSignal(s schema.Signal) *heraclesv1.Signal {
	return &heraclesv1.Signal{
		Id: s.ID,
	}
}

// fromProtoSignal is the inverse of toProtoSignal.
func fromProtoSignal(s *heraclesv1.Signal) schema.Signal {
	return schema.Signal{
		ID: s.GetId(),
	}
}
