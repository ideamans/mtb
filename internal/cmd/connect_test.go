package cmd

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/ideamans/mtb/internal/api"
	"github.com/ideamans/mtb/internal/license"
)

func codeChallengeOf(verifier string) string { return license.CodeChallenge(verifier) }

// noConnect は MtbConnect が入っていない MT の管理画面の応答です（知らないモードに HTML の画面を返す）。
var noConnect = stub{status: 200, body: `<!DOCTYPE html><html><body>Unknown action</body></html>`, contentType: "text/html"}

// cmsJSON は管理画面のモードが返す JSON（{"error":null,"result":…}）です。
func cmsJSON(result string) stub {
	return stub{status: 200, body: `{"error":null,"result":` + result + `}`, contentType: "application/json"}
}

var connectInfo = cmsJSON(`{"plugin":"MtbConnect","version":"0.1.0","authorizeMode":"mtb_connect_authorize","flows":["loopback","manual"]}`)

const testConnectCode = "mtbc-ABCDEFGHIJKLMNOPQRSTUVWXYZ012345"

func connectToken(user string) stub { return connectTokenAt(user, "") }

func connectTokenAt(user, dataAPIURL string) stub {
	return cmsJSON(`{"sessionId":"s1","accessToken":"t1","expiresIn":3600,"remember":true,"username":"` + user +
		`","userId":1,"dataApiUrl":"` + dataAPIURL + `"}`)
}

// 端末の無い場面（エージェント）では、URL を出して終わる（終了コード 2）。検証値を控え、--code で引き換える
func TestConnectManualTwoSteps(t *testing.T) {
	h := newHarness(t)
	h.env.License = &fakeSystem{}
	h.reply(connectInfo)
	err := h.run("auth", "login")
	if ExitCode(err) != ExitAuth {
		t.Fatalf("exit = %d (%v)", ExitCode(err), err)
	}
	if !strings.Contains(err.Error(), "--code") {
		t.Errorf("次の手が書いていない: %v", err)
	}
	if len(h.env.License.(*fakeSystem).opened) != 0 {
		t.Error("端末が無いのにブラウザを開いた")
	}
	if !strings.Contains(h.errOut.String(), "https://example.com/mt/mt.cgi?__mode=mtb_connect_authorize") {
		t.Errorf("許可の URL が出ていない: %s", h.errOut.String())
	}
	if strings.Contains(h.errOut.String(), "callback=") {
		t.Error("リモート方式なのに callback を付けた")
	}
	u := urlIn(t, h.errOut.String())
	challenge := u.Query().Get("code_challenge")

	h.reply(connectToken("alice"))
	out := h.mustRun("auth", "login", "--code", testConnectCode)
	if !strings.Contains(out, "サインインしました") {
		t.Errorf("出力 = %s", out)
	}
	if !strings.HasPrefix(h.last().URL, "https://example.com/mt/mt.cgi?__mode=mtb_connect_token") {
		t.Errorf("引き換えの送り先 = %s（管理画面の URL のはず）", h.last().URL)
	}
	sent, _ := url.ParseQuery(h.last().Body)
	if sent.Get("code") != testConnectCode || sent.Get("clientId") != "mtb" {
		t.Errorf("送ったもの = %v", sent)
	}
	if got := codeChallengeOf(sent.Get("codeVerifier")); got != challenge {
		t.Errorf("控えた検証値が URL の code_challenge と合わない")
	}
	cred, err := h.store.Credential("prod")
	if err != nil || cred.SessionID != "s1" || cred.Username != "alice" {
		t.Errorf("認証情報 = %+v (%v)", cred, err)
	}
	// 控えは消える。同じコードの2回目は送らずに止める
	n := len(h.doer.sent)
	if err := h.run("auth", "login", "--code", testConnectCode); ExitCode(err) != ExitUsage {
		t.Errorf("2回目: exit = %d (%v)", ExitCode(err), err)
	}
	if len(h.doer.sent) != n {
		t.Error("控えが無いのに送った")
	}
}

