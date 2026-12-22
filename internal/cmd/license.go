package cmd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ideamans/mtb/internal/extension"
	"github.com/ideamans/mtb/internal/i18n"
	"github.com/ideamans/mtb/internal/license"
)

// 有料の拡張（mtb-pro など）のライセンス。
//
// mtb license activate で id.mtbcli.com にサインインし、この端末に縛ったトークン（7日）を受け取って
// 設定ディレクトリの license に置く。拡張の manifest が requires.license を持つとき、その拡張のコマンドは
// 送る前にトークンを手元で確かめる。残りが4日を切るか切れていれば、端末の鍵で署名して自動で延長する
// （席が止まっていれば延長を断られ、遅くとも7日で使えなくなる）。
// 環境変数 MTB_LICENSE があればそちらが勝つ（CI と mtb studio。延長しない）。
// 約束の正は harness の plans/extension-catalog-and-pro-subscription.md の 8章。
// 本体の機能と、ライセンスの要らない拡張には一切関わらない。

const (
	licenseFile   = "license"
	deviceKeyFile = "device.key"
	licenseEnv    = "MTB_LICENSE"
	idURLEnv      = "MTB_ID_URL"
	// refreshBefore を切ったら延長する
	refreshBefore = 4 * 24 * time.Hour
	// licenseWarnDays 日以内に切れる、延長しないトークン（MTB_LICENSE・試用）は標準エラーに知らせる
	licenseWarnDays = 3
	// activateWait はブラウザから戻るのを待つ長さ
	activateWait = 10 * time.Minute
)

// licenseError はライセンスが無い・切れた（終了コード 9）。
type licenseError struct{ msg string }

func (e *licenseError) Error() string { return e.msg }

// errDeviceRevoked は id.mtbcli.com でこの端末が外されたことです。
var errDeviceRevoked = errors.New("license: device revoked")

// errUpgradeRequired は id.mtbcli.com が「この mtb の知っている鍵ではもう発行できない」と返したことです（426）。
// 鍵の入れ替えのあと、古い mtb に起きる。直すのは mtb upgrade（有効にし直しても同じ）。
type errUpgradeRequired struct{ minVersion string }

func (e *errUpgradeRequired) Error() string {
	return "license: upgrade required (" + e.minVersion + ")"
}

// errOffline は延長しようとして id.mtbcli.com につながらなかったことです。
type errOffline struct{ err error }

func (e *errOffline) Error() string { return e.err.Error() }

// idURL はライセンスを発行する場所です。
//
// **MTB_ID_URL が効くのは開発版（make build-dev。license.AcceptTest が "1"）だけ。**
// リリース版で差し替えられると、端末の鍵の登録やブラウザでの有効化を
// 偽の発行元へ向けられるためです（.env からはそもそも読まない。config.DotEnvAllowed）。
func (a *App) idURL() string {
	if license.AcceptTest == "1" {
		if v := strings.TrimRight(strings.TrimSpace(a.env.getenv(idURLEnv)), "/"); v != "" {
			return v
		}
	}
	return license.DefaultIDURL
}

// licenseToken は今のトークンと、その出どころ（表示用）です。
func (a *App) licenseToken() (token, source string) {
	if v := strings.TrimSpace(a.env.getenv(licenseEnv)); v != "" {
		return v, licenseEnv
	}
	if a.env.Store == nil {
		return "", ""
	}
	b, err := a.env.Store.ReadFile(licenseFile)
	if err != nil {
		return "", ""
	}
	return strings.TrimSpace(string(b)), a.env.Store.Location(licenseFile)
}

// trustedLicenseKeys は信用する公開鍵です。テストは自前の鍵に差し替えます。
var trustedLicenseKeys = license.Trusted

func (a *App) now() time.Time {
	if a.env.Now != nil {
		return a.env.Now()
	}
	return time.Now()
}

