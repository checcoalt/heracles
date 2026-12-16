package dot11

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/vishvananda/netlink/nl"
)

// ifaceMsg is one nl80211 GET_INTERFACE reply payload: the generic netlink
// header, then the wiphy index and, unless name is empty, the netdev name.
func ifaceMsg(wiphy uint32, name string) []byte {
	msg := (&nl.Genlmsg{Command: nl80211CmdGetInterface}).Serialize()
	msg = append(msg, nl.NewRtAttr(nl80211AttrWiphy, nl.Uint32Attr(wiphy)).Serialize()...)
	if name != "" {
		msg = append(msg, nl.NewRtAttr(nl80211AttrIfname, nl.ZeroTerminated(name)).Serialize()...)
	}
	return msg
}

// TestWiphyIfaceNamesFindsTheRadioByIndex reproduces the collision the
// lookup exists for: the namespace already holds a simulated radio named
// wlan0 (wiphy 3), and the moved real radio (wiphy 0) was renamed wlan1 by
// the kernel. The real radio is found by its index, never by its host name.
func TestWiphyIfaceNamesFindsTheRadioByIndex(t *testing.T) {
	msgs := [][]byte{ifaceMsg(3, "wlan0"), ifaceMsg(0, "wlan1"), ifaceMsg(5, "wlan2")}
	names, err := wiphyIfaceNames(msgs, 0)
	if err != nil || !slices.Equal(names, []string{"wlan1"}) {
		t.Fatalf("wiphyIfaceNames = %v, %v; want [wlan1]", names, err)
	}
	name, err := radioIface(names, "phy0")
	if err != nil || name != "wlan1" {
		t.Fatalf("radioIface = %q, %v; want wlan1", name, err)
	}
}

// TestWiphyIfaceNamesSkipsNetdevlessDevices checks a wireless device with no
// netdev (a P2P device carries no IFNAME) is not a candidate.
func TestWiphyIfaceNamesSkipsNetdevlessDevices(t *testing.T) {
	names, err := wiphyIfaceNames([][]byte{ifaceMsg(0, ""), ifaceMsg(0, "wlan4")}, 0)
	if err != nil || !slices.Equal(names, []string{"wlan4"}) {
		t.Fatalf("wiphyIfaceNames = %v, %v; want [wlan4]", names, err)
	}
}

// TestWiphyIfaceNamesRejectsMalformedMessages refuses a truncated payload,
// an unparsable attribute list and a short wiphy attribute.
func TestWiphyIfaceNamesRejectsMalformedMessages(t *testing.T) {
	shortWiphy := append((&nl.Genlmsg{}).Serialize(), nl.NewRtAttr(nl80211AttrWiphy, []byte{1, 2}).Serialize()...)
	badAttrs := append((&nl.Genlmsg{}).Serialize(), 0x10, 0x00, 0x01, 0x00) // an attribute claiming 16 bytes in 4
	for name, msg := range map[string][]byte{
		"truncated":   {1, 2},
		"bad attrs":   badAttrs,
		"short wiphy": shortWiphy,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := wiphyIfaceNames([][]byte{msg}, 0); err == nil {
				t.Fatal("wiphyIfaceNames accepted a malformed message")
			}
		})
	}
}

// TestRadioIfaceNeedsExactlyOne checks no interface is the retryable
// not-yet-visible error, and several are refused rather than guessed at.
func TestRadioIfaceNeedsExactlyOne(t *testing.T) {
	if _, err := radioIface(nil, "phy0"); !errors.Is(err, errNoRadioIface) || !strings.Contains(err.Error(), "phy0") {
		t.Fatalf("radioIface(none) = %v, want errNoRadioIface naming phy0", err)
	}
	if _, err := radioIface([]string{"wlan1", "wlan9"}, "phy0"); err == nil || errors.Is(err, errNoRadioIface) || !strings.Contains(err.Error(), "wlan1, wlan9") {
		t.Fatalf("radioIface(two) = %v, want an ambiguity error naming both", err)
	}
}

