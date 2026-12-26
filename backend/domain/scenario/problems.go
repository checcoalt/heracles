package scenario

import (
	"fmt"
	"slices"

	"heracles/backend/schema"
)

// TargetKind names what a deploy problem is about, and so where a client
// leads its user to fix it.
type TargetKind int

const (
	// TargetUnspecified is the zero value; no rule produces it.
	TargetUnspecified TargetKind = iota
	// TargetNode is a node, fixed in its configuration.
	TargetNode
	// TargetBus is a bus, fixed in its configuration.
	TargetBus
)

// Configuration sections a problem is fixed in, by the id clients know.
const (
	SectionGeneral    = "general"
	SectionInterfaces = "interfaces"
	SectionSignals    = "signals"
	SectionPlant      = "plant"
	SectionProtocols  = "protocols"
	SectionSecrets    = "secrets"
	SectionBus        = "bus"
	SectionContainer  = "container"
	SectionActor      = "actor"
	SectionDNS        = "dns"
)

// Problem codes: one stable id per deploy rule.
const (
	CodeSecretUnset            = "secret_unset"
	CodeInputAlsoProtocolFed   = "input_also_protocol_fed"
	CodeSignalTwoWriters       = "signal_two_writers"
	CodeBusTooFewMembers       = "bus_too_few_members"
	CodeBusMemberUnsupported   = "bus_member_unsupported"
	CodeCanopenBusUnknown      = "canopen_bus_unknown"
	CodeCanopenNodeNotOnBus    = "canopen_node_not_on_bus"
	CodeCanopenTargetSelf      = "canopen_target_self"
	CodeCanopenTargetNotOnBus  = "canopen_target_not_on_bus"
	CodeHostPortDuplicate      = "host_port_duplicate"
	CodeInterfaceNameReserved  = "interface_name_reserved"
	CodeMACDuplicate           = "mac_duplicate"
	CodeInterfaceTwoLinks      = "interface_two_links"
	CodeLinkMediumMismatch     = "link_medium_mismatch"
	CodeRadioMismatch          = "radio_mismatch"
	CodeLinkAddressMismatch    = "link_address_mismatch"
	CodeNameTargetUnresolved   = "name_target_unresolved"
	CodeGooseWithoutRawSocket  = "goose_without_raw_socket"
	CodeProtocolSettingInvalid = "protocol_setting_invalid"
	CodeProtocolSettingMissing = "protocol_setting_missing"

	// The host rules, run where the host's configuration, the running scenarios
	// and the host itself are known.
	CodeHostPortTaken          = "host_port_taken"
	CodeHardwareMissing        = "hardware_missing"
	CodeHardwareTaken          = "hardware_taken"
	CodeBindRefused            = "bind_refused"
	CodeActorWithoutModelProxy = "actor_without_model_proxy"

	// The rules on what a node's own compile and files need, run by
	// domain/deployment, which compiles them.
	CodeVMNetworkUnusable = "vm_network_unusable"
	CodeNodeFileUnusable  = "node_file_unusable"

	// The node-signal rules, run by domain/nodesignals where the code is read.
	CodePlantWithoutIO             = "plant_without_io"
	CodeScriptSignalsMissing       = "script_signals_missing"
	CodeSignalUnwritten            = "signal_unwritten"
	CodeSignalNameInvalid          = "signal_name_invalid"
	CodeOpenPLCProgramUnusable     = "openplc_program_unusable"
	CodeOpenPLCVariableUnsupported = "openplc_variable_unsupported"

	// The vm image rules, run by the orchestration where the files are read.
	CodeVMImageMissing     = "vm_image_missing"
	CodeVMImageUnreadable  = "vm_image_unreadable"
	CodeVMDiskUnusable     = "vm_disk_unusable"
	CodeVMKernelUnusable   = "vm_kernel_unusable"
	CodeVMUSBImageUnusable = "vm_usb_image_unusable"
)

// Severity is whether a problem stops a deploy.
type Severity int

const (
	// SeverityError stops a deploy.
	SeverityError Severity = iota + 1
	// SeverityWarning does not: the scenario runs with it.
	SeverityWarning
)

// warningCodes are the rules whose problems only warn.
var warningCodes = map[string]bool{
	CodeSignalUnwritten: true,
}

// VMImageUse is what a vm node uses an image file as.
type VMImageUse int

