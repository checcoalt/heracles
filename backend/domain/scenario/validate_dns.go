package scenario

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"heracles/backend/schema"
)

// validate turns a raw dns block into a validated zone: hostnames, no
// duplicate (case-insensitive) name, well-formed targets; an empty zone is
// valid. Records are checked in name order, so the error is deterministic.
func (rd rawDNS) validate() (schema.DNSConfig, error) {
	seen := make(map[string]string, len(rd.Records))
	for _, name := range slices.Sorted(maps.Keys(rd.Records)) {
		target := rd.Records[name]
		if len(name) > maxHostnameLen || !hostnamePattern.MatchString(name) {
			return schema.DNSConfig{}, fmt.Errorf("record name %q is not a hostname", name)
		}
		if prev, dup := seen[strings.ToLower(name)]; dup {
			return schema.DNSConfig{}, fmt.Errorf("record names %q and %q are the same DNS name", prev, name)
		}
		seen[strings.ToLower(name)] = name
		if err := validateTargetSyntax(target); err != nil {
			return schema.DNSConfig{}, fmt.Errorf("record %q: %w", name, err)
		}
	}
	if len(rd.Records) == 0 {
		return schema.DNSConfig{}, nil
	}
	return schema.DNSConfig{Records: rd.Records}, nil
}
