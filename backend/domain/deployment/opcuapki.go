package deployment

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"heracles/backend/domain/scenario"
	"heracles/backend/schema"
)

// OpcuaPKIConfig sizes the certificates of a scenario's OPC UA PKI
// (config.toml's deployment.opcua_key_bits and
// deployment.opcua_certificate_validity).
type OpcuaPKIConfig struct {
	// KeyBits is the RSA modulus of the CA and of every application
	// instance key; the Basic256Sha256 and Aes profiles take 2048 to 4096.
	KeyBits int
	// Validity is how long a newly issued certificate is valid.
	Validity time.Duration
}

// The scenario PKI's files, relative to its directory: the CA certificate and key,
// and one certificate and key per node in a folder of their own, so no node's name
// can be a CA file's. Certificates are DER, as OPC UA exchanges them; keys are PEM
// PKCS#8, named .pem, the extension by which asyncua tells a PEM key.
const (
	opcuaCACert   = "ca.der"
	opcuaCAKey    = "ca.key.pem"
	opcuaNodesDir = "nodes"
	opcuaCertExt  = ".der"
	opcuaKeyExt   = ".key.pem"
	// opcuaPKIDirPerm keeps every other user of the host out of the PKI.
	opcuaPKIDirPerm = 0o700
	// opcuaPKIFilePerm is world-readable: a node's key is mounted alone into its
	// container, where the runner opens it as an unprivileged user.
	opcuaPKIFilePerm = 0o644
	// opcuaCAKeyPerm is the owner's alone: no node ever mounts the CA's key.
	opcuaCAKeyPerm = 0o600
	// opcuaClockSkew backdates a new certificate, so a peer whose clock runs
	// slightly behind still finds it valid.
	opcuaClockSkew = time.Hour
	// opcuaSerialBits sizes a certificate's random serial number.
	opcuaSerialBits = 128
)

// Where the runner finds a secured binding's PKI inside its container.
const (
	opcuaCertMount     = "/heracles/pki/node.der"
	opcuaKeyMount      = "/heracles/pki/node.key.pem"
	opcuaTrustMount    = "/heracles/pki/trust"
	opcuaTrustCAMount  = opcuaTrustMount + "/ca.der"
	opcuaTrustedPrefix = opcuaTrustMount + "/trusted-"
)

// opcuaTrustedDesc names a certificate of a binding's "trusted" list in errors.
const opcuaTrustedDesc = "opcua trusted certificate"

// opcuaSecured reports whether a binding is an OPC UA binding with a
// security policy, the case that needs the node's certificate.
func opcuaSecured(b schema.ProtocolBinding) bool {
	return b.Protocol == scenario.OpcuaProtocol && scenario.OpcuaPolicy(b.Config) != scenario.OpcuaPolicyNone
}

// opcuaPKIFiles are a node's PKI files on the host.
type opcuaPKIFiles struct {
	caCert, cert, key string
}

// EnsureOpcuaPKI issues into dir whatever the scenario PKI behind the secured
// OPC UA bindings of nodes misses: the CA once per scenario, then a certificate
// per node with a secured binding, signed by it, with the node's application URI
// and name in its subject alternative name. A certificate whose key is missing
// or another's, that is not valid at now, or whose URI or issuer does not match is
// reissued. dir is the scenario's own and outlives its deploys, so the certificates
// stay the same from one to the next; the deploy mounts them from there
// (Layout.PKIDir).
func EnsureOpcuaPKI(dir string, nodes []schema.Node, cfg OpcuaPKIConfig, now time.Time) error {
	for _, node := range nodes {
		if !slices.ContainsFunc(node.Protocols, opcuaSecured) {
			continue
		}
		if _, err := ensureNodePKI(dir, node.Name, cfg, now); err != nil {
			return fmt.Errorf("node %q: %w", node.Name, err)
		}
	}
	return nil
}

// ensureNodePKI returns the paths of the CA's certificate and of node's
// certificate and key in dir, issuing whichever is missing or stale.
func ensureNodePKI(dir, node string, cfg OpcuaPKIConfig, now time.Time) (opcuaPKIFiles, error) {
	if err := os.MkdirAll(filepath.Join(dir, opcuaNodesDir), opcuaPKIDirPerm); err != nil {
		return opcuaPKIFiles{}, fmt.Errorf("create opcua pki directory: %w", err)
	}
	// One that was already there, put back by hand, may be open to others
	if err := os.Chmod(dir, opcuaPKIDirPerm); err != nil {
		return opcuaPKIFiles{}, fmt.Errorf("close opcua pki directory: %w", err)
	}
	files := nodePKIFiles(dir, node)
	ca, caKey, err := loadOrIssueCA(files.caCert, filepath.Join(dir, opcuaCAKey), cfg, now)
	if err != nil {
		return opcuaPKIFiles{}, err
	}
	uri := scenario.OpcuaApplicationURI(node)
	current, certErr := readCert(files.cert)
	key, keyErr := readKey(files.key)
	if certErr == nil && keyErr == nil && certFits(current, key, ca, uri, now) {
		return files, nil
	}
	if err := issueNodeCert(files, node, uri, ca, caKey, cfg, now); err != nil {
		return opcuaPKIFiles{}, err
	}
	return files, nil
}

