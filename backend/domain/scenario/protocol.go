package scenario

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"heracles/backend/schema"
)

// protocolMeta describes a protocol for binding validation: the roles it
// offers and how a signal address is written. It is not the wire codec.
type protocolMeta struct {
	// roles is the set of role ids the protocol offers.
	roles map[string]bool
	// parseAddress checks a single signal address's syntax for this protocol.
	parseAddress func(string) error
	// feeds reports whether a binding in role writes the point at a valid
	// address into the node's data table.
	feeds func(role, addr string) bool
	// checkBinding, when set, checks the binding as a whole (config values,
	// the signal layout, what its role may map) once every address has parsed.
	checkBinding func(role string, config, signals map[string]string) error
}

// CanopenProtocol is the canopen protocol id, with its two roles and the
// config keys naming the bus it taps and (master only) the peer it polls.
// Exported so domain/deployment resolves the same key spelling.
const (
	CanopenProtocol     = "canopen"
	CanopenRoleMaster   = "master"
	CanopenRoleSlave    = "slave"
	CanopenConfigBus    = "bus"
	CanopenConfigTarget = "target"
)

// GooseProtocol and GooseIcdProtocol are the GOOSE protocol ids;
// GooseIcdConfigModel is the config key naming a publisher's model asset,
// which domain/deployment rewrites into its mounted path.
const (
	GooseProtocol       = "goose"
	GooseIcdProtocol    = "goose_icd"
	GooseIcdConfigModel = "model_config"
)

// ModbusConfigRegisterMap is a Modbus server binding's config key asking for
// a device's own register map instead of explicit signals, and
// ModbusRegisterMapOpenPLC its one value: OpenPLC's native map, which the
// runner's OpenPLC bridge derives from the node's io map.
const (
	ModbusConfigRegisterMap  = "register_map"
	ModbusRegisterMapOpenPLC = "openplc"
)

// OPC UA security: the protocol id, the config keys an author sets, and
// their values, mirroring the runner's protocols/opcua.py. The scenario PKI
// domain/deployment issues stands behind every policy but None.
const (
	OpcuaProtocol             = "opcua"
	OpcuaConfigSecurityPolicy = "security_policy"
	OpcuaConfigSecurityMode   = "security_mode"
	OpcuaConfigAllowNone      = "allow_none"
	OpcuaConfigAutoAccept     = "auto_accept"
	OpcuaConfigUsers          = "users"
	OpcuaConfigUsername       = "username"
	OpcuaConfigPassword       = "password"
	OpcuaConfigTrusted        = "trusted"
	// OpcuaConfigApplicationURI is set by domain/deployment, never authored.
	OpcuaConfigApplicationURI = "application_uri"
	OpcuaPolicyNone           = "None"
	// OpcuaDefaultPolicy is the policy of a binding that names none: secure,
	// as Kepware, Ignition and hardened S7 servers ship.
	OpcuaDefaultPolicy = "Basic256Sha256"
)

// opcuaPolicies and opcuaModes are the security policies and message
// security modes a binding may name.
var (
	opcuaPolicies = map[string]bool{
		OpcuaPolicyNone: true, "Basic256Sha256": true, "Aes128_Sha256_RsaOaep": true, "Aes256_Sha256_RsaPss": true,
	}
	opcuaModes = map[string]bool{"Sign": true, "SignAndEncrypt": true}
)

// OpcuaPolicy returns the security policy an OPC UA binding's config names,
// OpcuaDefaultPolicy when it names none.
func OpcuaPolicy(config map[string]string) string {
	if policy := config[OpcuaConfigSecurityPolicy]; policy != "" {
		return policy
	}
	return OpcuaDefaultPolicy
}

// OpcuaApplicationURI is a node's OPC UA application URI, the URI its
// certificate names and its client or server announces.
func OpcuaApplicationURI(node string) string {
	return "urn:" + node + ":opcua"
}

// OpcuaTrusted returns the scenario-relative certificates an OPC UA
// binding's "trusted" list adds to its trust store, beside the scenario CA:
// a real device's certificate, for hardware in the loop.
func OpcuaTrusted(config map[string]string) []string {
	var out []string
	for _, rel := range strings.Split(config[OpcuaConfigTrusted], ",") {
		if rel = strings.TrimSpace(rel); rel != "" {
			out = append(out, rel)
		}
	}
	return out
}

// checkOpcuaBinding checks an OPC UA binding's security config: a known
// policy and mode, boolean switches, "name:password" users without
// duplicates, a username only with a password, and trusted certificates
// that are .der or .pem files.
func checkOpcuaBinding(_ string, config, _ map[string]string) error {
	if policy := OpcuaPolicy(config); !opcuaPolicies[policy] {
		return fmt.Errorf("opcua %s %q is unknown (want None, Basic256Sha256, Aes128_Sha256_RsaOaep, Aes256_Sha256_RsaPss)", OpcuaConfigSecurityPolicy, policy)
	}
	if mode := config[OpcuaConfigSecurityMode]; mode != "" && !opcuaModes[mode] {
		return fmt.Errorf("opcua %s %q is unknown (want Sign, SignAndEncrypt)", OpcuaConfigSecurityMode, mode)
	}
	for _, key := range []string{OpcuaConfigAllowNone, OpcuaConfigAutoAccept} {
		if v := config[key]; v != "" && v != "true" && v != "false" {
			return fmt.Errorf("opcua %s %q must be true or false", key, v)
		}
	}
	if err := checkUserList(config[OpcuaConfigUsers]); err != nil {
		return fmt.Errorf("opcua %w", err)
	}
	if (config[OpcuaConfigUsername] == "") != (config[OpcuaConfigPassword] == "") {
		return fmt.Errorf("opcua %s and %s go together", OpcuaConfigUsername, OpcuaConfigPassword)
	}
	for _, rel := range OpcuaTrusted(config) {
		if ext := strings.ToLower(filepath.Ext(rel)); ext != ".der" && ext != ".pem" {
			return fmt.Errorf("opcua trusted certificate %q must be a .der or .pem file", rel)
		}
	}
	return nil
}

