package investigate

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "regenerate the plugin skill's generated sections")

// skillPath is the Claude Code plugin's skill (spec 029 T013).
var skillPath = filepath.Join("..", "plugins", "serendip", "skills", "serendip-investigate", "SKILL.md")

// pluginSections are the skill's generated sections: the method and the
// report's schema, so all three runners follow one method (plan decision
// 15) and the plugin submits what the server validates.
func pluginSections() []struct{ name, body string } {
	return []struct{ name, body string }{
		{"method", Method},
		{"schema", "```json\n" + string(ReportSchema) + "\n```\n"},
	}
}

// fill puts body between section name's markers in doc.
func fill(t *testing.T, doc, name, body string) string {
	t.Helper()
	begin, end := "<!-- "+name+" begins -->\n", "<!-- "+name+" ends -->"
	i, j := strings.Index(doc, begin), strings.Index(doc, end)
	if i < 0 || j < i {
		t.Fatalf("%s: no %q ... %q markers", skillPath, begin, end)
	}
	body = strings.TrimRight(normalize(body), "\n") + "\n"
	return doc[:i+len(begin)] + body + doc[j:]
}

func normalize(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// The plugin's skill carries method.md and report.schema.json verbatim.
// After editing either, run: go test ./investigate -run TestPluginSkill -update
func TestPluginSkill(t *testing.T) {
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	got := normalize(string(raw))
	want := got
	for _, s := range pluginSections() {
		want = fill(t, want, s.name, s.body)
	}
	if *update {
		if err := os.WriteFile(skillPath, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got != want {
		t.Fatalf("%s is out of date with method.md or report.schema.json: run go test ./investigate -run TestPluginSkill -update", skillPath)
	}
}

// The skill takes the watcher's arguments and still calls
// investigation_claim (it answers the claim already made), names the
// plugin's and the watcher's tool prefixes, and submits through
// investigation_submit.
func TestPluginSkillRun(t *testing.T) {
	raw, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatal(err)
	}
	doc := normalize(string(raw))
	for _, want := range []string{
		"name: serendip-investigate\n",
		"--claimed --incident <id> --investigation <iid>",
		"call `investigation_claim` with\n  `id: <id>` and `iid: <iid>`",
		"`investigation_submit`",
		"mcp__plugin_serendip_serendip__",
		"mcp__serendip__",
		"$ARGUMENTS",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("SKILL.md lacks %q", want)
		}
	}
}