// nodePKIFiles names the CA's certificate and node's certificate and key in dir.
func nodePKIFiles(dir, node string) opcuaPKIFiles {
	return opcuaPKIFiles{
		caCert: filepath.Join(dir, opcuaCACert),
		cert:   filepath.Join(dir, opcuaNodesDir, node+opcuaCertExt),
		key:    filepath.Join(dir, opcuaNodesDir, node+opcuaKeyExt),
	}
}

// loadOrIssueCA loads the scenario CA, or issues and writes a new one when
// either of its files is missing or the certificate is not a CA's valid at now for
// that key.
func loadOrIssueCA(certPath, keyPath string, cfg OpcuaPKIConfig, now time.Time) (*x509.Certificate, *rsa.PrivateKey, error) {
	cert, certErr := readCert(certPath)
	key, keyErr := readKey(keyPath)
	if certErr == nil && keyErr == nil && cert.IsCA && validAt(cert, now) && key.PublicKey.Equal(cert.PublicKey) {
		return cert, key, nil
	}
	// Only a missing file is reissued; an unreadable one is an error to report.
	for _, err := range []error{certErr, keyErr} {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("opcua ca: %w", err)
		}
	}
	key, err := rsa.GenerateKey(rand.Reader, cfg.KeyBits)
	if err != nil {
		return nil, nil, fmt.Errorf("generate opcua ca key: %w", err)
	}
	template, err := certTemplate("Scenario OPC UA CA", now, cfg.Validity)
	if err != nil {
		return nil, nil, err
	}
	template.IsCA = true
	template.BasicConstraintsValid = true
	template.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("issue opcua ca: %w", err)
	}
	if err := writePKIFiles(certPath, der, keyPath, key, opcuaCAKeyPerm); err != nil {
		return nil, nil, err
	}
	cert, err = x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, fmt.Errorf("parse opcua ca: %w", err)
	}
	return cert, key, nil
}

// issueNodeCert issues and writes node's application instance certificate
// and key, signed by the CA: both server and client authentication, the key
// usages OPC UA requires, and the application URI and node name as subject
// alternative names.
func issueNodeCert(files opcuaPKIFiles, node, uri string, ca *x509.Certificate, caKey *rsa.PrivateKey, cfg OpcuaPKIConfig, now time.Time) error {
	key, err := rsa.GenerateKey(rand.Reader, cfg.KeyBits)
	if err != nil {
		return fmt.Errorf("generate opcua key for %q: %w", node, err)
	}
	template, err := certTemplate(node, now, cfg.Validity)
	if err != nil {
		return err
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		return fmt.Errorf("opcua application uri %q: %w", uri, err)
	}
	template.URIs = []*url.URL{parsed}
	template.DNSNames = []string{node}
	template.BasicConstraintsValid = true
	template.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment |
		x509.KeyUsageKeyEncipherment | x509.KeyUsageDataEncipherment
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		return fmt.Errorf("issue opcua certificate for %q: %w", node, err)
	}
	return writePKIFiles(files.cert, der, files.key, key, opcuaPKIFilePerm)
}

// certTemplate returns a certificate template with a random serial, the
// common name, and a validity starting slightly before now.
func certTemplate(commonName string, now time.Time, validity time.Duration) (*x509.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), opcuaSerialBits))
	if err != nil {
		return nil, fmt.Errorf("opcua certificate serial: %w", err)
	}
	return &x509.Certificate{
		SerialNumber:       serial,
		Subject:            pkix.Name{CommonName: commonName},
		NotBefore:          now.Add(-opcuaClockSkew),
		NotAfter:           now.Add(validity),
		SignatureAlgorithm: x509.SHA256WithRSA,
	}, nil
}

// validAt reports whether now falls in cert's validity.
func validAt(cert *x509.Certificate, now time.Time) bool {
	return !now.Before(cert.NotBefore) && !now.After(cert.NotAfter)
}