// checkUserList checks a server's "name:password" user list, comma
// separated: each entry has both parts and each name appears once. The
// placeholder stands for a list kept in local metadata. An error never
// quotes an entry, which may hold a password.
func checkUserList(users string) error {
	if users == schema.RedactedSecret {
		return nil
	}
	seen := map[string]bool{}
	for i, entry := range strings.Split(users, ",") {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		name, password, ok := strings.Cut(entry, ":")
		if !ok || name == "" || password == "" {
			return fmt.Errorf("users entry %d must be name:password", i)
		}
		if seen[name] {
			return fmt.Errorf("user %q is listed twice", name)
		}
		seen[name] = true
	}
	return nil
}

// knownProtocols maps each protocol id a binding may reference to its meta.
var knownProtocols = map[string]protocolMeta{
	"modbus_tcp": {
		roles:        map[string]bool{"client": true, "server": true},
		parseAddress: parseModbusAddress,
		feeds:        modbusFeeds,
		checkBinding: checkModbusBinding,
	},
	"ethernet_ip": {
		roles:        map[string]bool{"client": true, "server": true},
		parseAddress: parseTagAddress,
		feeds:        directionFeeds("server"),
		checkBinding: checkEnipBinding,
	},
	CanopenProtocol: {
		roles:        map[string]bool{CanopenRoleMaster: true, CanopenRoleSlave: true},
		parseAddress: parseCanopenAddress,
		feeds:        directionFeeds(CanopenRoleSlave),
	},
	OpcuaProtocol: {
		roles:        map[string]bool{"client": true, "server": true},
		parseAddress: parseOpcuaAddress,
		feeds:        directionFeeds("server"),
		checkBinding: checkOpcuaBinding,
	},
	GooseProtocol: {
		roles:        map[string]bool{"publisher": true, "subscriber": true},
		parseAddress: parseGooseAddress,
		feeds:        subscriberFeeds,
		checkBinding: checkGooseBinding,
	},
	GooseIcdProtocol: {
		roles:        map[string]bool{"publisher": true, "subscriber": true},
		parseAddress: parseGooseIcdAddress,
		feeds:        subscriberFeeds,
		checkBinding: checkGooseIcdBinding,
	},
	MmsProtocol: {
		roles:        map[string]bool{MmsRoleClient: true},
		parseAddress: parseMmsAddress,
		feeds:        mmsFeeds,
	},
	Dnp3Protocol: {
		roles:        map[string]bool{Dnp3RoleOutstation: true, Dnp3RoleMaster: true},
		parseAddress: parseDnp3Address,
		feeds:        dnp3Feeds,
		checkBinding: checkDnp3Binding,
	},
	MqttProtocol: {
		roles:        map[string]bool{MqttRoleBroker: true, MqttRoleClient: true},
		parseAddress: parseMqttAddress,
		feeds:        mqttFeeds,
		checkBinding: checkMqttBinding,
	},
}

// modbusSpaces is the set of Modbus address spaces: holding register, input
// register, coil, discrete input.
var modbusSpaces = map[string]bool{"hr": true, "ir": true, "coil": true, "di": true}

// modbusReadOnlySpaces are the spaces with no write function code on the wire,
// so they can never be an "output".
var modbusReadOnlySpaces = map[string]bool{"ir": true, "di": true}

// signalDirections is the set of flow directions a signal address may carry as
// a qualifier: "input" (backend -> wire) or "output" (wire -> backend).
var signalDirections = map[string]bool{"input": true, "output": true}

// qualifierTypes is every value type a protocol's address may name as a
// trailing qualifier, lowercase: the CIP atomic types of an EtherNet/IP tag
// and the OPC UA built-in types.
var qualifierTypes = func() map[string]bool {
	types := map[string]bool{}
	for typ := range cipTypes {
		types[typ] = true
	}
	for typ := range opcuaTypes {
		types[typ] = true
	}
	return types
}()

// peelQualifiers splits addr into its head and the type and direction its
// trailing ":"-separated qualifiers name (case-insensitive), mirroring the
// runner's base.parse_qualifiers; the head keeps its own colons. An omitted
// qualifier comes back empty; a kind given twice is an error.
func peelQualifiers(addr string, types map[string]bool) (head, direction string, err error) {
	var typ string
	segments := strings.Split(addr, ":")
	// Stop at the first segment from the right that is no qualifier: it belongs to the head
	for len(segments) > 1 {
		lowered := strings.ToLower(segments[len(segments)-1])
		var kind string
		var slot *string
		switch {
		case types[lowered]:
			kind, slot = "type", &typ
		case signalDirections[lowered]:
			kind, slot = "direction", &direction
		default:
			return strings.Join(segments, ":"), direction, nil
		}
		if *slot != "" {
			return "", direction, fmt.Errorf("sets the %s more than once", kind)
		}
		*slot = lowered
		segments = segments[:len(segments)-1]
	}
	return segments[0], direction, nil
}

// addressDirection returns the direction an address's trailing qualifiers
// name, "input" when none does.
func addressDirection(addr string) string {
	if _, direction, _ := peelQualifiers(addr, qualifierTypes); direction != "" {
		return direction
	}
	return "input"
}

// directionFeeds is the feeds rule of a request/response protocol: the
// serving role (server or slave) writes the points a peer sends it, its
// "output" points; the polling role writes what it reads, its "input" ones.
func directionFeeds(servingRole string) func(role, addr string) bool {
	return func(role, addr string) bool {
		output := addressDirection(addr) == "output"
		return output == (role == servingRole)
	}
}

// subscriberFeeds is the feeds rule of a publish/subscribe protocol, where
// the role alone sets the direction: a subscriber writes every point.
func subscriberFeeds(role, _ string) bool {
	return role == "subscriber"
}

