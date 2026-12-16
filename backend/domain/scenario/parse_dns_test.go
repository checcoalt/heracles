package scenario

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"heracles/backend/schema"
)

// TestParseResolverRoundTrips checks a node's resolver survives parse and
// encode, and that an invalid one fails the parse with the field named.
func TestParseResolverRoundTrips(t *testing.T) {
	const y = `
id: s
nodes:
  - name: orchestrator
    image: img
    resolver: 1.1.1.1
`
	sc, err := Parse([]byte(y))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := sc.Nodes[0].Resolver; got != "1.1.1.1" {
		t.Fatalf("Resolver = %q, want 1.1.1.1", got)
	}
	if raw := toRawNodes(sc.Nodes); raw[0].Resolver != "1.1.1.1" {
		t.Fatalf("encoded Resolver = %q, want 1.1.1.1", raw[0].Resolver)
	}

	_, err = Parse([]byte(strings.Replace(y, "1.1.1.1", "dns-1", 1)))
	if err == nil || !strings.Contains(err.Error(), "resolver") {
		t.Fatalf("Parse with an invalid resolver = %v, want an error naming the resolver", err)
	}
}

// TestParseProxyRoundTrips checks a proxy node's block survives parse and
// encode.
func TestParseProxyRoundTrips(t *testing.T) {
	sc, err := Parse([]byte(proxyScenario("proxy", "    proxy:\n      upstream: github.com\n      ports: [443, 22]\n")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := &schema.ProxyConfig{Upstream: "github.com", Ports: []int{443, 22}}
	if got := sc.Nodes[0].Proxy; !reflect.DeepEqual(got, want) {
		t.Fatalf("Proxy = %+v, want %+v", got, want)
	}
	if raw := toRawNodes(sc.Nodes); !reflect.DeepEqual(raw[0].Proxy, &rawProxy{Upstream: "github.com", Ports: []int{443, 22}}) {
		t.Fatalf("encoded Proxy = %+v", raw[0].Proxy)
	}
}

// TestParseProxyRules checks the block is required exactly for runtime
// proxy, that a proxy may not author its own egress or protocols, and that
// an invalid block fails with the field named.
func TestParseProxyRules(t *testing.T) {
	const block = "    proxy:\n      upstream: github.com\n      ports: [443]\n"
	for name, y := range map[string]string{
		"proxy without block":  proxyScenario("proxy", ""),
		"block on image node":  proxyScenario("image", block),
		"authored egress":      proxyScenario("proxy", block+"    egress:\n      mode: internet\n"),
		"protocols on a proxy": proxyScenario("proxy", block+"    protocols:\n      - protocol: modbus\n        role: server\n"),
	} {
		if _, err := Parse([]byte(y)); err == nil {
			t.Errorf("%s: expected a parse error", name)
		}
	}
	_, err := Parse([]byte(proxyScenario("proxy", "    proxy:\n      upstream: github.com\n")))
	if err == nil || !strings.Contains(err.Error(), "proxy") {
		t.Fatalf("Parse with no ports = %v, want an error naming the proxy block", err)
	}
}

// TestParseProxyTakesNoGateway checks a proxy may hold an address on an
// interface but no gateway: the gateway would replace the management default
// route the proxy reaches its upstream through.
func TestParseProxyTakesNoGateway(t *testing.T) {
	const doc = `
id: s
nodes:
    - name: vendor
      runtime: proxy
      image: alpine/socat
      proxy: {upstream: github.com, ports: [443]}
      interfaces:
        - name: eth1
          address: 10.30.0.20/24%s
    - {name: ews, image: img, interfaces: [{name: eth1, address: 10.30.0.30/24}]}
links:
    - endpoints: [{node: vendor, iface: eth1}, {node: ews, iface: eth1}]
`
	if _, err := Parse([]byte(fmt.Sprintf(doc, ""))); err != nil {
		t.Fatalf("proxy with an address: %v", err)
	}
	_, err := Parse([]byte(fmt.Sprintf(doc, "\n      gateway: 10.30.0.1")))
	if err == nil || !strings.Contains(err.Error(), "management interface") {
		t.Fatalf("proxy with a gateway = %v, want the management-route error", err)
	}
}

// TestParseDNSScenarioRoundTrips checks a dns node's zone and a consumer's
// node-reference resolver survive parse and encode.
func TestParseDNSScenarioRoundTrips(t *testing.T) {
	sc, err := Parse([]byte(dnsScenario))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := &schema.DNSConfig{Records: map[string]string{"hmi.plant.local": "hmi-1"}}
	if !reflect.DeepEqual(sc.Nodes[0].DNS, want) || sc.Nodes[1].Resolver != "dns-1" {
		t.Fatalf("DNS = %+v, Resolver = %q", sc.Nodes[0].DNS, sc.Nodes[1].Resolver)
	}
	raw := toRawNodes(sc.Nodes)
	if !reflect.DeepEqual(raw[0].DNS, &rawDNS{Records: want.Records}) || raw[1].Resolver != "dns-1" {
		t.Fatalf("encoded DNS = %+v, Resolver = %q", raw[0].DNS, raw[1].Resolver)
	}
}

// TestParseDNSRules checks the block is required exactly for runtime dns,
// that a dns node may not bind protocols, and that a resolver naming a node
// that is not a dns server fails the parse.
func TestParseDNSRules(t *testing.T) {
	for name, y := range map[string]string{
		"dns without block": strings.Replace(dnsScenario, "    dns:\n      records:\n        hmi.plant.local: hmi-1\n", "", 1),
		"block on image":    strings.Replace(dnsScenario, "runtime: dns", "runtime: image", 1),
		"resolver to image": strings.Replace(dnsScenario, "resolver: dns-1", "resolver: sw", 1),
		"record to nothing": strings.Replace(dnsScenario, "hmi.plant.local: hmi-1", "hmi.plant.local: ghost", 1),
		"protocols on dns":  strings.Replace(dnsScenario, "    image: img\n    dns:", "    image: img\n    protocols:\n      - protocol: modbus\n        role: server\n    dns:", 1),
	} {
		if _, err := Parse([]byte(y)); err == nil {
			t.Errorf("%s: expected a parse error", name)
		}
	}
}

// proxyScenario is a one-node scenario whose node carries body under its
// name, image and runtime lines.
func proxyScenario(runtime, body string) string {
	return "id: s\nnodes:\n  - name: gh\n    runtime: " + runtime + "\n    image: img\n" + body
}

// dnsScenario is a dns node and a consumer on one link, the consumer
// resolving through the dns node, plus an unlinked plain node.
const dnsScenario = `
id: s
nodes:
  - name: dns-1
    runtime: dns
    image: img
    dns:
      records:
        hmi.plant.local: hmi-1
    interfaces: [{name: eth1, address: 10.0.9.2/24}]
  - name: hmi-1
    image: img
    resolver: dns-1
    interfaces: [{name: eth1, address: 10.0.9.3/24}]
  - name: sw
    image: img
links:
  - endpoints: [{node: dns-1, iface: eth1}, {node: hmi-1, iface: eth1}]
`
