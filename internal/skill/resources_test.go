package skill

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNestedResourceInvocation(t *testing.T) {
	home := t.TempDir()
	dir := ".reasonix/skills/apple-design/"
	writeSkill(t, home, dir+"SKILL.md", "---\nname: apple-design\ndescription: ui\n---\nreview")
	writeSkill(t, home, dir+"references/hig/type.md", "nested content")
	writeSkill(t, home, dir+"references/large.md", strings.Repeat("huge content", 4200))
	writeSkill(t, home, dir+"references/.hidden.md", "secret")
	writeSkill(t, home, dir+"scripts/contrast.mjs", "script contents")
	writeSkill(t, home, dir+"scripts/dev/check.cjs", "script contents")
	writeSkill(t, home, dir+"assets/theme.css", "style contents")
	writeSkill(t, home, "escape.md", "external")
	os.Symlink(filepath.Join(home, "escape.md"), filepath.Join(home, dir, "references", "link.md"))
	st := New(Options{HomeDir: home, DisableBuiltins: true})
	sk, ok := st.ReadSlash("apple-design")
	if !ok {
		t.Fatal("not discovered")
	}
	tool := NewReadSkillTool(st)
	body, err := tool.Execute(context.Background(), json.RawMessage(`{"name":"apple-design"}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{st.Render(sk, ""), body} {
		for _, key := range []string{"references/hig/type.md", "references/large.md", "contrast.mjs", "dev/check.cjs", "assets/theme.css"} {
			if !strings.Contains(text, key) {
				t.Error("missing", key)
			}
		}
		for _, key := range []string{"nested content", "huge content", "script contents", "style contents", ".hidden", "external"} {
			if strings.Contains(text, key) {
				t.Error("unexpected", key)
			}
		}
	}
	read := func(resource string) (string, error) {
		b, _ := json.Marshal(map[string]string{"name": "apple-design", "resource": resource})
		return tool.Execute(context.Background(), b)
	}
	if content, err := read("references/hig/type.md"); err != nil || content != "nested content" {
		t.Fatal(err, content)
	}
	for _, bad := range []string{"references/.hidden.md", "references/link.md", "references/../SKILL.md", "/tmp/x.md", "references/hig/../../SKILL.md", "scripts/contrast.mjs", "references/..\\SKILL.md"} {
		if _, err := read(bad); err == nil {
			t.Error(bad)
		}
	}
}