// certFits reports whether a node certificate is key's, is valid at now, names uri
// and was signed by ca, so it need not be reissued.
func certFits(cert *x509.Certificate, key *rsa.PrivateKey, ca *x509.Certificate, uri string, now time.Time) bool {
	if !key.PublicKey.Equal(cert.PublicKey) || !validAt(cert, now) || cert.CheckSignatureFrom(ca) != nil {
		return false
	}
	return slices.ContainsFunc(cert.URIs, func(u *url.URL) bool { return u.String() == uri })
}

// readCert reads a DER certificate.
func readCert(path string) (*x509.Certificate, error) {
	der, err := os.ReadFile(path) // #nosec G304 -- a fixed name in the scenario's own pki directory.
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// readKey reads a PEM PKCS#8 RSA key.
func readKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- a fixed name in the scenario's own pki directory.
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("%s: no PEM block", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s: not an RSA key", path)
	}
	return key, nil
}

// writePKIFiles writes a DER certificate and its PEM PKCS#8 key, the key with
// mode keyPerm.
func writePKIFiles(certPath string, der []byte, keyPath string, key *rsa.PrivateKey, keyPerm os.FileMode) error {
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fmt.Errorf("encode opcua key: %w", err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), keyPerm); err != nil {
		return fmt.Errorf("write opcua key: %w", err)
	}
	if err := os.WriteFile(certPath, der, opcuaPKIFilePerm); err != nil {
		return fmt.Errorf("write opcua certificate: %w", err)
	}
	return nil
}

// opcuaPKIBinds returns, for a node with a secured OPC UA binding, the
// read-only bind mounts compileBindings pointed the runner at: the node's
// certificate and key and the scenario CA from layout.PKIDir (which
// EnsureOpcuaPKI filled), and each certificate a binding's "trusted" list
// adds to its trust store, from the scenario source.
func opcuaPKIBinds(node schema.Node, layout Layout) ([]string, error) {
	var binds []string
	mounted := false
	for i, b := range node.Protocols {
		if !opcuaSecured(b) {
			continue
		}
		if !mounted {
			files := nodePKIFiles(layout.PKIDir, node.Name)
			for _, f := range []string{files.cert, files.key, files.caCert} {
				if _, err := os.Stat(f); err != nil {
					return nil, fmt.Errorf("node %q: opcua pki: %w", node.Name, err)
				}
			}
			binds = append(binds,
				files.cert+":"+opcuaCertMount+":ro",
				files.key+":"+opcuaKeyMount+":ro",
				files.caCert+":"+opcuaTrustCAMount+":ro",
			)
			mounted = true
		}
		for j, rel := range scenario.OpcuaTrusted(b.Config) {
			host, err := resolveSrcPath(layout.SrcDir, rel, opcuaTrustedDesc)
			if err != nil {
				return nil, err
			}
			binds = append(binds, host+":"+opcuaTrustedMount(i, j, filepath.Ext(rel))+":ro")
		}
	}
	return binds, nil
}

// opcuaTrustedMount is where binding index's j-th "trusted" certificate sits
// in the trust store directory, keeping its extension (.der or .pem), by
// which the runner's trust store tells the encoding.
func opcuaTrustedMount(index, j int, ext string) string {
	return fmt.Sprintf("%s%d-%d%s", opcuaTrustedPrefix, index, j, ext)
}

// resolveOpcuaConfig rewrites a secured OPC UA binding's config for the
// runner: the mounted certificate, key and trust store, and the node's
// application URI, in place of the authored "trusted" list.
func resolveOpcuaConfig(nodeName string, b schema.ProtocolBinding) map[string]string {
	cfg := make(map[string]string, len(b.Config)+4)
	for k, v := range b.Config {
		if k != scenario.OpcuaConfigTrusted {
			cfg[k] = v
		}
	}
	cfg[scenario.OpcuaConfigApplicationURI] = scenario.OpcuaApplicationURI(nodeName)
	if !opcuaSecured(b) {
		return cfg
	}
	cfg[opcuaRunnerCertificate] = opcuaCertMount
	cfg[opcuaRunnerPrivateKey] = opcuaKeyMount
	cfg[opcuaRunnerTrustDir] = opcuaTrustMount
	return cfg
}

// The config keys runners/node-runner/src/runner/node.py's _opcua reads for
// the PKI, which an author never writes.
const (
	opcuaRunnerCertificate = "certificate"
	opcuaRunnerPrivateKey  = "private_key"
	opcuaRunnerTrustDir    = "trust_dir"
)
