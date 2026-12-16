package scenario

import (
	"fmt"

	"heracles/backend/schema"
)

// validate checks one canvas drawing-layer shape, rejecting only a Kind or
// Geometry the frontend cannot render and an anchor that names no node of
// byName or no known side.
func (ra rawAnnotation) validate(byName map[string]schema.Node) (schema.Annotation, error) {
	kind := schema.AnnotationKind(ra.Kind)
	if !kind.Valid() {
		return schema.Annotation{}, fmt.Errorf("unknown kind %q; want arrow, boundary, zone, subnetLabel, text, image, or shape", ra.Kind)
	}
	geometry := schema.ShapeGeometry(ra.Geometry)
	if kind == schema.AnnotationKindShape && !geometry.Valid() {
		return schema.Annotation{}, fmt.Errorf("unknown shape geometry %q; want rectangle, ellipse, or triangle", ra.Geometry)
	}
	start, err := ra.StartAnchor.validate(byName)
	if err != nil {
		return schema.Annotation{}, fmt.Errorf("start_anchor: %w", err)
	}
	end, err := ra.EndAnchor.validate(byName)
	if err != nil {
		return schema.Annotation{}, fmt.Errorf("end_anchor: %w", err)
	}
	return schema.Annotation{
		ID:           ra.ID,
		Kind:         kind,
		X:            ra.X,
		Y:            ra.Y,
		W:            ra.W,
		H:            ra.H,
		X1:           ra.X1,
		Y1:           ra.Y1,
		X2:           ra.X2,
		Y2:           ra.Y2,
		Color:        ra.Color,
		Label:        ra.Label,
		Sublabel:     ra.Sublabel,
		Text:         ra.Text,
		Path:         ra.Path,
		AspectRatio:  ra.AspectRatio,
		Dashed:       ra.Dashed,
		DoubleHeaded: ra.DoubleHeaded,
		Protocol:     ra.Protocol,
		BendX:        ra.BendX,
		BendY:        ra.BendY,
		Geometry:     geometry,
		Filled:       ra.Filled,
		StartAnchor:  start,
		EndAnchor:    end,
		Locked:       ra.Locked,
		Alt:          ra.Alt,
	}, nil
}

// validate checks an arrow end's anchor: its node must be one of byName and
// its side a known one. A nil anchor, a free end, stays nil.
func (ra *rawAnnotationAnchor) validate(byName map[string]schema.Node) (*schema.AnnotationAnchor, error) {
	if ra == nil {
		return nil, nil
	}
	if _, ok := byName[ra.Node]; !ok {
		return nil, fmt.Errorf("unknown node %q", ra.Node)
	}
	side := schema.AnchorSide(ra.Side)
	if !side.Valid() {
		return nil, fmt.Errorf("unknown side %q; want top, right, bottom, or left", ra.Side)
	}
	return &schema.AnnotationAnchor{Node: ra.Node, Side: side}, nil
}
