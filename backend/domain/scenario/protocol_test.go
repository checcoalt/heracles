package scenario

import (
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestParseModbusAddress checks every branch: no colon, unknown space, a
// non-numeric or negative offset, the qualifiers (direction, type, scale in
// any order), the type/space pairing and the 16-bit space with each width.
func TestParseModbusAddress(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantErr bool
	}{
		{"missing colon", "hr0", true},
		{"unknown space", "xx:0", true},
		{"non-numeric offset", "hr:abc", true},
		{"empty offset", "hr:", true},
		{"negative offset", "hr:-1", true},
		{"valid", "hr:0", false},
		{"explicit input", "ir:1:input", false},
		{"explicit output", "coil:2:OUTPUT", false},
		{"output on hr", "hr:0:output", false},
		{"output on ir", "ir:0:output", true},
		{"output on di", "di:0:output", true},
		{"unknown direction", "hr:0:rw", true},
		{"unknown trailing qualifier", "hr:0:input:x", true},
		{"signed offset", "hr:+1", true},
		{"all qualifiers", "hr:0:output:float32:0.1", false},
		{"qualifiers in any order", "ir:3:0.01:INT32:input", false},
		{"empty qualifiers omitted", "hr:0:input::", false},
		{"bit with its own type", "coil:0:input:bool", false},
		{"auto type and neutral scale on a bit", "coil:0:output:auto:1", false},
		{"auto type and default scale on a register", "hr:0:output:auto:1", false},
		{"auto type on a bit without scale", "coil:0:output:auto", false},
		{"type set twice", "hr:0:int16:uint16", true},
		{"direction set twice", "hr:0:input:output", true},
		{"scale set twice", "hr:0:2:3", true},
		{"zero scale", "hr:0:0", true},
		{"infinite scale", "hr:0:inf", true},
		{"register type on a coil", "coil:0:int16", true},
		{"scale on a bit", "di:0:0.5", true},
		{"bit type on a register", "hr:0:bool", true},
		{"int16 at the top of the space", "hr:65535", false},
		{"float at the top of the space", "hr:65534:float32", false},
		{"float past the top of the space", "hr:65535:float32", true},
		{"int32 input register past the top", "ir:65535:input:int32", true},
		{"int16 past the top", "hr:65536", true},
		{"bit at the top of the space", "coil:65535", false},
		{"bit past the top of the space", "di:65536", true},
		{"offset overflowing int", "hr:99999999999999999999", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := parseModbusAddress(c.addr)
			if (err != nil) != c.wantErr {
				t.Fatalf("parseModbusAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
			}
		})
	}
}

// TestCheckModbusBinding checks the layout rule: points of one space may not
// share a register or bit, while distinct spaces and adjacent ranges may sit
// side by side; the error names both signals in name order.
func TestCheckModbusBinding(t *testing.T) {
	cases := []struct {
		name    string
		signals map[string]string
		wantErr string
	}{
		{"floats one register apart", map[string]string{"a": "hr:0:float32", "b": "hr:1:output"}, `modbus signals "a" (hr:0) and "b" (hr:1) overlap: the point at hr:0 spans 2`},
		{"later float overlapping an earlier one", map[string]string{"a": "ir:5", "b": "ir:4:int32"}, `modbus signals "a" (ir:5) and "b" (ir:4) overlap: the point at ir:5 spans 1`},
		{"two bits at one offset", map[string]string{"x": "coil:3", "y": "coil:3:output"}, `modbus signals "x" (coil:3) and "y" (coil:3) overlap: the point at coil:3 spans 1`},
		{"adjacent floats", map[string]string{"a": "hr:0:float32", "b": "hr:2:float32"}, ""},
		{"adjacent int16 registers", map[string]string{"a": "hr:0", "b": "hr:1"}, ""},
		{"same offset in distinct spaces", map[string]string{"a": "hr:0", "b": "ir:0", "c": "coil:0", "d": "di:0"}, ""},
		{"adjacent bits", map[string]string{"a": "di:0", "b": "di:1"}, ""},
		{"no signals", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkModbusBinding("server", nil, c.signals)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("checkModbusBinding() = %v, want nil", err)
				}
				return
			}
			if err == nil || err.Error() != c.wantErr {
				t.Fatalf("checkModbusBinding() = %v, want %q", err, c.wantErr)
			}
		})
	}
}

