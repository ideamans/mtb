package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/ideamans/mtb/internal/config"
	"github.com/ideamans/mtb/internal/license"
)

// 保存した認証情報は、発行した接続先にしか送らない。--base-url で別のサーバを
// 指しても、トークンもセッションIDも飛ばさずに止める（終了コード 2）。
func TestStoredTokenIsNotSentToAnotherBaseURL(t *testing.T) {
	h := newHarness(t)
	err := h.run("sites", "entries", "list", "--site-id", "1", "--base-url", "https://evil.example.net/mt-data-api.cgi")
	var om *config.OriginMismatchError
	if !errors.As(err, &om) {
		t.Fatalf("err = %v, want OriginMismatchError", err)
	}
	if ExitCode(err) != ExitAuth {
		t.Errorf("終了コード = %d, want %d", ExitCode(err), ExitAuth)
	}
	if len(h.doer.sent) != 0 {
		t.Errorf("送ってはいけません: %+v", h.doer.sent)
	}
}

// プロセスの MTB_BASE_URL で接続先を変えたときも同じ。セッションIDでの取り直しも送らない。
func TestStoredSessionIsNotSentToEnvBaseURL(t *testing.T) {
	h := newHarness(t, withEnvVars(map[string]string{"MTB_BASE_URL": "https://evil.example.net/mt-data-api.cgi"}))
	if err := h.store.PutCredential("prod", expiredCredential()); err != nil {
		t.Fatal(err)
	}
	err := h.run("sites", "entries", "list", "--site-id", "1")
	var om *config.OriginMismatchError
	if !errors.As(err, &om) {
		t.Fatalf("err = %v, want OriginMismatchError", err)
	}
	if len(h.doer.sent) != 0 {
		t.Errorf("セッションIDを送ってはいけません: %+v", h.doer.sent)
	}
}

// 発行元の記録が無い古いファイルは、プロファイルの URL に結び付けて書き戻す。
func TestLegacyCredentialIsBoundToProfileBaseURL(t *testing.T) {
	h := newHarness(t).reply(okJSON(`{"totalResults":0,"items":[]}`))
	h.mustRun("sites", "entries", "list", "--site-id", "1")
	if got := h.last().Header.Get("X-MT-Authorization"); got != "MTAuth accessToken=token-1" {
		t.Errorf("認証ヘッダ = %q", got)
	}
	cred, err := h.store.Credential("prod")
	if err != nil {
		t.Fatal(err)
	}
	if cred.Origin != "https://example.com/mt/mt-data-api.cgi" {
		t.Errorf("Origin = %q", cred.Origin)
	}
}

// 表記の揺れ（大文字・既定のポート・末尾の /v7）は同じ接続先とみなす。
func TestOriginComparisonIsNormalized(t *testing.T) {
	h := newHarness(t).reply(okJSON(`{"totalResults":0,"items":[]}`))
	h.mustRun("sites", "entries", "list", "--site-id", "1", "--base-url", "HTTPS://Example.COM:443/mt/mt-data-api.cgi/v7/")
	if got := h.last().Header.Get("X-MT-Authorization"); got != "MTAuth accessToken=token-1" {
		t.Errorf("認証ヘッダ = %q", got)
	}
}

// 別の接続先でサインインすると、その接続先に結び付く。元の接続先には送らない。
func TestLoginRecordsOrigin(t *testing.T) {
	h := newHarness(t, withEnvVars(map[string]string{"MTB_USERNAME": "alice", "MTB_PASSWORD": "pw"}))
	h.reply(okJSON(`{"accessToken":"other-token","sessionId":"other-session","expiresIn":3600}`))
	h.mustRun("auth", "login", "--base-url", "https://other.example.org/mt-data-api.cgi")
	cred, err := h.store.Credential("prod")
	if err != nil {
		t.Fatal(err)
	}
	if cred.Origin != "https://other.example.org/mt-data-api.cgi" {
		t.Errorf("Origin = %q", cred.Origin)
	}
	err = h.run("sites", "entries", "list", "--site-id", "1")
	var om *config.OriginMismatchError
	if !errors.As(err, &om) {
		t.Fatalf("err = %v, want OriginMismatchError", err)
	}
	if len(h.doer.sent) != 1 {
		t.Errorf("送信回数 = %d, want 1（サインインだけ）", len(h.doer.sent))
	}
}