// protocolFed returns, for each signal one of n's protocol bindings writes
// into its data table, the protocol writing it.
func protocolFed(n schema.Node) map[string]string {
	fed := make(map[string]string)
	for _, b := range n.Protocols {
		meta, ok := knownProtocols[b.Protocol]
		if !ok {
			continue
		}
		for name, addr := range b.Signals {
			if meta.feeds(b.Role, addr) {
				fed[name] = b.Protocol
			}
		}
	}
	return fed
}

// isDigits reports whether s is a non-empty run of ASCII decimal digits.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// modbusAddressSpace is the size of each Modbus space: a 16-bit wire address.
const modbusAddressSpace = 65536

// modbusRegisterWidths maps each Modbus register type to the 16-bit registers
// it spans, mirroring the runner's protocols/modbus.py _REGISTER_FORMATS.
var modbusRegisterWidths = map[string]int{"int16": 1, "uint16": 1, "int32": 2, "uint32": 2, "float32": 2}

// modbusDefaultRegisterType is the type of a register point whose address
// names none: one 16-bit register, as the Modbus data model defines it.
const modbusDefaultRegisterType = "int16"

// modbusBitType is the only type of a coil or discrete input point.
const modbusBitType = "bool"

// modbusAutoType names the space's own default type explicitly: int16 for a
// register, a bit for a coil or discrete input.
const modbusAutoType = "auto"

// modbusPoint is a parsed Modbus address: its space, first offset, the
// registers or bits it spans, and its direction.
type modbusPoint struct {
	space     string
	offset    int
	width     int
	direction string
}

// parseModbusAddress checks a Modbus address "space:offset" followed, in any
// order, by a direction, a type (a register type for hr/ir, bool for
// coil/di, auto for the space's default) and a non-zero scale, such as
// "hr:4:output:float32". It refuses a point past the 16-bit address space or
// an ir/di output.
func parseModbusAddress(addr string) error {
	_, err := parseModbusPoint(addr)
	return err
}

// parseModbusPoint parses and checks a Modbus address as parseModbusAddress
// does, returning the point it names.
func parseModbusPoint(addr string) (modbusPoint, error) {
	parts := strings.Split(addr, ":")
	if len(parts) < 2 {
		return modbusPoint{}, fmt.Errorf("modbus address %q must be \"space:offset\" plus optional direction, type and scale (e.g. hr:0)", addr)
	}
	space := parts[0]
	if !modbusSpaces[space] {
		return modbusPoint{}, fmt.Errorf("unknown modbus space %q (want hr, ir, coil, di)", space)
	}
	if !isDigits(parts[1]) {
		return modbusPoint{}, fmt.Errorf("modbus address %q has an invalid offset", addr)
	}
	found, err := modbusQualifiers(addr, parts[2:])
	if err != nil {
		return modbusPoint{}, err
	}
	isBit := space == "coil" || space == "di"
	typ := found["type"]
	if typ == "" || typ == modbusAutoType {
		typ = modbusDefaultRegisterType
		if isBit {
			typ = modbusBitType
		}
	}
	// A bit takes no register type and no scale but the neutral 1.
	if isBit != (typ == modbusBitType) || (isBit && found["scale"] != "" && modbusScale(found["scale"]) != 1) {
		if isBit {
			return modbusPoint{}, fmt.Errorf("modbus address %q: a %s point is a bit, with no register type or scale", addr, space)
		}
		return modbusPoint{}, fmt.Errorf("modbus address %q: a %s point is a register, not a bit", addr, space)
	}
	width := 1
	if !isBit {
		width = modbusRegisterWidths[typ]
	}
	direction := found["direction"]
	if direction == "" {
		direction = "input"
	}
	// Atoi fails only on overflow here, which is past the space as well.
	offset, err := strconv.Atoi(parts[1])
	if err != nil || offset+width > modbusAddressSpace {
		return modbusPoint{}, fmt.Errorf(
			"modbus address %q spans %d from offset %s, past the last address %d",
			addr, width, parts[1], modbusAddressSpace-1,
		)
	}
	if direction == "output" && modbusReadOnlySpaces[space] {
		return modbusPoint{}, fmt.Errorf("modbus address %q: space %q has no write function code, so it cannot be output", addr, space)
	}
	return modbusPoint{space: space, offset: offset, width: width, direction: direction}, nil
}

// modbusQualifiers classifies the qualifiers after a Modbus offset into a
// lowercase direction, type and scale, keyed by kind; an empty segment is
// omitted. It returns an error for an unknown or repeated qualifier, or a
// zero or non-finite scale.
func modbusQualifiers(addr string, qualifiers []string) (map[string]string, error) {
	found := map[string]string{}
	for _, q := range qualifiers {
		if q == "" {
			continue
		}
		lowered := strings.ToLower(q)
		var kind string
		switch {
		case signalDirections[lowered]:
			kind = "direction"
		case modbusRegisterWidths[lowered] > 0 || lowered == modbusBitType || lowered == modbusAutoType:
			kind = "type"
		default:
			scale, err := strconv.ParseFloat(lowered, 64)
			if err != nil {
				return nil, fmt.Errorf("modbus address %q has an unrecognized qualifier %q (want input/output, a type, or a scale)", addr, q)
			}
			if scale == 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
				return nil, fmt.Errorf("modbus address %q: the scale must be a non-zero number", addr)
			}
			kind = "scale"
		}
		if found[kind] != "" {
			return nil, fmt.Errorf("modbus address %q sets the %s more than once", addr, kind)
		}
		found[kind] = lowered
	}
	return found, nil
}

// modbusScale parses a scale qualifier modbusQualifiers already accepted.
func modbusScale(q string) float64 {
	scale, _ := strconv.ParseFloat(q, 64)
	return scale
}

