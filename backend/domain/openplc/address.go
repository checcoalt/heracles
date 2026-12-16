package openplc

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
)

// Area is a located variable's area: I (input), Q (output) or M (memory).
type Area byte

// The located variables' areas that the package's rules name.
const (
	// AreaOutput is the area a PLC program writes every scan.
	AreaOutput Area = 'Q'
	// areaMemory is the area with no byte slots in the runtime's image table.
	areaMemory Area = 'M'
)

// typesBySize lists, for each size, the IEC types a slot of that size holds,
// its default (the type an address without a suffix is read as) first.
var typesBySize = map[byte][]string{
	'X': {"BOOL"},
	'B': {"BYTE", "SINT", "USINT"},
	'W': {"INT", "UINT", "WORD"},
	'D': {"REAL", "DINT", "UDINT", "DWORD"},
	'L': {"LREAL", "LINT", "ULINT", "LWORD"},
}

// addressPattern is the grammar: an area, a size, an index, an optional bit
// and an optional IEC type suffix.
var addressPattern = regexp.MustCompile(`^%([IQM])([XBWDL])(\d+)(?:\.(\d+))?(?::([A-Z]+))?$`)

// bitsPerByte bounds a bit address's bit: %IX3.7 is bit 7 of byte 3.
const bitsPerByte = 8

// ValidateAddress checks a located variable such as %IX0.1, %QW3, %MD0 or
// %MD1:DINT and returns its area. It fails when the text does not match the
// grammar, the index overflows, the type suffix does not fit the size, the
// address is a memory byte, or the bit is missing, out of 0-7, or on a size
// other than X.
func ValidateAddress(text string) (Area, error) {
	m := addressPattern.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("%q is not a located variable (%%<I|Q|M><X|B|W|D|L><n>[.<bit>][:<type>])", text)
	}
	area, size, index, bit, typ := Area(m[1][0]), m[2][0], m[3], m[4], m[5]
	if _, err := strconv.Atoi(index); err != nil {
		return 0, fmt.Errorf("%q: index out of range", text)
	}
	if types := typesBySize[size]; typ != "" && !slices.Contains(types, typ) {
		return 0, fmt.Errorf("%q: a %c variable holds %v, not %s", text, size, types, typ)
	}
	if size == 'B' && area == areaMemory {
		return 0, fmt.Errorf("%q: the runtime has no memory bytes; use %%MW, %%MD or %%ML", text)
	}
	// A bit address needs a bit from 0 to 7; no other size takes one
	switch {
	case size == 'X' && !validBit(bit):
		return 0, fmt.Errorf("%q needs a bit from 0 to 7 (%%%cX<byte>.<bit>)", text, area)
	case size != 'X' && bit != "":
		return 0, fmt.Errorf("%q: only a bit address (X) takes a bit", text)
	}
	return area, nil
}

// validBit reports whether bit, as the grammar captured it, names a bit of a
// byte; the empty string does not.
func validBit(bit string) bool {
	n, err := strconv.Atoi(bit)
	return err == nil && n < bitsPerByte
}