// 端末があり、ブラウザを開ける場面では 127.0.0.1 で受け取る
func TestConnectLoopback(t *testing.T) {
	h := newHarness(t)
	h.prompt.NotInteractive = false
	sys := &fakeSystem{reply: func(q url.Values) url.Values {
		return url.Values{"code": {testConnectCode}, "state": {q.Get("state")}}
	}, stray: []url.Values{{"code": {"mtbc-XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX"}, "state": {"wrong"}}}}
	h.env.License = sys
	h.env.GOOS = "darwin" // Linux で DISPLAY が無いとリモート方式になる（CI は Linux）
	h.reply(connectInfo, connectToken("bob"))
	h.mustRun("auth", "login")
	if len(sys.opened) != 1 || !strings.Contains(sys.opened[0], "callback=http%3A%2F%2F127.0.0.1%3A5555%2Fcallback") {
		t.Fatalf("開いた URL = %v", sys.opened)
	}
	sent, _ := url.ParseQuery(h.last().Body)
	if sent.Get("code") != testConnectCode {
		t.Errorf("state の合わない戻りを使った: %v", sent)
	}
	if len(h.prompt.Asked) != 0 {
		t.Errorf("パスワードを聞いた: %v", h.prompt.Asked)
	}
}

// 管理画面で [キャンセル] を押したら、サインインしない
func TestConnectLoopbackCancelled(t *testing.T) {
	h := newHarness(t)
	h.env.License = &fakeSystem{reply: func(q url.Values) url.Values {
		return url.Values{"error": {"access_denied"}, "state": {q.Get("state")}}
	}}
	h.reply(connectInfo)
	err := h.run("auth", "login", "--browser")
	if err == nil || !strings.Contains(err.Error(), "キャンセル") {
		t.Fatalf("err = %v", err)
	}
	for _, r := range h.doer.sent {
		if strings.Contains(r.URL, "mtb_connect_token") {
			t.Error("取りやめたのにコードを引き換えに行った")
		}
	}
}

// SSH の先では、端末があってもリモート方式（URL を出してコードを貼る）
func TestConnectOverSSHPastesCode(t *testing.T) {
	h := newHarness(t, withEnvVars(map[string]string{"SSH_CONNECTION": "1.2.3.4 5 6.7.8.9 22"}))
	h.prompt.NotInteractive = false
	h.prompt.Lines = []string{"  " + testConnectCode + "  "}
	sys := &fakeSystem{}
	h.env.License = sys
	h.reply(connectInfo, connectToken("carol"))
	h.mustRun("auth", "login")
	if len(sys.opened) != 0 {
		t.Error("SSH の先でブラウザを開いた")
	}
	if !contains(h.prompt.Asked, "接続コード") {
		t.Errorf("聞いた項目 = %v", h.prompt.Asked)
	}
}

// MtbConnect が無ければ、今までどおり Webサービスパスワードを聞く
func TestConnectAbsentFallsBackToPassword(t *testing.T) {
	h := newHarness(t)
	h.prompt.NotInteractive = false
	h.prompt.Lines = []string{"bob"}
	h.prompt.Secrets = []string{"pw"}
	h.reply(noConnect, okJSON(`{"accessToken":"t","sessionId":"s","expiresIn":3600}`))
	h.mustRun("auth", "login")
	if !contains(h.prompt.Asked, "Webサービスパスワード") {
		t.Errorf("聞いた項目 = %v", h.prompt.Asked)
	}
}

// フラグで頼まれたのに無ければ、入れ方とパスワードの道を示して止める
func TestConnectFlagWithoutPlugin(t *testing.T) {
	h := newHarness(t)
	h.reply(noConnect)
	err := h.run("auth", "login", "--no-browser")
	if ExitCode(err) != ExitUsage || !strings.Contains(err.Error(), "mtb Connect") {
		t.Fatalf("exit = %d (%v)", ExitCode(err), err)
	}
}

// ユーザー名・パスワードを渡したら問い合わせない（今までどおり）
func TestConnectNotProbedWithPassword(t *testing.T) {
	h := newHarness(t, withEnvVars(map[string]string{"MTB_PASSWORD": "pw"}))
	h.reply(okJSON(`{"accessToken":"t","sessionId":"s","expiresIn":3600}`))
	h.mustRun("auth", "login", "--username", "alice")
	if len(h.doer.sent) != 1 || !strings.HasSuffix(h.doer.sent[0].URL, "/authentication") {
		t.Errorf("送ったもの = %v", h.doer.sent)
	}
}