// modbusFeeds is the feeds rule of a Modbus binding: directionFeeds over the
// direction the address's own qualifiers name, which may come before a type
// or a scale.
func modbusFeeds(role, addr string) bool {
	point, err := parseModbusPoint(addr)
	if err != nil {
		return false
	}
	return (point.direction == "output") == (role == "server")
}

// checkModbusBinding rejects two signals of one Modbus binding whose register
// or bit ranges overlap in the same space; the runner refuses the same
// layout. Signals are compared in name order so the error is deterministic.
func checkModbusBinding(_ string, _, signals map[string]string) error {
	names := slices.Sorted(maps.Keys(signals))
	points := make([]modbusPoint, len(names))
	for i, name := range names {
		// The addresses parsed already, so the error is always nil.
		points[i], _ = parseModbusPoint(signals[name])
	}
	for i := range points {
		for j := i + 1; j < len(points); j++ {
			a, b := points[i], points[j]
			// Two ranges [start, start+width) overlap when each starts
			// before the other ends.
			if a.space == b.space && a.offset < b.offset+b.width && b.offset < a.offset+a.width {
				return fmt.Errorf(
					"modbus signals %q (%s:%d) and %q (%s:%d) overlap: the point at %s:%d spans %d",
					names[i], a.space, a.offset, names[j], b.space, b.offset, a.space, a.offset, a.width,
				)
			}
		}
	}
	return nil
}

// cipTypes is the set of CIP atomic types an EtherNet/IP tag address may
// name, lowercase, mirroring the runner's ethernet_ip.py _ATOMIC_TYPE_CODES.
var cipTypes = map[string]bool{"bool": true, "sint": true, "int": true, "dint": true, "real": true}

// logixTagName is Logix tag-name syntax, mirroring the runner's ethernet_ip.py
// _TAG_NAME: identifier members (letter or underscore first) joined by dots,
// each with an optional [i] or [i,j] index, behind an optional
// "Program:<name>." scope prefix, the only colon a tag name may contain.
var logixTagName = regexp.MustCompile(
	`^(?:(?i:program):[A-Za-z_][A-Za-z0-9_]*\.)?` +
		`[A-Za-z_][A-Za-z0-9_]*(?:\[\d+(?:,\d+)*\])?` +
		`(?:\.[A-Za-z_][A-Za-z0-9_]*(?:\[\d+(?:,\d+)*\])?)*$`,
)

// parseTagAddress checks an EtherNet/IP address "Tag[:TYPE][:DIRECTION]":
// qualifiers in either order, each at most once, peeled from the right, and a
// head that is a Logix tag name, so a typo'd qualifier ("Mode:DINTX") stays in
// the head and fails as an invalid tag name.
func parseTagAddress(addr string) error {
	head, _, err := peelQualifiers(addr, cipTypes)
	if err != nil {
		return fmt.Errorf("ethernet_ip address %q %w", addr, err)
	}
	if !logixTagName.MatchString(head) {
		return fmt.Errorf(
			"ethernet_ip address %q has an invalid tag name %q: want a Logix tag name "+
				"(e.g. Level, Tank.Level[2], Program:Main.Level) followed by an optional "+
				"type (BOOL, SINT, INT, DINT, REAL) and direction (input, output)", addr, head,
		)
	}
	return nil
}

// canopenMaxNodeID is the highest node id on a CANopen bus.
const canopenMaxNodeID = 127

// parseCanopenAddress checks a CANopen SDO address of the form
// "sdo:[<node_id>:]<index>[:input|output]", where index and node_id are hex
// or decimal integers and index fits 16 bits; it returns an error otherwise.
func parseCanopenAddress(addr string) error {
	parts := strings.Split(addr, ":")
	if parts[0] != "sdo" {
		return fmt.Errorf("canopen address %q must be \"sdo:[node_id:]index[:input|output]\" (e.g. sdo:0x2000)", addr)
	}
	rest := parts[1:]
	if n := len(rest); n > 0 && signalDirections[strings.ToLower(rest[n-1])] {
		rest = rest[:n-1]
	}
	if len(rest) != 1 && len(rest) != 2 {
		return fmt.Errorf("canopen address %q must be \"sdo:[node_id:]index[:input|output]\" (e.g. sdo:0x2000)", addr)
	}
	if len(rest) == 2 {
		if err := checkUint(rest[0], canopenMaxNodeID); err != nil {
			return fmt.Errorf("canopen address %q has an invalid node id: %w", addr, err)
		}
	}
	if err := checkUint(rest[len(rest)-1], math.MaxUint16); err != nil {
		return fmt.Errorf("canopen address %q has an invalid index: %w", addr, err)
	}
	return nil
}

// opcuaTypes is the set of OPC UA built-in types a node address may declare,
// lowercase, mirroring the runner's opcua.py _TYPES.
var opcuaTypes = map[string]bool{
	"boolean": true, "sbyte": true, "byte": true, "int16": true, "uint16": true, "int32": true,
	"uint32": true, "int64": true, "uint64": true, "float": true, "double": true,
}

// opcuaNodeID matches an OPC-UA NodeId string: an optional "ns=<index>;" or
// "nsu=<uri>;" prefix, then a numeric, string, GUID or opaque identifier,
// which may hold spaces and colons. Mirrors protocols/opcua.yaml's pattern.
var opcuaNodeID = regexp.MustCompile(`^(ns=\d+;|nsu=[^;]+;)?[isgb]=.+$`)

// parseOpcuaAddress checks an OPC-UA address of the form
// "NodeId[:type][:direction]", for example "ns=2;s=Temperature:float:output":
// trailing qualifiers at most once each in any order, after a NodeId.
func parseOpcuaAddress(addr string) error {
	nodeID, _, err := peelQualifiers(addr, opcuaTypes)
	if err != nil {
		return fmt.Errorf("opcua address %q %w", addr, err)
	}
	if !opcuaNodeID.MatchString(nodeID) {
		return fmt.Errorf("opcua address %q must start with a NodeId (e.g. ns=2;s=Tag or nsu=urn:plant;s=Tag)", addr)
	}
	return nil
}