const (
	// VMImageDisk is the disk the node boots (vm.disk with boot: disk).
	VMImageDisk VMImageUse = iota + 1
	// VMImageKernel is the kernel QEMU loads (vm.disk with boot: kernel).
	VMImageKernel
	// VMImageUSB is the node's USB stick (vm.usb_image).
	VMImageUSB
	// VMImageInitrd is the initial ramdisk of a kernel boot (vm.initrd);
	// any file can be one, so it is never unusable.
	VMImageInitrd
)

// vmImageUses gives each use its name in a sentence, the node field that
// names the file, and the code and words of a file that cannot fill it.
var vmImageUses = map[VMImageUse]struct {
	noun, field, code, unusable string
}{
	VMImageDisk:   {"disk", "vm.disk", CodeVMDiskUnusable, "cannot be booted as a disk"},
	VMImageKernel: {"kernel", "vm.disk", CodeVMKernelUnusable, "is not a kernel QEMU can load"},
	VMImageUSB:    {"USB image", "vm.usb_image", CodeVMUSBImageUnusable, "cannot be a USB stick: it is attached raw, so the guest would not see its content"},
	VMImageInitrd: {noun: "initrd", field: "vm.initrd"},
}

// ProblemTarget is what a problem is about: its kind, the name of that node or
// bus and, optionally, the field within it.
type ProblemTarget struct {
	Kind  TargetKind
	Name  string
	Field string
}

// Problem is one reason a scenario cannot deploy, or may not do what its author
// expects (Severity): the rule's code, its
// target, the configuration section it is fixed in, the problem in one
// sentence (with the compiler's own lines, for a program that does not
// compile) and what to do about it.
type Problem struct {
	Code    string
	Target  ProblemTarget
	Section string
	Message string
	Remedy  string
}

// Severity returns whether p stops a deploy, which its rule decides.
func (p Problem) Severity() Severity {
	if warningCodes[p.Code] {
		return SeverityWarning
	}
	return SeverityError
}

// Error returns the problem and its remedy as one line.
func (p Problem) Error() string {
	return p.Message + " " + p.Remedy
}

// DeployProblems runs every deploy rule of the descriptor on sc, its bindings
// against the descriptors in protocols, and returns all the problems found, in
// rule order then scenario order. The nodes' signals are those already in sc;
// the rules on the nodes' code, the vm image files and the host are the
// caller's.
func DeployProblems(sc *schema.Scenario, protocols []schema.ProtocolType) []Problem {
	var out []Problem
	out = append(out, secretProblems(sc)...)
	out = append(out, fieldBusProblems(sc)...)
	out = append(out, busMemberProblems(sc.Nodes, sc.Buses)...)
	out = append(out, bindingProblems(sc.Nodes, protocols)...)
	out = append(out, canopenProblems(sc.Nodes, sc.Buses)...)
	out = append(out, hostPortProblems(sc.Nodes)...)
	out = append(out, interfaceNameProblems(sc.Nodes)...)
	out = append(out, macProblems(sc.Nodes)...)
	out = append(out, linkProblems(sc.Nodes, sc.Links)...)
	out = append(out, nameTargetProblems(sc.Nodes)...)
	out = append(out, gooseProblems(sc.Nodes)...)
	return out
}

// HostPortTakenProblem reports that node's published port binding (as
// "addr:port/proto") is already bound on this host by holder, which names
// who holds it (scenario "x", node "y"; or another program on the host).
func HostPortTakenProblem(node, binding, holder string) Problem {
	return Problem{
		Code:    CodeHostPortTaken,
		Target:  ProblemTarget{Kind: TargetNode, Name: node, Field: binding},
		Section: SectionContainer,
		Message: fmt.Sprintf("Node %q: host port %s is already taken by %s.", node, binding, holder),
		Remedy:  "Change the node's published port, or stop what holds it.",
	}
}

// HardwareMissingProblem reports that this host's inventory has no port, radio
// or device of the name node asks for.
func HardwareMissingProblem(node, name string) Problem {
	return Problem{
		Code:    CodeHardwareMissing,
		Target:  ProblemTarget{Kind: TargetNode, Name: node, Field: name},
		Section: SectionGeneral,
		Message: fmt.Sprintf("Node %q: this host's hardware inventory has no %q.", node, name),
		Remedy:  "Choose hardware this host has, or add it to hardware.ports or hardware.devices in the settings and restart Heracles.",
	}
}

