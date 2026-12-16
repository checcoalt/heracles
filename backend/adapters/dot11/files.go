package dot11

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// validateWorkPath refuses a node or interface name that is not a single
// path element, so the daemon's work dir stays under the client's.
func validateWorkPath(node, iface string) error {
	for _, part := range []string{node, iface} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\x00") {
			return fmt.Errorf("work dir component %q is not a single path element", part)
		}
	}
	return nil
}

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
func writeMACACL(dir string, cfg HostapdConfig) (hostapdFiles, error) {
	var files hostapdFiles
	var err error
	switch {
	case len(cfg.MACAllowlist) > 0:
		files.accept, err = writeMACList(dir, "hostapd.accept", cfg.MACAllowlist)
	case len(cfg.MACDenylist) > 0:
		files.deny, err = writeMACList(dir, "hostapd.deny", cfg.MACDenylist)
	}
	return files, err
}

// writeMACList renders macs and writes them to dir/name.
func writeMACList(dir, name string, macs []string) (string, error) {
	rendered, err := renderMACList(macs)
	if err != nil {
		return "", err
	}
	return writeWorkFile(dir, name, rendered)
}

// writeEAPFiles writes the CA certificate of any EAP method and the client
// certificate and key of EAP-TLS, files wpa_supplicant reads only by path.
func writeEAPFiles(dir string, sec Security) (eapTLSFiles, error) {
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
	if ent.EAPMethod != EAPMethodTLS {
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

// removeWorkDir deletes a daemon's work dir, then its node directory if no
// other radio's dir is left in it.
func removeWorkDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(dir))
	return nil
}
