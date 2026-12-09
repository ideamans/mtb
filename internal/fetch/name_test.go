package fetch

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// 名前の検査は OS によらず同じ結果になること（Windows で抜ける名前も、ここで落とす）。
func TestValidName(t *testing.T) {
	for _, bad := range []string{
		`..\..\x`, `ext\..\..\x`, `a\b.md`, // Windows では区切り
		`C:x`, `C:\x`, `a/b:stream`, // ドライブ名・NTFS の別ストリーム
		"a\x00b", "a\nb", "a\tb", "a\x7fb", // NUL・制御文字
		"/etc/passwd", "../x", "a/../../x", "a/..", "",
	} {
		if err := ValidName(bad); !errors.Is(err, ErrUnsafeName) {
			t.Errorf("ValidName(%q) = %v, want ErrUnsafeName", bad, err)
		}
	}
	for _, good := range []string{"mtb-extension.json", "plugins/x/skills/y/SKILL.md", "a/./b", "日本語.md"} {
		if err := ValidName(good); err != nil {
			t.Errorf("ValidName(%q) = %v", good, err)
		}
	}
}

func TestSafeJoin(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "ext")
	p, err := SafeJoin(dest, "a/b.md")
	if err != nil || p != filepath.Join(dest, "a", "b.md") {
		t.Errorf("SafeJoin = %q, %v", p, err)
	}
	for _, bad := range []string{`..\..\x`, "../x", "/x", "C:x", "a\x00"} {
		if _, err := SafeJoin(dest, bad); !errors.Is(err, ErrUnsafeName) {
			t.Errorf("SafeJoin(%q) = %v", bad, err)
		}
	}
}

// tar の名前に `..\` が入っていたら、取ってくる時点で断る（subdir の中のものだけ）。
func TestUntarRejectsUnsafeNames(t *testing.T) {
	body := tarball(t, map[string]string{
		"repo-v1/ext/mtb-extension.json": `{}`,
		`repo-v1/ext/..\..\evil`:         "x",
	})
	if _, err := untar(strings.NewReader(string(body)), "ext"); !errors.Is(err, ErrUnsafeName) {
		t.Errorf("err = %v, want ErrUnsafeName", err)
	}
	// subdir の外の変わった名前は見ない
	body = tarball(t, map[string]string{
		"repo-v1/ext/mtb-extension.json": `{}`,
		`repo-v1/other/a:b`:              "x",
	})
	if files, err := untar(strings.NewReader(string(body)), "ext"); err != nil || len(files) != 1 {
		t.Errorf("files = %v, err = %v", files, err)
	}
}