// HardwareTakenProblem reports that holder (scenario "x", or node "y" of the
// same scenario) has the port, radio or device of the host node needs.
func HardwareTakenProblem(node, resource, holder string) Problem {
	return Problem{
		Code:    CodeHardwareTaken,
		Target:  ProblemTarget{Kind: TargetNode, Name: node, Field: resource},
		Section: SectionGeneral,
		Message: fmt.Sprintf("Node %q: %s already holds %s.", node, holder, resource),
		Remedy:  "Stop what holds it, or change the node.",
	}
}

// VMImageMissingProblem reports that the file node names for use does not
// exist, in the vm image library or under the scenario's files.
func VMImageMissingProblem(node string, use VMImageUse, image string) Problem {
	u := vmImageUses[use]
	return vmImageProblem(CodeVMImageMissing, node, u.field,
		fmt.Sprintf("Node %q: %s %q does not exist.", node, u.noun, image),
		"Add the file to the VM images or to the scenario's files, or choose another one for the node.")
}

// VMImageUnreadableProblem reports that the file node names for use could
// not be read; remedy says why and what to do.
func VMImageUnreadableProblem(node string, use VMImageUse, image, remedy string) Problem {
	u := vmImageUses[use]
	return vmImageProblem(CodeVMImageUnreadable, node, u.field,
		fmt.Sprintf("Node %q: %s %q cannot be read.", node, u.noun, image), remedy)
}

// VMImageUnusableProblem reports that the file node names for use is of a
// format that cannot fill it; remedy says what to do.
func VMImageUnusableProblem(node string, use VMImageUse, image, format, remedy string) Problem {
	u := vmImageUses[use]
	return vmImageProblem(u.code, node, u.field,
		fmt.Sprintf("Node %q: %s %q (%s) %s.", node, u.noun, image, format, u.unusable), remedy)
}

// vmImageProblem builds a vm image problem on node's field, fixed in the
// node's general configuration.
func vmImageProblem(code, node, field, message, remedy string) Problem {
	return Problem{
		Code:    code,
		Target:  ProblemTarget{Kind: TargetNode, Name: node, Field: field},
		Section: SectionGeneral,
		Message: message,
		Remedy:  remedy,
	}
}

// secretProblems reports each secret this host does not hold, one problem
// per secret, on its node, through schema.UnsetSecrets.
func secretProblems(sc *schema.Scenario) []Problem {
	var out []Problem
	for _, n := range sc.Nodes {
		for _, path := range schema.UnsetSecrets(n) {
			out = append(out, Problem{
				Code:    CodeSecretUnset,
				Target:  ProblemTarget{Kind: TargetNode, Name: n.Name, Field: path},
				Section: SectionSecrets,
				Message: fmt.Sprintf("Node %q: secret %s is not set on this host.", n.Name, path),
				Remedy:  "Enter the secret again in the node's secrets.",
			})
		}
	}
	return out
}

// fieldBusProblems checks every signal has one writer: no two nodes write it to the
// field bus, and no node's own protocol binding writes one it reads from the bus,
// which overwrites it every cycle. One that no node writes is nodesignals.Resolve's.
func fieldBusProblems(sc *schema.Scenario) []Problem {
	var out []Problem
	writer := make(map[string]string)
	for _, n := range sc.Nodes {
		fed := ProtocolFed(n)
		for _, id := range n.ReadSignals() {
			if protocol, ok := fed[id]; ok {
				out = append(out, Problem{
					Code:    CodeInputAlsoProtocolFed,
					Target:  ProblemTarget{Kind: TargetNode, Name: n.Name, Field: id},
					Section: SectionSignals,
					Message: fmt.Sprintf("Node %q: signal %q, which it reads from the field bus, is also written by the node's %s binding.", n.Name, id, protocol),
					Remedy:  "Keep one writer: remove the signal from the field-bus inputs or from the binding.",
				})
			}
		}
		for _, id := range n.WrittenSignals() {
			if other, ok := writer[id]; ok && other != n.Name {
				out = append(out, Problem{
					Code:    CodeSignalTwoWriters,
					Target:  ProblemTarget{Kind: TargetNode, Name: n.Name, Field: id},
					Section: SectionSignals,
					Message: fmt.Sprintf("Signal %q is published by both node %q and node %q.", id, other, n.Name),
					Remedy:  "Keep one writer: publish the signal from only one of the two nodes.",
				})
				continue
			}
			writer[id] = n.Name
		}
	}
	return out
}

