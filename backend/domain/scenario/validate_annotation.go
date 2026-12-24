package scenario

import (
	"fmt"

	"heracles/backend/schema"
)

// validateAnnotation checks one canvas drawing-layer shape, rejecting only a
// Kind or Geometry the frontend cannot render and an anchor that names no node
// of byName or no known side.
func validateAnnotation(a schema.Annotation, byName map[string]schema.Node) error {
	if !a.Kind.Valid() {
		return fmt.Errorf("unknown kind %q; want arrow, boundary, zone, subnetLabel, text, image, or shape", a.Kind)
	}
	if a.Kind == schema.AnnotationKindShape && !a.Geometry.Valid() {
		return fmt.Errorf("unknown shape geometry %q; want rectangle, ellipse, or triangle", a.Geometry)
	}
	if err := validateAnchor(a.StartAnchor, byName); err != nil {
		return fmt.Errorf("start_anchor: %w", err)
	}
	if err := validateAnchor(a.EndAnchor, byName); err != nil {
		return fmt.Errorf("end_anchor: %w", err)
	}
	return nil
}

// validateAnchor checks an arrow end's anchor: its node must be one of byName
// and its side a known one. A nil anchor is a free end.
func validateAnchor(a *schema.AnnotationAnchor, byName map[string]schema.Node) error {
	if a == nil {
		return nil
	}
	if _, ok := byName[a.Node]; !ok {
		return fmt.Errorf("unknown node %q", a.Node)
	}
	if !a.Side.Valid() {
		return fmt.Errorf("unknown side %q; want top, right, bottom, or left", a.Side)
	}
	return nil
}