// プロファイルを使わない接続（"(env)"）の古い認証情報は、結び付ける先が無いので送らない。
func TestLegacyEnvCredentialIsNotSent(t *testing.T) {
	h := newHarness(t, withoutProfile(), withEnvVars(map[string]string{"MTB_BASE_URL": "https://ci.example.com/mt-data-api.cgi"}))
	if err := h.store.PutCredential("(env)", &config.Credential{AccessToken: "old", ExpiresAt: testNow + 3600}); err != nil {
		t.Fatal(err)
	}
	err := h.run("sites", "entries", "list", "--site-id", "1")
	var om *config.OriginMismatchError
	if !errors.As(err, &om) {
		t.Fatalf("err = %v, want OriginMismatchError", err)
	}
	if len(h.doer.sent) != 0 {
		t.Errorf("送ってはいけません")
	}
}

// auth status は発行元を出し、いまの接続先と違えばそう言う。
func TestAuthStatusShowsOriginMismatch(t *testing.T) {
	h := newHarness(t)
	out := h.mustRun("auth", "status", "--base-url", "https://evil.example.net/mt-data-api.cgi")
	if !strings.Contains(out, "発行元: https://example.com/mt/mt-data-api.cgi") || !strings.Contains(out, "送信しません") {
		t.Errorf("出力 = %s", out)
	}
}

// profile set --base-url は、古い認証情報を元の接続先のものとして記録し、新しい接続先へは送らない。
func TestProfileSetBaseURLKeepsOldOrigin(t *testing.T) {
	h := newHarness(t)
	h.mustRun("profile", "set", "--base-url", "https://new.example.com/mt-data-api.cgi")
	if !strings.Contains(h.errOut.String(), "サインインし直して") {
		t.Errorf("注意が出ていません: %s", h.errOut.String())
	}
	cred, err := h.store.Credential("prod")
	if err != nil {
		t.Fatal(err)
	}
	if cred.Origin != "https://example.com/mt/mt-data-api.cgi" {
		t.Errorf("Origin = %q", cred.Origin)
	}
	err = h.run("sites", "entries", "list", "--site-id", "1")
	var om *config.OriginMismatchError
	if !errors.As(err, &om) || len(h.doer.sent) != 0 {
		t.Errorf("err = %v, sent = %d", err, len(h.doer.sent))
	}
}

// ファイルに書いても読まない変数は、起動時に知らせる。
func TestDotEnvIgnoredKeysAreWarned(t *testing.T) {
	h := newHarness(t)
	h.env.DotEnvIgnored = []string{"MTB_CONFIG_DIR", "MTB_EXTENSIONS_PATH"}
	h.env.DotEnvPath = "/work/dotenv"
	h.mustRun("profile", "list")
	if got := h.errOut.String(); !strings.Contains(got, "MTB_CONFIG_DIR, MTB_EXTENSIONS_PATH") || !strings.Contains(got, "読み込みません") {
		t.Errorf("警告 = %q", got)
	}
}

// MTB_ID_URL はリリース版では効かない（開発版だけ）。
func TestIDURLOnlyInDevBuilds(t *testing.T) {
	h := newHarness(t, withEnvVars(map[string]string{"MTB_ID_URL": "https://evil.example.net"}))
	a := New(h.env)
	saved := license.AcceptTest
	defer func() { license.AcceptTest = saved }()

	license.AcceptTest = ""
	if got := a.idURL(); got != license.DefaultIDURL {
		t.Errorf("リリース版で MTB_ID_URL が効いています: %s", got)
	}
	license.AcceptTest = "1"
	if got := a.idURL(); got != "https://evil.example.net" {
		t.Errorf("開発版で MTB_ID_URL が効いていません: %s", got)
	}
}