// TestParseTagAddress checks the qualifiers (case-insensitive, either order,
// at most once) and the Logix tag-name syntax of the head.
func TestParseTagAddress(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantErr bool
	}{
		{"bare tag", "Level", false},
		{"type", "Mode:DINT", false},
		{"lowercase type", "Mode:dint", false},
		{"type and direction", "HMI_Setpoint:DINT:output", false},
		{"direction then type", "HMI_Setpoint:OUTPUT:sint", false},
		{"program scope", "Program:MainProgram.Tag1:REAL", false},
		{"member and index", "Tank.Level[2]:input", false},
		{"two-dimensional index", "Matrix[1,2]", false},
		{"blank", "  ", true},
		{"empty head", ":DINT", true},
		{"typo'd type", "Mode:DINTX", true},
		{"unknown type", "Name:STRING", true},
		{"repeated type", "Name:DINT:REAL", true},
		{"repeated direction", "Name:input:output", true},
		{"program without member", "Program:Tag1", true},
		{"leading digit", "1Tag", true},
		{"space in name", "My Tag", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := parseTagAddress(c.addr)
			if (err != nil) != c.wantErr {
				t.Fatalf("parseTagAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
			}
		})
	}
}

// TestParseGooseAddress checks every branch: wrong part count, wrong prefix,
// unknown type, a non-numeric or negative position, and the valid form.
func TestParseGooseAddress(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantErr bool
	}{
		{"missing type", "goose:0", true},
		{"wrong prefix", "sdo:0:bool", true},
		{"unknown type", "goose:0:string", true},
		{"non-numeric position", "goose:abc:bool", true},
		{"negative position", "goose:-1:bool", true},
		{"valid bool", "goose:0:bool", false},
		{"valid real", "goose:1:real", false},
		{"valid int", "goose:2:int", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := parseGooseAddress(c.addr)
			if (err != nil) != c.wantErr {
				t.Fatalf("parseGooseAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
			}
		})
	}
}

// TestParseGooseIcdAddress checks every branch: missing prefix, wrong
// prefix, empty/whitespace-only reference, and a valid reference.
func TestParseGooseIcdAddress(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantErr bool
	}{
		{"no colon", "goose_icd", true},
		{"wrong prefix", "goose:IED1LD0/XCBR1.Pos.stVal", true},
		{"empty reference", "goose_icd:", true},
		{"whitespace reference", "goose_icd:   ", true},
		{"valid reference", "goose_icd:IED1LD0/XCBR1.Pos.stVal", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := parseGooseIcdAddress(c.addr)
			if (err != nil) != c.wantErr {
				t.Fatalf("parseGooseIcdAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
			}
		})
	}
}

