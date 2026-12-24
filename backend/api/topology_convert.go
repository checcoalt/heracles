package api

import (
	"errors"
	"fmt"

	"heracles/backend/schema"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// runtimeToProto and protoToRuntime are the one authored mapping between the
// domain's Runtime string enum and the wire's Runtime int enum; a test
// asserts they are exact inverses so there is never a second, drifting copy.
var runtimeToProto = map[schema.Runtime]heraclesv1.Runtime{
	schema.RuntimeImage:      heraclesv1.Runtime_RUNTIME_IMAGE,
	schema.RuntimePlant:      heraclesv1.Runtime_RUNTIME_PLANT,
	schema.RuntimeController: heraclesv1.Runtime_RUNTIME_CONTROLLER,
	schema.RuntimeNetwork:    heraclesv1.Runtime_RUNTIME_NETWORK,
	schema.RuntimeVM:         heraclesv1.Runtime_RUNTIME_VM,
	schema.RuntimeOpenPLC:    heraclesv1.Runtime_RUNTIME_OPENPLC,
	schema.RuntimeHardware:   heraclesv1.Runtime_RUNTIME_HARDWARE,
	schema.RuntimeProxy:      heraclesv1.Runtime_RUNTIME_PROXY,
	schema.RuntimeDNS:        heraclesv1.Runtime_RUNTIME_DNS,
	schema.RuntimeBus:        heraclesv1.Runtime_RUNTIME_BUS,
}

var protoToRuntime = invert(runtimeToProto)

// toProtoTopology converts a domain topology to the wire message; it never
// fails.
func toProtoTopology(topo schema.Topology) *heraclesv1.Topology {
	return &heraclesv1.Topology{
		Types:       mapSlice(topo.Types, toProtoNodeType),
		Signals:     mapSlice(topo.Signals, toProtoSignal),
		Nodes:       mapSlice(topo.Nodes, toProtoNode),
		Links:       mapSlice(topo.Links, toProtoLink),
		Buses:       mapSlice(topo.Buses, toProtoBus),
		Layout:      toProtoNodeLayoutMap(topo.Layout),
		BusLayout:   toProtoBusLayoutMap(topo.BusLayout),
		Annotations: mapSlice(topo.Annotations, toProtoAnnotation),
	}
}

// fromProtoTopology converts a wire Topology to the domain; it fails on an
// unknown enum value or an out-of-range field.
func fromProtoTopology(t *heraclesv1.Topology) (schema.Topology, error) {
	topo := schema.Topology{
		Types:       make([]schema.NodeType, len(t.GetTypes())),
		Signals:     mapSlice(t.GetSignals(), fromProtoSignal),
		Nodes:       make([]schema.Node, len(t.GetNodes())),
		Links:       mapSlice(t.GetLinks(), fromProtoLink),
		Buses:       make([]schema.Bus, len(t.GetBuses())),
		Layout:      fromProtoNodeLayoutMap(t.GetLayout()),
		BusLayout:   fromProtoBusLayoutMap(t.GetBusLayout()),
		Annotations: make([]schema.Annotation, len(t.GetAnnotations())),
	}
	var err error
	for i, nt := range t.GetTypes() {
		topo.Types[i] = schema.NodeType{ID: nt.GetId(), Category: nt.GetCategory()}
		if topo.Types[i].Node, err = fromProtoNode(nt.GetNode()); err != nil {
			return schema.Topology{}, fmt.Errorf("node type %q: %w", nt.GetId(), err)
		}
	}
	for i, n := range t.GetNodes() {
		if topo.Nodes[i], err = fromProtoNode(n); err != nil {
			return schema.Topology{}, fmt.Errorf("node %d: %w", i, err)
		}
	}
	for i, b := range t.GetBuses() {
		if topo.Buses[i], err = fromProtoBus(b); err != nil {
			return schema.Topology{}, fmt.Errorf("bus %d: %w", i, err)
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
// read has no node.
func toProtoNodeType(t schema.NodeType) *heraclesv1.NodeType {
	out := &heraclesv1.NodeType{Id: t.ID, Category: t.Category, Revision: t.Revision, LoadError: t.LoadError}
	if t.LoadError == "" {
		out.Node = toProtoNode(t.Node)
	}
	return out
}

// toProtoBusLayoutMap converts the buses' canvas positions to their wire
// shape; nil in, nil out.
func toProtoBusLayoutMap(layout map[string]schema.BusLayout) map[string]*heraclesv1.BusLayout {
	if layout == nil {
		return nil
	}
	out := make(map[string]*heraclesv1.BusLayout, len(layout))
	for name, l := range layout {
		out[name] = &heraclesv1.BusLayout{X: l.X, Y: l.Y}
	}
	return out
}

// fromProtoBusLayoutMap is the inverse of toProtoBusLayoutMap; empty in, nil
// out.
func fromProtoBusLayoutMap(layout map[string]*heraclesv1.BusLayout) map[string]schema.BusLayout {
	if len(layout) == 0 {
		return nil
	}
	out := make(map[string]schema.BusLayout, len(layout))
	for name, l := range layout {
		out[name] = schema.BusLayout{X: l.GetX(), Y: l.GetY()}
	}
	return out
}

// toProtoNodeLayoutMap converts a canvas layout map to its wire shape; nil in,
// nil out.
func toProtoNodeLayoutMap(layout map[string]schema.NodeLayout) map[string]*heraclesv1.NodeLayout {
	if layout == nil {
		return nil
	}
	out := make(map[string]*heraclesv1.NodeLayout, len(layout))
	for name, l := range layout {
		ifaces := mapSlice(l.Interfaces, func(il schema.InterfaceLayout) *heraclesv1.InterfaceLayout {
			return &heraclesv1.InterfaceLayout{
				Name:      il.Name,
				Placement: il.Placement,
				Bus:       il.Bus,
			}
		})
		out[name] = &heraclesv1.NodeLayout{X: l.X, Y: l.Y, Interfaces: ifaces}
	}
	return out
}

// fromProtoNodeLayoutMap converts a wire canvas layout map back to its domain
// shape; an empty map yields nil so an absent `layout` field round-trips to
// nil rather than an empty, non-nil map.
func fromProtoNodeLayoutMap(layout map[string]*heraclesv1.NodeLayout) map[string]schema.NodeLayout {
	if len(layout) == 0 {
		return nil
	}
	out := make(map[string]schema.NodeLayout, len(layout))
	for name, l := range layout {
		ifaces := mapSlice(l.GetInterfaces(), func(il *heraclesv1.InterfaceLayout) schema.InterfaceLayout {
			return schema.InterfaceLayout{
				Name:      il.GetName(),
				Placement: il.GetPlacement(),
				Bus:       il.GetBus(),
			}
		})
		out[name] = schema.NodeLayout{X: l.GetX(), Y: l.GetY(), Interfaces: ifaces}
	}
	return out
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

// shapeGeometryToProto and protoToShapeGeometry are the one authored mapping
// between the domain's ShapeGeometry and the wire's; a test asserts they are
// exact inverses. UNSPECIFIED is absent, so a lookup miss rejects it.
var shapeGeometryToProto = map[schema.ShapeGeometry]heraclesv1.ShapeGeometry{
	schema.ShapeGeometryRectangle: heraclesv1.ShapeGeometry_SHAPE_GEOMETRY_RECTANGLE,
	schema.ShapeGeometryEllipse:   heraclesv1.ShapeGeometry_SHAPE_GEOMETRY_ELLIPSE,
	schema.ShapeGeometryTriangle:  heraclesv1.ShapeGeometry_SHAPE_GEOMETRY_TRIANGLE,
}

var protoToShapeGeometry = invert(shapeGeometryToProto)

// anchorSideToProto and protoToAnchorSide are the one authored mapping
// between the domain's AnchorSide and the wire's; a test asserts they are
// exact inverses. UNSPECIFIED is absent, so a lookup miss rejects it.
var anchorSideToProto = map[schema.AnchorSide]heraclesv1.AnchorSide{
	schema.AnchorSideTop:    heraclesv1.AnchorSide_ANCHOR_SIDE_TOP,
	schema.AnchorSideRight:  heraclesv1.AnchorSide_ANCHOR_SIDE_RIGHT,
	schema.AnchorSideBottom: heraclesv1.AnchorSide_ANCHOR_SIDE_BOTTOM,
	schema.AnchorSideLeft:   heraclesv1.AnchorSide_ANCHOR_SIDE_LEFT,
}

var protoToAnchorSide = invert(anchorSideToProto)

// toProtoAnnotationAnchor converts an arrow end's optional anchor; nil in,
// nil out.
func toProtoAnnotationAnchor(a *schema.AnnotationAnchor) *heraclesv1.AnnotationAnchor {
	if a == nil {
		return nil
	}
	return &heraclesv1.AnnotationAnchor{Node: a.Node, Side: anchorSideToProto[a.Side]}
}

// fromProtoAnnotationAnchor converts a wire anchor back to its domain shape;
// nil in, nil out. It fails on a side outside the enum's named values.
func fromProtoAnnotationAnchor(a *heraclesv1.AnnotationAnchor) (*schema.AnnotationAnchor, error) {
	if a == nil {
		return nil, nil
	}
	side, ok := protoToAnchorSide[a.GetSide()]
	if !ok {
		return nil, fmt.Errorf("unknown anchor side %v", a.GetSide())
	}
	return &schema.AnnotationAnchor{Node: a.GetNode(), Side: side}, nil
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
			Geometry: shapeGeometryToProto[a.Geometry], Filled: a.Filled, Dashed: a.Dashed, Label: a.Label,
			Locked: a.Locked,
		}}}
	default:
		// Unreachable: every Annotation in memory was itself decoded through
		// fromProtoAnnotation or the scenario loader, both of which already
		// reject an unknown Kind.
		return &heraclesv1.Annotation{}
	}
}

// fromProtoAnnotation converts a wire annotation back to its domain shape. It
// can fail: a client-supplied message may leave every oneof case unset, or
// carry a shape geometry or an anchor side outside the named values.
func fromProtoAnnotation(a *heraclesv1.Annotation) (schema.Annotation, error) {
	switch shape := a.GetShape().(type) {
	case *heraclesv1.Annotation_Arrow:
		x, y := fromProtoAnnotationBend(shape.Arrow.GetBend())
		start, err := fromProtoAnnotationAnchor(shape.Arrow.GetStartAnchor())
		if err != nil {
			return schema.Annotation{}, fmt.Errorf("annotation: start anchor: %w", err)
		}
		end, err := fromProtoAnnotationAnchor(shape.Arrow.GetEndAnchor())
		if err != nil {
			return schema.Annotation{}, fmt.Errorf("annotation: end anchor: %w", err)
		}
		return schema.Annotation{
			ID: shape.Arrow.GetId(), Kind: schema.AnnotationKindArrow,
			X1: shape.Arrow.GetX1(), Y1: shape.Arrow.GetY1(), X2: shape.Arrow.GetX2(), Y2: shape.Arrow.GetY2(),
			Color: shape.Arrow.GetColor(), Dashed: shape.Arrow.GetDashed(),
			DoubleHeaded: shape.Arrow.GetDoubleHeaded(), Protocol: shape.Arrow.GetProtocol(),
			BendX: x, BendY: y, StartAnchor: start, EndAnchor: end, Locked: shape.Arrow.GetLocked(),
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
		geometry, ok := protoToShapeGeometry[s.GetGeometry()]
		if !ok {
			return schema.Annotation{}, fmt.Errorf("annotation: unknown shape geometry %v", s.GetGeometry())
		}
		return schema.Annotation{
			ID: s.GetId(), Kind: schema.AnnotationKindShape,
			X: s.GetX(), Y: s.GetY(), W: s.GetW(), H: s.GetH(), Color: s.GetColor(),
			Geometry: geometry, Filled: s.GetFilled(), Dashed: s.GetDashed(), Label: s.GetLabel(),
			Locked: s.GetLocked(),
		}, nil
	default:
		return schema.Annotation{}, errors.New("annotation: no shape set")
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

// invert returns m with keys and values swapped, so each wire enum mapping
// is authored once and its inverse derived; m must be one to one.
func invert[K, V comparable](m map[K]V) map[V]K {
	out := make(map[V]K, len(m))
	for k, v := range m {
		out[v] = k
	}
	return out
}
