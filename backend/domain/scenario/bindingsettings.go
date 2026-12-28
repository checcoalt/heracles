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

// WithProtocolDefaults returns nodes with every setting their bindings leave unset or
// empty at the default its protocol's descriptor in protocols gives the role. The given
// nodes stay as they are.
func WithProtocolDefaults(nodes []schema.Node, protocols []schema.ProtocolType) []schema.Node {
	out := slices.Clone(nodes)
	for i := range out {
		out[i].Protocols = slices.Clone(out[i].Protocols)
		for j, b := range out[i].Protocols {
			config := map[string]string{}
			maps.Copy(config, b.Config)
			for _, f := range roleFields(findProtocol(b.Protocol, protocols), b.Role) {
				if config[f.Key] == "" && f.Default != "" {
					config[f.Key] = f.Default
				}
			}
			out[i].Protocols[j].Config = config
		}
	}
	return out
}

// bindingProblems reports what a node's protocol binding holds that its
// protocol's descriptor does not allow (bindingFaults), and each setting its role
// requires and leaves unset. The nodes carry their defaults (WithProtocolDefaults). A
// scenario is saved and imported with either.
func bindingProblems(nodes []schema.Node, protocols []schema.ProtocolType) []Problem {
	var out []Problem
	for _, n := range nodes {
		for _, b := range n.Protocols {
			for _, err := range bindingFaults(b, protocols) {
				out = append(out, bindingProblem(CodeProtocolSettingInvalid, n.Name, "",
					fmt.Sprintf("Node %q: %s.", n.Name, err), "Correct the binding's settings."))
			}
			for _, f := range roleFields(findProtocol(b.Protocol, protocols), b.Role) {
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

// findProtocol returns the descriptor of protocol id, empty for one that is
// not in protocols.
func findProtocol(id string, protocols []schema.ProtocolType) schema.ProtocolType {
	i := slices.IndexFunc(protocols, func(p schema.ProtocolType) bool { return p.ID == id })
	if i < 0 {
		return schema.ProtocolType{}
	}
	return protocols[i]
}

// roleFields returns the settings the protocol pt offers role.
func roleFields(pt schema.ProtocolType, role string) []schema.FieldSpec {
	var out []schema.FieldSpec
	for _, f := range pt.Config {
		if len(f.Roles) == 0 || slices.Contains(f.Roles, role) {
			out = append(out, f)
		}
	}
	return out
}

// bindingFaults returns what is wrong in the binding's role and settings, in
// key order, then between them; a protocol without a descriptor has no role.
func bindingFaults(b schema.ProtocolBinding, protocols []schema.ProtocolType) []error {
	pt := findProtocol(b.Protocol, protocols)
	if !slices.ContainsFunc(pt.Roles, func(r schema.ProtocolRole) bool { return r.ID == b.Role }) {
		return []error{fmt.Errorf("protocol %q has no role %q", b.Protocol, b.Role)}
	}
	fields := roleFields(pt, b.Role)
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
	if b.Protocol == EthernetIPProtocol {
		if err := checkEnipAssemblies(b.Config); err != nil {
			errs = append(errs, err)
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
	switch {
	case f.Pattern == nil || f.Pattern.MatchString(value):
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
