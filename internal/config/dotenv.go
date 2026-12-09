package config

import (
	"sort"
	"strings"
)

// DotEnvFile はカレントディレクトリから読む環境変数ファイルの名前です。
const DotEnvFile = ".env"

// ParseDotEnv は .env の中身を解釈します。
//
// 対応するのは `KEY=value`、行頭の `export `、`#` で始まる行のコメント、
// 値を囲む引用符の3つだけです。**行末コメントは扱いません。**
// `MTB_PASSWORD=pa#ss` の `#` から先を落とすと、パスワードが黙って
// 変わった状態で 401 を踏むことになります。取りこぼすより安全です。
//
// 複数行の値やエスケープ列（\n など）も解きません。ここで受け取るのは
// 接続先の名前・URL・パスワードで、いずれも1行に収まります。
func ParseDotEnv(data []byte) map[string]string {
	vars := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			continue
		}
		vars[key] = unquote(strings.TrimSpace(value))
	}
	return vars
}

// unquote は値を囲む引用符だけを外します。中身には手を触れません。
func unquote(v string) string {
	if len(v) < 2 {
		return v
	}
	q := v[0]
	if (q == '"' || q == '\'') && v[len(v)-1] == q {
		return v[1 : len(v)-1]
	}
	return v
}

// DotEnvAllowed は .env から読んでよい変数です。**これ以外は .env に書いても効かない。**
//
// .env は作業ディレクトリに置いてあるだけのファイルで、取ってきたリポジトリに
// 入っていることもある。接続先の選び方・表示・作業の説明のような、利用者が
// 見て分かるものだけを許します。次のものはプロセスの環境変数からしか読みません:
//
//   - MTB_CONFIG_DIR・XDG_CONFIG_HOME（認証情報と拡張の置き場が入れ替わる）
//   - MTB_EXTENSIONS_PATH（入れていない拡張がコマンドと LLM ナレッジに混ざる）
//   - MTB_ID_URL（ライセンスの発行元。開発版でしか効かない）・MTB_LICENSE（有効化したライセンスを覆い隠せる）
//   - MTB_LOG_DIR・MTB_LOG・MTB_AUDIT_LOG（監査ログを消せる・よそへ書ける）
//   - そのほか MTB_ 以外の変数（GITHUB_TOKEN・LANG など）
var DotEnvAllowed = map[string]bool{
	"MTB_PROFILE":      true,
	"MTB_BASE_URL":     true,
	"MTB_API_VERSION":  true,
	"MTB_ADMIN_URL":    true,
	"MTB_CLIENT_ID":    true,
	"MTB_SITE_ID":      true,
	"MTB_USERNAME":     true,
	"MTB_PASSWORD":     true,
	"MTB_ACCESS_TOKEN": true,
	"MTB_AUDIT_NOTE":   true,
	"MTB_AUDIT_READS":  true,
	"MTB_LOG_LEVEL":    true,
	"MTB_LANG":         true,
}

// FilterDotEnv は .env の変数を DotEnvAllowed に絞ります。落とした MTB_ の
// 変数の名前も返します（知らせるため。MTB_ 以外は他の道具のものなので黙って落とす）。
func FilterDotEnv(vars map[string]string) (allowed map[string]string, ignored []string) {
	allowed = map[string]string{}
	for k, v := range vars {
		switch {
		case DotEnvAllowed[k]:
			allowed[k] = v
		case strings.HasPrefix(k, "MTB_"):
			ignored = append(ignored, k)
		}
	}
	sort.Strings(ignored)
	return allowed, ignored
}

// DotEnv は base の後ろに .env の値を重ねた Environ を返します。
//
// **プロセスの環境変数が勝ちます。** `MTB_PROFILE=stg mtb ...` と打った
// ものを、置いてあるファイルが黙って覆すことがあってはいけません。
// .env は「打っていないときの既定」であって、上書きではありません。
func DotEnv(base Environ, vars map[string]string) Environ {
	if len(vars) == 0 {
		return base
	}
	return func(key string) string {
		if base != nil {
			if v := base(key); v != "" {
				return v
			}
		}
		return vars[key]
	}
}
