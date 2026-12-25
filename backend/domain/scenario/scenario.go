// Package scenario decodes, validates and encodes scenario descriptors and
// node-type files, and protocol descriptors, into the data model of
// heracles/backend/schema. It does no I/O: on-disk storage of scenarios lives
// in the subpackage storage.
package scenario

import "errors"

// ErrInvalidContent marks a refusal of what a caller asked to store: it does
// not validate, or exceeds a limit.
var ErrInvalidContent = errors.New("invalid content")
