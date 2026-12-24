package scenario

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"heracles/backend/schema"
)

// CheckBindings refuses a node's protocol binding with a role its protocol
// does not offer, a setting unknown to that role or a value its descriptor
// in protocols does not allow, and joins every fault found. A missing
// setting passes: a scenario may be saved unfinished.
func CheckBindings(nodes []schema.Node, protocols []schema.ProtocolType) error {
	var errs []error
	for _, n := range nodes {
		for i, b := range n.Protocols {
			for _, err := range bindingFaults(b, protocols) {
				errs = append(errs, fmt.Errorf("node %q: protocol binding %d: %w", n.Name, i, err))
			}
		}
	}
	return errors.Join(errs...)
}

// bindingProblems reports what CheckBindings refuses, for a scenario written
// by hand, and each setting a binding's role requires and leaves unset.
func bindingProblems(nodes []schema.Node, protocols []schema.ProtocolType) []Problem {
	var out []Problem
	for _, n := range nodes {
		for _, b := range n.Protocols {
			for _, err := range bindingFaults(b, protocols) {
				out = append(out, bindingProblem(CodeProtocolSettingInvalid, n.Name, "",
					fmt.Sprintf("Node %q: %s.", n.Name, err), "Correct the binding's settings."))
			}
			for _, f := range roleFields(b, protocols) {
				if f.Required && b.Config[f.Key] == "" {
					out = append(out, bindingProblem(CodeProtocolSettingMissing, n.Name, f.Key,
						fmt.Sprintf("Node %q: the %s %s binding has no %s.", n.Name, b.Protocol, b.Role, f.Key),
						fmt.Sprintf("Set %q in the binding.", f.Label)))
				}
			}
		}
	}
	return out
}

// bindingProblem builds a problem on node's field, fixed in its protocols.
func bindingProblem(code, node, field, message, remedy string) Problem {
	return Problem{
		Code:    code,
		Target:  ProblemTarget{Kind: TargetNode, Name: node, Field: field},
		Section: SectionProtocols,
		Message: message,
		Remedy:  remedy,
	}
}

// findProtocol returns the descriptor of protocol id, and whether there is
// one.
func findProtocol(id string, protocols []schema.ProtocolType) (schema.ProtocolType, bool) {
	i := slices.IndexFunc(protocols, func(p schema.ProtocolType) bool { return p.ID == id })
	if i < 0 {
		return schema.ProtocolType{}, false
	}
	return protocols[i], true
}

// roleFields returns the settings the binding's protocol offers its role.
func roleFields(b schema.ProtocolBinding, protocols []schema.ProtocolType) []schema.FieldSpec {
	p, _ := findProtocol(b.Protocol, protocols)
	var out []schema.FieldSpec
	for _, f := range p.Config {
		if len(f.Roles) == 0 || slices.Contains(f.Roles, b.Role) {
			out = append(out, f)
		}
	}
	return out
}

// bindingFaults returns what is wrong in the binding's role and settings, in
// key order; a protocol without a descriptor has nothing to be checked by.
func bindingFaults(b schema.ProtocolBinding, protocols []schema.ProtocolType) []error {
	p, ok := findProtocol(b.Protocol, protocols)
	if !ok {
		return nil
	}
	if !slices.ContainsFunc(p.Roles, func(r schema.ProtocolRole) bool { return r.ID == b.Role }) {
		return []error{fmt.Errorf("protocol %q has no role %q", b.Protocol, b.Role)}
	}
	fields := roleFields(b, protocols)
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(b.Config)) {
		i := slices.IndexFunc(fields, func(f schema.FieldSpec) bool { return f.Key == key })
		if i < 0 {
			errs = append(errs, fmt.Errorf("the %s %s has no setting %q", b.Protocol, b.Role, key))
			continue
		}
		if err := checkFieldValue(fields[i], b.Config[key]); err != nil {
			errs = append(errs, fmt.Errorf("%s %s %w", b.Protocol, key, err))
		}
	}
	return errs
}

// decimalInteger is an integer as the runner's int() and a person agree on
// it: no sign but a minus, no leading zero, no separator.
var decimalInteger = regexp.MustCompile(`^(0|-?[1-9][0-9]*)$`)

// checkFieldValue checks a setting's value against its field: the kind, the
// range, the options and the pattern. An empty value is an unset one. A
// secret's error never quotes it, and its placeholder passes.
func checkFieldValue(f schema.FieldSpec, value string) error {
	if value == "" || f.Secret && value == schema.RedactedSecret {
		return nil
	}
	switch f.Kind {
	case schema.FieldKindInteger, schema.FieldKindFloat:
		return checkFieldNumber(f, value)
	case schema.FieldKindBoolean:
		if value != "true" && value != "false" {
			return fmt.Errorf("%q must be true or false", value)
		}
	case schema.FieldKindEnum:
		options := make([]string, len(f.Options))
		for i, o := range f.Options {
			options[i] = o.Value
		}
		if !slices.Contains(options, value) {
			return fmt.Errorf("%q is unknown (want %s)", value, strings.Join(options, ", "))
		}
	}
	if f.Pattern == "" {
		return nil
	}
	pattern, err := regexp.Compile(f.Pattern)
	if err != nil {
		return fmt.Errorf("has an invalid pattern in its descriptor: %w", err)
	}
	switch {
	case pattern.MatchString(value):
		return nil
	case f.Secret:
		return errors.New("is malformed")
	}
	return fmt.Errorf("%q does not match %s", value, f.Pattern)
}

// checkFieldNumber checks an integer or float value and its range.
func checkFieldNumber(f schema.FieldSpec, value string) error {
	kind := "a number"
	if f.Kind == schema.FieldKindInteger {
		kind = "a whole number"
	}
	n, err := strconv.ParseFloat(value, 64)
	// Python's float() refuses the hex form Go reads
	wellFormed := err == nil && !math.IsInf(n, 0) && !math.IsNaN(n) && !strings.ContainsAny(value, "xX") &&
		(f.Kind != schema.FieldKindInteger || decimalInteger.MatchString(value))
	if wellFormed && (f.Min == nil || n >= *f.Min) && (f.Max == nil || n <= *f.Max) {
		return nil
	}
	switch {
	case f.Min != nil && f.Max != nil:
		return fmt.Errorf("%q must be %s from %.10g to %.10g", value, kind, *f.Min, *f.Max)
	case f.Min != nil:
		return fmt.Errorf("%q must be %s of at least %.10g", value, kind, *f.Min)
	}
	return fmt.Errorf("%q must be %s", value, kind)
}