func TestConnectFlagsConflict(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{
		{"auth", "login", "--browser", "--username", "a"},
		{"auth", "login", "--browser", "--no-browser"},
	} {
		if err := h.run(args...); ExitCode(err) != ExitUsage {
			t.Errorf("%v: exit = %d (%v)", args, ExitCode(err), err)
		}
	}
	if len(h.doer.sent) != 0 {
		t.Error("送った")
	}
}

func TestConnectCodeShapeChecked(t *testing.T) {
	h := newHarness(t)
	if err := h.run("auth", "login", "--code", "nope"); ExitCode(err) != ExitUsage {
		t.Errorf("exit = %d (%v)", ExitCode(err), err)
	}
}

func urlIn(t *testing.T, s string) *url.URL {
	t.Helper()
	for _, f := range strings.Fields(s) {
		if strings.HasPrefix(f, "https://") {
			u, err := url.Parse(f)
			if err != nil {
				t.Fatal(err)
			}
			return u
		}
	}
	t.Fatalf("URL がありません: %s", s)
	return nil
}

// mtb profile add（対話）: 管理画面の URL → MtbConnect がある → 許可 → Data API の URL はプラグインから →
// バージョンを確認して選ぶ → 登録してセッションを保存。パスワードは聞かない
func TestProfileAddGuidedWithConnect(t *testing.T) {
	h := newHarness(t, withoutProfile())
	h.prompt.NotInteractive = false
	h.prompt.Lines = []string{"https://cms.example.com/admin"}
	h.prompt.Confirms = []bool{true}
	sys := &fakeSystem{reply: func(q url.Values) url.Values {
		return url.Values{"code": {testConnectCode}, "state": {q.Get("state")}}
	}}
	h.env.License = sys
	h.env.GOOS = "darwin" // ブラウザを開ける端末として試す（CI は DISPLAY の無い Linux）
	h.reply(connectInfo, connectTokenAt("alice", "https://cms.example.com/cgi/mt-data-api.cgi"),
		okJSON(`{"totalResults":1,"items":[{"id":"list_endpoints"}]}`))

	out := h.mustRun("profile", "add", "prod")

	if !strings.HasPrefix(h.doer.sent[0].URL, "https://cms.example.com/admin?__mode=mtb_connect_info") {
		t.Errorf("最初に管理画面で MtbConnect を確かめていない: %s", h.doer.sent[0].URL)
	}
	if got := h.doer.sent[2].URL; !strings.HasPrefix(got, "https://cms.example.com/cgi/mt-data-api.cgi/v7/endpoints") {
		t.Errorf("プラグインが教えた Data API の URL でバージョンを確認していない: %s", got)
	}
	f, _ := h.store.Load()
	p := f.Profiles["prod"]
	if p == nil || p.BaseURL != "https://cms.example.com/cgi/mt-data-api.cgi" || p.AdminURL != "https://cms.example.com/admin" ||
		p.APIVersion != "v7" || p.Username != "alice" {
		t.Fatalf("プロファイル = %+v", p)
	}
	cred, err := h.store.Credential("prod")
	if err != nil || cred.SessionID != "s1" {
		t.Errorf("セッションが保存されていない: %+v (%v)", cred, err)
	}
	if containsPrefix(h.prompt.Asked, "Webサービスパスワード") || containsPrefix(h.prompt.Asked, "Data API の URL") {
		t.Errorf("聞かなくてよいものを聞いた: %v", h.prompt.Asked)
	}
	if !strings.Contains(out, "サインインしました") {
		t.Errorf("出力 = %s", out)
	}
}

