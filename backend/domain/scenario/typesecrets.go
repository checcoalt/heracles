package scenario

import (
	"heracles/backend/schema"
)

// SealType returns type file data with every secret replaced by
// schema.RedactedSecret, and the values it took out by path within the type's
// node; keys names the secrets of protocol binding configs. A type with no
// clear secret is returned as it is; a sealed one is re-encoded, keeping its
// package catalog. A type that does not decode is an error.
func SealType(data []byte, id string, keys schema.SecretConfigKeys) ([]byte, map[string]string, error) {
	nt, err := DecodeType(data, id, "")
	if err != nil {
		return nil, nil, err
	}
	sealed, secrets, err := schema.ExtractSecrets(nt.Node, keys)
	if err != nil || len(secrets) == 0 {
		return data, nil, err
	}
	out, err := encodeTypeLike(data, sealed)
	return out, secrets, err
}

// RevealType returns type file data with each placeholder whose path has a
// value in secrets replaced by it. A type with nothing to fill is returned
// as it is. A type that does not decode is an error.
func RevealType(data []byte, id string, secrets map[string]string) ([]byte, error) {
	nt, err := DecodeType(data, id, "")
	if err != nil {
		return nil, err
	}
	if schema.FillSecrets(&nt.Node, secrets) == 0 {
		return data, nil
	}
	return encodeTypeLike(data, nt.Node)
}

// encodeTypeLike encodes n as a type body carrying the package catalog of
// the type file it was decoded from.
func encodeTypeLike(original []byte, n schema.Node) ([]byte, error) {
	body, err := EncodeType(n)
	if err != nil {
		return nil, err
	}
	return KeepCatalog(original, body)
}