func fmtDate(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// deviceKey は端末の鍵です。create なら無ければ作ります。無くて create でなければ nil。
func (a *App) deviceKey(create bool) (ed25519.PrivateKey, error) {
	if a.env.Store == nil {
		return nil, errors.New("no config directory")
	}
	if b, err := a.env.Store.ReadFile(deviceKeyFile); err == nil {
		seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err == nil && len(seed) == ed25519.SeedSize {
			return ed25519.NewKeyFromSeed(seed), nil
		}
		if !create {
			return nil, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if !create {
		return nil, nil
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	if err := a.env.Store.WriteFile(deviceKeyFile, []byte(base64.StdEncoding.EncodeToString(seed)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// local はこの端末で分かることです（端末の鍵の指紋とマシンの指紋）。
func (a *App) local() license.Local {
	var l license.Local
	if k, _ := a.deviceKey(false); k != nil {
		l.Device = license.DeviceID(k.Public().(ed25519.PublicKey))
	}
	if a.machine == nil {
		m := ""
		if a.env.License != nil {
			m = license.MachineFingerprint(a.env.License.MachineID())
		}
		a.machine = &m
	}
	l.Machine = *a.machine
	return l
}

// currentLicense は今のトークンを確かめ、要れば延長してから返します。
// product が空でなければ、その製品を使ってよいかまで確かめます。network が偽なら延長しません（mtb version）。
// 返す Claims は、失敗でも読めたなら中身を入れます（表示用）。
func (a *App) currentLicense(product string, network bool) (*license.Claims, error) {
	tok, src := a.licenseToken()
	c, err := license.Verify(tok, trustedLicenseKeys(), a.now())
	var le *license.Error
	if err != nil && !(errors.As(err, &le) && errors.Is(err, license.ErrExpired)) {
		if le != nil {
			return le.Claims, err
		}
		return nil, err
	}
	claims := c
	if claims == nil {
		claims = le.Claims
	}
	need := err != nil || claims.ExpiresAt().Sub(a.now()) < refreshBefore
	if err == nil && product != "" {
		// 製品が無い・試用が切れた: 買った直後かもしれないので、1回だけ取り直す
		if cerr := license.Check(c, product, a.local(), a.now()); errors.Is(cerr, license.ErrNotEntitled) || errors.Is(cerr, license.ErrEntExpired) {
			need = true
		}
	}
	if network && need && src != licenseEnv && claims.Type == license.TypeDevice {
		nc, rerr := a.refreshLicense(tok, claims)
		switch {
		case rerr == nil:
			c, err, claims = nc, nil, nc
		case errors.Is(rerr, errDeviceRevoked):
			return claims, rerr
		case isUpgradeRequired(rerr):
			if err != nil {
				return claims, rerr
			}
			// まだ期限内なら使えるが、切れる前に更新してもらう
			fmt.Fprintln(a.env.Err, i18n.T("注意: ", "Note: ")+a.upgradeMessage(rerr))
		case err != nil:
			return claims, &errOffline{rerr}
		default:
			// 延長できなくても、まだ期限内なら黙って使う（次の実行でまた試す）
		}
	}
	if err != nil {
		return claims, err
	}
	if product == "" {
		return c, license.CheckBinding(c, a.local())
	}
	return c, license.Check(c, product, a.local(), a.now())
}

type idErrorBody struct {
	Error      string `json:"error"`
	Code       string `json:"code"`
	MinVersion string `json:"minVersion"`
}

// idCall は id.mtbcli.com の API を JSON で呼びます。2xx でなければ本文の error を返します。
func (a *App) idCall(ctx context.Context, method, path string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.idURL()+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "mtb/"+Version)
	resp, err := a.env.NewDoer(false, 30*time.Second).Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e idErrorBody
		_ = json.Unmarshal(raw, &e)
		if e.Code == "device_revoked" || e.Code == "unknown_device" {
			return resp.StatusCode, errDeviceRevoked
		}
		if e.Code == "upgrade_required" {
			return resp.StatusCode, &errUpgradeRequired{e.MinVersion}
		}
		msg := e.Error
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		return resp.StatusCode, fmt.Errorf("id.mtbcli.com: HTTP %d %s", resp.StatusCode, msg)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}

// refreshLicense は端末の鍵で署名して、トークンを延長します。受け取ったものは確かめてから置きます。
func (a *App) refreshLicense(tok string, c *license.Claims) (*license.Claims, error) {
	key, err := a.deviceKey(false)
	if err != nil {
		return nil, err
	}
	if key == nil || license.DeviceID(key.Public().(ed25519.PublicKey)) != c.Device {
		return nil, &license.Error{Kind: license.ErrDevice, Claims: c}
	}
	ts := a.now().Unix()
	sig := ed25519.Sign(key, []byte(license.RefreshMessage(c.Device, ts)))
	var out struct {
		Token string `json:"token"`
	}
	if _, err := a.idCall(context.Background(), http.MethodPost, "/api/cli/refresh",
		map[string]any{"token": tok, "ts": ts, "sig": base64.RawURLEncoding.EncodeToString(sig), "kids": trustedKids(), "mtb": Version}, &out); err != nil {
		return nil, err
	}
	return a.storeToken(out.Token)
}

// storeToken は受け取ったトークンを確かめ（署名・期限・この端末か）、設定ディレクトリに置きます。
func (a *App) storeToken(tok string) (*license.Claims, error) {
	tok = strings.TrimSpace(tok)
	c, err := license.Verify(tok, trustedLicenseKeys(), a.now())
	if err != nil {
		return nil, err
	}
	if err := license.CheckBinding(c, a.local()); err != nil {
		return nil, err
	}
	if a.env.Store == nil {
		return nil, errors.New("no config directory")
	}
	if err := a.env.Store.WriteFile(licenseFile, []byte(tok+"\n"), 0o600); err != nil {
		return nil, err
	}
	return c, nil
}

// checkLicense は拡張 e のコマンドを送ってよいかです。要らない拡張なら何もしない。
func (a *App) checkLicense(e *extension.Extension) error {
	if e.Requires == nil || e.Requires.License == "" {
		return nil
	}
	product := e.Requires.License
	c, err := a.currentLicense(product, true)
	if err != nil {
		return &licenseError{a.licenseMessage(product, c, err)}
	}
	// 延長しないもの（MTB_LICENSE・試用）は、切れる前に知らせる
	ent := c.Ent(product)
	until := c.EntExpiresAt(ent)
	_, src := a.licenseToken()
	renews := src != licenseEnv && c.Type == license.TypeDevice && !ent.Trial()
	if !renews && until.Sub(a.now()) < licenseWarnDays*24*time.Hour {
		if ent.Trial() {
			fmt.Fprintf(a.env.Err, i18n.T(
				"注意: %s の試用期間は %s に終了します。継続する場合は mtb license activate で購入してください。\n",
				"Note: your %s trial ends at %s. To keep using it, buy it with: mtb license activate\n"),
				product, fmtDate(until))
		} else {
			fmt.Fprintf(a.env.Err, i18n.T(
				"注意: %s のトークン（%s）は %s に有効期限が切れます。id.mtbcli.com で再発行してください。\n",
				"Note: the %s token (%s) expires at %s. Issue a new one at id.mtbcli.com.\n"),
				product, src, fmtDate(until))
		}
	}
	return nil
}

func (a *App) licenseMessage(product string, c *license.Claims, err error) string {
	var off *errOffline
	if c == nil {
		var le *license.Error
		if errors.As(err, &le) {
			c = le.Claims
		}
	}
	if c == nil {
		c = &license.Claims{}
	}
	switch {
	case errors.Is(err, license.ErrMissing):
		return fmt.Sprintf(i18n.T(
			"このコマンドには %s のライセンスが必要です。mtb license activate で有効にしてください（ブラウザで id.mtbcli.com にサインインします。試用もできます）。",
			"This command needs a %s license. Activate it with: mtb license activate (signs in at id.mtbcli.com in your browser; a trial is available)."),
			product)
	case errors.Is(err, errDeviceRevoked):
		return i18n.T(
			"この端末の登録は id.mtbcli.com で解除されています。使用するには mtb license activate で再度有効にしてください。",
			"This device was removed at id.mtbcli.com. To use it again: mtb license activate")
	case errors.As(err, &off):
		return fmt.Sprintf(i18n.T(
			"ライセンスのトークンは %s に有効期限が切れ、延長できませんでした（id.mtbcli.com に接続できません: %v）。ネットワークに接続してもう一度実行してください。",
			"The license token expired at %s and could not be renewed (cannot reach id.mtbcli.com: %v). Connect to the network and run it again."),
			fmtDate(c.ExpiresAt()), off.err)
	case errors.Is(err, license.ErrExpired):
		return fmt.Sprintf(i18n.T(
			"ライセンスのトークンは %s に有効期限が切れました。CI 用のトークン（MTB_LICENSE）の場合は id.mtbcli.com で再発行し、この端末の場合は mtb license activate で再度有効にしてください。",
			"The license token expired at %s. For a CI token (MTB_LICENSE), issue a new one at id.mtbcli.com; on this device, run: mtb license activate"),
			fmtDate(c.ExpiresAt()))
	case errors.Is(err, license.ErrNotEntitled):
		return fmt.Sprintf(i18n.T(
			"%s（%s）は %s のライセンスを持っていません。mtb license activate で試用・購入できます。",
			"%s (%s) has no %s license. Start a trial or buy one with: mtb license activate"),
			c.Email, c.Type, product)
	case errors.Is(err, license.ErrEntExpired):
		return fmt.Sprintf(i18n.T(
			"%s の試用期間は %s に終了しました。継続するには mtb license activate で購入してください。",
			"Your %s trial ended at %s. To keep using it, buy it with: mtb license activate"),
			product, fmtDate(c.EntExpiresAt(c.Ent(product))))
	case errors.Is(err, license.ErrDevice), errors.Is(err, license.ErrMachine):
		return i18n.T(
			"このトークンは別の端末で有効にしたものです。この端末で mtb license activate を実行してください。",
			"This token was activated on another device. Run mtb license activate on this one.")
	case isUpgradeRequired(err):
		return a.upgradeMessage(err)
	case errors.Is(err, license.ErrUntrusted):
		switch license.KeyStateOf(c.Kid) {
		case license.KeyTest:
			return i18n.T(
				"このトークンはサンドボックス（テスト）の鍵で署名されていて、リリース版の mtb では使用できません。本番の id.mtbcli.com で mtb license activate を実行してください。",
				"This token is signed with the sandbox (test) key, which release builds of mtb do not accept. Run mtb license activate against the production id.mtbcli.com.")
		case license.KeyRevoked:
			return fmt.Sprintf(i18n.T(
				"このトークンの鍵（%s）は失効しました。mtb license activate で再度有効にしてください。",
				"The key of this token (%s) has been revoked. Activate again with: mtb license activate"), c.Kid)
		default:
			return fmt.Sprintf(i18n.T(
				"このトークンは、この mtb（%s）が認識できない新しい鍵（%s）で署名されています。mtb upgrade で mtb を更新してください（再度有効にする必要はありません）。",
				"This mtb (%s) does not know the key this token is signed with (%s) yet. Update mtb with: mtb upgrade (no need to activate again)."), Version, c.Kid)
		}
	case errors.Is(err, license.ErrSignature):
		return i18n.T(
			"ライセンスのトークンの署名が一致しません（破損しているか、改ざんされています）。mtb license activate で再度有効にしてください。",
			"The license token's signature does not match (it is damaged or was altered). Activate again with: mtb license activate")
	default:
		return fmt.Sprintf(i18n.T(
			"ライセンスのトークンを検証できません（形式か署名が正しくありません: %v）。mtb license activate で再度有効にしてください。",
			"Cannot verify the license token (wrong format or signature: %v). Activate again with: mtb license activate"),
			err)
	}
}

// trustedKids は信用している鍵の kid です（名前順。id.mtbcli.com に送る）。
func trustedKids() []string {
	out := []string{}
	for kid := range trustedLicenseKeys() {
		out = append(out, kid)
	}
	sort.Strings(out)
	return out
}

func isUpgradeRequired(err error) bool {
	var u *errUpgradeRequired
	return errors.As(err, &u)
}

// upgradeMessage は「mtb を更新して」の文言です（id.mtbcli.com の鍵が新しくなり、この mtb では確かめられない）。
func (a *App) upgradeMessage(err error) string {
	var u *errUpgradeRequired
	min := ""
	if errors.As(err, &u) && u.minVersion != "" {
		min = u.minVersion
	}
	if min == "" {
		return fmt.Sprintf(i18n.T(
			"id.mtbcli.com のライセンスの鍵が新しくなり、この mtb（%s）では検証できません。mtb upgrade で mtb を更新してから、もう一度実行してください（再度有効にする必要はありません）。",
			"id.mtbcli.com now signs licenses with a newer key that this mtb (%s) cannot verify. Update mtb with mtb upgrade and run it again (no need to activate again)."), Version)
	}
	return fmt.Sprintf(i18n.T(
		"id.mtbcli.com のライセンスの鍵が新しくなり、この mtb（%s）では検証できません。mtb upgrade で %s 以降に更新してから、もう一度実行してください（再度有効にする必要はありません）。",
		"id.mtbcli.com now signs licenses with a newer key that this mtb (%s) cannot verify. Update mtb to %s or later with mtb upgrade and run it again (no need to activate again)."), Version, min)
}

func (a *App) newLicenseCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "license",
		Short: i18n.T("有料の拡張（mtb-pro など）のライセンスを有効化・確認する", "Activate or check the license for paid extensions (mtb-pro and others)"),
		Long: i18n.T(
			"mtb-pro のような有料の拡張は、mtb license activate で id.mtbcli.com にサインインし、\n"+
				"この端末を有効にすると使用できます。ライセンスはメールアドレス単位で、端末と MT の数は問いません。\n"+
				"トークンはローカルで検証するため、コマンドを実行するたびにネットワークに接続することはありません。有効期限は7日で、\n"+
				"残りが4日を切ると（期限切れでも）自動で延長します。\n\n"+
				"環境変数 MTB_LICENSE にトークン（id.mtbcli.com で発行する CI 用のもの）を設定すると、\n"+
				"設定ファイルより優先します（延長はしません）。\n"+
				"ライセンスが無い・有効期限が切れた場合の終了コードは 9 です。mtb 本体の機能には影響しません。",
			"Paid extensions such as mtb-pro work once you sign in at id.mtbcli.com with\n"+
				"mtb license activate and activate this device. A license belongs to an email address;\n"+
				"any number of devices and MTs. The token is verified locally, so commands do not go\n"+
				"online. It lasts 7 days and renews itself when fewer than 4 days are left (or after it expired).\n\n"+
				"The MTB_LICENSE environment variable (a CI token issued at id.mtbcli.com) takes\n"+
				"precedence over the stored token and is never renewed.\n"+
				"A missing or expired license exits with code 9. mtb's own features never need one."),
	}
	c.AddCommand(a.newLicenseActivateCmd(), a.newLicenseStatusCmd(), a.newLicenseDeactivateCmd(), a.newLicenseSetCmd())
	return c
}

// licensedProducts は入っている拡張が求める製品です（無ければ mtb-pro）。
func (a *App) licensedProducts() []string {
	set := map[string]bool{}
	for _, e := range a.env.Extensions {
		if e.Requires != nil && e.Requires.License != "" {
			set[e.Requires.License] = true
		}
	}
	if len(set) == 0 {
		set["mtb-pro"] = true
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func randomURLString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// confirmCode は paste の確認コード（K7Q-42M の形）です。紛らわしい文字（0・O・1・I）は使わない。
func confirmCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	out := make([]byte, 0, 7)
	for i, v := range b {
		if i == 3 {
			out = append(out, '-')
		}
		out = append(out, alphabet[int(v)%len(alphabet)])
	}
	return string(out)
}

func (a *App) newLicenseActivateCmd() *cobra.Command {
	var (
		noBrowser bool
		products  []string
	)
	cmd := &cobra.Command{
		Use:   "activate",
		Short: i18n.T("この端末でライセンスを有効にする（ブラウザでサインイン）", "Activate the license on this device (sign in in the browser)"),
		Long: i18n.T(
			"ブラウザで id.mtbcli.com を開き、サインインしたアドレスのライセンスでこの端末を有効にします。\n"+
				"ライセンスが無ければ、その画面で試用を開始するか購入できます。組織で購入済みの場合はそのまま有効になります。\n\n"+
				"ブラウザを開けない端末（SSH 接続先・コンテナ）では --no-browser を指定します（SSH_CONNECTION があれば自動）。\n"+
				"表示された URL を手元のブラウザで開き、画面に表示されたトークンを貼り付けます。\n\n"+
				"製品は導入済みの拡張が必要とするもの（無ければ mtb-pro）です。--product で選択できます。",
			"Opens id.mtbcli.com in the browser and activates this device with the license of the\n"+
				"address you sign in with. If you have none yet, start a trial or buy one on that page.\n"+
				"If your organization pays, it just activates.\n\n"+
				"On a machine without a browser (over SSH, in a container) add --no-browser (automatic when\n"+
				"SSH_CONNECTION is set): open the printed URL in a browser elsewhere and paste the token shown.\n\n"+
				"The products are those the installed extensions need (mtb-pro if none); choose with --product."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if a.env.License == nil {
				return errors.New("license activation is not available")
			}
			if len(products) == 0 {
				products = a.licensedProducts()
			}
			key, err := a.deviceKey(true)
			if err != nil {
				return err
			}
			pub := key.Public().(ed25519.PublicKey)
			q := url.Values{}
			q.Set("device_key", base64.RawURLEncoding.EncodeToString(pub))
			q.Set("host", a.env.License.Hostname())
			q.Set("os", a.goos()+"/"+a.goarch())
			if m := a.local().Machine; m != "" {
				q.Set("mid", m)
			}
			q.Set("products", strings.Join(products, ","))
			// 信用している鍵（id.mtbcli.com はこの中から署名の鍵を選ぶ。どれも知らなければ「mtb upgrade」を出す）
			q.Set("kids", strings.Join(trustedKids(), ","))
			q.Set("mtb", Version)

			paste := noBrowser || a.env.getenv("SSH_CONNECTION") != ""
			var tok string
			if paste {
				tok, err = a.activatePaste(q)
			} else {
				tok, err = a.activateLoopback(cmd.Context(), q)
			}
			if isUpgradeRequired(err) {
				return &licenseError{a.upgradeMessage(err)}
			}
			if err != nil {
				return err
			}
			c, err := a.storeToken(tok)
			if err != nil {
				return &licenseError{a.licenseMessage(strings.Join(products, ","), nil, err)}
			}
			fmt.Fprintf(a.env.Out, i18n.T("この端末を有効にしました（%s）。\n", "Activated this device (%s).\n"), c.Email)
			a.writeEnts(c, products)
			return nil
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, i18n.T(
		"ブラウザを開かず、URL を表示してトークンを貼り付ける（SSH 接続先など）",
		"do not open a browser; print the URL and paste the token (over SSH and the like)"))
	cmd.Flags().StringSliceVar(&products, "product", nil, i18n.T(
		"有効にする製品（既定は導入済みの拡張が必要とするもの）",
		"products to activate (default: those the installed extensions need)"))
	return cmd
}

func (a *App) goos() string {
	if a.env.GOOS != "" {
		return a.env.GOOS
	}
	return runtime.GOOS
}

func (a *App) goarch() string {
	if a.env.GOARCH != "" {
		return a.env.GOARCH
	}
	return runtime.GOARCH
}

func (a *App) activateLoopback(ctx context.Context, q url.Values) (string, error) {
	cb, err := a.env.License.Listen()
	if err != nil {
		return "", err
	}
	defer cb.Close()
	verifier := randomURLString(32)
	state := randomURLString(16)
	q.Set("mode", "loopback")
	q.Set("redirect_uri", cb.RedirectURI())
	q.Set("state", state)
	q.Set("code_challenge", license.CodeChallenge(verifier))
	u := a.idURL() + "/cli/activate?" + q.Encode()
	fmt.Fprintln(a.env.Err, i18n.T("ブラウザで id.mtbcli.com を開きます。開かない場合は、次の URL を開いてください:", "Opening id.mtbcli.com in your browser. If it does not open, visit:"))
	fmt.Fprintln(a.env.Err, "  "+u)
	if err := a.env.License.OpenBrowser(u); err != nil {
		fmt.Fprintln(a.env.Err, i18n.T("（ブラウザを開けませんでした。--no-browser も使えます）", "(could not open a browser; --no-browser also works)"))
	}
	if ctx == nil {
		ctx = context.Background()
	}
	wctx, cancel := context.WithTimeout(ctx, activateWait)
	defer cancel()
	// state が合わない戻りは無視して待ち続ける。手元の別のプロセスやページが 127.0.0.1 の口を
	// 先に叩いても、有効化を止められない（id.mtbcli.com は error のときも state を付けて戻す）
	var got url.Values
	for {
		got, err = cb.Wait(wctx)
		if err != nil {
			return "", fmt.Errorf(i18n.T("ブラウザからの応答を受け取れませんでした: %w", "did not hear back from the browser: %w"), err)
		}
		if got.Get("state") == state {
			break
		}
		fmt.Fprintln(a.env.Err, i18n.T("（state が一致しない応答を無視しました。ブラウザでの操作を続けてください）", "(ignored a reply whose state does not match; continue in the browser)"))
	}
	if got.Get("error") == "upgrade_required" {
		return "", &errUpgradeRequired{got.Get("min_version")}
	}
	if e := got.Get("error"); e != "" {
		return "", fmt.Errorf(i18n.T("有効化をキャンセルしました（%s）", "activation was cancelled (%s)"), e)
	}
	if got.Get("code") == "" {
		return "", errors.New(i18n.T("ブラウザからの応答に code がありません。もう一度実行してください", "the browser's reply has no code; run it again"))
	}
	var out struct {
		Token string `json:"token"`
	}
	if _, err := a.idCall(ctx, http.MethodPost, "/api/cli/token", map[string]any{"code": got.Get("code"), "codeVerifier": verifier, "kids": trustedKids(), "mtb": Version}, &out); err != nil {
		return "", err
	}
	return out.Token, nil
}

func (a *App) activatePaste(q url.Values) (string, error) {
	if a.env.Prompt == nil || !a.env.Prompt.Interactive() {
		return "", &usageError{errors.New(i18n.T(
			"対話できない環境のため、トークンを入力できません。id.mtbcli.com で CI 用のトークンを発行し、MTB_LICENSE に設定してください",
			"cannot take a pasted token without a terminal; issue a CI token at id.mtbcli.com and put it in MTB_LICENSE"))}
	}
	code := confirmCode()
	q.Set("mode", "paste")
	q.Set("n", code)
	u := a.idURL() + "/cli/activate?" + q.Encode()
	fmt.Fprintln(a.env.Err, i18n.T("手元のブラウザで次の URL を開いてください:", "Open this URL in a browser:"))
	fmt.Fprintln(a.env.Err, "  "+u)
	fmt.Fprintf(a.env.Err, i18n.T("画面に確認コード %s が表示されていることを確認してから、表示されたトークンを貼り付けてください。\n", "Check that the page shows the code %s, then paste the token it displays.\n"), code)
	tok, err := a.env.Prompt.Line(i18n.T("トークン", "Token"), "")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(tok) == "" {
		return "", &usageError{errors.New(i18n.T("トークンが空です", "the token is empty"))}
	}
	return tok, nil
}

// writeEnts は製品ごとの状態を並べます。
func (a *App) writeEnts(c *license.Claims, products []string) {
	seen := map[string]bool{}
	for _, e := range c.Ents {
		seen[e.Product] = true
		e := e
		until := fmtDate(c.EntExpiresAt(&e))
		if e.Trial() {
			fmt.Fprintf(a.env.Out, i18n.T("  %s: 試用中（%s まで）\n", "  %s: trial (until %s)\n"), e.Product, until)
		} else {
			fmt.Fprintf(a.env.Out, i18n.T("  %s: 有効\n", "  %s: active\n"), e.Product)
		}
	}
	for _, p := range products {
		if !seen[p] {
			fmt.Fprintf(a.env.Out, i18n.T("  %s: ライセンスがありません\n", "  %s: no license\n"), p)
		}
	}
}

type licenseStatus struct {
	Set       bool            `json:"set"`
	Valid     bool            `json:"valid"`
	Source    string          `json:"source,omitempty"`
	Type      string          `json:"type,omitempty"`
	Email     string          `json:"email,omitempty"`
	ExpiresAt string          `json:"expiresAt,omitempty"`
	Renews    bool            `json:"renews,omitempty"`
	Test      bool            `json:"test,omitempty"`
	Products  []productStatus `json:"products,omitempty"`
	Problem   string          `json:"problem,omitempty"`
}

type productStatus struct {
	Product   string `json:"product"`
	Trial     bool   `json:"trial,omitempty"`
	ExpiresAt string `json:"expiresAt"`
}

func (a *App) newLicenseStatusCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:     "status",
		Aliases: []string{"show"},
		Short:   i18n.T("ライセンスの状態（アドレス・製品・期限）を表示する", "Show the license (address, products, expiry)"),
		Long: i18n.T(
			"ローカルのトークンを検証して表示します。延長の時期であれば延長してから表示します。\n"+
				"トークンが無い・使用できない場合の終了コードは 9 です。",
			"Verifies and shows the local token, renewing it first when it is due.\n"+
				"Exits with code 9 when there is no usable token."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			tok, src := a.licenseToken()
			st := licenseStatus{Set: tok != "", Source: src}
			var problem error
			if st.Set {
				c, err := a.currentLicense("", true)
				if err != nil {
					problem = err
					st.Problem = a.licenseMessage("", c, err)
				} else {
					st.Valid = true
				}
				if c != nil {
					_, src = a.licenseToken()
					st.Source = src
					st.Type, st.Email, st.Test = c.Type, c.Email, c.Test()
					st.ExpiresAt = c.ExpiresAt().UTC().Format(time.RFC3339)
					st.Renews = src != licenseEnv && c.Type == license.TypeDevice
					for _, e := range c.Ents {
						e := e
						st.Products = append(st.Products, productStatus{Product: e.Product, Trial: e.Trial(), ExpiresAt: c.EntExpiresAt(&e).UTC().Format(time.RFC3339)})
					}
				}
			}
			if asJSON {
				b, _ := json.MarshalIndent(st, "", "  ")
				fmt.Fprintln(a.env.Out, string(b))
			} else if !st.Set {
				// 理由はエラー（終了コード 9）で1回だけ伝える
			} else {
				if st.Email != "" {
					fmt.Fprintf(a.env.Out, i18n.T("アドレス: %s\n種類: %s\n", "Address: %s\nType: %s\n"), st.Email, st.Type)
					exp := fmtDate(mustTime(st.ExpiresAt))
					if st.Renews {
						fmt.Fprintf(a.env.Out, i18n.T("トークンの期限: %s（自動で延長）\n", "Token expires: %s (renews itself)\n"), exp)
					} else {
						fmt.Fprintf(a.env.Out, i18n.T("トークンの期限: %s（延長しない）\n", "Token expires: %s (not renewed)\n"), exp)
					}
				}
				fmt.Fprintf(a.env.Out, i18n.T("保存場所: %s\n", "Source: %s\n"), st.Source)
				if st.Valid {
					fmt.Fprintln(a.env.Out, i18n.T("製品:", "Products:"))
					if len(st.Products) == 0 {
						fmt.Fprintln(a.env.Out, i18n.T("  （なし。mtb license activate で試用・購入できます）", "  (none; start a trial or buy with: mtb license activate)"))
					}
					for _, p := range st.Products {
						if p.Trial {
							fmt.Fprintf(a.env.Out, i18n.T("  %s: 試用中（%s まで）\n", "  %s: trial (until %s)\n"), p.Product, fmtDate(mustTime(p.ExpiresAt)))
						} else {
							fmt.Fprintf(a.env.Out, i18n.T("  %s: 有効\n", "  %s: active\n"), p.Product)
						}
					}
				} else {
					fmt.Fprintf(a.env.Out, i18n.T("状態: 使用できません — %s\n", "Status: not usable — %s\n"), st.Problem)
				}
			}
			if !st.Set {
				return &licenseError{i18n.T(
					"ライセンスは有効になっていません。mtb license activate で有効にしてください（ブラウザで id.mtbcli.com にサインインします。試用もできます）。",
					"No license is active. Activate one with: mtb license activate (signs in at id.mtbcli.com in your browser; a trial is available).")}
			}
			if problem != nil {
				return &licenseError{st.Problem}
			}
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, i18n.T("JSON で出力する", "Print as JSON"))
	return c
}

func mustTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func (a *App) newLicenseDeactivateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "deactivate",
		Aliases: []string{"clear"},
		Short:   i18n.T("この端末のトークンを削除する", "Remove the token from this device"),
		Long: i18n.T(
			"設定ディレクトリの license を削除します。id.mtbcli.com の端末の登録は残るため、\n"+
				"解除する場合はライセンスの画面（https://id.mtbcli.com/licenses）で解除してください。\n"+
				"再度使用するときは mtb license activate を実行します。",
			"Deletes license in the config directory. The device stays registered at id.mtbcli.com;\n"+
				"remove it on the licenses page (https://id.mtbcli.com/licenses).\n"+
				"To use it again: mtb license activate"),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if a.env.Store == nil {
				return nil
			}
			if b, err := a.env.Store.ReadFile(licenseFile); errors.Is(err, fs.ErrNotExist) || strings.TrimSpace(string(b)) == "" {
				fmt.Fprintln(a.env.Out, i18n.T("この端末にトークンはありません。", "There is no token on this device."))
				return nil
			}
			if err := a.env.Store.WriteFile(licenseFile, nil, 0o600); err != nil {
				return err
			}
			fmt.Fprintln(a.env.Out, i18n.T("この端末のトークンを削除しました。", "Removed the token from this device."))
			if v := strings.TrimSpace(a.env.getenv(licenseEnv)); v != "" {
				fmt.Fprintf(a.env.Err, i18n.T("注意: 環境変数 %s が設定されているため、引き続きそちらが使用されます。\n", "Note: %s is set and is still used.\n"), licenseEnv)
			}
			return nil
		},
	}
}

func (a *App) newLicenseSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <token|->",
		Short: i18n.T("トークンを直接保存する（- なら標準入力から。CI 用のトークンなど）", "Store a token directly (- reads stdin; for CI tokens and the like)"),
		Long: i18n.T(
			"id.mtbcli.com で発行した CI 用のトークンを、環境変数ではなく設定ファイルに保存したいときに使います。\n"+
				"通常は mtb license activate を使用してください。\n\n"+
				"トークンは - を指定して標準入力から渡してください（例: mtb license set - < token.txt）。\n"+
				"引数に直接指定するとシェルの履歴やプロセス一覧に残ります（mtb の動作ログではマスクします）。",
			"For storing a CI token issued at id.mtbcli.com in the config file instead of an environment variable.\n"+
				"Normally use mtb license activate.\n\n"+
				"Pass the token on stdin with - (e.g. mtb license set - < token.txt). On the command line it stays\n"+
				"in your shell history and the process list (mtb's own run log redacts it)."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tok := args[0]
			if tok == "-" {
				b, err := io.ReadAll(a.env.In)
				if err != nil {
					return err
				}
				tok = string(b)
			}
			c, err := a.storeToken(tok)
			if err != nil {
				return &licenseError{a.licenseMessage("", nil, err)}
			}
			fmt.Fprintf(a.env.Out, i18n.T("トークンを保存しました（%s・%s まで有効）。\n", "Stored the token (%s, valid until %s).\n"), c.Email, fmtDate(c.ExpiresAt()))
			a.writeEnts(c, nil)
			if v := strings.TrimSpace(a.env.getenv(licenseEnv)); v != "" {
				fmt.Fprintf(a.env.Err, i18n.T(
					"注意: 環境変数 %s が設定されているため、そちらが使用されます。\n",
					"Note: %s is set and takes precedence over the stored token.\n"), licenseEnv)
			}
			return nil
		},
	}
}