// TestRawProtocolBindingValidate checks the binding-level rules: an unknown
// protocol, a role the protocol does not offer, an empty signal name, an
// address the protocol's own parser rejects, and the fully valid case.
func TestRawProtocolBindingValidate(t *testing.T) {
	cases := []struct {
		name    string
		binding rawProtocolBinding
		wantErr bool
	}{
		{"unknown protocol", rawProtocolBinding{Protocol: "carrier_pigeon", Role: "server"}, true},
		{"role not offered", rawProtocolBinding{Protocol: "modbus_tcp", Role: "overlord"}, true},
		{"empty signal name", rawProtocolBinding{Protocol: "modbus_tcp", Role: "server", Signals: map[string]string{"": "hr:0"}}, true},
		{"bad signal address", rawProtocolBinding{Protocol: "modbus_tcp", Role: "server", Signals: map[string]string{"level": "xx:0"}}, true},
		{"valid", rawProtocolBinding{Protocol: "modbus_tcp", Role: "server", Signals: map[string]string{"level": "hr:0"}}, false},
		{"modbus_tcp rejects overlapping signals", rawProtocolBinding{Protocol: "modbus_tcp", Role: "server", Signals: map[string]string{"a": "hr:0:uint32", "b": "hr:1"}}, true},
		{"goose valid", rawProtocolBinding{Protocol: "goose", Role: "publisher", Signals: map[string]string{"trip": "goose:0:bool"}}, false},
		{"goose rejects a role it does not offer", rawProtocolBinding{Protocol: "goose", Role: "server"}, true},
		{"goose rejects a bad address", rawProtocolBinding{Protocol: "goose", Role: "publisher", Signals: map[string]string{"trip": "goose:0:string"}}, true},
		{"goose rejects a position gap", rawProtocolBinding{Protocol: "goose", Role: "publisher", Signals: map[string]string{"a": "goose:0:bool", "b": "goose:2:bool"}}, true},
		{"goose subscriber maps any members", rawProtocolBinding{Protocol: "goose", Role: "subscriber", Signals: map[string]string{"a": "goose:0:dbpos", "b": "goose:2:quality"}}, false},
		{"goose rejects an out-of-range appid", rawProtocolBinding{Protocol: "goose", Role: "publisher", Config: map[string]string{"appid": "0x4000"}}, true},
		{
			"goose_icd valid", rawProtocolBinding{
				Protocol: "goose_icd", Role: "publisher",
				Config:  map[string]string{"iface": "eth1", "model_config": "files/model.cfg"},
				Signals: map[string]string{"trip": "goose_icd:IED1LD0/XCBR1.Pos.stVal"},
			}, false,
		},
		{"goose_icd rejects a role it does not offer", rawProtocolBinding{Protocol: "goose_icd", Role: "server"}, true},
		{
			"goose_icd rejects a bad address", rawProtocolBinding{
				Protocol: "goose_icd", Role: "publisher",
				Signals: map[string]string{"trip": "goose_icd:"},
			}, true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.binding.validate()
			if (err != nil) != c.wantErr {
				t.Fatalf("validate() error = %v, wantErr %v", err, c.wantErr)
			}
		})
	}
}

// TestPeriodsArePositive checks every key holding seconds is refused, on any
// protocol, unless it is a positive finite number, as the runner needs it.
func TestPeriodsArePositive(t *testing.T) {
	for _, key := range []string{"interval", "integrity_interval", "refresh_interval", "timeout"} {
		for _, v := range []string{"0", "-1", "nan", "inf", "fast"} {
			b := rawProtocolBinding{Protocol: "canopen", Role: "slave", Config: map[string]string{key: v}}
			if _, err := b.validate(); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("%s %q = %v, want a refusal naming the key", key, v, err)
			}
		}
		b := rawProtocolBinding{Protocol: "canopen", Role: "slave", Config: map[string]string{key: "0.5"}}
		if _, err := b.validate(); err != nil {
			t.Errorf("%s 0.5 = %v, want it accepted", key, err)
		}
	}
}

