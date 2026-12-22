package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/ideamans/mtb/internal/i18n"
	"github.com/ideamans/mtb/internal/spec"
)

// lintBodies は、リソース本体のよくある取り違えを送る前に知らせます。
//
// どれも MT が受け付けてしまい（黙って無視する・別の値で保存する・保存してから壊れる）、
// 届いた先で初めて分かるものです。00-guide.md の「失敗モード」に書いてあっても、
// 長い資料は読まれないことがある（2026-12-14 の再現確認で、ページの本文を `text` で
// 送る罠をまた踏んだ）。だから送る側で止める。
//
// 止めはせず警告だけにします。MT の版や拡張で正しい場合がありうるので、
// 判断は打った側に残す。
func (a *App) lintBodies(op *spec.Operation, bodies map[string]string) {
	for flag, payload := range bodies {
		for _, w := range bodyWarnings(op.Method, flag, payload) {
			fmt.Fprintf(a.env.Err, "%s %s\n", i18n.T("警告:", "Warning:"), w)
		}
	}
}

// bodyWarnings は、--<flag> の JSON に含まれる取り違えを文で返します。
func bodyWarnings(method, flag, payload string) []string {
	var obj map[string]any
	if json.Unmarshal([]byte(payload), &obj) != nil {
		return nil // オブジェクトでなければ見ない（配列の permutate など）
	}
	var out []string
	has := func(k string) bool { _, ok := obj[k]; return ok }
	switch flag {
	case "page", "entry":
		if has("text") && !has("body") {
			out = append(out, fmt.Sprintf(i18n.T(
				"--%s に text があり body がありません。本文の項目名は body です（text は無視され、本文が空になります）",
				"--%s has text but no body. The body field is called body (text is ignored and the body stays empty)"), flag))
		}
		if flag == "page" && method == http.MethodPut && !has("folder") {
			out = append(out, i18n.T(
				"--page に folder がありません。ページの更新で folder を送らないと、ページがフォルダから外れてサイト直下に移ります（basename が index ならトップを上書きします）",
				"--page has no folder. Updating a page without folder takes it out of its folder to the site root (with basename index it overwrites the top page)"))
		}
	case "content-data":
		if has("identifier") && !has("basename") {
			out = append(out, i18n.T(
				"--content-data に identifier があり basename がありません。URL の末尾は basename です（指定しないと 40 桁の英数字になります）",
				"--content-data has identifier but no basename. The last segment of the URL is basename (without it MT makes a 40-character string)"))
		}
	case "content-field":
		if opts, ok := obj["options"].(map[string]any); ok {
			var keys []string
			for k, v := range opts {
				if _, isBool := v.(bool); isBool {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			if len(keys) > 0 {
				out = append(out, fmt.Sprintf(i18n.T(
					"--content-field の options に真偽値があります（%s）。MT は不正な形式で保存し、コンテンツタイプ全体が 500 エラーで読めなくなります。真偽値は options に含めないでください",
					"--content-field has booleans in options (%s). MT saves them in a broken form and the whole content type then answers 500. Leave booleans out of options"),
					strings.Join(keys, ", ")))
			}
		}
	case "template":
		if v, ok := obj["contentType"]; ok {
			if _, isObj := v.(map[string]any); !isObj && v != nil {
				out = append(out, i18n.T(
					`--template の contentType はオブジェクトで渡します（{"id":N}）。文字列や数値だと 500 エラーになります`,
					`--template takes contentType as an object ({"id":N}). A string or a number gets a 500`))
			}
		}
	case "templatemap":
		if has("filePath") && !has("fileTemplate") {
			out = append(out, i18n.T(
				"--templatemap に filePath があり fileTemplate がありません。出力パスの項目名は fileTemplate です（filePath は無視されます）",
				"--templatemap has filePath but no fileTemplate. The output path is called fileTemplate (filePath is ignored)"))
		}
	case "role":
		if perms, ok := obj["permissions"].([]any); ok {
			var bad []string
			for _, p := range perms {
				if s, ok := p.(string); ok && strings.HasPrefix(s, "content_type:") {
					bad = append(bad, s)
				}
			}
			if len(bad) > 0 {
				out = append(out, fmt.Sprintf(i18n.T(
					"--role の権限 %s は MT が警告なしに破棄します。コンテンツタイプごとの権限は create_content_data:<UUID>・publish_content_data:<UUID>・edit_all_content_data:<UUID>・manage_content_data:<UUID> の形です。作成後は roles get で確認してください",
					"--role permission %s is silently dropped by MT. Per-content-type permissions look like create_content_data:<UUID>, publish_content_data:<UUID>, edit_all_content_data:<UUID> or manage_content_data:<UUID>. Read the role back with roles get"),
					strings.Join(bad, ", ")))
			}
		}
	}
	return out
}
