package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

// serendip version needs no server or sign-in (spec 033 T015).
func TestVersionCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	getenv := func(string) string { return "" }
	if code := run(context.Background(), []string{"version"}, getenv, strings.NewReader(""), &out, &errOut); code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if got := out.String(); !strings.HasPrefix(got, "serendip dev") || !strings.Contains(got, "(CLI "+cliVersion+")") {
		t.Errorf("version printed %q", got)
	}
	out.Reset()
	if code := run(context.Background(), []string{"version", "extra"}, getenv, strings.NewReader(""), &out, &errOut); code != exitUsage {
		t.Errorf("version extra: exit %d, want %d", code, exitUsage)
	}
}
