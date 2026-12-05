package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The Claude Code plugin is versioned with the CLI (spec 029 T013).
func TestPluginVersion(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", "serendip", ".claude-plugin", "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Name, Version string }
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.Name != "serendip" || m.Version != cliVersion {
		t.Fatalf("plugin.json: name %q version %q, want serendip %s", m.Name, m.Version, cliVersion)
	}
}
