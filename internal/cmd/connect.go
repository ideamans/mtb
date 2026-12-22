package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ideamans/mtb/internal/api"
	"github.com/ideamans/mtb/internal/config"
	"github.com/ideamans/mtb/internal/i18n"
	"github.com/ideamans/mtb/internal/license"
	"github.com/ideamans/mtb/internal/prompt"
)

// 管理画面で「許可」してサインインする（MT のプラグイン mtb Connect）。
//
// 流れは OAuth の認可コード＋PKCE と同じです。mtb が管理画面の URL（__mode=mtb_connect_authorize）を開き、
// 利用者がいつものサインインのあとで [許可する] をクリックすると、接続コードが mtb に渡ります。
// mtb はそれを管理画面の __mode=mtb_connect_token で、Data API のセッションとアクセストークン、
// Data API の URL に引き換えます（口はすべて管理画面の URL。internal/api/connect.go）。
// 保存するものは Webサービスパスワードでのサインインと同じ（セッションIDとアクセストークン）です。
//
// 受け取り方は2つあります。
//
//   - ブラウザ方式: 127.0.0.1 で待ち受け、許可のあとブラウザがそこへ戻る
//   - リモート方式（--no-browser）: 許可のあと画面に接続コードが出るので、利用者が入力する。
//     SSH の先・画面の無いサーバ・エージェントが動かすときのため。検証値（PKCE）は
//     connect-pending.json に控えるので、`mtb auth login --code <コード>` で後から引き換えてもよい

const (
	// connectPendingFile はリモート方式の検証値の控えです（0600）。
	connectPendingFile = "connect-pending.json"
	// connectPendingTTL を過ぎた控えは使わない。管理画面で許可するまでの猶予
	connectPendingTTL = 30 * time.Minute
	// connectWait はブラウザ方式で戻りを待つ長さ
	connectWait = 10 * time.Minute
)

var connectCodeRE = regexp.MustCompile(`^mtbc-[A-Za-z0-9_-]{32}$`)

// connectOptions は auth login の mtb Connect まわりのフラグです。
type connectOptions struct {
	browser   bool
	noBrowser bool
	code      string
	// callbackURL と state は、許可の結果をブラウザで受け取る Web サービス（mtb studio など）向け。
	// mtb Connect の設定で、システム管理者がその URL を許可しておく必要がある
	callbackURL string
	state       string
}

func (o connectOptions) requested() bool {
	return o.browser || o.noBrowser || o.code != "" || o.callbackURL != ""
}

// errConnectStarted は「許可の URL を出した。結果は戻り先が受け取る」です。成功として終える。
var errConnectStarted = errors.New("connect started")

var connectStateRE = regexp.MustCompile(`\A[A-Za-z0-9._~-]{16,200}\z`)

// checkCallbackURL は --callback-url の形を確かめます（http(s)・問い合わせ文字列と # なし）。
// 本当に使ってよいかは mtb Connect が許可リストとの完全一致で決める。
func checkCallbackURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" ||
		printable(raw) != raw {
		return usagef("%s", i18n.T(
			"--callback-url は http(s) の URL で、? と # を含められません",
			"--callback-url must be an http(s) URL without ? or #"))
	}
	return nil
}

// connectPending はリモート方式の控え1つ分です。
type connectPending struct {
	Verifier  string `json:"verifier"`
	Origin    string `json:"origin"`
	CreatedAt int64  `json:"createdAt"`
}

// connectPendingError は「許可の URL を出したので、コードを持って戻ってきてほしい」です（終了コード 2）。
// まだサインインしていないので成功ではない。
type connectPendingError struct{ msg string }

func (e *connectPendingError) Error() string { return e.msg }

// newConnector は管理画面の URL で mtb Connect と話す相手を作ります。
func (a *App) newConnector(adminURL string, insecure bool) *api.Connector {
	c := &api.Connector{
		AdminURL:  adminURL,
		ClientID:  firstNonEmptyString(a.g.clientID, config.DefaultClientID),
		HTTP:      a.env.NewDoer(insecure || a.g.insecure, a.g.timeout),
		UserAgent: "mtb/" + Version,
		Now:       a.env.now,
	}
	if a.g.verbose {
		c.Trace = a.env.Err
	}
	return c
}

// connectAdminURL はプロファイルの管理画面の URL です。登録が無ければ Data API の URL から推測します。
func connectAdminURL(r *config.Resolved) (string, bool) {
	if r.AdminURL != "" {
		return r.AdminURL, false
	}
	return config.GuessAdminURL(r.BaseURL), true
}

