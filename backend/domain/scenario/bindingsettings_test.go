package scenario

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestBindingFaults checks the shipped descriptors find a role the protocol
// lacks, a setting the role has not and a value out of its kind, range, options
// or pattern, naming the setting, and nothing in what they allow.
func TestBindingFaults(t *testing.T) {
	protocols := libraryProtocolTypes(t)
	cases := []struct {
		protocol, role, key, value, wantErr string
	}{
		{"modbus_tcp", "overlord", "port", "502", `has no role "overlord"`},
		{"goose", "server", "iface", "eth1", `has no role "server"`},
		{"modbus_tcp", "server", "prot", "502", `the modbus_tcp server has no setting "prot"`},
		{"modbus_tcp", "server", "timeout", "1", `the modbus_tcp server has no setting "timeout"`},
		{"modbus_tcp", "server", "interval", "1", `the modbus_tcp server has no setting "interval"`},
		{"canopen", "slave", "interval", "1", `the canopen slave has no setting "interval"`},
		{"modbus_tcp", "client", "timeout", "1", ""},
		{"modbus_tcp", "server", "port", "502", ""},
		{"modbus_tcp", "server", "port", "", ""},
		{"modbus_tcp", "server", "port", "0", "from 1 to 65535"},
		{"modbus_tcp", "server", "port", "65535", ""},
		{"modbus_tcp", "server", "port", "65536", "from 1 to 65535"},
		{"modbus_tcp", "server", "port", "abc", "a whole number"},
		{"modbus_tcp", "server", "port", "0502", "a whole number"},
		{"modbus_tcp", "server", "port", "5e2", "a whole number"},
		{"modbus_tcp", "client", "device_id", "0", ""},
		{"modbus_tcp", "server", "byte_order", "abcd", "want ABCD, CDAB, BADC, DCBA"},
		{"modbus_tcp", "server", "register_map", "s7", "register_map"},
		{"canopen", "master", "interval", "0.5", ""},
		{"canopen", "master", "interval", "0", "at least 0.001"},
		{"canopen", "master", "interval", "-1", "at least 0.001"},
		{"canopen", "master", "interval", "nan", "a number"},
		{"canopen", "master", "interval", "inf", "a number"},
		{"canopen", "master", "interval", "0x1p2", "a number"},
		{"goose", "publisher", "dst_mac", "01:0c:cd:01:00:00", ""},
		{"goose", "publisher", "dst_mac", "01:0c:cd:01:02:00", "dst_mac"},
		{"goose", "publisher", "dst_mac", "01-0c-cd-01-00-01", "dst_mac"},
		{"goose", "publisher", "vlan_id", "4094", ""},
		{"goose", "publisher", "vlan_id", "4095", "vlan_id"},
		{"goose", "publisher", "vlan_priority", "8", "vlan_priority"},
		{"goose", "publisher", "conf_rev", "4294967295", ""},
		{"goose", "publisher", "conf_rev", "0", "conf_rev"},
		{"goose", "publisher", "conf_rev", "0x2", "conf_rev"},
		{"goose", "publisher", "conf_rev", "4294967296", "conf_rev"},
		{"opcua", "server", "security_policy", "None", ""},
		{"opcua", "server", "security_policy", "Basic128Rsa15", "security_policy"},
		{"opcua", "server", "security_mode", "Encrypt", "security_mode"},
		{"opcua", "server", "auto_accept", "true", ""},
		{"opcua", "server", "auto_accept", "yes", "true or false"},
		{"mqtt", "client", "format", "xml", "format"},
		{"mqtt", "client", "qos", "3", "qos"},
		{"mqtt", "client", "keepalive", "0", "at least 1"},
		{"mqtt", "client", "edge_node_id", "a/b", "edge_node_id"},
		{"mqtt", "client", "sparkplug_role", "primary", "sparkplug_role"},
		{"mqtt", "broker", "users", schema.RedactedSecret, ""},
		{"dnp3", "master", "master_address", "65520", "master_address"},
		{"dnp3", "master", "command_mode", "push", "command_mode"},
		{"ethernet_ip", "client", "rpi", "5", "at least 10"},
		{"ethernet_ip", "client", "timeout_multiplier", "7", ""},
		{"ethernet_ip", "client", "timeout_multiplier", "8", "timeout_multiplier"},
		{"ethernet_ip", "server", "input_assembly", "0", "input_assembly"},
		{"ethernet_ip", "server", "implicit_io", "on", "implicit_io"},
		{"not_in_the_library", "x", "y", "z", `has no role "x"`},
	}
	for _, c := range cases {
		t.Run(c.protocol+" "+c.role+" "+c.key+"="+c.value, func(t *testing.T) {
			err := errors.Join(bindingFaults(schema.ProtocolBinding{Protocol: c.protocol, Role: c.role, Config: map[string]string{c.key: c.value}}, protocols)...)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("bindingFaults() = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("bindingFaults() = %v, want %q", err, c.wantErr)
			}
		})
	}
}

