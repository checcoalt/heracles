package deployment

import (
	"bytes"
	"crypto/x509"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// testPKIConfig keeps keys small so the tests stay fast; the config's own
// validation enforces the profiles' 2048-bit floor.
var testPKIConfig = OpcuaPKIConfig{KeyBits: 1024, Validity: 24 * time.Hour}

// TestEnsureOpcuaPKIIssuesACAAndANodeCertificate checks the first issuance:
// a CA, and a node certificate it signed with the OPC UA key usages, both
// authentications, the application URI and the node name.
func TestEnsureOpcuaPKIIssuesACAAndANodeCertificate(t *testing.T) {
	src := t.TempDir()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	files, err := ensureNodePKI(src, "plc", testPKIConfig, now)
	if err != nil {
		t.Fatalf("ensureOpcuaPKI: %v", err)
	}
	ca, err := readCert(files.caCert)
	if err != nil || !ca.IsCA {
		t.Fatalf("ca = %v, %v; want a CA certificate", ca, err)
	}
	cert, err := readCert(files.cert)
	if err != nil {
		t.Fatalf("read node certificate: %v", err)
	}
	if err := cert.CheckSignatureFrom(ca); err != nil {
		t.Fatalf("node certificate not signed by the CA: %v", err)
	}
	if len(cert.URIs) != 1 || cert.URIs[0].String() != scenario.OpcuaApplicationURI("plc") {
		t.Fatalf("URIs = %v, want the application URI", cert.URIs)
	}
	if !slices.Equal(cert.DNSNames, []string{"plc"}) {
		t.Fatalf("DNSNames = %v, want [plc]", cert.DNSNames)
	}
	wantUsage := x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment | x509.KeyUsageKeyEncipherment | x509.KeyUsageDataEncipherment
	if cert.KeyUsage != wantUsage {
		t.Fatalf("KeyUsage = %v, want %v", cert.KeyUsage, wantUsage)
	}
	if !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageServerAuth) || !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageClientAuth) {
		t.Fatalf("ExtKeyUsage = %v, want server and client authentication", cert.ExtKeyUsage)
	}
	if !cert.NotBefore.Before(now) || !cert.NotAfter.Equal(now.Add(testPKIConfig.Validity)) {
		t.Fatalf("validity = %v..%v, want from before now to now+validity", cert.NotBefore, cert.NotAfter)
	}
	if _, err := readKey(files.key); err != nil {
		t.Fatalf("read node key: %v", err)
	}
	if filepath.Dir(files.cert) != filepath.Join(src, opcuaNodesDir) {
		t.Fatalf("certificate at %s, want under nodes/", files.cert)
	}
}

// TestEnsureOpcuaPKIReusesWhatExists checks a second deploy keeps the CA and
// the node's certificate byte for byte, and a second node shares the CA.
func TestEnsureOpcuaPKIReusesWhatExists(t *testing.T) {
	src := t.TempDir()
	first, err := ensureNodePKI(src, "plc", testPKIConfig, time.Now())
	if err != nil {
		t.Fatalf("ensureOpcuaPKI: %v", err)
	}
	before := readAll(t, first.caCert, first.cert, first.key)
	if _, err := ensureNodePKI(src, "plc", testPKIConfig, time.Now()); err != nil {
		t.Fatalf("ensureOpcuaPKI again: %v", err)
	}
	if after := readAll(t, first.caCert, first.cert, first.key); !bytes.Equal(before, after) {
		t.Fatal("a second deploy reissued the PKI")
	}
	hmi, err := ensureNodePKI(src, "hmi", testPKIConfig, time.Now())
	if err != nil {
		t.Fatalf("ensureOpcuaPKI hmi: %v", err)
	}
	ca, _ := readCert(hmi.caCert)
	cert, _ := readCert(hmi.cert)
	if err := cert.CheckSignatureFrom(ca); err != nil || hmi.caCert != first.caCert {
		t.Fatalf("second node not under the same CA: %v", err)
	}
}