// busMemberProblems checks every bus has at least two members to carry
// frames between, each running in its container: a vcan interface lands in the
// container's namespace, which a vm's guest kernel cannot see and a hardware
// envelope runs nothing in.
func busMemberProblems(nodes []schema.Node, buses []schema.Bus) []Problem {
	var out []Problem
	for _, b := range buses {
		for _, n := range nodes {
			if slices.Contains(b.Members, n.Name) && !n.Runtime.RunsInContainer() {
				out = append(out, Problem{
					Code:    CodeBusMemberUnsupported,
					Target:  ProblemTarget{Kind: TargetBus, Name: b.Name, Field: n.Name},
					Section: SectionBus,
					Message: fmt.Sprintf("Bus %q: node %q is a %s node, which cannot use a CAN interface.", b.Name, n.Name, n.Runtime),
					Remedy:  "Disconnect the node from the bus.",
				})
			}
		}
		if len(b.Members) < 2 {
			out = append(out, Problem{
				Code:    CodeBusTooFewMembers,
				Target:  ProblemTarget{Kind: TargetBus, Name: b.Name},
				Section: SectionBus,
				Message: fmt.Sprintf("Bus %q has %d members; a bus needs at least 2.", b.Name, len(b.Members)),
				Remedy:  "Connect at least two nodes to the bus.",
			})
		}
	}
	return out
}

// canopenProblems checks every canopen binding names a declared CAN bus its
// node is on and, for a master, a target that is another member of that
// bus, so domain/deployment can always derive the runner's iface and
// node_id.
func canopenProblems(nodes []schema.Node, buses []schema.Bus) []Problem {
	canBuses := make(map[string]schema.Bus, len(buses))
	for _, b := range buses {
		if b.Kind == schema.BusKindCAN {
			canBuses[b.Name] = b
		}
	}
	var out []Problem
	for _, n := range nodes {
		for _, p := range n.Protocols {
			if p.Protocol != CanopenProtocol {
				continue
			}
			bus, known := canBuses[p.Config[CanopenConfigBus]]
			if problem, ok := canopenBusProblem(n.Name, p, bus, known); ok {
				out = append(out, problem)
			}
			if p.Role != CanopenRoleMaster {
				continue
			}
			if problem, ok := canopenTargetProblem(n.Name, p, bus, known); ok {
				out = append(out, problem)
			}
		}
	}
	return out
}

// canopenBusProblem reports a canopen binding of node that names a bus that
// is not a declared CAN bus (known false), or one node is not on. A binding
// that names none is a missing setting (bindingProblems).
func canopenBusProblem(node string, p schema.ProtocolBinding, bus schema.Bus, known bool) (Problem, bool) {
	name := p.Config[CanopenConfigBus]
	switch {
	case name == "":
		return Problem{}, false
	case !known:
		return bindingProblem(CodeCanopenBusUnknown, node, "",
			fmt.Sprintf("Node %q: the canopen binding names bus %q, which is not a declared CAN bus.", node, name),
			"Choose a declared CAN bus for the binding."), true
	case !slices.Contains(bus.Members, node):
		return bindingProblem(CodeCanopenNodeNotOnBus, node, "",
			fmt.Sprintf("Node %q: the canopen binding names bus %q, but the node is not a member of it.", node, name),
			"Connect the node to the bus, or choose a bus it is on."), true
	}
	return Problem{}, false
}

// canopenTargetProblem reports a canopen master binding of node
// targeting itself, or targeting a node off its bus (checked only
// when the bus is known).
func canopenTargetProblem(node string, p schema.ProtocolBinding, bus schema.Bus, known bool) (Problem, bool) {
	target := p.Config[CanopenConfigTarget]
	switch {
	case target == "":
		return Problem{}, false
	case target == node:
		return bindingProblem(CodeCanopenTargetSelf, node, "",
			fmt.Sprintf("Node %q: the canopen master's target is the node itself.", node),
			"Choose another member of the bus as the target."), true
	case known && !slices.Contains(bus.Members, target):
		return bindingProblem(CodeCanopenTargetNotOnBus, node, "",
			fmt.Sprintf("Node %q: the canopen master targets %q, which is not a member of bus %q.", node, target, bus.Name),
			"Choose a target on the same bus, or connect it to the bus."), true
	}
	return Problem{}, false
}

