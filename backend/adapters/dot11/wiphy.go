package dot11

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/vishvananda/netlink/nl"
)

// Radio is one 802.11 radio as observed on the host.
type Radio struct {
	// Phy is the wiphy name, e.g. "phy3".
	Phy string
	// Index is the wiphy index, the radio's identity in nl80211: unlike its
	// interface's name, it does not change when the radio moves to another
	// namespace.
	Index uint32
	// Iface is the radio's first interface, empty when it has none.
	Iface string
	// MAC is the radio's permanent address.
	MAC string
}

// discoverRadios lists every wiphy under sysfs with its index, first
// interface and permanent MAC; an index or MAC that cannot be read is an
// error.
func discoverRadios(sysClassIEEE80211 fs.FS) ([]Radio, error) {
	entries, err := fs.ReadDir(sysClassIEEE80211, ".")
	if err != nil {
		return nil, fmt.Errorf("read sysfs ieee80211 class: %w", err)
	}
	var radios []Radio
	for _, e := range entries {
		phy := e.Name()
		mac, err := fs.ReadFile(sysClassIEEE80211, phy+"/macaddress")
		if err != nil {
			return nil, fmt.Errorf("read %s mac address: %w", phy, err)
		}
		rawIndex, err := fs.ReadFile(sysClassIEEE80211, phy+"/index")
		if err != nil {
			return nil, fmt.Errorf("read %s index: %w", phy, err)
		}
		index, err := strconv.ParseUint(strings.TrimSpace(string(rawIndex)), 10, 32)
		if err != nil {
			return nil, fmt.Errorf("parse %s index %q: %w", phy, rawIndex, err)
		}
		iface := ""
		if netEntries, err := fs.ReadDir(sysClassIEEE80211, phy+"/device/net"); err == nil && len(netEntries) > 0 {
			iface = netEntries[0].Name()
		}
		radios = append(radios, Radio{Phy: phy, Index: uint32(index), Iface: iface, MAC: strings.TrimSpace(string(mac))})
	}
	return radios, nil
}

// errModuleResident means the radio module is already loaded, so its radio
// count cannot be set.
var errModuleResident = errors.New("radio module is already loaded")

// checkModuleNotLoaded refuses a Load while HwsimModule is in the kernel:
// modprobe would keep the resident copy's radio count and exit 0.
func checkModuleNotLoaded(sysModule fs.FS) error {
	_, err := fs.Stat(sysModule, HwsimModule)
	switch {
	case err == nil:
		return fmt.Errorf("%w: %s (another tool, a boot-time autoload or an interrupted session loaded it); run 'sudo modprobe -r %s' and deploy again", errModuleResident, HwsimModule, HwsimModule)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("check whether %s is loaded: %w", HwsimModule, err)
	}
}

// pidFromNetns parses the PID out of a "/proc/<pid>/ns/net" path, the only
// form iw accepts for a namespace.
func pidFromNetns(path string) (int, error) {
	digits, okPrefix := strings.CutPrefix(path, "/proc/")
	digits, okSuffix := strings.CutSuffix(digits, "/ns/net")
	pid, err := strconv.Atoi(digits)
	if !okPrefix || !okSuffix || err != nil || pid <= 0 {
		return 0, fmt.Errorf("resolve pid from namespace %q: want /proc/<pid>/ns/net", path)
	}
	return pid, nil
}

// nl80211 ABI values (include/uapi/linux/nl80211.h) the interface lookup
// sends and reads.
const (
	// nl80211CmdGetInterface is NL80211_CMD_GET_INTERFACE.
	nl80211CmdGetInterface = 5
	// nl80211AttrWiphy is NL80211_ATTR_WIPHY, the wiphy index (u32).
	nl80211AttrWiphy = 1
	// nl80211AttrIfname is NL80211_ATTR_IFNAME, the netdev name (NUL-terminated).
	nl80211AttrIfname = 4
)

// errNoRadioIface reports a wiphy with no network interface in the
// namespace looked at (yet: the move may not be visible at once).
var errNoRadioIface = errors.New("no network interface of the radio is in the namespace")

// wiphyIfaceNames returns, from the payloads of an nl80211 GET_INTERFACE
// dump (each a generic netlink header followed by attributes), the netdev
// names of the interfaces that belong to wiphy. A wireless device with no
// netdev (a P2P device) carries no IFNAME and is skipped.
func wiphyIfaceNames(msgs [][]byte, wiphy uint32) ([]string, error) {
	var names []string
	for _, msg := range msgs {
		if len(msg) < nl.SizeofGenlmsg {
			return nil, fmt.Errorf("nl80211 interface message too short (%d bytes)", len(msg))
		}
		attrs, err := nl.ParseRouteAttr(msg[nl.SizeofGenlmsg:])
		if err != nil {
			return nil, fmt.Errorf("parse nl80211 interface message: %w", err)
		}
		var (
			name     string
			index    uint32
			hasIndex bool
		)
		for _, a := range attrs {
			switch a.Attr.Type & nl.NLA_TYPE_MASK {
			case nl80211AttrWiphy:
				if len(a.Value) < 4 {
					return nil, errors.New("nl80211 wiphy attribute too short")
				}
				index, hasIndex = binary.NativeEndian.Uint32(a.Value), true
			case nl80211AttrIfname:
				name = strings.TrimRight(string(a.Value), "\x00")
			}
		}
		if hasIndex && index == wiphy && name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// radioIface picks the one interface a moved radio carries. None means the
// move is not visible yet (errNoRadioIface); more than one is refused, since
// renaming a guess could rename the wrong device.
func radioIface(names []string, phy string) (string, error) {
	switch len(names) {
	case 0:
		return "", fmt.Errorf("%s: %w", phy, errNoRadioIface)
	case 1:
		return names[0], nil
	default:
		return "", fmt.Errorf("%s carries %d network interfaces (%s): cannot tell which one to rename", phy, len(names), strings.Join(names, ", "))
	}
}