// gooseTypes is the set of GOOSE dataset value types a signal address may
// declare: bool, real (float32 on the wire), int (int32), and IEC 61850's
// dbpos (a 2-bit double-point position), quality (13 bits) and timestamp
// (UtcTime), mirroring the runner's goose.py _TYPES.
var gooseTypes = map[string]bool{"bool": true, "real": true, "int": true, "dbpos": true, "quality": true, "timestamp": true}

// parseGooseAddress checks a GOOSE address of the form "goose:position:type",
// for example "goose:0:bool", and returns an error when it is malformed.
func parseGooseAddress(addr string) error {
	parts := strings.Split(addr, ":")
	if len(parts) != 3 || parts[0] != "goose" {
		return fmt.Errorf("goose address %q must be \"goose:position:type\" (e.g. goose:0:bool)", addr)
	}
	if !gooseTypes[parts[2]] {
		return fmt.Errorf("goose address %q has an unknown type %q (want bool, real, int, dbpos, quality, timestamp)", addr, parts[2])
	}
	position, err := strconv.Atoi(parts[1])
	if err != nil || position < 0 {
		return fmt.Errorf("goose address %q has an invalid position", addr)
	}
	return nil
}

// gooseMaxAppID is the top of the GOOSE APPID range, 0x0000..0x3FFF
// (IEC 61850-8-1 Annex C).
const gooseMaxAppID = 0x3FFF

// gooseMaxVlanID and gooseMaxVlanPriority bound an 802.1Q tag: VLAN id 4095
// is reserved, and the priority is a 3-bit field.
const (
	gooseMaxVlanID       = 4094
	gooseMaxVlanPriority = 7
)

// gooseMulticastMAC is the GOOSE destination range 01-0C-CD-01-00-00 to
// 01-0C-CD-01-01-FF, written as the runner parses it (colon-separated).
var gooseMulticastMAC = regexp.MustCompile(`^01:0[cC]:[cC][dD]:01:0[01]:[0-9a-fA-F]{2}$`)

// checkGooseBinding checks a goose binding's config values (APPID, a GOOSE
// multicast dst_mac, an 802.1Q VLAN id and priority, confRev from 1) and its
// dataset positions. An unset config key is left to the runner.
func checkGooseBinding(role string, config, signals map[string]string) error {
	if raw := config["appid"]; raw != "" {
		if err := checkUint(raw, gooseMaxAppID); err != nil {
			return fmt.Errorf("goose appid: %w", err)
		}
	}
	if mac := config["dst_mac"]; mac != "" && !gooseMulticastMAC.MatchString(mac) {
		return fmt.Errorf("goose dst_mac %q is outside the GOOSE multicast range 01:0c:cd:01:00:00..01:0c:cd:01:01:ff", mac)
	}
	if raw := config["vlan_id"]; raw != "" {
		if err := checkUint(raw, gooseMaxVlanID); err != nil {
			return fmt.Errorf("goose vlan_id: %w", err)
		}
	}
	if raw := config["vlan_priority"]; raw != "" {
		if err := checkUint(raw, gooseMaxVlanPriority); err != nil {
			return fmt.Errorf("goose vlan_priority: %w", err)
		}
	}
	// conf_rev is decimal: the runner reads it with int()
	if raw := config["conf_rev"]; raw != "" {
		if n, err := strconv.ParseUint(raw, 10, 32); err != nil || n == 0 {
			return fmt.Errorf("goose conf_rev %q must be a decimal from 1 to %d", raw, uint32(math.MaxUint32))
		}
	}
	return checkGoosePositions(signals, role == "publisher")
}

// checkUint checks raw is a decimal integer, or hex with a 0x prefix,
// of at most limit. A decimal with a leading zero is
// refused, as the runner's int(raw, 0) refuses it: it would read as octal.
func checkUint(raw string, limit uint64) error {
	digits, base := raw, 10
	if len(raw) >= 2 && (raw[:2] == "0x" || raw[:2] == "0X") {
		digits, base = raw[2:], 16
	} else if len(raw) > 1 && raw[0] == '0' {
		return fmt.Errorf("%q has a leading zero (write it in decimal or 0x hex)", raw)
	}
	// An explicit base makes ParseUint refuse signs, underscores and prefixes.
	value, err := strconv.ParseUint(digits, base, 64)
	if err != nil {
		return fmt.Errorf("%q is not a decimal or 0x hex integer", raw)
	}
	if value > limit {
		return fmt.Errorf("%q is above the maximum %d", raw, limit)
	}
	return nil
}

// checkGoosePositions checks the dataset positions of already-parsed goose
// addresses are each used once and, when contiguous (a publisher, which
// sends the whole data set), are 0..n-1: a gap or a duplicate would misalign
// publisher and subscriber.
func checkGoosePositions(signals map[string]string, contiguous bool) error {
	used := make(map[int]string, len(signals))
	for name, addr := range signals {
		// The address parsed already, so the position is a valid integer.
		position, _ := strconv.Atoi(strings.Split(addr, ":")[1])
		if other, dup := used[position]; dup {
			return fmt.Errorf("goose signals %q and %q share dataset position %d", min(name, other), max(name, other), position)
		}
		used[position] = name
	}
	// A publisher sends the whole data set; a subscriber may map any members
	for position := range len(signals) {
		if _, ok := used[position]; !ok && contiguous {
			return fmt.Errorf("goose dataset positions must be contiguous from 0: position %d is missing", position)
		}
	}
	return nil
}

// parseGooseIcdAddress checks the shape of a goose_icd address,
// "goose_icd:<object-reference>" (e.g. "goose_icd:IED1LD0/XCBR1.Pos.stVal").
func parseGooseIcdAddress(addr string) error {
	protocol, ref, ok := strings.Cut(addr, ":")
	if !ok || protocol != GooseIcdProtocol || strings.TrimSpace(ref) == "" {
		return fmt.Errorf(
			"goose_icd address %q must be \"goose_icd:<object-reference>\" "+
				"(e.g. goose_icd:IED1LD0/XCBR1.Pos.stVal)", addr,
		)
	}
	return nil
}

