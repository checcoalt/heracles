package scenario

import (
	"strings"
	"testing"
)

// TestImageOfEachRuntime checks who brings a node's image: an image node its own,
// a plant or a controller nothing but packages, and any other runtime nothing.
func TestImageOfEachRuntime(t *testing.T) {
	const packages, based = `{packages: {apt: [curl]}}`, `{packages: {base: debian:12-slim, apt: [curl]}}`
	const ref, build = `{ref: debian:12-slim}`, `{build: {dockerfile: "FROM debian:12-slim"}}`
	const adds, refuses = "an image of packages alone", "remove image"
	runtimes := map[string]string{
		"image":      "",
		"plant":      "plant: {script: p.py, step: 10ms}",
		"controller": "controller: {script: c.py, step: 10ms}",
		"openplc":    "",
		"network":    "network_device: {mode: router, routes: [{destination: 10.0.9.0/24, via: 10.0.1.2}]}",
		"proxy":      "proxy: {upstream: github.com, ports: [443]}",
		"dns":        "dns: {records: {}}",
		"vm":         "vm: {disk: d.qcow2, cpu: 1, memory_mib: 512, firmware: bios}",
		"hardware":   "hardware: {kind: ethernet, port: p}",
	}
	// By image, what each runtime answers; one not listed refuses every image
	want := map[string]map[string]string{
		"image":      {"": "requires an image", packages: "need a base image", based: "", ref: "", build: ""},
		"plant":      {"": "", packages: "", based: adds, ref: adds, build: adds},
		"controller": {"": "", packages: "", based: adds, ref: adds, build: adds},
	}
	for runtime, block := range runtimes {
		answers, ok := want[runtime]
		if !ok {
			answers = map[string]string{"": "", packages: refuses, based: refuses, ref: refuses, build: refuses}
		}
		for image, wantErr := range answers {
			t.Run(runtime+" "+image, func(t *testing.T) {
				y := "nodes:\n  - name: n\n    runtime: " + runtime + "\n"
				if block != "" {
					y += "    " + block + "\n"
				}
				if image != "" {
					y += "    image: " + image + "\n"
				}
				_, err := Parse([]byte(y))
				if wantErr == "" && err != nil || wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)) {
					t.Fatalf("Parse = %v, want an error containing %q", err, wantErr)
				}
			})
		}
	}
}