// connectSignIn は mtb auth login を mtb Connect で行います（プロファイルはもうある）。
func (a *App) connectSignIn(ctx context.Context, r *config.Resolved, opts connectOptions, conn *api.Connector, info *api.ConnectInfo) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if conn == nil {
		adminURL, _ := connectAdminURL(r)
		if adminURL == "" {
			return errors.New(i18n.T(
				"管理画面の URL が不明です。mtb profile set --admin-url で登録してください",
				"the admin screen URL is unknown; register it with mtb profile set --admin-url"))
		}
		conn = a.newConnector(adminURL, r.Insecure)
	}
	if opts.code != "" {
		res, err := a.connectRedeem(ctx, r.Name, conn, strings.TrimSpace(opts.code))
		if err != nil {
			return err
		}
		return a.connectSave(r, conn, res)
	}
	if info == nil {
		var err error
		if info, err = conn.Info(ctx); err != nil {
			return a.connectUnavailable(err)
		}
	}
	res, err := a.connectAuthorize(ctx, r.Name, conn, info, opts)
	if errors.Is(err, errConnectStarted) {
		return nil
	}
	if err != nil {
		return err
	}
	return a.connectSave(r, conn, res)
}

// connectAuthorize は管理画面で許可を受け、接続コードを引き換えるところまでを行います（保存はしない）。
func (a *App) connectAuthorize(ctx context.Context, profile string, conn *api.Connector, info *api.ConnectInfo, opts connectOptions) (*api.ConnectResult, error) {
	if opts.callbackURL != "" {
		return nil, a.connectCallback(profile, conn, info, opts)
	}
	if a.connectRemote(opts) {
		return a.connectManual(ctx, profile, conn, info)
	}
	res, err := a.connectLoopback(ctx, profile, conn, info)
	if errors.Is(err, errBrowserUnavailable) {
		fmt.Fprintln(a.env.Err, i18n.T(
			"ブラウザを起動できなかったため、URL を表示して接続コードを入力する方式に切り替えます。",
			"Could not open a browser; switching to showing the URL and entering the connection code."))
		return a.connectManual(ctx, profile, conn, info)
	}
	return res, err
}

var errBrowserUnavailable = errors.New("browser unavailable")

// printVerifyCode は確認コードを出します。許可画面にも同じものが出る（mtb Connect が code_challenge から同じ計算で作る）。
func (a *App) printVerifyCode(challenge string) {
	fmt.Fprintf(a.env.Err, i18n.T(
		"確認コード: %s（管理画面に同じコードが表示されていることを確認してください）\n",
		"Confirmation code: %s (check that the admin screen shows the same code)\n"), prompt.VerifyBadge(a.env.Err, api.VerifyCode(challenge)))
}

// connectRemote はリモート方式（URL を表示してコードを入力する）にするかを決めます。
func (a *App) connectRemote(opts connectOptions) bool {
	if opts.browser {
		return false
	}
	if opts.noBrowser {
		return true
	}
	if a.env.Prompt == nil || !a.env.Prompt.Interactive() {
		return true // 端末が無い（エージェント・CI）。勝手にブラウザを開いて待ち続けない
	}
	if a.env.getenv("SSH_CONNECTION") != "" || a.env.getenv("SSH_TTY") != "" {
		return true
	}
	if a.goos() == "linux" && a.env.getenv("DISPLAY") == "" && a.env.getenv("WAYLAND_DISPLAY") == "" &&
		a.env.getenv("WSL_DISTRO_NAME") == "" {
		return true
	}
	return false
}

func (a *App) connectClientName(profile string) string {
	host := ""
	if a.env.License != nil {
		host = a.env.License.Hostname()
	}
	if host == "" {
		host = "mtb"
	}
	return fmt.Sprintf("%s · mtb (%s)", host, profile)
}

func (a *App) connectLoopback(ctx context.Context, profile string, conn *api.Connector, info *api.ConnectInfo) (*api.ConnectResult, error) {
	if a.env.License == nil {
		return nil, errBrowserUnavailable
	}
	cb, err := a.env.License.Listen()
	if err != nil {
		return nil, errBrowserUnavailable
	}
	defer cb.Close()
	verifier := randomURLString(32)
	state := randomURLString(16)
	challenge := license.CodeChallenge(verifier)
	u := conn.AuthorizeURL(info, a.connectClientName(profile), challenge, cb.RedirectURI(), state)
	fmt.Fprintln(a.env.Err, i18n.T(
		"ブラウザで MT の管理画面を開きます。サインインして、確認コードが一致していれば [許可する] をクリックしてください。ブラウザが起動しない場合は、次の URL を開いてください:",
		"Opening the Movable Type admin screen in your browser. Sign in and, if the confirmation code matches, click Approve. If the browser does not open, visit:"))
	fmt.Fprintln(a.env.Err, "  "+prompt.Link(a.env.Err, u))
	a.printVerifyCode(challenge)
	if err := a.env.License.OpenBrowser(u); err != nil {
		return nil, errBrowserUnavailable
	}
	wctx, cancel := context.WithTimeout(ctx, connectWait)
	defer cancel()
	var got url.Values
	for {
		got, err = cb.Wait(wctx)
		if err != nil {
			return nil, fmt.Errorf(i18n.T(
				"ブラウザからの応答がありませんでした（--no-browser を付けると、URL を表示して接続コードを入力する方式になります）: %w",
				"no reply came back from the browser (with --no-browser, the URL is shown and you enter the connection code instead): %w"), err)
		}
		// state の合わない戻りは無視する。手元の別のプロセスやページが口を叩いても、接続を止められない
		if got.Get("state") == state {
			break
		}
	}
	if e := got.Get("error"); e != "" {
		return nil, fmt.Errorf(i18n.T("接続をキャンセルしました（%s）", "the connection was cancelled (%s)"), e)
	}
	code := got.Get("code")
	if !connectCodeRE.MatchString(code) {
		return nil, errors.New(i18n.T(
			"ブラウザからの応答に接続コードが含まれていません。もう一度実行してください",
			"the browser's reply has no connection code; run it again"))
	}
	return conn.Exchange(ctx, code, verifier)
}