// periodKeys are the config keys that hold a number of seconds, whatever the
// protocol.
var periodKeys = []string{"integrity_interval", "interval", "refresh_interval", "timeout"}

// validate checks a binding's protocol, role, signal addresses and config and returns
// it as a schema.ProtocolBinding, or an error naming the first problem.
func (rb rawProtocolBinding) validate() (schema.ProtocolBinding, error) {
	meta, ok := knownProtocols[rb.Protocol]
	if !ok {
		return schema.ProtocolBinding{}, fmt.Errorf("unknown protocol %q", rb.Protocol)
	}
	if !meta.roles[rb.Role] {
		return schema.ProtocolBinding{}, fmt.Errorf("protocol %q has no role %q", rb.Protocol, rb.Role)
	}
	for _, name := range slices.Sorted(maps.Keys(rb.Signals)) {
		if name == "" {
			return schema.ProtocolBinding{}, errors.New("signal name must not be empty")
		}
		if err := meta.parseAddress(rb.Signals[name]); err != nil {
			return schema.ProtocolBinding{}, fmt.Errorf("signal %q: %w", name, err)
		}
	}
	for _, key := range periodKeys {
		if v := rb.Config[key]; v != "" {
			if f, err := strconv.ParseFloat(v, 64); err != nil || !(f > 0) || math.IsInf(f, 0) {
				return schema.ProtocolBinding{}, fmt.Errorf("protocol %q %s %q must be a positive number of seconds", rb.Protocol, key, v)
			}
		}
	}
	if meta.checkBinding != nil {
		if err := meta.checkBinding(rb.Role, rb.Config, rb.Signals); err != nil {
			return schema.ProtocolBinding{}, err
		}
	}
	return schema.ProtocolBinding(rb), nil
}

// MQTT: the protocol id, its roles, and the config keys domain/deployment
// fills, mirroring the runner's protocols/mqtt.py.
const (
	MqttProtocol       = "mqtt"
	MqttRoleBroker     = "broker"
	MqttRoleClient     = "client"
	MqttConfigClientID = "client_id"
)

// mqttFormats are a client's payload formats, and mqttSparkplugRoles a
// Sparkplug client's parts.
var (
	mqttFormats        = map[string]bool{"plain": true, "json": true, "sparkplug": true}
	mqttSparkplugRoles = map[string]bool{"edge": true, "host": true}
	mqttTypes          = map[string]bool{"boolean": true, "int32": true, "int64": true, "float": true, "double": true}
)

// parseMqttAddress checks an MQTT address "topic-or-metric[:type][:direction]",
// for example "plant/tank/level:float" or "Tank/Setpoint:double:output": a
// head with no wildcard and no leading "$", and trailing qualifiers at most
// once each.
func parseMqttAddress(addr string) error {
	head, _, err := peelQualifiers(addr, mqttTypes)
	if err != nil {
		return fmt.Errorf("mqtt address %q %w", addr, err)
	}
	if head == "" || strings.ContainsAny(head, "+#") || strings.HasPrefix(head, "$") {
		return fmt.Errorf("mqtt address %q needs a topic or metric with no wildcard and no leading $", addr)
	}
	return nil
}

// mqttFeeds is the feeds rule of MQTT: a client writes the points it
// receives, its "output" ones; a broker maps none.
func mqttFeeds(role, addr string) bool {
	return role == MqttRoleClient && addressDirection(addr) == "output"
}

// checkMqttBinding checks an MQTT binding as a whole: both roles' user list,
// a broker mapping no points, and a client's format, QoS, switches,
// keepalive, credentials and, for Sparkplug, its part and namespace ids.
func checkMqttBinding(role string, config, signals map[string]string) error {
	if err := checkUserList(config["users"]); err != nil {
		return fmt.Errorf("mqtt %w", err)
	}
	if role == MqttRoleBroker {
		if len(signals) > 0 {
			return errors.New("an mqtt broker maps no points; its clients do")
		}
		return nil
	}
	format := cmp.Or(config["format"], "plain")
	if !mqttFormats[format] {
		return fmt.Errorf("mqtt format %q is unknown (want plain, json, sparkplug)", format)
	}
	if q := config["qos"]; q != "" && q != "0" && q != "1" && q != "2" {
		return fmt.Errorf("mqtt qos %q must be 0, 1 or 2", q)
	}
	if v := config["retain"]; v != "" && v != "true" && v != "false" {
		return fmt.Errorf("mqtt retain %q must be true or false", v)
	}
	if k := config["keepalive"]; k != "" {
		if n, err := strconv.Atoi(k); err != nil || n <= 0 {
			return fmt.Errorf("mqtt keepalive %q must be a positive number of seconds", k)
		}
	}
	if (config["username"] == "") != (config["password"] == "") {
		return errors.New("mqtt username and password go together")
	}
	if format != "sparkplug" {
		return nil
	}
	if part := cmp.Or(config["sparkplug_role"], "edge"); !mqttSparkplugRoles[part] {
		return fmt.Errorf("mqtt sparkplug_role %q is unknown (want edge, host)", part)
	}
	for _, key := range []string{"group_id", "edge_node_id"} {
		if v := config[key]; v == "" || strings.ContainsAny(v, "/+#") {
			return fmt.Errorf("mqtt sparkplug %s %q must be set, with no / + or #", key, v)
		}
	}
	return nil
}

// DNP3: the protocol id and its roles, mirroring the runner's
// protocols/dnp3_stack.py.
const (
	Dnp3Protocol       = "dnp3"
	Dnp3RoleOutstation = "outstation"
	Dnp3RoleMaster     = "master"
)

