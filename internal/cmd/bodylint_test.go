package cmd

import (
	"strings"
	"testing"
)

// 本体のよくある取り違えは、送る前に知らせる（止めはしない）。
// どれも MT が黙って受け付け、届いた先で初めて分かるもの。
func TestBodyLintWarns(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string // 警告に含まれるはずの語
	}{
		{"ページの本文を text で送る", []string{"sites", "pages", "create", "1", "--page", `{"title":"会社概要","text":"<p>本文</p>"}`}, "body"},
		{"記事の本文を text で送る", []string{"sites", "entries", "create", "1", "--entry", `{"title":"t","text":"x"}`}, "body"},
		{"ページの更新で folder を送らない", []string{"sites", "pages", "update", "1", "2", "--page", `{"title":"t","body":"x"}`}, "folder"},
		{"コンテンツデータに identifier", []string{"sites", "content-types", "data", "create", "1", "3", "--content-data", `{"label":"l","identifier":"office-move"}`}, "basename"},
		{"フィールドの options に真偽値", []string{"sites", "content-types", "fields", "create", "1", "3", "--content-field", `{"label":"写真","type":"asset_image","options":{"multiple":false,"label":"写真"}}`}, "multiple"},
		{"テンプレートの contentType が文字列", []string{"sites", "templates", "create", "1", "--template", `{"name":"n","type":"ct","contentType":"3"}`}, `{"id":N}`},
		{"マッピングの出力パスを filePath で送る", []string{"sites", "templates", "templatemaps", "create", "1", "5", "--templatemap", `{"archiveType":"ContentType","filePath":"news/x.html"}`}, "fileTemplate"},
		{"ロールの権限名の形が違う", []string{"roles", "create", "--role", `{"name":"広報","permissions":["upload","content_type:abc-content_data:create"]}`}, "create_content_data:<UUID>"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t).reply(okJSON(`{"id":2}`))
			h.mustRun(c.args...)
			got := h.errOut.String()
			if !strings.Contains(got, "警告") || !strings.Contains(got, c.want) {
				t.Errorf("警告に %q がありません: %q", c.want, got)
			}
			if len(h.doer.sent) != 1 {
				t.Errorf("送信は止めない: 送信回数 = %d", len(h.doer.sent))
			}
		})
	}
}

// 正しい形では何も言わない。警告が出すぎると読まれなくなる。
func TestBodyLintQuietWhenCorrect(t *testing.T) {
	cases := [][]string{
		{"sites", "pages", "create", "1", "--page", `{"title":"t","body":"x"}`},
		{"sites", "pages", "update", "1", "2", "--page", `{"title":"t","folder":{"id":3}}`},
		{"sites", "entries", "create", "1", "--entry", `{"title":"t","body":"x","text":"y"}`},
		{"sites", "content-types", "data", "create", "1", "3", "--content-data", `{"label":"l","basename":"office-move"}`},
		{"sites", "content-types", "fields", "create", "1", "3", "--content-field", `{"label":"写真","type":"asset_image","required":true,"options":{"label":"写真"}}`},
		{"sites", "templates", "create", "1", "--template", `{"name":"n","type":"ct","contentType":{"id":3}}`},
		{"sites", "templates", "templatemaps", "create", "1", "5", "--templatemap", `{"archiveType":"ContentType","fileTemplate":"news/x.html"}`},
		{"roles", "create", "--role", `{"name":"広報","permissions":["upload","create_content_data:abc"]}`},
	}
	for _, args := range cases {
		h := newHarness(t).reply(okJSON(`{"id":2}`))
		h.mustRun(args...)
		if strings.Contains(h.errOut.String(), "警告") {
			t.Errorf("%v: 余計な警告: %q", args, h.errOut.String())
		}
	}
}