// connectCallback は許可の結果を Web サービスの戻り先で受け取る方式です。URL と確認コードを JSON で出して終わり、
// 戻り先が受け取った接続コードで mtb auth login --code を実行して完了します（リモート方式の2段と同じ控えを使う）。
//
// 戻り先は、許可したブラウザ（接続を始めた本人のもの）を state で確かめなければならない。確かめないと、
// 他人が作ったリンクを許可させられたときに、その人の作業環境へ接続コードが届いてしまう
func (a *App) connectCallback(profile string, conn *api.Connector, info *api.ConnectInfo, opts connectOptions) error {
	verifier := randomURLString(32)
	if err := a.saveConnectPending(profile, conn.AdminURL, verifier); err != nil {
		return err
	}
	challenge := license.CodeChallenge(verifier)
	out := map[string]any{
		"authorizeUrl":     conn.AuthorizeURL(info, a.connectClientName(profile), challenge, opts.callbackURL, opts.state),
		"confirmationCode": api.VerifyCode(challenge),
		"profile":          profile,
		"expiresIn":        int(connectPendingTTL / time.Second),
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Fprintln(a.env.Out, string(b))
	return errConnectStarted
}

func (a *App) connectManual(ctx context.Context, profile string, conn *api.Connector, info *api.ConnectInfo) (*api.ConnectResult, error) {
	verifier := randomURLString(32)
	if err := a.saveConnectPending(profile, conn.AdminURL, verifier); err != nil {
		return nil, err
	}
	challenge := license.CodeChallenge(verifier)
	u := conn.AuthorizeURL(info, a.connectClientName(profile), challenge, "", "")
	fmt.Fprintln(a.env.Err, i18n.T(
		"次の URL をブラウザで開き、MT にサインインして、確認コードが一致していれば [許可する] をクリックしてください（スマートフォンや別の PC のブラウザでもかまいません）:",
		"Open this URL in a browser, sign in to Movable Type and, if the confirmation code matches, click Approve (a phone or another computer is fine):"))
	fmt.Fprintln(a.env.Err, "  "+prompt.Link(a.env.Err, u))
	a.printVerifyCode(challenge)

	if a.env.Prompt == nil || !a.env.Prompt.Interactive() {
		return nil, &connectPendingError{fmt.Sprintf(i18n.T(
			"まだサインインしていません。許可すると、画面に接続コード（mtbc-…）が表示されます。そのコードを使って mtb auth login --profile %s --code <接続コード> を実行してください（%d 分以内）",
			"not signed in yet. After approving, the page shows a connection code (mtbc-...). Use it to run mtb auth login --profile %s --code <connection code> (within %d minutes)"),
			profile, int(connectPendingTTL/time.Minute))}
	}
	fmt.Fprintln(a.env.Err, i18n.T(
		"許可すると、画面に接続コード（mtbc-…）が表示されます。そのコードを貼り付けてください。",
		"After approving, the page shows a connection code (mtbc-...). Paste it here."))
	code, err := a.env.Prompt.Line(i18n.T("接続コード", "Connection code"), "")
	if err != nil {
		return nil, err
	}
	code = strings.TrimSpace(code)
	if !connectCodeRE.MatchString(code) {
		return nil, usagef("%s", i18n.T(
			"接続コードの形式が正しくありません（mtbc- で始まる37文字）。もう一度 mtb auth login を実行してください",
			"that does not look like a connection code (37 characters starting with mtbc-); run mtb auth login again"))
	}
	res, err := conn.Exchange(ctx, code, verifier)
	a.dropConnectPending(profile)
	return res, err
}

// connectRedeem は --code で渡された接続コードを、控えておいた検証値で引き換えます。
func (a *App) connectRedeem(ctx context.Context, profile string, conn *api.Connector, code string) (*api.ConnectResult, error) {
	if !connectCodeRE.MatchString(code) {
		return nil, usagef("%s", i18n.T(
			"接続コードの形式が正しくありません（mtbc- で始まる37文字）",
			"that does not look like a connection code (37 characters starting with mtbc-)"))
	}
	m := a.loadConnectPending()
	p, ok := m[profile]
	now := a.now()
	if !ok || p.Verifier == "" || now.Sub(time.Unix(p.CreatedAt, 0)) > connectPendingTTL {
		return nil, usagef(i18n.T(
			"プロファイル %s に開始済みの接続が見つかりません（有効期限が切れたか、別の PC・別のプロファイルで開始した接続です）。mtb auth login --profile %s --no-browser からやり直してください",
			"there is no pending connection for profile %s (expired, or started on another computer or profile); start again with mtb auth login --profile %s --no-browser"),
			profile, profile)
	}
	if p.Origin != "" && p.Origin != canonicalAdminURL(conn.AdminURL) {
		return nil, usagef(i18n.T(
			"開始済みの接続は別の接続先（%s）のものです。mtb auth login --no-browser からやり直してください",
			"the pending connection is for another server (%s); start again with mtb auth login --no-browser"), p.Origin)
	}
	res, err := conn.Exchange(ctx, code, p.Verifier)
	a.dropConnectPending(profile)
	return res, err
}

// connectSave は引き換えたセッションをプロファイルに保存します。
func (a *App) connectSave(r *config.Resolved, conn *api.Connector, res *api.ConnectResult) error {
	if err := newStoreTokens(a.env.Store, r).Save(res.Credential); err != nil {
		return fmt.Errorf("save credentials: %w", err)
	}
	cred := res.Credential
	if r.FromFile {
		if err := a.updateProfile(r.Name, func(p *config.Profile) {
			if cred.Username != "" {
				p.Username = cred.Username
			}
			if p.AdminURL == "" {
				p.AdminURL = conn.AdminURL
			}
		}); err != nil {
			return err
		}
	}
	fmt.Fprintf(a.env.Out, i18n.T(
		"%s にサインインしました（プロファイル %s / ユーザー %s。管理画面で許可）\n",
		"Signed in to %s (profile %s, user %s; approved in the admin screen)\n"),
		r.BaseURL, r.Name, prompt.Strong(a.env.Out, printable(cred.Username)))
	if res.DataAPIURL != "" && config.CanonicalBaseURL(res.DataAPIURL) != config.CanonicalBaseURL(r.BaseURL) {
		fmt.Fprintf(a.env.Err, i18n.T(
			"注意: mtb Connect に設定された Data API の URL（%s）が、プロファイルの URL と異なります。接続できない場合は mtb profile set --base-url で変更してください\n",
			"Note: the Data API URL set in mtb Connect (%s) differs from the profile's; if you cannot connect, change it with mtb profile set --base-url\n"),
			printable(res.DataAPIURL))
	}
	a.printExpiry(cred)
	return nil
}

func (a *App) connectUnavailable(err error) error {
	if errors.Is(err, api.ErrConnectUnavailable) {
		return usagef("%s", i18n.T(
			"この MT には mtb Connect プラグインが導入されていません（MT 9 以上が必要です）。プラグインを導入するか、Webサービスパスワードを使って mtb auth login --username <ユーザー名> を実行してください",
			"the mtb Connect plugin is not installed on this Movable Type (it needs MT 9 or later). Install it, or sign in with the Web Services Password: mtb auth login --username <name>"))
	}
	return err
}

func canonicalAdminURL(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

func (a *App) loadConnectPending() map[string]connectPending {
	m := map[string]connectPending{}
	buf, err := a.env.Store.ReadFile(connectPendingFile)
	if err != nil {
		return m
	}
	_ = json.Unmarshal(buf, &m)
	return m
}

func (a *App) writeConnectPending(m map[string]connectPending) error {
	now := a.now()
	for k, p := range m {
		if now.Sub(time.Unix(p.CreatedAt, 0)) > connectPendingTTL {
			delete(m, k)
		}
	}
	buf, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return a.env.Store.WriteFile(connectPendingFile, buf, fs.FileMode(0o600))
}

func (a *App) saveConnectPending(profile, adminURL, verifier string) error {
	m := a.loadConnectPending()
	m[profile] = connectPending{Verifier: verifier, Origin: canonicalAdminURL(adminURL), CreatedAt: a.now().Unix()}
	return a.writeConnectPending(m)
}

func (a *App) dropConnectPending(name string) {
	m := a.loadConnectPending()
	if _, ok := m[name]; !ok {
		return
	}
	delete(m, name)
	_ = a.writeConnectPending(m)
}
