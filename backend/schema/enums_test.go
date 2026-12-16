package schema

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// declaredEnums parses the package's sources and returns, for each named
// type with a Valid method, the string constants declared of that type.
func declaredEnums(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	consts, valid := map[string][]string{}, map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch d := n.(type) {
			case *ast.FuncDecl:
				if d.Name.Name == "Valid" && d.Recv != nil {
					valid[d.Recv.List[0].Type.(*ast.Ident).Name] = true
				}
			case *ast.ValueSpec:
				if typ, ok := d.Type.(*ast.Ident); ok && len(d.Values) == 1 {
					if lit, ok := d.Values[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
						value, _ := strconv.Unquote(lit.Value)
						consts[typ.Name] = append(consts[typ.Name], value)
					}
				}
			}
			return true
		})
	}
	enums := map[string][]string{}
	for name := range valid {
		enums[name] = consts[name]
	}
	return enums
}

// enumValues returns the values of every string enum, keyed by its type; a
// node's runtime lists only what a node may declare.
func enumValues() map[reflect.Type][]string {
	return map[reflect.Type][]string{
		reflect.TypeFor[AnchorSide]():           enumStrings(allAnchorSides),
		reflect.TypeFor[AnnotationKind]():       enumStrings(allAnnotationKinds),
		reflect.TypeFor[BusKind]():              enumStrings(allBusKinds),
		reflect.TypeFor[Capability]():           enumStrings(allCapabilities),
		reflect.TypeFor[EAPMethod]():            enumStrings(allEAPMethods),
		reflect.TypeFor[EgressMode]():           enumStrings(allEgressModes),
		reflect.TypeFor[FieldKind]():            enumStrings(allFieldKinds),
		reflect.TypeFor[Firmware]():             enumStrings(allFirmwares),
		reflect.TypeFor[ForwardProtocol]():      enumStrings(allForwardProtocols),
		reflect.TypeFor[HardwareKind]():         enumStrings(allHardwareKinds),
		reflect.TypeFor[HardwareMode]():         enumStrings(allHardwareModes),
		reflect.TypeFor[ISISLevel]():            enumStrings(allISISLevels),
		reflect.TypeFor[InterfaceNetworkType](): enumStrings(allInterfaceNetworkTypes),
		reflect.TypeFor[MirrorDirection]():      enumStrings(allMirrorDirections),
		reflect.TypeFor[OSPF6Algorithm]():       enumStrings(allOSPF6Algorithms),
		reflect.TypeFor[PackageEcosystem]():     enumStrings(allPackageEcosystems),
		reflect.TypeFor[PasswordAuthMode]():     enumStrings(allPasswordAuthModes),
		reflect.TypeFor[RadioRole]():            enumStrings(allRadioRoles),
		reflect.TypeFor[RouteSource]():          enumStrings(allRouteSources),
		reflect.TypeFor[Runtime]():              enumStrings(NodeRuntimes()),
		reflect.TypeFor[SecurityMode]():         enumStrings(allSecurityModes),
		reflect.TypeFor[ShapeGeometry]():        enumStrings(allShapeGeometries),
		reflect.TypeFor[VMAccel]():              enumStrings(allVMAccels),
		reflect.TypeFor[VMArch]():               enumStrings(allVMArchs),
		reflect.TypeFor[VMBoot]():               enumStrings(allVMBoots),
		reflect.TypeFor[VMDiskBus]():            enumStrings(allVMDiskBuses),
		reflect.TypeFor[VMDisplay]():            enumStrings(allVMDisplays),
		reflect.TypeFor[VMNIC]():                enumStrings(allVMNICs),
		reflect.TypeFor[VlanMode]():             enumStrings(allVlanModes),
	}
}