// hostPortProblems reports each published port that opens a host port and
// protocol an earlier one in the scenario already opens: every node binds
// the same publish address, so Docker could start only the first.
func hostPortProblems(nodes []schema.Node) []Problem {
	type key struct {
		port  uint16
		proto schema.PortProto
	}
	first := make(map[key]string)
	var out []Problem
	for _, n := range nodes {
		for _, p := range n.PublishedPorts {
			k := key{p.HostPort, p.Proto}
			other, seen := first[k]
			if !seen {
				first[k] = n.Name
				continue
			}
			binding := fmt.Sprintf("%d/%s", p.HostPort, p.Proto)
			message := fmt.Sprintf("Node %q: host port %s is also published by node %q.", n.Name, binding, other)
			if other == n.Name {
				message = fmt.Sprintf("Node %q publishes host port %s twice.", n.Name, binding)
			}
			out = append(out, Problem{
				Code:    CodeHostPortDuplicate,
				Target:  ProblemTarget{Kind: TargetNode, Name: n.Name, Field: binding},
				Section: SectionContainer,
				Message: message,
				Remedy:  "Publish each host port from one node only: change one of the two published ports.",
			})
		}
	}
	return out
}

// interfaceNameProblems reports each declared interface named like one its
// node's container already has, which the deploy could not create.
func interfaceNameProblems(nodes []schema.Node) []Problem {
	var out []Problem
	for _, n := range nodes {
		for _, i := range n.Interfaces {
			holder := reservedIfaceHolder(n, i.Name)
			if holder == "" {
				continue
			}
			out = append(out, Problem{
				Code:    CodeInterfaceNameReserved,
				Target:  ProblemTarget{Kind: TargetNode, Name: n.Name, Field: i.Name},
				Section: SectionInterfaces,
				Message: fmt.Sprintf("Node %q: interface name %s is already taken in the container by %s.", n.Name, i.Name, holder),
				Remedy:  "Rename the interface.",
			})
		}
	}
	return out
}

// bridges reports whether n joins its links into one layer-2 segment instead of
// routing between them: a switching network node, or a hardware node, whose
// links join the real port (or radio) in its bridge.
func bridges(n schema.Node) bool {
	return n.Runtime == schema.RuntimeHardware ||
		n.Runtime == schema.RuntimeNetwork && n.NetworkDevice != nil && n.NetworkDevice.Bridges()
}

// gooseProblems reports each node that speaks GOOSE without NET_RAW: GOOSE
// frames need a raw socket, so its runner would stop right after the start.
func gooseProblems(nodes []schema.Node) []Problem {
	var out []Problem
	for _, n := range nodes {
		speaks := slices.ContainsFunc(n.Protocols, func(b schema.ProtocolBinding) bool {
			return b.Protocol == GooseProtocol || b.Protocol == GooseIcdProtocol
		})
		if !speaks || n.Security != nil && slices.Contains(n.Security.CapAdd, schema.CapabilityNetRaw) {
			continue
		}
		out = append(out, Problem{
			Code:    CodeGooseWithoutRawSocket,
			Target:  ProblemTarget{Kind: TargetNode, Name: n.Name, Field: "security.cap_add"},
			Section: SectionContainer,
			Message: fmt.Sprintf("Node %q speaks GOOSE without the NET_RAW capability its raw socket needs.", n.Name),
			Remedy:  "Add NET_RAW to the node's capabilities.",
		})
	}
	return out
}

// reservedIfaceHolder says what holds the interface name in n's container
// before any declared interface is created, or "" when the name is free.
func reservedIfaceHolder(n schema.Node, name string) string {
	switch {
	case name == "lo":
		return "the loopback"
	case name == "eth0":
		return "Docker's management interface"
	case name == "br0" && n.NetworkDevice != nil && n.NetworkDevice.Bridges():
		return "the switch's own bridge"
	case (name == "hw0" || name == "hwbr0") && n.Hardware != nil:
		return "the lent host port and its bridge"
	}
	return ""
}
