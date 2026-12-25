package scenario

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"

	"heracles/backend/domain/openplc"
	"heracles/backend/schema"
)

// cpusetPattern matches a Linux cgroup cpuset list: comma-separated core
// indices or inclusive ranges (e.g. "0-2", "0,2,4", "0-1,4").
var cpusetPattern = regexp.MustCompile(`^\d+(-\d+)?(,\d+(-\d+)?)*$`)

// nodeNamePattern is the charset Docker accepts in a container name, which
// deploy derives from the node name; it also keeps the name one path element.
var nodeNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// userPattern matches Docker's User syntax: a numeric or named user,
// optionally followed by a numeric or named group ("uid", "uid:gid",
// "name", "name:group").
var userPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+(:[a-zA-Z0-9_.-]+)?$`)

// Node validation: every check names the offending field in its error.

// validateResources checks resource limits are non-negative and cpuset well-formed;
// all-zero limits, or none, yield nil.
func validateResources(rr *schema.Resources) (*schema.Resources, error) {
	if rr == nil {
		return nil, nil
	}
	if rr.CPU < 0 {
		return nil, fmt.Errorf("resources cpu must be non-negative, got %g", rr.CPU)
	}
	if rr.MemoryMiB < 0 || rr.MemoryMiB > math.MaxInt32 {
		return nil, fmt.Errorf("resources memory_mib must be between 0 and %d, got %d", math.MaxInt32, rr.MemoryMiB)
	}
	if rr.CPUSet != "" && !cpusetPattern.MatchString(rr.CPUSet) {
		return nil, fmt.Errorf("resources cpuset %q must be a Linux cpuset list (e.g. \"0-2\", \"0,2,4\")", rr.CPUSet)
	}
	if rr.CPU == 0 && rr.MemoryMiB == 0 && rr.CPUSet == "" {
		return nil, nil
	}
	out := *rr
	return &out, nil
}

// validateSecurity checks a node's container security overrides (user syntax,
// non-negative pids_limit, non-empty security_opt without no-new-privileges,
// which allow_new_privileges owns, known cap_add).
func validateSecurity(rr *schema.ContainerSecurity) (*schema.ContainerSecurity, error) {
	if rr == nil {
		return nil, nil
	}
	if rr.User != "" && !userPattern.MatchString(rr.User) {
		return nil, fmt.Errorf("security user %q must be \"uid[:gid]\" or \"name[:group]\"", rr.User)
	}
	if rr.PidsLimit != nil && *rr.PidsLimit < 0 {
		return nil, fmt.Errorf("security pids_limit must be non-negative, got %d", *rr.PidsLimit)
	}
	for _, opt := range rr.SecurityOpt {
		if opt == "" {
			return nil, errors.New("security security_opt entries must not be empty")
		}
		// allow_new_privileges is the one switch for this option
		if strings.HasPrefix(opt, "no-new-privileges") {
			return nil, fmt.Errorf("security security_opt %q: set allow_new_privileges instead", opt)
		}
	}
	for _, c := range rr.CapAdd {
		if !c.Valid() {
			return nil, fmt.Errorf("security cap_add: %q is not a known Linux capability", c)
		}
	}
	out := *rr
	return &out, nil
}

// validateEgress checks a node's egress policy: mode none (default), internet or
// allowlist, with a non-empty list of "host:port" entries only for allowlist.
func validateEgress(rr *schema.Egress) (*schema.Egress, error) {
	if rr == nil {
		return nil, nil
	}
	mode := rr.Mode
	if rr.Mode == "" {
		mode = schema.EgressNone
	}
	if !mode.Valid() {
		return nil, fmt.Errorf("egress mode %q must be one of none, internet, allowlist", rr.Mode)
	}
	if mode == schema.EgressAllowlist {
		if len(rr.Allow) == 0 {
			return nil, errors.New(`egress mode "allowlist" requires at least one entry in allow`)
		}
		for _, a := range rr.Allow {
			if err := validateEgressAllowEntry(a); err != nil {
				return nil, err
			}
		}
	} else if len(rr.Allow) > 0 {
		return nil, fmt.Errorf("egress allow is only valid with mode \"allowlist\", got mode %q", mode)
	}
	return &schema.Egress{Mode: mode, Allow: rr.Allow}, nil
}

// validateResolver checks a node's resolver: empty, or a well-formed target
// on a runtime that resolves names -- one whose container does, or a vm,
// whose guest is handed the resolver by the runner's DHCP.
func validateResolver(runtime schema.Runtime, resolver string) error {
	if resolver == "" {
		return nil
	}
	if !runtime.RunsInContainer() && runtime != schema.RuntimeVM {
		return fmt.Errorf("runtime %q must not set a resolver", runtime)
	}
	return validateTargetSyntax(resolver)
}

// validateEgressAllowEntry checks one Egress.Allow entry is "host:port" with
// host a hostname, an IPv4 address or an IPv4 CIDR.
func validateEgressAllowEntry(entry string) error {
	host, port, ok := strings.Cut(entry, ":")
	if !ok || host == "" {
		return fmt.Errorf("egress allow entry %q must be \"host:port\"", entry)
	}
	if !isIPv4OrPrefix(host) && !isHostname(host) {
		return fmt.Errorf("egress allow entry %q: %q must be a hostname, an IPv4 address, or an IPv4 CIDR", entry, host)
	}
	if _, err := schema.ParsePort(port); err != nil {
		return fmt.Errorf("egress allow entry %q: %w", entry, err)
	}
	return nil
}

// validateHardware checks a hardware attachment: the closed kind,
// a logical port name, and a claim mode defaulting to macvlan.
func validateHardware(rh schema.HardwareSpec) (schema.HardwareSpec, error) {
	if !rh.Kind.Valid() {
		return schema.HardwareSpec{}, fmt.Errorf("unknown kind %q; want ethernet (a real radio is an interface's radio.port)", rh.Kind)
	}
	if rh.Port == "" {
		return schema.HardwareSpec{}, errors.New("port is required: the logical name a host's [hardware.ports] resolves")
	}
	if rh.Mode == "" {
		rh.Mode = schema.HardwareModeMacvlan
	}
	if !rh.Mode.Valid() {
		return schema.HardwareSpec{}, fmt.Errorf("unknown mode %q; want macvlan or passthrough", rh.Mode)
	}
	return rh, nil
}

// validate turns a decoded node into a Node: its identity, then host
// access, command, runtime blocks, protocols, radios and posture.
func (rn rawNode) validate() (schema.Node, error) {
	runtime, err := rn.validateIdentity()
	if err != nil {
		return schema.Node{}, err
	}
	node := schema.Node{ID: rn.ID, Name: rn.Name, Type: rn.Type, Runtime: runtime, Env: rn.Env, Category: rn.Category, UI: rn.UI, URL: rn.URL}
	for _, step := range []func(*schema.Node) error{
		rn.validateHostAccess,
		rn.validateCommand,
		rn.validateRuntimeBlocks,
		rn.validateProtocols,
		rn.validateInterfaces,
		rn.validatePosture,
	} {
		if err := step(&node); err != nil {
			return schema.Node{}, err
		}
	}
	return node, nil
}

// validateIdentity checks the node's name (it names containers and host paths)
// and returns its runtime, image by default.
func (rn rawNode) validateIdentity() (schema.Runtime, error) {
	if rn.Name == "" {
		return "", errors.New("name is required")
	}
	if !nodeNamePattern.MatchString(rn.Name) {
		return "", fmt.Errorf("node name %q must start with a letter or digit and hold only letters, digits, '_', '.' and '-'", rn.Name)
	}
	runtime := schema.Runtime(rn.Runtime)
	if rn.Runtime == "" {
		runtime = schema.RuntimeImage
	}
	if !runtime.Valid() {
		return "", fmt.Errorf("unknown runtime %q", rn.Runtime)
	}
	return runtime, nil
}

// validateHostAccess checks the node's binds and published ports, none of
// which a hardware envelope or a bus can use, nor a vm the binds.
func (rn rawNode) validateHostAccess(node *schema.Node) error {
	binds, err := schema.ParseBinds(rn.Binds)
	if err != nil {
		return err
	}
	ports, err := schema.ParsePublishedPorts(rn.PublishedPorts)
	if err != nil {
		return err
	}
	if !node.Runtime.RunsInContainer() {
		what := map[schema.Runtime]string{
			schema.RuntimeHardware: "its container is an empty envelope", schema.RuntimeBus: "it is a shared medium",
			schema.RuntimeVM: "its guest does not see the files of its container",
		}[node.Runtime]
		switch {
		case len(binds) > 0:
			return fmt.Errorf("runtime %s must not set binds; %s", node.Runtime, what)
		case len(ports) > 0 && node.Runtime != schema.RuntimeVM:
			return fmt.Errorf("runtime %s must not set published_ports; %s", node.Runtime, what)
		}
	}
	node.Binds, node.PublishedPorts = binds, ports
	return nil
}

// validateCommand checks the image source and what the node runs: cmd only
// on image and network nodes, and on a network node at most one of cmd,
// script and network_device, on an FRR image when the device needs one.
func (rn rawNode) validateCommand(node *schema.Node) error {
	src, err := rn.Image.validate()
	if err != nil {
		return fmt.Errorf("image: %w", err)
	}
	if err := validateImageForRuntime(node.Runtime, src); err != nil {
		return err
	}
	node.Image = src
	cmd := rn.Cmd
	switch node.Runtime {
	case schema.RuntimeImage, schema.RuntimeNetwork:
		node.Cmd = cmd
	default:
		if len(cmd) > 0 {
			return fmt.Errorf("runtime %q must not set cmd", node.Runtime)
		}
	}
	switch {
	case node.Runtime == schema.RuntimeNetwork:
		if countSet(len(cmd) > 0, rn.Script != "", rn.NetworkDevice != nil) > 1 {
			return errors.New("a network node must set at most one of cmd, script, network_device")
		}
		nd, err := rn.NetworkDevice.validate()
		if err != nil {
			return fmt.Errorf("network_device: %w", err)
		}
		if err := validateFRRImage(node.Image, nd); err != nil {
			return err
		}
		node.Script, node.NetworkDevice = rn.Script, nd
	case rn.Script != "":
		return fmt.Errorf("runtime %q must not set script", node.Runtime)
	case rn.NetworkDevice != nil:
		return fmt.Errorf("runtime %q must not set network_device", node.Runtime)
	}
	return nil
}

// countSet counts the true values of set.
func countSet(set ...bool) int {
	n := 0
	for _, s := range set {
		if s {
			n++
		}
	}
	return n
}

// blockMatchesRuntime refuses a runtime block present on another runtime,
// or missing on its own one.
func blockMatchesRuntime(present bool, runtime, want schema.Runtime, name string) error {
	if present != (runtime == want) {
		return fmt.Errorf("a %s block is required for runtime %s and forbidden otherwise", name, want)
	}
	return nil
}

// validateRuntimeBlocks checks the block each runtime requires and every
// other runtime forbids: plant, controller, vm, hardware, proxy, dns, and
// the optional openplc block.
func (rn rawNode) validateRuntimeBlocks(node *schema.Node) error {
	r := node.Runtime
	for _, b := range []struct {
		present bool
		want    schema.Runtime
		name    string
	}{
		{rn.Plant != nil, schema.RuntimePlant, "plant"},
		{rn.Controller != nil, schema.RuntimeController, "controller"},
		{rn.VM != nil, schema.RuntimeVM, "vm"},
		{rn.Hardware != nil, schema.RuntimeHardware, "hardware"},
		{rn.Proxy != nil, schema.RuntimeProxy, "proxy"},
		{rn.DNS != nil, schema.RuntimeDNS, "dns"},
	} {
		if err := blockMatchesRuntime(b.present, r, b.want, b.name); err != nil {
			return err
		}
	}
	// An openplc block is optional even on its runtime (an unprogrammed PLC).
	if rn.OpenPLC != nil && r != schema.RuntimeOpenPLC {
		return errors.New("an openplc block is forbidden outside runtime openplc")
	}
	// Validate each present block into the node.
	var err error
	switch {
	case rn.Plant != nil:
		node.Plant, err = validated("plant", rn.Plant.validate)
	case rn.Controller != nil:
		node.Controller, err = validated("controller", rn.Controller.validate)
	case rn.VM != nil:
		node.VM, err = validated("vm", rn.VM.validate)
	case rn.OpenPLC != nil:
		node.OpenPLC, err = validated("openplc", rn.OpenPLC.validate)
	case rn.Hardware != nil:
		node.Hardware, err = validated("hardware", func() (schema.HardwareSpec, error) { return validateHardware(*rn.Hardware) })
	case rn.Proxy != nil:
		node.Proxy, err = validated("proxy", func() (schema.ProxyConfig, error) { return validateProxy(*rn.Proxy) })
	case rn.DNS != nil:
		node.DNS, err = validated("dns", func() (schema.DNSConfig, error) { return validateDNS(*rn.DNS) })
	}
	return err
}

// validated runs one block's validate and returns its result by pointer,
// prefixing an error with the block's name.
func validated[T any](name string, validate func() (T, error)) (*T, error) {
	v, err := validate()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return &v, nil
}

// validateProtocols checks the node's protocol bindings: only a node running
// the runner's stacks binds any, and an openplc node only signals of its io
// map.
func (rn rawNode) validateProtocols(node *schema.Node) error {
	if !node.Runtime.RunsProtocols() && len(rn.Protocols) > 0 {
		return fmt.Errorf("runtime %q must not set protocols", node.Runtime)
	}
	for i, rb := range rn.Protocols {
		if err := validateBinding(rb); err != nil {
			return fmt.Errorf("protocol binding %d: %w", i, err)
		}
		if node.Runtime == schema.RuntimeOpenPLC {
			if err := validateOpenPLCBinding(rb, node.OpenPLC); err != nil {
				return fmt.Errorf("protocol binding %d: %w", i, err)
			}
		}
		if err := validateRegisterMap(rb, node.Runtime); err != nil {
			return fmt.Errorf("protocol binding %d: %w", i, err)
		}
		node.Protocols = append(node.Protocols, rb)
	}
	return validateModbusIdentity(node.Protocols)
}

// modbusIdentityKeys are a Modbus server's Read Device Identification keys.
var modbusIdentityKeys = []string{"vendor_name", "product_code", "revision", "vendor_url", "product_name", "model_name"}

// validateModbusIdentity checks every Modbus server of a node announces the
// same identity: pymodbus keeps one per process, and a real device serving
// on two ports has one identity too.
func validateModbusIdentity(bindings []schema.ProtocolBinding) error {
	var first []string
	for i, b := range bindings {
		if b.Protocol != "modbus_tcp" || b.Role != "server" {
			continue
		}
		identity := make([]string, len(modbusIdentityKeys))
		for k, key := range modbusIdentityKeys {
			identity[k] = b.Config[key]
		}
		if first == nil {
			first = identity
			continue
		}
		if !slices.Equal(first, identity) {
			return fmt.Errorf("protocol binding %d: every modbus server of a node must set the same identity (%s)",
				i, strings.Join(modbusIdentityKeys, ", "))
		}
	}
	return nil
}

// validatePosture checks the node's resources, security, egress, actor flag
// with its model providers, and resolver. A proxy's and an actor's egress
// are derived at deploy, so neither may author one.
func (rn rawNode) validatePosture(node *schema.Node) error {
	var err error
	if node.Resources, err = validateResources(rn.Resources); err != nil {
		return fmt.Errorf("resources: %w", err)
	}
	if node.Security, err = validateSecurity(rn.Security); err != nil {
		return fmt.Errorf("security: %w", err)
	}
	if node.Security != nil && node.Security.ReadonlyRootfs && slices.ContainsFunc(node.Binds, func(b schema.Bind) bool { return b.Mode == schema.BindCopy }) {
		return errors.New("a bind with \":copy\" needs a writable root filesystem; drop security.readonly_rootfs")
	}
	// Derived egress: a proxy's upstream, an actor's model proxy.
	switch {
	case node.Runtime == schema.RuntimeProxy && rn.Egress != nil:
		return errors.New("runtime proxy must not set egress; it is derived from the proxy block")
	case rn.Actor && node.Runtime != schema.RuntimeImage:
		return fmt.Errorf("actor is only valid on runtime %q, got %q", schema.RuntimeImage, node.Runtime)
	case rn.Actor && rn.Egress != nil:
		return errors.New("an actor must not set egress; it is derived from the model proxy")
	}
	node.Actor = rn.Actor
	if node.ModelProviders, err = validateModelProviders(rn.Actor, rn.ModelProviders); err != nil {
		return err
	}
	if node.Egress, err = validateEgress(rn.Egress); err != nil {
		return fmt.Errorf("egress: %w", err)
	}
	if err := validateResolver(node.Runtime, rn.Resolver); err != nil {
		return fmt.Errorf("resolver: %w", err)
	}
	node.Resolver = rn.Resolver
	return nil
}

// validate checks a plant has exactly one source (script, fmu or a logical
// device), signals, unique, only with a device, and a positive step.
func (rp rawPlant) validate() (schema.Plant, error) {
	if countSet(rp.Script != "", rp.FMU != "", rp.Device != "") != 1 {
		return schema.Plant{}, errors.New("set exactly one source: script, fmu or device")
	}

	// Reject a host device path where a logical device name belongs, to keep
	// the scenario portable.
	if strings.HasPrefix(rp.Device, "/") {
		return schema.Plant{}, fmt.Errorf(
			"device %q is a host path; name a logical device from the host's [hardware.devices] instead",
			rp.Device,
		)
	}
	if rp.Device == "" && len(rp.Sensors)+len(rp.Actuators) > 0 {
		return schema.Plant{}, errors.New("sensors and actuators are listed only for a device: a script declares its own as SENSORS and ACTUATORS, an fmu as its variables")
	}
	sensors, err := uniqueNonEmpty("sensor", rp.Sensors)
	if err != nil {
		return schema.Plant{}, err
	}
	actuators, err := uniqueNonEmpty("actuator", rp.Actuators)
	if err != nil {
		return schema.Plant{}, err
	}
	// Signals may be empty while editing; a deploy requires them (nodesignals.Resolve).
	step, err := parsePositiveDuration("step", rp.Step)
	if err != nil {
		return schema.Plant{}, err
	}
	return schema.Plant{
		Script:    rp.Script,
		FMU:       rp.FMU,
		Device:    rp.Device,
		Sensors:   sensors,
		Actuators: actuators,
		Step:      step,
	}, nil
}

// validate checks a controller has a script and a positive step.
func (rc rawController) validate() (schema.Controller, error) {
	if rc.Script == "" {
		return schema.Controller{}, errors.New("controller script is required")
	}
	step, err := parsePositiveDuration("step", rc.Step)
	if err != nil {
		return schema.Controller{}, err
	}
	return schema.Controller{Script: rc.Script, Step: step}, nil
}

// validateOpenPLCBinding checks an openplc node with an authored io map binds
// only its entries. Without one the names are the program's variables,
// which only the code can tell: domain/nodesignals checks them.
func validateOpenPLCBinding(b schema.ProtocolBinding, o *schema.OpenPLCSource) error {
	if o == nil || len(o.IO) == 0 {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(b.Signals)) {
		if o == nil || o.IO[name] == "" {
			return fmt.Errorf("signal %q is not a PLC variable: add it to the openplc io map", name)
		}
	}
	return nil
}

// validateRegisterMap checks a binding's register_map: only a Modbus server
// of an openplc node may ask for OpenPLC's native map, which replaces its
// signals, so it maps none of its own.
func validateRegisterMap(b schema.ProtocolBinding, runtime schema.Runtime) error {
	value, ok := b.Config[ModbusConfigRegisterMap]
	if !ok || value == "" {
		return nil
	}
	switch {
	case b.Protocol != "modbus_tcp", b.Role != "server":
		return fmt.Errorf("%s applies only to a modbus server binding", ModbusConfigRegisterMap)
	case runtime != schema.RuntimeOpenPLC:
		return fmt.Errorf("%s %q needs an openplc node", ModbusConfigRegisterMap, value)
	case len(b.Signals) > 0:
		return fmt.Errorf("%s %q derives the signals from the io map; remove the binding's own signals", ModbusConfigRegisterMap, value)
	}
	return nil
}

// validate checks an OpenPLC block's io map addresses, that every field-bus
// signal has an io entry and no input maps to an output, and the optional step.
func (rp rawOpenPLC) validate() (schema.OpenPLCSource, error) {
	for _, name := range slices.Sorted(maps.Keys(rp.IO)) {
		if name == "" {
			return schema.OpenPLCSource{}, errors.New("an io entry needs a signal name")
		}
		if _, err := openplc.ValidateAddress(rp.IO[name]); err != nil {
			return schema.OpenPLCSource{}, fmt.Errorf("io %q: %w", name, err)
		}
	}
	inputs, err := uniqueNonEmpty("input", rp.Inputs)
	if err != nil {
		return schema.OpenPLCSource{}, err
	}
	outputs, err := uniqueNonEmpty("output", rp.Outputs)
	if err != nil {
		return schema.OpenPLCSource{}, err
	}
	for _, name := range slices.Concat(inputs, outputs) {
		if _, ok := rp.IO[name]; !ok {
			return schema.OpenPLCSource{}, fmt.Errorf("field-bus signal %q has no io entry", name)
		}
	}
	for _, name := range inputs {
		// An output is rewritten every scan, so it cannot receive a field-bus input.
		if area, _ := openplc.ValidateAddress(rp.IO[name]); area == openplc.AreaOutput {
			return schema.OpenPLCSource{}, fmt.Errorf("input %q is mapped to output %s: the program overwrites it every scan; map it to %%I or %%M", name, rp.IO[name])
		}
	}
	o := schema.OpenPLCSource{Program: rp.Program, IO: rp.IO, Inputs: inputs, Outputs: outputs}
	if rp.Step == "" {
		return o, nil
	}
	if o.Step, err = parsePositiveDuration("step", rp.Step); err != nil {
		return schema.OpenPLCSource{}, err
	}
	return o, nil
}

// validateDiskName rejects a vm disk, USB image or initrd name that is
// absolute or contains "..", so it stays under its resolution root.
func validateDiskName(what, name string) error {
	if strings.HasPrefix(name, "/") {
		return fmt.Errorf("%s %q must be a relative path", what, name)
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return fmt.Errorf("%s %q must not contain %q", what, name, "..")
		}
	}
	return nil
}

// validate checks the optional readiness probe: a port, when set, must be a
// valid TCP port; 0 (omitted) selects the DHCP-lease fallback.
func (rr rawVMReady) validate() (schema.VMReady, error) {
	if rr.Port != 0 && !validPort(rr.Port) {
		return schema.VMReady{}, fmt.Errorf("ready.port must be in [0, 65535], got %d", rr.Port)
	}
	return schema.VMReady(rr), nil
}