// MtbConnect が無ければ: Data API の URL を推測して聞く → 接続できなければ訂正を求める → ユーザー名と
// Webサービスパスワード
func TestProfileAddGuidedWithoutConnect(t *testing.T) {
	h := newHarness(t, withoutProfile())
	h.prompt.NotInteractive = false
	h.prompt.Lines = []string{"https://cms.example.com/mt/mt.cgi", "", "https://api.example.com/mt-data-api.cgi", "bob"}
	h.prompt.Secrets = []string{"pw"}
	notFound := stub{status: 404, body: "<html>Not Found</html>", contentType: "text/html"}
	h.reply(noConnect, notFound, // 推測した URL は外れ（Data API は別のホスト）
		okJSON(`{"totalResults":1,"items":[{"id":"list_endpoints"}]}`),
		okJSON(`{"accessToken":"t","sessionId":"s","expiresIn":3600}`))

	h.mustRun("profile", "add", "prod")

	if !containsPrefix(h.prompt.Asked, "正しい Data API の URL") {
		t.Errorf("接続できないのに URL の訂正を求めていない: %v", h.prompt.Asked)
	}
	if !contains(h.prompt.Asked, "Webサービスパスワード") {
		t.Errorf("パスワードを聞いていない: %v", h.prompt.Asked)
	}
	f, _ := h.store.Load()
	if p := f.Profiles["prod"]; p == nil || p.BaseURL != "https://api.example.com/mt-data-api.cgi" || p.Username != "bob" {
		t.Fatalf("プロファイル = %+v", p)
	}
}

// 訂正を求められても URL を変えずに Enter を押せば、確認しないまま既定のバージョンで登録する
// （まだ届かないサーバを先に登録することもある）
func TestProfileAddGuidedKeepsUncheckedURL(t *testing.T) {
	h := newHarness(t, withoutProfile())
	h.prompt.NotInteractive = false
	h.prompt.Lines = []string{"", "https://far.example.com/mt-data-api.cgi", "", ""}
	h.doer.err = errors.New("connection refused")
	err := h.run("profile", "add", "prod")
	f, _ := h.store.Load()
	if p := f.Profiles["prod"]; p == nil || p.APIVersion != "v7" {
		t.Fatalf("登録されていない: %+v (%v)", p, err)
	}
}

func containsPrefix(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// プラグインが管理画面と別のホスト（または http への格下げ）を返したら、自動では採らずに確認する。
// プラグインの設定を書き換えられた MT が、トークンを別のホストへ送らせるのを防ぐ
func TestProfileAddGuidedRejectsOtherHostDataAPIURL(t *testing.T) {
	for _, evil := range []string{"https://evil.example.com/mt-data-api.cgi", "http://cms.example.com/mt/mt-data-api.cgi"} {
		h := newHarness(t, withoutProfile())
		h.prompt.NotInteractive = false
		h.prompt.Lines = []string{"https://cms.example.com/mt/mt.cgi", ""} // 確認では Enter（推測した URL を採る）
		h.prompt.Confirms = []bool{true}
		h.env.License = &fakeSystem{reply: func(q url.Values) url.Values {
			return url.Values{"code": {testConnectCode}, "state": {q.Get("state")}}
		}}
		h.env.GOOS = "darwin" // ブラウザを開ける端末として試す（CI は DISPLAY の無い Linux）
		h.reply(connectInfo, connectTokenAt("alice", evil), endpointsOK)

		h.mustRun("profile", "add", "prod")

		f, _ := h.store.Load()
		if p := f.Profiles["prod"]; p == nil || p.BaseURL != "https://cms.example.com/mt/mt-data-api.cgi" {
			t.Errorf("%s を自動で採った: %+v", evil, p)
		}
		if !strings.Contains(h.errOut.String(), "自動では使用しません") {
			t.Errorf("%s: 注意を出していない: %s", evil, h.errOut.String())
		}
	}
}

// 許可の URL を出すときは確認コードも出す（許可画面と同じもの）
func TestConnectPrintsVerifyCode(t *testing.T) {
	h := newHarness(t)
	h.env.License = &fakeSystem{}
	h.reply(connectInfo)
	_ = h.run("auth", "login")
	u := urlIn(t, h.errOut.String())
	want := api.VerifyCode(u.Query().Get("code_challenge"))
	if !strings.Contains(h.errOut.String(), "確認コード: "+want) {
		t.Errorf("確認コード %s が出ていない: %s", want, h.errOut.String())
	}
}
