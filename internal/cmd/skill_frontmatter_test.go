package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// Claude Code は frontmatter が YAML として壊れていても読むが、gh skill（Codex・OpenCode などへの導入）は断る。
// 値に「: 」を含むのに引用符で囲んでいないと、そのスキルだけ入らない（1.1.0 の mtb-usage で起きた）。
func TestSkillFrontmatterIsValidYAML(t *testing.T) {
	files, _ := filepath.Glob("../../plugins/*/skills/*/SKILL.md")
	if len(files) < 6 {
		t.Fatalf("スキルが %d 個しか見つからない", len(files))
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		parts := bytes.SplitN(b, []byte("---\n"), 3)
		if len(parts) != 3 || len(parts[0]) != 0 {
			t.Errorf("%s: frontmatter が無い", f)
			continue
		}
		var m struct{ Name, Description string }
		if err := yaml.Unmarshal(parts[1], &m); err != nil {
			t.Errorf("%s: %v", f, err)
		} else if m.Name != filepath.Base(filepath.Dir(f)) || m.Description == "" {
			t.Errorf("%s: name または description が正しくない", f)
		}
	}
}