// dnp3Groups maps each DNP3 point group an address may name to whether a
// master may command it: binary input, binary output, analog input, analog
// output, counter.
var dnp3Groups = map[string]bool{"bi": false, "bo": true, "ai": false, "ao": true, "counter": false}

// dnp3MaxIndex and dnp3MaxLinkAddress bound a point index (16 bits) and a
// device's link address (0xFFF0 and above are reserved).
const (
	dnp3MaxIndex       = 65535
	dnp3MaxLinkAddress = 0xFFEF
)

// dnp3Point is a parsed DNP3 address.
type dnp3Point struct {
	group     string
	index     int
	direction string
}

// parseDnp3Address checks a DNP3 address "group:index" followed, in any
// order, by a direction and (ai/ao only, others the neutral 1) a non-zero
// scale, for example
// "bi:0", "ai:3:0.01" or "ao:2:0.1:output"; only bo and ao take "output".
func parseDnp3Address(addr string) error {
	_, err := parseDnp3Point(addr)
	return err
}

// parseDnp3Point parses a DNP3 address as parseDnp3Address checks it.
func parseDnp3Point(addr string) (dnp3Point, error) {
	parts := strings.Split(addr, ":")
	commandable, known := dnp3Groups[parts[0]]
	if len(parts) < 2 || !known || !isDigits(parts[1]) {
		return dnp3Point{}, fmt.Errorf("dnp3 address %q must be <bi|bo|ai|ao|counter>:<index>", addr)
	}
	index, err := strconv.Atoi(parts[1])
	if err != nil || index > dnp3MaxIndex {
		return dnp3Point{}, fmt.Errorf("dnp3 address %q: the index must be 0 to %d", addr, dnp3MaxIndex)
	}
	point := dnp3Point{group: parts[0], index: index}
	scaled := false
	for _, q := range parts[2:] {
		lowered := strings.ToLower(q)
		switch {
		case q == "":
			continue
		case signalDirections[lowered]:
			if point.direction != "" {
				return dnp3Point{}, fmt.Errorf("dnp3 address %q sets the direction more than once", addr)
			}
			point.direction = lowered
		default:
			scale, err := strconv.ParseFloat(lowered, 64)
			if err != nil {
				return dnp3Point{}, fmt.Errorf("dnp3 address %q has an unknown qualifier %q", addr, q)
			}
			if scaled {
				return dnp3Point{}, fmt.Errorf("dnp3 address %q sets the scale more than once", addr)
			}
			// Any group takes the neutral 1, which the descriptor composes
			analog := point.group == "ai" || point.group == "ao"
			if (!analog && scale != 1) || scale == 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
				return dnp3Point{}, fmt.Errorf("dnp3 address %q: a non-zero scale applies to ai/ao only", addr)
			}
			scaled = true
		}
	}
	if point.direction == "" {
		point.direction = "input"
	}
	if point.direction == "output" && !commandable {
		return dnp3Point{}, fmt.Errorf("dnp3 address %q: only bo and ao points take commands", addr)
	}
	return point, nil
}

// dnp3Feeds is directionFeeds over the DNP3 address's own direction: an
// outstation writes the points a master commands, a master what it polls.
func dnp3Feeds(role, addr string) bool {
	point, err := parseDnp3Point(addr)
	if err != nil {
		return false
	}
	return (point.direction == "output") == (role == Dnp3RoleOutstation)
}

// checkDnp3Binding checks a DNP3 binding as a whole: no two signals at one
// group and index, link addresses in range and a known command mode.
func checkDnp3Binding(_ string, config, signals map[string]string) error {
	names := slices.Sorted(maps.Keys(signals))
	seen := map[[2]string]string{}
	for _, name := range names {
		// The addresses parsed already, so the error is always nil.
		point, _ := parseDnp3Point(signals[name])
		key := [2]string{point.group, strconv.Itoa(point.index)}
		if other, dup := seen[key]; dup {
			return fmt.Errorf("dnp3 signals %q and %q share %s:%d", other, name, point.group, point.index)
		}
		seen[key] = name
	}
	for _, key := range []string{"outstation_address", "master_address"} {
		if v := config[key]; v != "" {
			if n, err := strconv.Atoi(v); err != nil || n < 0 || n > dnp3MaxLinkAddress {
				return fmt.Errorf("dnp3 %s %q must be 0 to %d", key, v, dnp3MaxLinkAddress)
			}
		}
	}
	if m := config["command_mode"]; m != "" && m != "direct" && m != "sbo" {
		return fmt.Errorf("dnp3 command_mode %q is unknown (want direct, sbo)", m)
	}
	return nil
}

// EtherNet/IP class 1 I/O bounds, mirroring the runner's enip_io.py: an
// assembly instance is 16 bits, the runner honours RPIs from 10 ms, and a
// Forward Open's timeout multiplier code is 0 (x4) to 7 (x512).
const (
	enipMaxAssembly          = 0xFFFF
	enipMinRPIMillis         = 10
	enipMaxTimeoutMultiplier = 7
)

// EtherNet/IP Identity object bounds, mirroring the runner's EnipIdentity:
// UINT attributes, a UDINT serial, an SSTRING product name and a major
// revision below 21, where Logix clients switch to Symbol Instance
// Addressing, which the runner does not serve.
const (
	enipMaxUint          = 0xFFFF
	enipMaxUdint         = 0xFFFFFFFF
	enipMaxSString       = 255
	enipMaxMajorRevision = 20
	enipMaxMinorRevision = 0xFF
)

// enipDefaultAssemblies are the assembly instances of a binding that names
// none, mirroring the runner's enip_io.py.
var enipDefaultAssemblies = map[string]string{"input_assembly": "100", "output_assembly": "150", "config_assembly": "151"}