// TestCheckGooseBinding checks every rule of a goose binding: APPID range and
// spelling, destination MAC range, VLAN id and priority bounds, and dataset
// positions contiguous from 0 without duplicates.
func TestCheckGooseBinding(t *testing.T) {
	cases := []struct {
		name    string
		config  map[string]string
		signals map[string]string
		wantErr string
	}{
		{"empty binding", nil, nil, ""},
		{"valid full binding", map[string]string{
			"appid": "0x3FFF", "dst_mac": "01:0C:CD:01:01:FF", "vlan_id": "4094", "vlan_priority": "7",
		}, map[string]string{"a": "goose:0:bool", "b": "goose:1:real", "c": "goose:2:int"}, ""},
		{"lowest decimal appid", map[string]string{"appid": "0"}, nil, ""},
		{"highest decimal appid", map[string]string{"appid": "16383"}, nil, ""},
		{"appid above range", map[string]string{"appid": "16384"}, nil, "above the maximum"},
		{"hex appid above range", map[string]string{"appid": "0x4000"}, nil, "above the maximum"},
		{"appid with a leading zero", map[string]string{"appid": "0100"}, nil, "leading zero"},
		{"negative appid", map[string]string{"appid": "-1"}, nil, "not a decimal"},
		{"appid with no hex digits", map[string]string{"appid": "0x"}, nil, "not a decimal"},
		{"lowest multicast MAC", map[string]string{"dst_mac": "01:0c:cd:01:00:00"}, nil, ""},
		{"MAC above the GOOSE range", map[string]string{"dst_mac": "01:0c:cd:01:02:00"}, nil, "multicast range"},
		{"sampled-values MAC", map[string]string{"dst_mac": "01:0c:cd:04:00:01"}, nil, "multicast range"},
		{"dash-separated MAC", map[string]string{"dst_mac": "01-0c-cd-01-00-01"}, nil, "multicast range"},
		{"vlan_id reserved 4095", map[string]string{"vlan_id": "4095"}, nil, "vlan_id"},
		{"vlan_id not a number", map[string]string{"vlan_id": "ten"}, nil, "vlan_id"},
		{"vlan_priority above 7", map[string]string{"vlan_priority": "8"}, nil, "vlan_priority"},
		{"conf_rev zero", map[string]string{"conf_rev": "0"}, nil, "conf_rev"},
		{"conf_rev hex", map[string]string{"conf_rev": "0x2"}, nil, "conf_rev"},
		{"conf_rev over 32 bits", map[string]string{"conf_rev": "4294967296"}, nil, "conf_rev"},
		{"position gap", nil, map[string]string{"a": "goose:0:bool", "b": "goose:2:bool"}, "position 1 is missing"},
		{"not starting at 0", nil, map[string]string{"a": "goose:1:bool"}, "position 0 is missing"},
		{"duplicate position", nil, map[string]string{"a": "goose:0:bool", "b": "goose:0:real"}, `"a" and "b" share dataset position 0`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkGooseBinding("publisher", c.config, c.signals)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("checkGooseBinding() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("checkGooseBinding() error = %v, want one containing %q", err, c.wantErr)
			}
		})
	}
}

// TestParseCanopenAddress mirrors the runner's canopen_stack.py
// _parse_address: optional node id, optional direction, 16-bit index.
func TestParseCanopenAddress(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantErr bool
	}{
		{"hex index", "sdo:0x2000", false},
		{"decimal index", "sdo:8192", false},
		{"index and direction", "sdo:0x2000:output", false},
		{"node id and index", "sdo:6:0x2000", false},
		{"node id, index, direction", "sdo:6:0x2000:input", false},
		{"wrong prefix", "pdo:0x2000", true},
		{"no index", "sdo", true},
		{"direction only", "sdo:input", true},
		{"too many parts", "sdo:1:2:3", true},
		{"index out of range", "sdo:0x10000", true},
		{"bad node id", "sdo:x:0x2000", true},
		{"bad index", "sdo:zz", true},
		{"index with a leading zero", "sdo:0014", true},
		{"node id with a leading zero", "sdo:06:0x2000", true},
		{"node id past the bus", "sdo:128:0x2000", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := parseCanopenAddress(c.addr)
			if (err != nil) != c.wantErr {
				t.Fatalf("parseCanopenAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
			}
		})
	}
}

// TestParseOpcuaAddress mirrors the runner's opcua.py _parse_node: bare
// NodeId, trailing qualifiers in either order, no duplicates, and colons,
// spaces and nsu= namespaces inside the NodeId.
func TestParseOpcuaAddress(t *testing.T) {
	cases := []struct {
		name    string
		addr    string
		wantErr bool
	}{
		{"bare node id", "ns=2;s=Temperature", false},
		{"type only", "ns=2;i=1001:int32", false},
		{"direction only", "ns=2;s=T:output", false},
		{"type then direction", "ns=2;s=T:boolean:output", false},
		{"direction then type", "ns=2;s=T:input:double", false},
		{"case-insensitive qualifiers", "ns=2;s=T:FLOAT:Output", false},
		{"every built-in type", "ns=2;s=T:uint64", false},
		{"implicit namespace 0", "i=2258", false},
		{"namespace uri", "nsu=urn:plant:line1;s=Tank Level:float:output", false},
		{"colon-bearing identifier", "ns=6;s=::Program:var", false},
		{"colon-bearing identifier with qualifiers", "ns=6;s=::Program:var:int16:output", false},
		{"unknown trailing segment is part of the identifier", "ns=2;s=T:string", false},
		{"trailing colon is part of the identifier", "ns=2;s=T:", false},
		{"empty", "", true},
		{"empty node id", ":float", true},
		{"no identifier type", "ns=2;Level", true},
		{"bare name", "Level:float", true},
		{"duplicate type", "ns=2;s=T:int32:float", true},
		{"duplicate direction", "ns=2;s=T:input:output", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := parseOpcuaAddress(c.addr)
			if (err != nil) != c.wantErr {
				t.Fatalf("parseOpcuaAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
			}
		})
	}
}

