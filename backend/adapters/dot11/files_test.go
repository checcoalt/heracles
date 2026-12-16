package dot11

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateWorkPath accepts a single path element and refuses names
// that would escape the work dir.
func TestValidateWorkPath(t *testing.T) {
	if err := validateWorkPath("ap", "wlan0"); err != nil {
		t.Fatalf("valid = %v", err)
	}
	for _, bad := range [][2]string{{"", "wlan0"}, {"..", "wlan0"}, {"ap", "."}, {"a/b", "wlan0"}, {"ap", "w\x00"}} {
		if err := validateWorkPath(bad[0], bad[1]); err == nil {
			t.Errorf("validateWorkPath(%q, %q) = nil error", bad[0], bad[1])
		}
	}
}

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

// TestWriteMACACL writes the allow or deny list, nothing without one, and
// refuses an invalid address.
func TestWriteMACACL(t *testing.T) {
	dir := t.TempDir()
	files, err := writeMACACL(dir, HostapdConfig{MACAllowlist: []string{"02:00:00:00:00:01"}})
	if err != nil || files.accept != filepath.Join(dir, "hostapd.accept") || files.deny != "" {
		t.Fatalf("allowlist = %+v, %v", files, err)
	}
	files, err = writeMACACL(dir, HostapdConfig{MACDenylist: []string{"02:00:00:00:00:02"}})
	if err != nil || files.deny != filepath.Join(dir, "hostapd.deny") || files.accept != "" {
		t.Fatalf("denylist = %+v, %v", files, err)
	}
	if files, err := writeMACACL(dir, HostapdConfig{}); err != nil || files != (hostapdFiles{}) {
		t.Fatalf("no list = %+v, %v", files, err)
	}
	if _, err := writeMACACL(dir, HostapdConfig{MACAllowlist: []string{"bad"}}); err == nil {
		t.Fatal("invalid mac = nil error")
	}
}

// TestWriteEAPFiles writes client credentials for TLS and CA trust for all EAP methods.
func TestWriteEAPFiles(t *testing.T) {
	dir := t.TempDir()
	tls := Security{Mode: SecurityWPA2Enterprise, Enterprise: &EnterpriseSecurity{EAPMethod: EAPMethodTLS, ClientCert: "cert", ClientKey: "key", CACert: "ca"}}
	files, err := writeEAPFiles(dir, tls)
	if err != nil {
		t.Fatalf("writeEAPFiles: %v", err)
	}
	for path, want := range map[string]string{files.clientCert: "cert", files.clientKey: "key", files.caCert: "ca"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want %q", path, data, err, want)
		}
	}
	peap := Security{Mode: SecurityWPA2Enterprise, Enterprise: &EnterpriseSecurity{EAPMethod: EAPMethodPEAPMSCHAPv2}}
	for _, sec := range []Security{peap, {Mode: SecurityOpen}} {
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
// supplicant, no client key is written, and missing trust files fail closed.
func TestPasswordEAPServerTrust(t *testing.T) {
	for _, method := range []EAPMethod{EAPMethodPEAPMSCHAPv2, EAPMethodTTLSMSCHAPv2} {
		t.Run(string(method), func(t *testing.T) {
			sec := Security{Mode: SecurityWPA2Enterprise, Enterprise: &EnterpriseSecurity{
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
			conf, err := renderWpaSupplicantConf(StationConfig{SSID: "s", Security: sec}, files)
			if err != nil || !strings.Contains(conf, `ca_cert="`+files.caCert+`"`) {
				t.Fatalf("CA trust missing from supplicant: %v", err)
			}
			if _, err = renderWpaSupplicantConf(StationConfig{SSID: "s", Security: sec}, eapTLSFiles{}); err == nil {
				t.Fatal("configured CA must never be silently discarded")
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
