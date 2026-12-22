package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ideamans/mtb/internal/config"
	"github.com/ideamans/mtb/internal/i18n"
)

// MtbConnect（MT のプラグイン）との約束。
//
// MtbConnect は、管理画面で「許可」するだけで mtb をサインインさせる無料のプラグインです
// （Webサービスパスワードを使わない）。**口はすべて管理画面の URL（mt.cgi）にあります。**
// プロファイルを作る時点で利用者が知っているのは管理画面の URL だけで、Data API の URL は
// 許可のあとにプラグインが教えるためです。
//
//   - GET  <管理画面>?__mode=mtb_connect_info       入っているか（サインイン不要）
//   - GET  <管理画面>?__mode=mtb_connect_authorize&…  利用者がブラウザで開いて許可する
//   - POST <管理画面>?__mode=mtb_connect_token      接続コード＋検証値（PKCE）を、Data API のセッションと
//     アクセストークン、Data API の URL に引き換える
//
// 応答は MT の管理画面の JSON（{"error": null, "result": {...}} か {"error": "…"}）です。

// ConnectInfo は mtb_connect_info の応答です。
type ConnectInfo struct {
	Plugin        string   `json:"plugin"`
	Version       string   `json:"version"`
	AuthorizeMode string   `json:"authorizeMode"`
	Flows         []string `json:"flows"`
}

// ConnectResult は引き換えの応答です。Credential はまだ保存していません（保存先のプロファイルが
// まだ無いことがあるため。呼ぶ側が TokenStore に入れる）。
type ConnectResult struct {
	Credential *config.Credential
	// DataAPIURL は MtbConnect が教える Data API の URL（mt-data-api.cgi まで）。空のこともある
	DataAPIURL string
}

// ErrConnectUnavailable は MtbConnect が入っていない（または MT 9 未満で動いていない）ことです。
var ErrConnectUnavailable = errors.New("mtb Connect is not available on this Movable Type")

// Connector は管理画面の URL で MtbConnect と話します。
type Connector struct {
	AdminURL  string
	ClientID  string
	HTTP      Doer
	UserAgent string
	Now       func() time.Time
	Trace     io.Writer
}

// Info は MtbConnect が入っているかを確かめます。入っていなければ ErrConnectUnavailable です。
// 管理画面に届かないときは、届かなかったことのエラーを返します。
func (c *Connector) Info(ctx context.Context) (*ConnectInfo, error) {
	var info ConnectInfo
	status, err := c.call(ctx, http.MethodGet, "mtb_connect_info", nil, &info)
	if err != nil {
		if status > 0 || errors.Is(err, errNotMTJSON) {
			// 届いたが MtbConnect の応答ではない（プラグインが無い MT は、知らないモードに HTML の画面を返す）
			return nil, ErrConnectUnavailable
		}
		return nil, err
	}
	if info.Plugin != "MtbConnect" || info.AuthorizeMode == "" {
		return nil, ErrConnectUnavailable
	}
	return &info, nil
}

// AuthorizeURL は管理画面で許可を求める URL です。callback が空なら、許可のあと画面に
// 接続コードが出ます（リモート方式）。
func (c *Connector) AuthorizeURL(info *ConnectInfo, client, challenge, callback, state string) string {
	q := url.Values{}
	q.Set("__mode", info.AuthorizeMode)
	q.Set("client", client)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if callback != "" {
		q.Set("callback", callback)
	}
	if state != "" {
		q.Set("state", state)
	}
	return c.AdminURL + "?" + q.Encode()
}

