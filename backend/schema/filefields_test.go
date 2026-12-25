package schema

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// stringFields calls visit with every string of v, the ones of an empty value
// made up on the way, and its path; a named string type is an enum, no path.
func stringFields(v reflect.Value, path string, visit func(path string, v reflect.Value)) {
	switch v.Kind() {
	case reflect.String:
		if v.Type() == reflect.TypeFor[string]() {
			visit(path, v)
		}
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		stringFields(v.Elem(), path, visit)
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		stringFields(v.Index(0), path, visit)
	case reflect.Map:
		// Its keys and values are names: none is a path
		visit(path, reflect.Value{})
	case reflect.Struct:
		for f, field := range v.Fields() {
			stringFields(field, strings.TrimPrefix(path+"."+f.Name, "."), visit)
		}
	}
}

// TestEveryStringFieldIsAFileOrNot checks each string field of a node and of a
// drawing either follows a renamed file or is listed here as no file, so a new
// field that names one is not forgotten.
func TestEveryStringFieldIsAFileOrNot(t *testing.T) {
	top := Topology{Nodes: make([]Node, 1), Annotations: make([]Annotation, 1)}
	each := func(visit func(path string, v reflect.Value)) {
		stringFields(reflect.ValueOf(&top.Nodes[0]).Elem(), "Node", visit)
		stringFields(reflect.ValueOf(&top.Annotations[0]).Elem(), "Annotation", visit)
	}
	each(func(_ string, v reflect.Value) {
		if v.IsValid() {
			v.SetString("files/old")
		}
	})
	top.RenameFile("files/old", "files/new")
	files, others := map[string]bool{}, map[string]bool{}
	each(func(path string, v reflect.Value) {
		if v.IsValid() && v.String() == "files/new" {
			files[path] = true
		} else {
			others[path] = true
		}
	})
	wantFiles := []string{
		"Annotation.Path", "Node.Binds", "Node.Controller.Script", "Node.OpenPLC.Program", "Node.Plant.FMU",
		"Node.Plant.Script", "Node.Script", "Node.SeedFiles.Src", "Node.VM.Disk", "Node.VM.Initrd",
		"Node.VM.USBImage",
	}
	wantOthers := []string{
		"Annotation.Alt", "Annotation.Color", "Annotation.EndAnchor.Node", "Annotation.ID", "Annotation.Label",
		"Annotation.Protocol", "Annotation.StartAnchor.Node", "Annotation.Sublabel", "Annotation.Text",
		"Node.Category", "Node.Cmd", "Node.Configured", "Node.Controller.Inputs", "Node.Controller.Outputs",
		"Node.DNS.Records", "Node.Egress.Allow", "Node.Env", "Node.Gateway", "Node.Hardware.Port", "Node.ID",
		"Node.Image.Build.Dockerfile", "Node.Image.Packages.Apt", "Node.Image.Packages.Base",
		"Node.Image.Packages.Pip", "Node.Image.Ref", "Node.Interfaces.Address", "Node.Interfaces.MAC",
		"Node.Interfaces.Name", "Node.Interfaces.Radio.Bridge", "Node.Interfaces.Radio.MACAllowlist",
		"Node.Interfaces.Radio.MACDenylist", "Node.Interfaces.Radio.Port", "Node.Interfaces.Radio.SSID",
		"Node.Interfaces.Radio.Security.Enterprise.CACert", "Node.Interfaces.Radio.Security.Enterprise.ClientCert",
		"Node.Interfaces.Radio.Security.Enterprise.ClientKey", "Node.Interfaces.Radio.Security.Enterprise.Identity",
		"Node.Interfaces.Radio.Security.Enterprise.Password",
		"Node.Interfaces.Radio.Security.Enterprise.RadiusServerAddr",
		"Node.Interfaces.Radio.Security.Enterprise.RadiusSharedSecret", "Node.Interfaces.Radio.Security.Passphrase",
		"Node.ModelProviders.APIKey", "Node.ModelProviders.BaseURL", "Node.ModelProviders.Model",
		"Node.ModelProviders.Name", "Node.Name", "Node.NetworkDevice.CustomLines", "Node.NetworkDevice.Dnat.DestIP",
		"Node.NetworkDevice.ForwardAllow.DstIP", "Node.NetworkDevice.ForwardAllow.InIface",
		"Node.NetworkDevice.ForwardAllow.OutIface", "Node.NetworkDevice.ForwardAllow.SrcIP",
		"Node.NetworkDevice.ForwardAllow.SrcMAC", "Node.NetworkDevice.Mirrors.From", "Node.NetworkDevice.Mirrors.To",
		"Node.NetworkDevice.NAT", "Node.NetworkDevice.RateLimit.Iface", "Node.NetworkDevice.RateLimit.Rate",
		"Node.NetworkDevice.Routes.Destination", "Node.NetworkDevice.Routes.Via",
		"Node.NetworkDevice.Routing.BGP.Neighbors.Address", "Node.NetworkDevice.Routing.BGP.Neighbors.Password",
		"Node.NetworkDevice.Routing.BGP.Neighbors.PrefixesIn", "Node.NetworkDevice.Routing.BGP.Neighbors.PrefixesOut",
		"Node.NetworkDevice.Routing.BGP.Networks", "Node.NetworkDevice.Routing.ISIS.Auth.Key",
		"Node.NetworkDevice.Routing.ISIS.Interfaces.Iface", "Node.NetworkDevice.Routing.ISIS.NET",
		"Node.NetworkDevice.Routing.OSPF.Auth.Key", "Node.NetworkDevice.Routing.OSPF.Interfaces.Area",
		"Node.NetworkDevice.Routing.OSPF.Interfaces.Iface", "Node.NetworkDevice.Routing.RIP.Auth.Key",
		"Node.NetworkDevice.Routing.RIP.Interfaces.Iface", "Node.NetworkDevice.Routing.RouterID",
		"Node.NetworkDevice.Routing.VRRP.Iface", "Node.NetworkDevice.Routing.VRRP.VirtualIPs",
		"Node.NetworkDevice.VPN.Address", "Node.NetworkDevice.VPN.Peers.AllowedIPs",
		"Node.NetworkDevice.VPN.Peers.Endpoint", "Node.NetworkDevice.VPN.Peers.PublicKey",
		"Node.NetworkDevice.VPN.PrivateKey", "Node.NetworkDevice.Vlans.Addresses.Address",
		"Node.NetworkDevice.Vlans.Iface", "Node.OpenPLC.IO", "Node.OpenPLC.Inputs", "Node.OpenPLC.Outputs",
		"Node.Plant.Actuators", "Node.Plant.Device", "Node.Plant.Sensors", "Node.Protocols.Config",
		"Node.Protocols.Protocol", "Node.Protocols.Role", "Node.Protocols.Signals", "Node.Proxy.Upstream",
		"Node.Resolver", "Node.Resources.CPUSet", "Node.Security.SecurityOpt", "Node.Security.User",
		"Node.Security.UsernsMode", "Node.SeedFiles.Dst", "Node.Type", "Node.UI.Description", "Node.UI.Icon",
		"Node.UI.Label", "Node.URL", "Node.VM.CPUModel", "Node.VM.KernelArgs",
	}
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, wantFiles) {
		t.Errorf("fields that name a file = %q,\nwant %q", got, wantFiles)
	}
	if got := slices.Sorted(maps.Keys(others)); !slices.Equal(got, wantOthers) {
		unlisted := slices.DeleteFunc(got, func(path string) bool { return slices.Contains(wantOthers, path) })
		gone := slices.DeleteFunc(wantOthers, func(path string) bool { return others[path] })
		t.Errorf("new fields %q: visit each in EachFile if it names a file, or list it here; listed but gone: %q", unlisted, gone)
	}
}