// TestCheckOpcuaBinding checks the security config: known policies and
// modes, boolean switches, the user list, the username/password pairing and
// trusted certificate files.
func TestCheckOpcuaBinding(t *testing.T) {
	cases := []struct {
		name    string
		config  map[string]string
		wantErr string
	}{
		{"defaults", map[string]string{}, ""},
		{"every field", map[string]string{"security_policy": "Aes256_Sha256_RsaPss", "security_mode": "Sign", "allow_none": "true", "auto_accept": "false", "users": "op:secret, eng:pw", "username": "op", "password": "secret", "trusted": "devices/kepware.der,devices/s7.pem"}, ""},
		{"explicit None", map[string]string{"security_policy": "None"}, ""},
		{"unknown policy", map[string]string{"security_policy": "Basic128Rsa15"}, "security_policy"},
		{"unknown mode", map[string]string{"security_mode": "Encrypt"}, "security_mode"},
		{"non-boolean switch", map[string]string{"auto_accept": "yes"}, "auto_accept"},
		{"user without password", map[string]string{"users": "op"}, "name:password"},
		{"empty user name", map[string]string{"users": ":pw"}, "name:password"},
		{"duplicate user", map[string]string{"users": "op:a,op:b"}, "listed twice"},
		{"users held in local metadata", map[string]string{"users": schema.RedactedSecret}, ""},
		{"username alone", map[string]string{"username": "op"}, "go together"},
		{"trusted not a certificate", map[string]string{"trusted": "devices/kepware.crt"}, ".der or .pem"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkOpcuaBinding("server", c.config, nil)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("checkOpcuaBinding() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("checkOpcuaBinding() = %v, want it to mention %q", err, c.wantErr)
			}
		})
	}
	if got := OpcuaPolicy(map[string]string{}); got != OpcuaDefaultPolicy {
		t.Fatalf("OpcuaPolicy(default) = %q, want %q", got, OpcuaDefaultPolicy)
	}
	if got := OpcuaTrusted(map[string]string{"trusted": " a.der , ,b.pem"}); len(got) != 2 || got[0] != "a.der" || got[1] != "b.pem" {
		t.Fatalf("OpcuaTrusted = %v", got)
	}
	if got := OpcuaApplicationURI("plc-1"); got != "urn:plc-1:opcua" {
		t.Fatalf("OpcuaApplicationURI = %q", got)
	}
}

