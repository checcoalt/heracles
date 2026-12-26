package dot11

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestWriteWorkFile writes an owner-only file and returns its path.
func TestWriteWorkFile(t *testing.T) {
	dir := t.TempDir()
	path, err := writeWorkFile(dir, "hostapd.conf", "ssid=s\n")
	if err != nil {
		t.Fatalf("writeWorkFile: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("stat = %v, %v; want mode 0600", info, err)
	}
	if data, _ := os.ReadFile(path); string(data) != "ssid=s\n" {
		t.Fatalf("content = %q", data)
	}
}

// TestWriteWorkFileError reports a file that cannot be written.
func TestWriteWorkFileError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeWorkFile(filepath.Join(blocker, "sub"), "x", ""); err == nil {
		t.Fatal("writeWorkFile under a file = nil error")
	}
}

// TestWriteMACACL writes the allow or deny list, one address a
// line, and nothing without one.
func TestWriteMACACL(t *testing.T) {
	dir := t.TempDir()
	files, err := writeMACACL(dir, schema.Radio{MACAllowlist: []string{"02:00:00:00:00:01", "02:00:00:00:00:AB"}})
	if err != nil || files.accept != filepath.Join(dir, "hostapd.accept") || files.deny != "" {
		t.Fatalf("allowlist = %+v, %v", files, err)
	}
	if data, err := os.ReadFile(files.accept); err != nil || string(data) != "02:00:00:00:00:01\n02:00:00:00:00:AB\n" {
		t.Fatalf("allowlist file = %q, %v", data, err)
	}
	files, err = writeMACACL(dir, schema.Radio{MACDenylist: []string{"02:00:00:00:00:02"}})
	if err != nil || files.deny != filepath.Join(dir, "hostapd.deny") || files.accept != "" {
		t.Fatalf("denylist = %+v, %v", files, err)
	}
	if files, err := writeMACACL(dir, schema.Radio{}); err != nil || files != (hostapdFiles{}) {
		t.Fatalf("no list = %+v, %v", files, err)
	}
}

// TestWriteEAPFiles writes client credentials for TLS and CA trust for all EAP methods.
func TestWriteEAPFiles(t *testing.T) {
	dir := t.TempDir()
	tls := schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: &schema.EnterpriseSecurity{EAPMethod: schema.EAPMethodTLS, ClientCert: "cert", ClientKey: "key", CACert: "ca"}}
	files, err := writeEAPFiles(dir, tls)
	if err != nil {
		t.Fatalf("writeEAPFiles: %v", err)
	}
	for path, want := range map[string]string{files.clientCert: "cert", files.clientKey: "key", files.caCert: "ca"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", path, data, err, want)
		}
	}
	peap := schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: &schema.EnterpriseSecurity{EAPMethod: schema.EAPMethodPEAPMSCHAPv2}}
	for _, sec := range []schema.RadioSecurity{peap, {Mode: schema.SecurityOpen}} {
		if files, err := writeEAPFiles(dir, sec); err != nil || files != (eapTLSFiles{}) {
			t.Errorf("non-TLS %s = %+v, %v; want no files", sec.Mode, files, err)
		}
	}
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeEAPFiles(filepath.Join(blocker, "sub"), tls); err == nil {
		t.Fatal("unwritable dir = nil error")
	}
}

// TestPasswordEAPServerTrust covers PEAP and TTLS: the CA reaches the
// supplicant and no client key is written.
func TestPasswordEAPServerTrust(t *testing.T) {
	for _, method := range []schema.EAPMethod{schema.EAPMethodPEAPMSCHAPv2, schema.EAPMethodTTLSMSCHAPv2} {
		t.Run(string(method), func(t *testing.T) {
			sec := schema.RadioSecurity{Mode: schema.SecurityWPA2Enterprise, Enterprise: &schema.EnterpriseSecurity{
				EAPMethod: method, Identity: "operator", Password: "pw", CACert: "dedicated-ca",
			}}
			files, err := writeEAPFiles(t.TempDir(), sec)
			if err != nil {
				t.Fatal(err)
			}
			if files.clientCert != "" || files.clientKey != "" {
				t.Fatal("password EAP must not write client keys")
			}
			if content, err := os.ReadFile(files.caCert); err != nil || string(content) != "dedicated-ca" {
				t.Fatalf("CA trust was not written: %v", err)
			}
			conf := renderWpaSupplicantConf(schema.Radio{SSID: "s", Security: sec}, files)
			if !strings.Contains(conf, `ca_cert="`+files.caCert+`"`) {
				t.Fatalf("CA trust missing from supplicant:\n%s", conf)
			}
		})
	}
}

// TestLogTail quotes the last bytes of a log without control characters.
func TestLogTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.log")
	if err := os.WriteFile(path, []byte("early line\n\x1b[31mlate failure\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := logTail(path, 1024); got != "early line\n[31mlate failure" {
		t.Fatalf("logTail = %q", got)
	}
	if got := logTail(path, 13); got != "late failure" {
		t.Fatalf("logTail(13) = %q", got)
	}
	if got := logTail(filepath.Join(t.TempDir(), "missing"), 10); !strings.Contains(got, "unreadable") {
		t.Fatalf("missing log = %q", got)
	}
}