// TestEnsureOpcuaPKIKeepsTheCAFromANodeOfItsName checks a node named "ca" gets
// its own certificate, and a CA such a node once overwrote is issued again.
func TestEnsureOpcuaPKIKeepsTheCAFromANodeOfItsName(t *testing.T) {
	dir := t.TempDir()
	files, err := ensureNodePKI(dir, "ca", testPKIConfig, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	checkCA := func() {
		t.Helper()
		ca, err := readCert(files.caCert)
		if err != nil || !ca.IsCA {
			t.Fatalf("the CA's file holds %+v, %v; want a CA", ca, err)
		}
		if cert, err := readCert(files.cert); err != nil || cert.CheckSignatureFrom(ca) != nil {
			t.Fatalf("node ca's certificate is not the CA's: %v", err)
		}
	}
	checkCA()
	for from, to := range map[string]string{files.cert: files.caCert, files.key: filepath.Join(dir, opcuaCAKey)} {
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ensureNodePKI(dir, "ca", testPKIConfig, time.Now()); err != nil {
		t.Fatal(err)
	}
	checkCA()
}

// TestEnsureOpcuaPKIReissuesUnderANewCA checks a node certificate that no
// longer chains to the CA (the CA was replaced) is issued again.
func TestEnsureOpcuaPKIReissuesUnderANewCA(t *testing.T) {
	src := t.TempDir()
	files, err := ensureNodePKI(src, "plc", testPKIConfig, time.Now())
	if err != nil {
		t.Fatalf("ensureOpcuaPKI: %v", err)
	}
	for _, f := range []string{files.caCert, filepath.Join(src, opcuaCAKey)} {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ensureNodePKI(src, "plc", testPKIConfig, time.Now()); err != nil {
		t.Fatalf("ensureOpcuaPKI: %v", err)
	}
	ca, _ := readCert(files.caCert)
	cert, _ := readCert(files.cert)
	if err := cert.CheckSignatureFrom(ca); err != nil {
		t.Fatalf("node certificate not reissued under the new CA: %v", err)
	}
}

// TestEnsureOpcuaPKIReissuesWhatCannotServe checks a certificate past its end and
// one whose key is missing are issued again, the CA's with what it signed, and
// that the CA's key is for its owner alone.
func TestEnsureOpcuaPKIReissuesWhatCannotServe(t *testing.T) {
	dir := t.TempDir()
	issued := time.Now().Add(-48 * time.Hour)
	files, err := ensureNodePKI(dir, "plc", testPKIConfig, issued)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ensureNodePKI(dir, "plc", testPKIConfig, time.Now()); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"ca": files.caCert, "node": files.cert} {
		if cert, err := readCert(path); err != nil || time.Now().After(cert.NotAfter) {
			t.Errorf("%s certificate ends at %v (%v), want one valid now", name, cert.NotAfter, err)
		}
	}
	if err := os.Remove(files.key); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureNodePKI(dir, "plc", testPKIConfig, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := readKey(files.key); err != nil {
		t.Errorf("the node's missing key was not issued again: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, opcuaCAKey)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("CA key = %v, %v; want it readable by its owner alone", info.Mode(), err)
	}
}

// TestEnsureOpcuaPKIRejectsACorruptCA checks an unreadable CA is reported,
// never silently replaced, which would orphan every issued certificate.
func TestEnsureOpcuaPKIRejectsACorruptCA(t *testing.T) {
	src := t.TempDir()
	if _, err := ensureNodePKI(src, "plc", testPKIConfig, time.Now()); err != nil {
		t.Fatalf("ensureOpcuaPKI: %v", err)
	}
	if err := os.WriteFile(filepath.Join(src, opcuaCAKey), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureNodePKI(src, "plc", testPKIConfig, time.Now()); err == nil || !strings.Contains(err.Error(), "opcua ca") {
		t.Fatalf("ensureOpcuaPKI error = %v, want the corrupt CA reported", err)
	}
}

// TestOpcuaPKIBindsMountsTheNodePKIAndTrustedCertificates checks a secured
// binding mounts the node's certificate, key and the CA once, plus each
// trusted certificate with its extension; a None binding mounts nothing, and
// a node whose PKI EnsureOpcuaPKI never issued fails.
func TestOpcuaPKIBindsMountsTheNodePKIAndTrustedCertificates(t *testing.T) {
	src := t.TempDir()
	pki := t.TempDir()
	err := EnsureOpcuaPKI(pki, []schema.Node{{Name: "plc", Protocols: []schema.ProtocolBinding{{Protocol: "opcua", Role: "server"}}}}, testPKIConfig, time.Now())
	if err != nil {
		t.Fatalf("EnsureOpcuaPKI: %v", err)
	}
	layout := Layout{SrcDir: src, PKIDir: pki}
	node := schema.Node{Name: "plc", Protocols: []schema.ProtocolBinding{
		{Protocol: "opcua", Role: "server", Config: map[string]string{"trusted": "devices/kepware.der, devices/s7.pem"}},
		{Protocol: "opcua", Role: "client", Config: map[string]string{"host": "hmi"}},
	}}
	binds, err := opcuaPKIBinds(node, layout)
	if err != nil {
		t.Fatalf("opcuaPKIBinds: %v", err)
	}
	want := []string{
		filepath.Join(pki, opcuaNodesDir, "plc.der") + ":" + opcuaCertMount + ":ro",
		filepath.Join(pki, opcuaNodesDir, "plc.key.pem") + ":" + opcuaKeyMount + ":ro",
		filepath.Join(pki, opcuaCACert) + ":" + opcuaTrustCAMount + ":ro",
		filepath.Join(src, "devices/kepware.der") + ":" + opcuaTrustMount + "/trusted-0-0.der:ro",
		filepath.Join(src, "devices/s7.pem") + ":" + opcuaTrustMount + "/trusted-0-1.pem:ro",
	}
	if !slices.Equal(binds, want) {
		t.Fatalf("binds = %v\nwant %v", binds, want)
	}
	insecure := schema.Node{Name: "hmi", Protocols: []schema.ProtocolBinding{
		{Protocol: "opcua", Role: "client", Config: map[string]string{"security_policy": "None"}},
	}}
	if binds, err := opcuaPKIBinds(insecure, layout); err != nil || len(binds) != 0 {
		t.Fatalf("None binding binds = %v, %v; want none", binds, err)
	}
	escaping := schema.Node{Name: "x", Protocols: []schema.ProtocolBinding{
		{Protocol: "opcua", Role: "client", Config: map[string]string{"trusted": "../outside.der"}},
	}}
	if _, err := opcuaPKIBinds(escaping, layout); err == nil {
		t.Fatal("a trusted certificate outside the scenario source was mounted")
	}
	unissued := schema.Node{Name: "late", Protocols: []schema.ProtocolBinding{{Protocol: "opcua", Role: "server"}}}
	if _, err := opcuaPKIBinds(unissued, layout); err == nil {
		t.Fatal("a node whose PKI was never issued was mounted")
	}
}

// TestResolveOpcuaConfig checks the runner's config: the application URI
// always, the mounted PKI paths only when secured, and never the authored
// "trusted" list.
func TestResolveOpcuaConfig(t *testing.T) {
	secured := resolveOpcuaConfig("plc", schema.ProtocolBinding{Protocol: "opcua", Role: "server", Config: map[string]string{"port": "4840", "trusted": "a.der"}})
	want := map[string]string{
		"port":            "4840",
		"application_uri": "urn:plc:opcua",
		"certificate":     opcuaCertMount,
		"private_key":     opcuaKeyMount,
		"trust_dir":       opcuaTrustMount,
	}
	if !maps.Equal(secured, want) {
		t.Fatalf("secured config = %v, want %v", secured, want)
	}
	plain := resolveOpcuaConfig("hmi", schema.ProtocolBinding{Protocol: "opcua", Role: "client", Config: map[string]string{"security_policy": "None"}})
	if !maps.Equal(plain, map[string]string{"security_policy": "None", "application_uri": "urn:hmi:opcua"}) {
		t.Fatalf("None config = %v", plain)
	}
}

// readAll concatenates the named files, failing the test on a read error.
func readAll(t *testing.T, paths ...string) []byte {
	t.Helper()
	var out []byte
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, data...)
	}
	return out
}

// TestEnsureOpcuaPKIIssuesOnlyForSecuredNodes checks the deploy-time entry
// point: a node with a secured binding gets its certificate, one with only
// None bindings or none at all gets nothing, and no other user of the host can
// reach a file of the PKI.
func TestEnsureOpcuaPKIIssuesOnlyForSecuredNodes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pki")
	nodes := []schema.Node{
		{Name: "plc", Protocols: []schema.ProtocolBinding{{Protocol: "opcua", Role: "server"}}},
		{Name: "hmi", Protocols: []schema.ProtocolBinding{{Protocol: "opcua", Role: "client", Config: map[string]string{"security_policy": "None"}}}},
		{Name: "pump", Protocols: []schema.ProtocolBinding{{Protocol: "modbus_tcp", Role: "server"}}},
	}
	if err := EnsureOpcuaPKI(dir, nodes, testPKIConfig, time.Now()); err != nil {
		t.Fatalf("EnsureOpcuaPKI: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, opcuaNodesDir))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"plc.der", "plc.key.pem"}; !slices.Equal(names, want) {
		t.Fatalf("node certificates = %v, want %v", names, want)
	}
	// The runner opens its key unprivileged, so the folder is what keeps others out
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("pki folder = %v, %v; want it for its owner alone", info.Mode(), err)
	}
}

// TestEnsureOpcuaPKIFailures checks the PKI fails, with its cause, when its
// directory cannot be created or a key cannot be generated.
func TestEnsureOpcuaPKIFailures(t *testing.T) {
	secured := []schema.Node{{Name: "plc", Protocols: []schema.ProtocolBinding{{Protocol: "opcua", Role: "server"}}}}
	blocked := filepath.Join(t.TempDir(), "pki")
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, dir string
		cfg       OpcuaPKIConfig
		wantErr   string
	}{
		{"pki path is a file", blocked, testPKIConfig, "create opcua pki directory"},
		{"key too small to generate", t.TempDir(), OpcuaPKIConfig{KeyBits: 256, Validity: time.Hour}, "generate opcua ca key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := EnsureOpcuaPKI(tc.dir, secured, tc.cfg, time.Now())
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("EnsureOpcuaPKI = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestEnsureOpcuaPKIRejectsAKeyOfAnotherKind checks a CA key that is not an
// RSA PKCS#8 key is reported, never replaced.
func TestEnsureOpcuaPKIRejectsAKeyOfAnotherKind(t *testing.T) {
	dir := t.TempDir()
	if _, err := ensureNodePKI(dir, "plc", testPKIConfig, time.Now()); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, opcuaCAKey)
	for name, content := range map[string]string{
		"no PEM block": "plain text",
		"not PKCS#8":   "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(keyPath, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := ensureNodePKI(dir, "plc", testPKIConfig, time.Now()); err == nil || !strings.Contains(err.Error(), "opcua ca") {
				t.Fatalf("ensureNodePKI = %v, want the CA key reported", err)
			}
		})
	}
}

// TestEnsureOpcuaPKIReissuesAKeyThatIsNotItsCertificates checks the CA and a node
// each get a new pair when the key beside the certificate is another's, and that a
// folder others could enter is closed to them.
func TestEnsureOpcuaPKIReissuesAKeyThatIsNotItsCertificates(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil { // #nosec G302 -- the open folder is the case.
		t.Fatal(err)
	}
	files, err := ensureNodePKI(dir, "plc", testPKIConfig, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("pki folder = %v, %v; want it for its owner alone", info.Mode(), err)
	}
	other, err := ensureNodePKI(t.TempDir(), "plc", testPKIConfig, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for certPath, keyPath := range map[string]string{files.cert: files.key, files.caCert: filepath.Join(dir, opcuaCAKey)} {
		if err := os.WriteFile(keyPath, readAll(t, other.key), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ensureNodePKI(dir, "plc", testPKIConfig, time.Now()); err != nil {
			t.Fatal(err)
		}
		cert, certErr := readCert(certPath)
		key, keyErr := readKey(keyPath)
		if certErr != nil || keyErr != nil || !key.PublicKey.Equal(cert.PublicKey) {
			t.Errorf("%s has a key that is not its own (%v, %v)", filepath.Base(certPath), certErr, keyErr)
		}
	}
}
