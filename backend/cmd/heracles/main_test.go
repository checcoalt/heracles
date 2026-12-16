package main

import (
	"testing"

	"heracles/backend/config"
)

// TestBuildAdaptersConstructsWithoutContactingDocker checks the adapters
// are built without a reachable Docker daemon: only verifyEnvironment's
// checks need one.
func TestBuildAdaptersConstructsWithoutContactingDocker(t *testing.T) {
	adapters, err := buildAdapters(&config.AppConfig{})
	if err != nil {
		t.Fatalf("buildAdapters() = %v, want nil", err)
	}
	defer adapters.Close()
	if adapters.deployer == nil || adapters.linker == nil || adapters.probe == nil || adapters.radio == nil || adapters.canMedium == nil {
		t.Fatal("buildAdapters() left a nil adapter")
	}
}
