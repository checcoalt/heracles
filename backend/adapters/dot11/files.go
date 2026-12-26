package dot11

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"heracles/backend/schema"
)

// writeWorkFile writes content to dir/name with owner-only permissions and
// returns the file's path; dir must exist.
func writeWorkFile(dir, name, content string) (string, error) {
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return "", fmt.Errorf("write %s: %w", name, err)
	}
	return path, nil
}

// writeMACACL writes the AP's MAC allow or deny list to its own file, since
// hostapd has no inline ACL directive.
func writeMACACL(dir string, r schema.Radio) (hostapdFiles, error) {
	var files hostapdFiles
	var err error
	switch {
	case len(r.MACAllowlist) > 0:
		files.accept, err = writeMACList(dir, "hostapd.accept", r.MACAllowlist)
	case len(r.MACDenylist) > 0:
		files.deny, err = writeMACList(dir, "hostapd.deny", r.MACDenylist)
	}
	return files, err
}

// writeMACList writes macs to dir/name, one per line as hostapd reads them.
func writeMACList(dir, name string, macs []string) (string, error) {
	return writeWorkFile(dir, name, strings.Join(macs, "\n")+"\n")
}

// writeEAPFiles writes the CA certificate of any EAP method and the client
// certificate and key of EAP-TLS, files wpa_supplicant reads only by path.
func writeEAPFiles(dir string, sec schema.RadioSecurity) (eapTLSFiles, error) {
	ent := sec.Enterprise
	if ent == nil {
		return eapTLSFiles{}, nil
	}
	var files eapTLSFiles
	var err error
	if ent.CACert != "" {
		if files.caCert, err = writeWorkFile(dir, "ca.pem", ent.CACert); err != nil {
			return eapTLSFiles{}, err
		}
	}
	if ent.EAPMethod != schema.EAPMethodTLS {
		return files, nil
	}
	if files.clientCert, err = writeWorkFile(dir, "client.pem", ent.ClientCert); err != nil {
		return eapTLSFiles{}, err
	}
	if files.clientKey, err = writeWorkFile(dir, "client-key.pem", ent.ClientKey); err != nil {
		return eapTLSFiles{}, err
	}
	return files, nil
}

// logTail returns at most n trailing bytes of the file at path with
// non-printable runes but newlines dropped, or a note when it cannot be read.
func logTail(path string, n int) string {
	f, err := os.Open(path) // #nosec G304 -- framework-built path under the work dir
	if err != nil {
		return fmt.Sprintf("(log unreadable: %v)", err)
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err == nil && info.Size() > int64(n) {
		if _, err := f.Seek(info.Size()-int64(n), io.SeekStart); err != nil {
			return fmt.Sprintf("(log unreadable: %v)", err)
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(n)))
	if err != nil {
		return fmt.Sprintf("(log unreadable: %v)", err)
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || unicode.IsPrint(r) {
			return r
		}
		return -1
	}, string(data)))
}