// Exchange は接続コードと検証値を、セッションとアクセストークンに引き換えます。
// 作られるセッションは POST /authentication のもの（remember）と同じなので、以後の取り直しと
// サインアウトは Webサービスパスワードでサインインしたときと同じに動きます。
func (c *Connector) Exchange(ctx context.Context, code, verifier string) (*ConnectResult, error) {
	form := url.Values{}
	form.Set("code", code)
	form.Set("codeVerifier", verifier)
	form.Set("clientId", c.ClientID)
	var tr struct {
		tokenResponse
		Username   string `json:"username"`
		DataAPIURL string `json:"dataApiUrl"`
	}
	if _, err := c.call(ctx, http.MethodPost, "mtb_connect_token", form, &tr); err != nil {
		return nil, err
	}
	if tr.AccessToken == "" || tr.SessionID == "" {
		return nil, errors.New(i18n.T(
			"接続コードを引き換えましたが、セッションが返りませんでした",
			"the connection code was exchanged, but no session came back"))
	}
	cred := &config.Credential{
		SessionID:   tr.SessionID,
		AccessToken: tr.AccessToken,
		Remember:    true,
		Username:    tr.Username,
	}
	if tr.ExpiresIn > 0 {
		now := time.Now
		if c.Now != nil {
			now = c.Now
		}
		cred.ExpiresAt = now().Add(time.Duration(int64(tr.ExpiresIn)) * time.Second).Unix()
	}
	return &ConnectResult{Credential: cred, DataAPIURL: strings.TrimSpace(tr.DataAPIURL)}, nil
}

// verifyAlphabet は確認コードの文字（母音を除いた子音20字）。MtbConnect の Code.pm と同じ規則
const verifyAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// VerifyCode は code_challenge から確認コード（XXXX-XXXX）を作ります。MtbConnect は許可画面に同じものを出すので、
// 利用者は一致を確かめてから許可します。他人から送られたリンクなら、本人の端末にはこのコードが出ていないので気づけます。
func VerifyCode(challenge string) string {
	sum := sha256.Sum256([]byte(challenge))
	b := make([]byte, 8)
	for i := range b {
		b[i] = verifyAlphabet[int(sum[i])%len(verifyAlphabet)]
	}
	return string(b[:4]) + "-" + string(b[4:])
}

var errNotMTJSON = errors.New("not a Movable Type JSON response")

// call は管理画面のモードを1つ呼び、result を out に読み込みます。戻り値の status は応答が
// あったときの HTTP ステータス（届かなかったら 0）です。
func (c *Connector) call(ctx context.Context, method, mode string, form url.Values, out any) (int, error) {
	u, err := url.Parse(c.AdminURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return 0, fmt.Errorf(i18n.T("管理画面の URL が正しくありません: %q", "the admin screen URL is not valid: %q"), c.AdminURL)
	}
	q := u.Query()
	q.Set("__mode", mode)
	u.RawQuery = q.Encode()

	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(sameOriginOnly(ctx), method, u.String(), body)
	if err != nil {
		return 0, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.Trace != nil {
		fmt.Fprintf(c.Trace, "> %s %s\n", method, u.Redacted())
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("%s %s: %w", method, u.Redacted(), err)
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, fmt.Errorf(i18n.T("応答を読み込めません: %w", "cannot read the response: %w"), err)
	}
	if c.Trace != nil {
		fmt.Fprintf(c.Trace, "< %d %s (%d bytes)\n", resp.StatusCode, resp.Header.Get("Content-Type"), len(buf))
	}
	var env struct {
		Error  json.RawMessage `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(buf, &env) != nil || (len(env.Result) == 0 && len(env.Error) == 0) {
		return resp.StatusCode, errNotMTJSON
	}
	if msg := errorText(env.Error); msg != "" {
		return resp.StatusCode, &Error{Status: resp.StatusCode, Method: method, URL: u.Redacted(), Message: msg, Body: buf}
	}
	if resp.StatusCode >= 400 {
		return resp.StatusCode, &Error{Status: resp.StatusCode, Method: method, URL: u.Redacted(), Body: buf}
	}
	return resp.StatusCode, json.Unmarshal(env.Result, out)
}

// errorText は {"error": "…"} と {"error": {"message": "…"}} のどちらからも文言を取り出します。
func errorText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &o) == nil && o.Message != "" {
		return o.Message
	}
	return string(raw)
}