// enumStrings converts enum values to their strings.
func enumStrings[T ~string](values []T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

// TestEnumValuesListsEveryDeclaredConstant checks enumValues covers every
// enum with a Valid method and lists exactly its declared constants; Runtime
// leaves out the catalog-only bus.
func TestEnumValuesListsEveryDeclaredConstant(t *testing.T) {
	listed := map[string][]string{}
	for typ, values := range enumValues() {
		listed[typ.Name()] = values
	}
	declared := declaredEnums(t)
	declared["Runtime"] = slices.DeleteFunc(declared["Runtime"], func(v string) bool { return v == string(RuntimeBus) })
	for name, want := range declared {
		got, ok := listed[name]
		if !ok {
			t.Errorf("enumValues() misses %s", name)
			continue
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("enumValues()[%s] = %v, declared %v", name, got, want)
		}
	}
	if len(listed) != len(declared) {
		t.Errorf("enumValues() has %d types, %d are declared with Valid", len(listed), len(declared))
	}
}

// TestEnumValid checks every enum's Valid accepts each listed value and
// rejects the empty string, an unknown value and a value in the wrong case.
func TestEnumValid(t *testing.T) {
	type validator interface{ Valid() bool }
	valid := func(typ reflect.Type, s string) bool {
		v := reflect.New(typ).Elem()
		v.SetString(s)
		return v.Interface().(validator).Valid()
	}
	for typ, values := range enumValues() {
		t.Run(typ.Name(), func(t *testing.T) {
			for _, s := range values {
				if !valid(typ, s) {
					t.Errorf("%q.Valid() = false, want true", s)
				}
			}
			for _, s := range []string{"", "not-a-value", swapCase(values[0])} {
				if valid(typ, s) {
					t.Errorf("%q.Valid() = true, want false", s)
				}
			}
		})
	}
	if !RuntimeBus.Valid() {
		t.Error("RuntimeBus.Valid() = false, want true: the catalog uses it")
	}
}

// swapCase swaps the case of every letter of s.
func swapCase(s string) string {
	return strings.Map(func(r rune) rune {
		if l := strings.ToLower(string(r)); l != string(r) {
			return []rune(l)[0]
		}
		return []rune(strings.ToUpper(string(r)))[0]
	}, s)
}

// TestNodeRuntimes checks node runtimes are every runtime but the
// catalog-only bus, and that the result is a fresh copy.
func TestNodeRuntimes(t *testing.T) {
	got := NodeRuntimes()
	if want := slices.DeleteFunc(slices.Clone(allRuntimes), func(r Runtime) bool { return r == RuntimeBus }); !slices.Equal(got, want) {
		t.Fatalf("NodeRuntimes() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if NodeRuntimes()[0] == "mutated" || !RuntimeImage.Valid() {
		t.Fatal("mutating NodeRuntimes()'s result changed the package's runtimes")
	}
}

// TestRuntimePredicates checks which runtimes run their own software in
// their container and which run the runner's protocol stacks.
func TestRuntimePredicates(t *testing.T) {
	cases := []struct {
		runtime                    Runtime
		inContainer, runsProtocols bool
	}{
		{RuntimeImage, true, true},
		{RuntimePlant, true, true},
		{RuntimeController, true, true},
		{RuntimeOpenPLC, true, true},
		{RuntimeNetwork, true, false},
		{RuntimeProxy, true, false},
		{RuntimeDNS, true, false},
		{RuntimeVM, false, false},
		{RuntimeHardware, false, false},
		{RuntimeBus, false, false},
	}
	if len(cases) != len(allRuntimes) {
		t.Fatalf("%d cases for %d runtimes", len(cases), len(allRuntimes))
	}
	for _, tc := range cases {
		t.Run(string(tc.runtime), func(t *testing.T) {
			if got := tc.runtime.RunsInContainer(); got != tc.inContainer {
				t.Errorf("RunsInContainer() = %v, want %v", got, tc.inContainer)
			}
			if got := tc.runtime.RunsProtocols(); got != tc.runsProtocols {
				t.Errorf("RunsProtocols() = %v, want %v", got, tc.runsProtocols)
			}
		})
	}
}

// TestForwardProtocolHasPorts checks only TCP and UDP carry ports.
func TestForwardProtocolHasPorts(t *testing.T) {
	for p, want := range map[ForwardProtocol]bool{
		ForwardProtocolTCP: true, ForwardProtocolUDP: true, ForwardProtocolICMP: false, "": false,
	} {
		t.Run(string(p), func(t *testing.T) {
			if got := p.HasPorts(); got != want {
				t.Errorf("HasPorts() = %v, want %v", got, want)
			}
		})
	}
}

// TestRouteSourceFamilies checks each source's address families, and that
// Carries answers for one family as Families does.
func TestRouteSourceFamilies(t *testing.T) {
	cases := []struct {
		source RouteSource
		v4, v6 bool
	}{
		{RouteSourceOSPF, true, false},
		{RouteSourceRIP, true, false},
		{RouteSourceOSPF6, false, true},
		{RouteSourceRIPng, false, true},
		{RouteSourceConnected, true, true},
		{RouteSourceStatic, true, true},
		{RouteSourceBGP, true, true},
		{RouteSourceISIS, true, true},
	}
	for _, tc := range cases {
		t.Run(string(tc.source), func(t *testing.T) {
			if v4, v6 := tc.source.Families(); v4 != tc.v4 || v6 != tc.v6 {
				t.Errorf("Families() = %v, %v, want %v, %v", v4, v6, tc.v4, tc.v6)
			}
			if tc.source.Carries(false) != tc.v4 || tc.source.Carries(true) != tc.v6 {
				t.Errorf("Carries(false), Carries(true) = %v, %v, want %v, %v",
					tc.source.Carries(false), tc.source.Carries(true), tc.v4, tc.v6)
			}
		})
	}
}