// checkEnipBinding checks an EtherNet/IP binding's class 1 I/O settings: the
// implicit_io switch, distinct assembly instances in range, an RPI the
// runner honours and a timeout multiplier code.
func checkEnipBinding(_ string, config, _ map[string]string) error {
	if v := config["implicit_io"]; v != "" && v != "true" && v != "false" {
		return fmt.Errorf("ethernet_ip implicit_io %q must be true or false", v)
	}
	seen := map[int]string{}
	for _, key := range slices.Sorted(maps.Keys(enipDefaultAssemblies)) {
		v := cmp.Or(config[key], enipDefaultAssemblies[key])
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > enipMaxAssembly {
			return fmt.Errorf("ethernet_ip %s %q must be 1 to %d", key, v, enipMaxAssembly)
		}
		if other, dup := seen[n]; dup {
			return fmt.Errorf("ethernet_ip %s and %s are both assembly %d", other, key, n)
		}
		seen[n] = key
	}
	if v := config["rpi"]; v != "" {
		if f, err := strconv.ParseFloat(v, 64); err != nil || !(f >= enipMinRPIMillis) || math.IsInf(f, 0) {
			return fmt.Errorf("ethernet_ip rpi %q must be at least %d ms", v, enipMinRPIMillis)
		}
	}
	if v := config["timeout_multiplier"]; v != "" {
		if n, err := strconv.Atoi(v); err != nil || n < 0 || n > enipMaxTimeoutMultiplier {
			return fmt.Errorf("ethernet_ip timeout_multiplier %q must be 0 to %d", v, enipMaxTimeoutMultiplier)
		}
	}
	return checkEnipIdentity(config)
}

// checkEnipIdentity checks an EtherNet/IP binding's Identity object keys:
// numbers (decimal or 0x hex) in their CIP range, a major.minor revision
// below Symbol Instance Addressing, and a product name an SSTRING holds.
func checkEnipIdentity(config map[string]string) error {
	for key, high := range map[string]uint64{
		"vendor_id": enipMaxUint, "device_type": enipMaxUint, "product_code": enipMaxUint, "serial_number": enipMaxUdint,
	} {
		v := config[key]
		if v == "" {
			continue
		}
		if err := checkUint(v, high); err != nil {
			return fmt.Errorf("ethernet_ip %s: %w", key, err)
		}
	}
	if v := config["revision"]; v != "" {
		major, minor, ok := strings.Cut(v, ".")
		ma, errMa := strconv.Atoi(major)
		mi, errMi := strconv.Atoi(minor)
		if !ok || errMa != nil || errMi != nil || ma < 1 || ma > enipMaxMajorRevision || mi < 0 || mi > enipMaxMinorRevision {
			return fmt.Errorf("ethernet_ip revision %q must be major.minor, 1.0 to %d.%d "+
				"(Symbol Instance Addressing from 21 on is not served)", v, enipMaxMajorRevision, enipMaxMinorRevision)
		}
	}
	if v := config["product_name"]; len(v) > enipMaxSString {
		return fmt.Errorf("ethernet_ip product_name is %d bytes, at most %d", len(v), enipMaxSString)
	}
	return nil
}

// checkGooseIcdBinding checks a goose_icd binding names its interface and
// model, and, for a subscriber, the publisher's GOOSE control block it
// receives (resolved from that model).
func checkGooseIcdBinding(role string, config, _ map[string]string) error {
	required := []string{"iface", GooseIcdConfigModel}
	if role == "subscriber" {
		required = append(required, GooseIcdConfigGocb)
	}
	for _, key := range required {
		if config[key] == "" {
			return fmt.Errorf("goose_icd %s needs %s", role, key)
		}
	}
	return nil
}

// GooseIcdConfigGocb is a goose_icd subscriber's config key naming the
// publisher's GOOSE control block.
const GooseIcdConfigGocb = "gocb"

// MMS: the protocol id and its one role, mirroring the runner's
// protocols/mms.py.
const (
	MmsProtocol   = "mms"
	MmsRoleClient = "client"
)

// mmsFunctionalConstraints are the functional constraints an MMS address may name.
var mmsFunctionalConstraints = map[string]bool{
	"ST": true, "MX": true, "SP": true, "SV": true, "CF": true, "DC": true, "SG": true, "SE": true, "EX": true, "BL": true,
}

// parseMmsAddress checks an MMS address "mms:<LD>/<LN>.<DO>.<DA>" followed,
// in any order, by a functional constraint and a direction, each at most once.
func parseMmsAddress(addr string) error {
	_, err := mmsDirection(addr)
	return err
}

// mmsDirection parses an MMS address as parseMmsAddress checks it and
// returns its direction, "input" when it names none.
func mmsDirection(addr string) (string, error) {
	parts := strings.Split(addr, ":")
	if len(parts) < 2 || parts[0] != MmsProtocol {
		return "", fmt.Errorf("mms address %q must be mms:<LD>/<LN>.<DO>.<DA>", addr)
	}
	if ld, local, ok := strings.Cut(parts[1], "/"); !ok || ld == "" || local == "" {
		return "", fmt.Errorf("mms address %q must be mms:<LD>/<LN>.<DO>.<DA>", addr)
	}
	direction, fc := "", ""
	for _, q := range parts[2:] {
		switch {
		case q == "":
		case mmsFunctionalConstraints[strings.ToUpper(q)]:
			if fc != "" {
				return "", fmt.Errorf("mms address %q sets the functional constraint twice", addr)
			}
			fc = q
		case signalDirections[strings.ToLower(q)]:
			if direction != "" {
				return "", fmt.Errorf("mms address %q sets the direction twice", addr)
			}
			direction = strings.ToLower(q)
		default:
			return "", fmt.Errorf("mms address %q has an unknown qualifier %q", addr, q)
		}
	}
	return cmp.Or(direction, "input"), nil
}

// mmsFeeds is the feeds rule of an MMS client: it writes the attributes it
// reads, its "input" points.
func mmsFeeds(_, addr string) bool {
	direction, err := mmsDirection(addr)
	return err == nil && direction == "input"
}
