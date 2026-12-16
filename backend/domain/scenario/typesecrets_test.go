package scenario

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// secretType is a type file with a secret-named and a plain env entry, a
// category and a package catalog.
const secretType = `image: img
category: control
env: [API_TOKEN=t0p, MODE=fast]
package_catalog: {categories: [{id: c, label: L, apt: [a]}]}
`

// TestSealTypeTakesSecretsOut checks a sealed type file holds the
// placeholder instead of its secret, keeps everything else, and reveals back
// to the original node.
func TestSealTypeTakesSecretsOut(t *testing.T) {
	sealed, secrets, err := SealType([]byte(secretType), "box", nil)
	if err != nil {
		t.Fatalf("SealType: %v", err)
	}
	if want := map[string]string{"Env[API_TOKEN#0]": "t0p"}; !reflect.DeepEqual(secrets, want) {
		t.Fatalf("secrets = %v, want %v", secrets, want)
	}
	body := string(sealed)
	for _, want := range []string{"API_TOKEN=" + schema.RedactedSecret, "MODE=fast", "category: control", "package_catalog"} {
		if !strings.Contains(body, want) {
			t.Fatalf("sealed type lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "t0p") {
		t.Fatalf("sealed type still holds the secret:\n%s", body)
	}
	revealed, err := RevealType(sealed, "box", secrets)
	if err != nil {
		t.Fatalf("RevealType: %v", err)
	}
	got, err := DecodeType(revealed, "box", "")
	if err != nil {
		t.Fatal(err)
	}
	want, err := DecodeType([]byte(secretType), "box", "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("revealed type = %+v, want %+v", got, want)
	}
}

// TestSealTypeLeavesBytesAlone checks a type file with nothing to take out,
// or nothing to put back, is returned byte for byte.
func TestSealTypeLeavesBytesAlone(t *testing.T) {
	plain := []byte("image: img # a comment\nenv: [MODE=fast]\n")
	sealed, secrets, err := SealType(plain, "box", nil)
	if err != nil || len(secrets) != 0 || !bytes.Equal(sealed, plain) {
		t.Fatalf("SealType = %q, %v, %v; want the input unchanged", sealed, secrets, err)
	}
	revealed, err := RevealType(plain, "box", map[string]string{"Env[API_TOKEN#0]": "t0p"})
	if err != nil || !bytes.Equal(revealed, plain) {
		t.Fatalf("RevealType = %q, %v; want the input unchanged", revealed, err)
	}
}

// TestSealTypeRefusesAnInvalidType checks a type file that does not decode
// is an error naming the type, for both directions.
func TestSealTypeRefusesAnInvalidType(t *testing.T) {
	bad := []byte("image: [\n")
	if _, _, err := SealType(bad, "box", nil); err == nil || !strings.Contains(err.Error(), `"box"`) {
		t.Fatalf("SealType = %v, want an error naming the type", err)
	}
	if _, err := RevealType(bad, "box", nil); err == nil || !strings.Contains(err.Error(), `"box"`) {
		t.Fatalf("RevealType = %v, want an error naming the type", err)
	}
}