// TestCheckModuleNotLoaded allows a Load only while the module is absent and
// reports a sysfs read failure instead of taking it as absence.
func TestCheckModuleNotLoaded(t *testing.T) {
	if err := checkModuleNotLoaded(fstest.MapFS{"vcan/refcnt": {Data: []byte("0\n")}}, "mac80211_hwsim"); err != nil {
		t.Fatalf("absent module = %v, want nil", err)
	}
	resident := fstest.MapFS{"mac80211_hwsim/parameters/radios": {Data: []byte("2\n")}}
	err := checkModuleNotLoaded(resident, "mac80211_hwsim")
	if !errors.Is(err, errModuleResident) || !strings.Contains(err.Error(), "modprobe -r mac80211_hwsim") {
		t.Fatalf("resident module = %v, want errModuleResident naming the module", err)
	}
	if err := checkModuleNotLoaded(errFS{}, "mac80211_hwsim"); err == nil || errors.Is(err, errModuleResident) {
		t.Fatalf("unreadable sysfs = %v, want a read error", err)
	}
}

// errFS is an fs.FS whose every Open fails, standing in for an unreadable
// sysfs.
type errFS struct{}

// Open fails every lookup with a permission error.
func (errFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
}

// TestDiscoverRadios lists each wiphy with its first interface and MAC.
func TestDiscoverRadios(t *testing.T) {
	sysfs := fstest.MapFS{
		"phy0/macaddress":       {Data: []byte("02:00:00:00:00:00\n")},
		"phy0/index":            {Data: []byte("0\n")},
		"phy0/device/net/wlan0": {Data: []byte{}},
		"phy7/macaddress":       {Data: []byte("02:00:00:00:01:00\n")},
		"phy7/index":            {Data: []byte("7\n")},
	}
	radios, err := discoverRadios(sysfs)
	if err != nil {
		t.Fatalf("discoverRadios: %v", err)
	}
	want := []Radio{{Phy: "phy0", Index: 0, Iface: "wlan0", MAC: "02:00:00:00:00:00"}, {Phy: "phy7", Index: 7, MAC: "02:00:00:00:01:00"}}
	if len(radios) != 2 || radios[0] != want[0] || radios[1] != want[1] {
		t.Fatalf("radios = %+v, want %+v", radios, want)
	}
}

// TestDiscoverRadiosEmpty reports no radios for an empty sysfs class.
func TestDiscoverRadiosEmpty(t *testing.T) {
	radios, err := discoverRadios(fstest.MapFS{})
	if err != nil || len(radios) != 0 {
		t.Fatalf("discoverRadios = %+v, %v; want none", radios, err)
	}
}

// TestDiscoverRadiosErrors surfaces an unreadable class directory and an
// unreadable MAC instead of reporting fewer radios.
func TestDiscoverRadiosErrors(t *testing.T) {
	if _, err := discoverRadios(errFS{}); err == nil {
		t.Fatal("unreadable class = nil error")
	}
	noMAC := fstest.MapFS{"phy0/device/net/wlan0": {Data: []byte{}}, "phy0/index": {Data: []byte("0")}}
	if _, err := discoverRadios(noMAC); err == nil || !strings.Contains(err.Error(), "phy0") {
		t.Fatalf("missing mac = %v, want an error naming phy0", err)
	}
	noIndex := fstest.MapFS{"phy0/macaddress": {Data: []byte("02:00:00:00:00:00")}}
	if _, err := discoverRadios(noIndex); err == nil || !strings.Contains(err.Error(), "phy0 index") {
		t.Fatalf("missing index = %v, want an error naming phy0's index", err)
	}
	badIndex := fstest.MapFS{"phy0/macaddress": {Data: []byte("02:00:00:00:00:00")}, "phy0/index": {Data: []byte("x")}}
	if _, err := discoverRadios(badIndex); err == nil || !strings.Contains(err.Error(), "parse phy0 index") {
		t.Fatalf("bad index = %v, want a parse error naming phy0", err)
	}
}

// TestPidFromNetns parses only the exact /proc/<pid>/ns/net form.
func TestPidFromNetns(t *testing.T) {
	pid, err := pidFromNetns("/proc/4242/ns/net")
	if err != nil || pid != 4242 {
		t.Fatalf("pidFromNetns = %d, %v; want 4242", pid, err)
	}
	for _, path := range []string{"", "/proc/net", "/proc/abc/ns/net", "/proc/1/ns/netX", "/proc/0/ns/net", "/proc/-3/ns/net", "x/proc/1/ns/net"} {
		if _, err := pidFromNetns(path); err == nil {
			t.Errorf("pidFromNetns(%q) = nil error", path)
		}
	}
}