// TestParseMqttAddress checks topics and metric names: slashes and colons
// survive, qualifiers peel from the right, wildcards and "$" topics fail.
func TestParseMqttAddress(t *testing.T) {
	cases := []struct {
		addr    string
		wantErr bool
	}{
		{"plant/tank/level", false},
		{"plant/pump/run:boolean:output", false},
		{"Tank/Setpoint:output:FLOAT", false},
		{"a:b/c", false},
		{"", true},
		{":output", true},
		{"plant/+/level", true},
		{"plant/#", true},
		{"$SYS/broker/version", true},
		{"t:int32:float", true},
	}
	for _, c := range cases {
		if err := parseMqttAddress(c.addr); (err != nil) != c.wantErr {
			t.Errorf("parseMqttAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
		}
	}
}

// TestCheckMqttBinding checks a broker maps nothing, and a client's format,
// QoS, switches, credentials and Sparkplug namespace.
func TestCheckMqttBinding(t *testing.T) {
	cases := []struct {
		name    string
		role    string
		config  map[string]string
		signals map[string]string
		wantErr string
	}{
		{"broker", "broker", map[string]string{"users": "op:pw"}, nil, ""},
		{"broker with points", "broker", nil, map[string]string{"l": "t"}, "maps no points"},
		{"broker bad user", "broker", map[string]string{"users": "op"}, nil, "name:password"},
		{"broker users held in local metadata", "broker", map[string]string{"users": schema.RedactedSecret}, nil, ""},
		{"plain client", "client", map[string]string{"qos": "1", "retain": "false", "keepalive": "30"}, nil, ""},
		{"unknown format", "client", map[string]string{"format": "xml"}, nil, "format"},
		{"bad qos", "client", map[string]string{"qos": "3"}, nil, "qos"},
		{"bad retain", "client", map[string]string{"retain": "yes"}, nil, "retain"},
		{"bad keepalive", "client", map[string]string{"keepalive": "0"}, nil, "keepalive"},
		{"username alone", "client", map[string]string{"username": "op"}, nil, "go together"},
		{"sparkplug edge", "client", map[string]string{"format": "sparkplug", "group_id": "plant", "edge_node_id": "edge1"}, nil, ""},
		{"sparkplug host", "client", map[string]string{"format": "sparkplug", "sparkplug_role": "host", "group_id": "plant", "edge_node_id": "edge1"}, nil, ""},
		{"sparkplug bad part", "client", map[string]string{"format": "sparkplug", "sparkplug_role": "primary", "group_id": "g", "edge_node_id": "e"}, nil, "sparkplug_role"},
		{"sparkplug no group", "client", map[string]string{"format": "sparkplug", "edge_node_id": "e"}, nil, "group_id"},
		{"sparkplug slash", "client", map[string]string{"format": "sparkplug", "group_id": "g", "edge_node_id": "a/b"}, nil, "edge_node_id"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkMqttBinding(c.role, c.config, c.signals)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("checkMqttBinding() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("checkMqttBinding() = %v, want it to mention %q", err, c.wantErr)
			}
		})
	}
}

// TestParseDnp3Address checks groups, indexes, direction and scale.
func TestParseDnp3Address(t *testing.T) {
	cases := []struct {
		addr    string
		wantErr bool
	}{
		{"bi:0", false},
		{"ai:3:0.01", false},
		{"ao:2:0.1:OUTPUT", false},
		{"bo:7:output", false},
		{"counter:65535", false},
		{"bi:0:input:1", false},
		{"bi:0::input", false},
		{"xx:0", true},
		{"bi", true},
		{"bi:-1", true},
		{"ai:65536", true},
		{"bi:0:output", true},
		{"counter:0:output", true},
		{"bi:0:0.5", true},
		{"ai:0:0", true},
		{"ai:0:1:2", true},
		{"bo:0:input:output", true},
		{"ai:0:high", true},
	}
	for _, c := range cases {
		if err := parseDnp3Address(c.addr); (err != nil) != c.wantErr {
			t.Errorf("parseDnp3Address(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
		}
	}
}

// TestCheckDnp3Binding checks unique group:index pairs, link addresses,
// command mode and integrity interval.
func TestCheckDnp3Binding(t *testing.T) {
	cases := []struct {
		name    string
		config  map[string]string
		signals map[string]string
		wantErr string
	}{
		{"valid", map[string]string{"outstation_address": "1024", "master_address": "1", "command_mode": "sbo", "integrity_interval": "30"}, map[string]string{"a": "bi:0", "b": "bo:0:output"}, ""},
		{"shared index", nil, map[string]string{"a": "ai:1", "b": "ai:1:0.1"}, `dnp3 signals "a" and "b" share ai:1`},
		{"reserved link address", map[string]string{"master_address": "65520"}, nil, "master_address"},
		{"unknown mode", map[string]string{"command_mode": "push"}, nil, "command_mode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkDnp3Binding("master", c.config, c.signals)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("checkDnp3Binding() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("checkDnp3Binding() = %v, want it to mention %q", err, c.wantErr)
			}
		})
	}
}

