package schema

import "slices"

// AnnotationKind is which of the seven drawing-layer shapes an Annotation carries.
type AnnotationKind string

const (
	// AnnotationKindArrow is a traffic arrow between two points.
	AnnotationKindArrow AnnotationKind = "arrow"
	// AnnotationKindBoundary is a dashed trust-boundary divider.
	AnnotationKindBoundary AnnotationKind = "boundary"
	// AnnotationKindZone is a labeled region enclosing part of the canvas.
	AnnotationKindZone AnnotationKind = "zone"
	// AnnotationKindSubnetLabel is a subnet tag with an optional second line.
	AnnotationKindSubnetLabel AnnotationKind = "subnetLabel"
	// AnnotationKindText is a free-text note.
	AnnotationKindText AnnotationKind = "text"
	// AnnotationKindImage is a photo placed on the canvas.
	AnnotationKindImage AnnotationKind = "image"
	// AnnotationKindShape is a basic geometric shape (rectangle, ellipse, triangle).
	AnnotationKindShape AnnotationKind = "shape"
)

// allAnnotationKinds lists every AnnotationKind value.
var allAnnotationKinds = []AnnotationKind{AnnotationKindArrow, AnnotationKindBoundary, AnnotationKindZone, AnnotationKindSubnetLabel, AnnotationKindText, AnnotationKindImage, AnnotationKindShape}

// Valid reports whether k is one of the seven known annotation kinds.
func (k AnnotationKind) Valid() bool {
	return slices.Contains(allAnnotationKinds, k)
}

// ShapeGeometry is the outline a shape annotation draws.
type ShapeGeometry string

const (
	// ShapeGeometryRectangle is an axis-aligned rectangle filling the box.
	ShapeGeometryRectangle ShapeGeometry = "rectangle"
	// ShapeGeometryEllipse is the ellipse inscribed in the box.
	ShapeGeometryEllipse ShapeGeometry = "ellipse"
	// ShapeGeometryTriangle is an isosceles triangle, apex at the box's top centre.
	ShapeGeometryTriangle ShapeGeometry = "triangle"
)

// allShapeGeometries lists every ShapeGeometry value.
var allShapeGeometries = []ShapeGeometry{ShapeGeometryRectangle, ShapeGeometryEllipse, ShapeGeometryTriangle}

// Valid reports whether g is one of the three known shape geometries.
func (g ShapeGeometry) Valid() bool {
	return slices.Contains(allShapeGeometries, g)
}

// AnchorSide is the side of a node an arrow end attaches to.
type AnchorSide string

const (
	// AnchorSideTop is the node's top side.
	AnchorSideTop AnchorSide = "top"
	// AnchorSideRight is the node's right side.
	AnchorSideRight AnchorSide = "right"
	// AnchorSideBottom is the node's bottom side.
	AnchorSideBottom AnchorSide = "bottom"
	// AnchorSideLeft is the node's left side.
	AnchorSideLeft AnchorSide = "left"
)

// allAnchorSides lists every AnchorSide value.
var allAnchorSides = []AnchorSide{AnchorSideTop, AnchorSideRight, AnchorSideBottom, AnchorSideLeft}

// Valid reports whether s is one of the four known anchor sides.
func (s AnchorSide) Valid() bool {
	return slices.Contains(allAnchorSides, s)
}

// AnnotationAnchor attaches an arrow end to a side of a node, so the editor
// moves the end with the node.
type AnnotationAnchor struct {
	// Node is the name of a node of the same scenario.
	Node string     `yaml:"node"`
	Side AnchorSide `yaml:"side"`
}

// Annotation is a canvas-only drawing-layer shape; it drives nothing about
// deployment. Its kinds share one struct, each using the fields named for it.
type Annotation struct {
	ID   string         `yaml:"id,omitempty"`
	Kind AnnotationKind `yaml:"kind,omitempty"`
	// Box-shaped kinds (zone, subnetLabel, text, image, shape): position and size.
	X float64 `yaml:"x,omitempty"`
	Y float64 `yaml:"y,omitempty"`
	W float64 `yaml:"w,omitempty"`
	H float64 `yaml:"h,omitempty"`
	// Line-shaped kinds (arrow, boundary): start and end points.
	X1    float64 `yaml:"x1,omitempty"`
	Y1    float64 `yaml:"y1,omitempty"`
	X2    float64 `yaml:"x2,omitempty"`
	Y2    float64 `yaml:"y2,omitempty"`
	Color string  `yaml:"color,omitempty"`
	// Label is a zone's, boundary's or shape's caption; Sublabel is a subnetLabel's
	// optional second line.
	Label    string `yaml:"label,omitempty"`
	Sublabel string `yaml:"sublabel,omitempty"`
	// Text is a free-text note's own content.
	Text string `yaml:"text,omitempty"`
	// Path is an image annotation's picture, relative to the scenario's src/
	// ("files/panel.png").
	Path string `yaml:"path,omitempty"`
	// Alt is an image annotation's text alternative.
	Alt string `yaml:"alt,omitempty"`
	// Dashed styles an arrow's shaft or a zone's or shape's outline;
	// DoubleHeaded an arrow.
	Dashed       bool `yaml:"dashed,omitempty"`
	DoubleHeaded bool `yaml:"double_headed,omitempty"`
	// Geometry is a shape's outline; Filled tints its interior.
	Geometry ShapeGeometry `yaml:"geometry,omitempty"`
	Filled   bool          `yaml:"filled,omitempty"`
	// Protocol is an arrow's protocol label.
	Protocol string `yaml:"protocol,omitempty"`
	// BendX, BendY are a line-shaped annotation's drag-to-bend offset from
	// its straight midpoint; nil means straight.
	BendX *float64 `yaml:"bend_x,omitempty"`
	BendY *float64 `yaml:"bend_y,omitempty"`
	// StartAnchor and EndAnchor attach an arrow's start (X1, Y1) and end
	// (X2, Y2) to a node side; nil means a free point. The coordinates keep
	// the last drawn position.
	StartAnchor *AnnotationAnchor `yaml:"start_anchor,omitempty"`
	EndAnchor   *AnnotationAnchor `yaml:"end_anchor,omitempty"`
	// Locked marks a drawing the editor must not move or edit; the backend
	// only stores it.
	Locked bool `yaml:"locked,omitempty"`
}