// TestBindingFaultsKeepSecretsOut checks the fault of a malformed secret names
// the setting and never quotes its value.
func TestBindingFaultsKeepSecretsOut(t *testing.T) {
	err := errors.Join(bindingFaults(schema.ProtocolBinding{Protocol: "mqtt", Role: "broker", Config: map[string]string{"users": "hunter2"}}, libraryProtocolTypes(t))...)
	if err == nil || !strings.Contains(err.Error(), "users is malformed") || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("bindingFaults() = %v, want the setting named without its value", err)
	}
}

// TestBindingProblems checks the deploy check reports each required setting
// its role leaves unset, a wrong value written by hand, and nothing on a
// complete binding or on a setting another role requires.
func TestBindingProblems(t *testing.T) {
	protocols := libraryProtocolTypes(t)
	missing := func(key string) problemKey {
		return problemKey{CodeProtocolSettingMissing, ProblemTarget{TargetNode, "n", key}, SectionProtocols}
	}
	invalid := problemKey{CodeProtocolSettingInvalid, ProblemTarget{TargetNode, "n", ""}, SectionProtocols}
	cases := []struct {
		name    string
		binding schema.ProtocolBinding
		want    []problemKey
	}{
		{"client without host or port", schema.ProtocolBinding{Protocol: "modbus_tcp", Role: "client"}, []problemKey{missing("host"), missing("port")}},
		{"server needs no host", schema.ProtocolBinding{Protocol: "modbus_tcp", Role: "server", Config: map[string]string{"port": "502"}}, nil},
		{"goose publisher", schema.ProtocolBinding{Protocol: "goose", Role: "publisher", Config: map[string]string{"iface": "eth1"}},
			[]problemKey{missing("dst_mac"), missing("appid"), missing("gocbref"), missing("dataset_ref")}},
		{"icd subscriber needs its control block", schema.ProtocolBinding{Protocol: "goose_icd", Role: "subscriber", Config: map[string]string{"iface": "eth1", "model_config": "m.cfg"}},
			[]problemKey{missing("gocb")}},
		{"wrong value", schema.ProtocolBinding{Protocol: "modbus_tcp", Role: "server", Config: map[string]string{"port": "abc"}}, []problemKey{invalid}},
		{"unknown role", schema.ProtocolBinding{Protocol: "mms", Role: "server"}, []problemKey{invalid, missing("host")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := bindingProblems([]schema.Node{{Name: "n", Protocols: []schema.ProtocolBinding{c.binding}}}, protocols)
			if keys := keysOf(got); len(keys) != len(c.want) || len(keys) > 0 && !reflect.DeepEqual(keys, c.want) {
				t.Fatalf("bindingProblems() = %+v, want %+v", keys, c.want)
			}
		})
	}
}