// TestCheckEnipBinding checks the class 1 I/O settings.
func TestCheckEnipBinding(t *testing.T) {
	cases := []struct {
		name    string
		config  map[string]string
		wantErr string
	}{
		{"defaults", nil, ""},
		{"all set", map[string]string{"implicit_io": "true", "input_assembly": "101", "output_assembly": "151", "config_assembly": "1", "rpi": "20", "timeout_multiplier": "3"}, ""},
		{"bad switch", map[string]string{"implicit_io": "on"}, "implicit_io"},
		{"assembly out of range", map[string]string{"input_assembly": "0"}, "input_assembly"},
		{"shared assembly", map[string]string{"input_assembly": "150", "output_assembly": "150"}, "both assembly 150"},
		{"assembly shared with a default", map[string]string{"input_assembly": "150"}, "both assembly 150"},
		{"rpi not a number", map[string]string{"rpi": "nan"}, "rpi"},
		{"rpi too fast", map[string]string{"rpi": "5"}, "rpi"},
		{"multiplier out of range", map[string]string{"timeout_multiplier": "8"}, "timeout_multiplier"},
		{"identity", map[string]string{"vendor_id": "1", "product_code": "0x00a6", "revision": "20.13", "serial_number": "0xc0ffee", "product_name": "1769-L33ER/A LOGIX5333ER"}, ""},
		{"vendor not a number", map[string]string{"vendor_id": "acme"}, "vendor_id"},
		{"serial with a leading zero", map[string]string{"serial_number": "0014"}, "leading zero"},
		{"product code over a UINT", map[string]string{"product_code": "65536"}, "product_code"},
		{"serial over a UDINT", map[string]string{"serial_number": "0x100000000"}, "serial_number"},
		{"revision without minor", map[string]string{"revision": "20"}, "major.minor"},
		{"revision on instance addressing", map[string]string{"revision": "21.1"}, "Symbol Instance"},
		{"product name over an SSTRING", map[string]string{"product_name": strings.Repeat("x", 256)}, "product_name"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkEnipBinding("server", c.config, nil)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("checkEnipBinding() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("checkEnipBinding() = %v, want it to mention %q", err, c.wantErr)
			}
		})
	}
}

// TestParseMmsAddress checks references, functional constraints and directions.
func TestParseMmsAddress(t *testing.T) {
	cases := []struct {
		addr    string
		wantErr bool
	}{
		{"mms:relayPROT/XCBR1.Pos.stVal", false},
		{"mms:relayPROT/MMXU1.TotW.mag.f:MX", false},
		{"mms:relayPROT/MMXU1.TotW.mag.f::MX", false},
		{"mms:relayPROT/PTOC1.StrVal.setMag.f:output:sp", false},
		{"goose:0:bool", true},
		{"mms:noslash", true},
		{"mms:/a", true},
		{"mms:a/b:ZZ", true},
		{"mms:a/b:ST:MX", true},
		{"mms:a/b:input:output", true},
	}
	for _, c := range cases {
		if err := parseMmsAddress(c.addr); (err != nil) != c.wantErr {
			t.Errorf("parseMmsAddress(%q) error = %v, wantErr %v", c.addr, err, c.wantErr)
		}
	}
	if !mmsFeeds("client", "mms:a/b") || mmsFeeds("client", "mms:a/b:SP:output") {
		t.Fatal("mmsFeeds: an input is fed, an output is not")
	}
}

// TestCheckGooseIcdBinding checks both roles name their interface and model,
// and a subscriber its control block.
func TestCheckGooseIcdBinding(t *testing.T) {
	full := map[string]string{"iface": "eth1", "model_config": "files/m.cfg", "gocb": "gcbEvents"}
	if err := checkGooseIcdBinding("subscriber", full, nil); err != nil {
		t.Fatalf("full subscriber: %v", err)
	}
	if err := checkGooseIcdBinding("publisher", map[string]string{"iface": "eth1", "model_config": "m.cfg"}, nil); err != nil {
		t.Fatalf("publisher: %v", err)
	}
	for _, key := range []string{"iface", "model_config", "gocb"} {
		config := map[string]string{}
		for k, v := range full {
			if k != key {
				config[k] = v
			}
		}
		if err := checkGooseIcdBinding("subscriber", config, nil); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("subscriber without %s: %v", key, err)
		}
	}
}
