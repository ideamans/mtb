// Package license は、有料の拡張のライセンスのトークンを手元で確かめます。
//
// トークンは id.mtbcli.com が発行します。形は
//
//	mtblic1.<payload>.<sig>
//	  payload = base64url(JSON {v, kid, typ, sub, email, iat, exp, did, mid, sid, ent})   iat・exp は UNIX 秒
//	  sig     = base64url(Ed25519 で "mtblic1.<payload>" に署名した 64 バイト)
//
// ent に製品ごとのライセンス（{prd, seat, exp?}）が並びます。1枚のトークンで、そのアドレスが使える製品が全部使えます。
// 確かめるのは「信用している鍵（kid）の署名か」「期限内か」「製品が ent にあるか」「端末とマシンが合うか」だけで、
// ネットにはつながりません。約束の正は harness の plans/extension-catalog-and-pro-subscription.md の 8章、
// 発行側の実装は mtb studio の app/account。
//
// 鍵は2つあります。本番（l1）はいつでも信用し、サンドボックス（t2。2026-12-08 に t1 から入れ替えた。Stripe のテストのカードで手に入る）は、
// ビルド時に AcceptTest を "1" にした開発版だけが信用します。リリース版がテストのトークンを受け付けると、
// 誰でも無料で使えてしまうためです。
package license

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Prefix はトークンの頭です（形の版）。
const Prefix = "mtblic1"

// DefaultIDURL はライセンスを発行する場所です（MTB_ID_URL で差し替えられる。開発用）。
const DefaultIDURL = "https://id.mtbcli.com"

// トークンの種類。
const (
	// TypeDevice は端末に縛ったトークンです（mtb license activate で手に入れ、自動で延長する）。
	TypeDevice = "device"
	// TypeCI は CI 用のトークンです（端末に縛らない・延長しない）。
	TypeCI = "ci"
	// TypeStudio は mtb studio がセッションに渡すトークンです。
	TypeStudio = "studio"
)

// AcceptTest が "1" なら、サンドボックスの鍵（t2）も信用します。
// 開発版のビルドだけが -ldflags で入れます（リリースの goreleaser は入れない）。
var AcceptTest = ""

var keys = map[string]string{
	"l1": "gcb8e3+KUVEdn6lnlTerCmG0s3O7k5mEjhnK7ryrbC0=",
}

var testKeys = map[string]string{
	"t2": "fKLjL9MGIyO0Sg/FXJvmuupOFr0S0vZML+rn2EEb8hA=",
}

// revokedKeys は失効させた鍵です（漏れた鍵など）。この鍵のトークンは「mtb を更新して」ではなく
// 「有効にし直して」を促します（新しい mtb でも使えないため）。公開鍵は keys から消し、kid だけをここに残す。
var revokedKeys = map[string]bool{}

// KeyState はトークンの鍵（kid）を、この mtb がどう扱うかです。
type KeyState int

const (
	// KeyTrusted は信用している鍵です。
	KeyTrusted KeyState = iota
	// KeyTest はサンドボックスの鍵で、このビルド（リリース版）は信用しません。
	KeyTest
	// KeyRevoked は失効させた鍵です（有効にし直す）。
	KeyRevoked
	// KeyUnknown はこの mtb が知らない鍵です（id.mtbcli.com が新しい鍵で署名した。mtb を更新する）。
	KeyUnknown
)

// KeyStateOf は kid の扱いです。
func KeyStateOf(kid string) KeyState {
	if _, ok := Trusted()[kid]; ok {
		return KeyTrusted
	}
	if revokedKeys[kid] {
		return KeyRevoked
	}
	if _, ok := testKeys[kid]; ok || strings.HasPrefix(kid, "t") {
		return KeyTest
	}
	return KeyUnknown
}

// TrustedKids は信用している鍵の kid です（名前順）。id.mtbcli.com に送り、そのどれかで署名してもらう。
func TrustedKids() []string {
	out := make([]string, 0, len(keys)+len(testKeys))
	for kid := range Trusted() {
		out = append(out, kid)
	}
	sort.Strings(out)
	return out
}

// Ent は製品1つ分のライセンスです。
type Ent struct {
	Product string `json:"prd"`
	Seat    string `json:"seat"`
	// Expires があれば、トークンの期限より先にこちらが効きます（試用の終わり）。
	Expires int64 `json:"exp,omitempty"`
}

// Trial は試用かどうかです。
func (e *Ent) Trial() bool { return e.Seat == "trial" }

// Claims はトークンの中身です。
type Claims struct {
	V       int    `json:"v"`
	Kid     string `json:"kid"`
	Type    string `json:"typ"`
	Subject string `json:"sub"`
	Email   string `json:"email"`
	Issued  int64  `json:"iat"`
	Expires int64  `json:"exp"`
	Device  string `json:"did,omitempty"`
	Machine string `json:"mid,omitempty"`
	Session string `json:"sid,omitempty"`
	Ents    []Ent  `json:"ent"`
}

// ExpiresAt は期限です。
func (c *Claims) ExpiresAt() time.Time { return time.Unix(c.Expires, 0) }

// IssuedAt は発行の時刻です。
func (c *Claims) IssuedAt() time.Time { return time.Unix(c.Issued, 0) }

// Test はサンドボックスの鍵のトークンかどうかです。
func (c *Claims) Test() bool { _, ok := testKeys[c.Kid]; return ok }

// Ent は製品 product のライセンスです。無ければ nil。
func (c *Claims) Ent(product string) *Ent {
	for i := range c.Ents {
		if c.Ents[i].Product == product {
			return &c.Ents[i]
		}
	}
	return nil
}

// EntExpiresAt は製品のライセンスが切れる時刻です（試用の終わりかトークンの期限の早い方）。
func (c *Claims) EntExpiresAt(e *Ent) time.Time {
	if e.Expires > 0 && e.Expires < c.Expires {
		return time.Unix(e.Expires, 0)
	}
	return c.ExpiresAt()
}

// 失敗の種類。表示の文言は呼び出し側（cmd）が i18n で付けます。
var (
	ErrMissing   = errors.New("license: missing")
	ErrMalformed = errors.New("license: malformed")
	ErrUntrusted = errors.New("license: untrusted key")
	ErrSignature = errors.New("license: bad signature")
	ErrExpired   = errors.New("license: expired")
	// ErrNotEntitled はトークンは有効だが、その製品が ent に無いことです。
	ErrNotEntitled = errors.New("license: product not entitled")
	// ErrEntExpired は製品のライセンス（試用）が切れたことです。
	ErrEntExpired = errors.New("license: product expired")
	// ErrDevice は別の端末（の鍵）のトークンであることです。
	ErrDevice = errors.New("license: issued for another device")
	// ErrMachine は別のマシンのトークンであることです。
	ErrMachine = errors.New("license: issued for another machine")
)

// Error は確かめた結果の失敗です。期限切れでも中身（いつ切れたか）は読めます。
type Error struct {
	Kind   error
	Claims *Claims
}

func (e *Error) Error() string { return e.Kind.Error() }
func (e *Error) Unwrap() error { return e.Kind }

// Trusted は信用する公開鍵です（kid → 鍵）。
func Trusted() map[string]ed25519.PublicKey {
	out := map[string]ed25519.PublicKey{}
	add := func(m map[string]string) {
		for kid, b64 := range m {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil || len(raw) != ed25519.PublicKeySize {
				panic(fmt.Sprintf("license: broken embedded public key %s", kid))
			}
			out[kid] = ed25519.PublicKey(raw)
		}
	}
	add(keys)
	if AcceptTest == "1" {
		add(testKeys)
	}
	return out
}

// Parse は署名を確かめずに中身だけを読みます（表示用）。
func Parse(token string) (*Claims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[0] != Prefix {
		return nil, ErrMalformed
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrMalformed
	}
	var c Claims
	if err := json.Unmarshal(body, &c); err != nil || c.V != 1 {
		return nil, ErrMalformed
	}
	return &c, nil
}

// Verify は token の署名と期限を確かめます。期限切れでも署名が合えば、Error.Claims に中身を入れて返します
// （延長に使うため）。
func Verify(token string, trusted map[string]ed25519.PublicKey, now time.Time) (*Claims, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, &Error{Kind: ErrMissing}
	}
	c, err := Parse(token)
	if err != nil {
		return nil, &Error{Kind: err}
	}
	key, ok := trusted[c.Kid]
	if !ok {
		return nil, &Error{Kind: ErrUntrusted, Claims: c}
	}
	parts := strings.Split(token, ".")
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(key, []byte(parts[0]+"."+parts[1]), sig) {
		return nil, &Error{Kind: ErrSignature}
	}
	if !now.Before(c.ExpiresAt()) {
		return nil, &Error{Kind: ErrExpired, Claims: c}
	}
	return c, nil
}

// Local はこの端末で分かることです。
type Local struct {
	// Device は端末の鍵の指紋（DeviceID）。鍵が無ければ空。
	Device string
	// Machine はマシンの指紋（MachineFingerprint）。取れなければ空。
	Machine string
}

// CheckBinding はトークンがこの端末・このマシンのものかです。
func CheckBinding(c *Claims, local Local) error {
	if c.Device != "" && c.Device != local.Device {
		return &Error{Kind: ErrDevice, Claims: c}
	}
	// マシンの指紋が取れない環境（一部のコンテナ）では照合しない
	if c.Machine != "" && local.Machine != "" && c.Machine != local.Machine {
		return &Error{Kind: ErrMachine, Claims: c}
	}
	return nil
}

// Check は確かめ済みのトークンで、製品 product を使ってよいかです。
func Check(c *Claims, product string, local Local, now time.Time) error {
	if err := CheckBinding(c, local); err != nil {
		return err
	}
	e := c.Ent(product)
	if e == nil {
		return &Error{Kind: ErrNotEntitled, Claims: c}
	}
	if !now.Before(c.EntExpiresAt(e)) {
		return &Error{Kind: ErrEntExpired, Claims: c}
	}
	return nil
}

// DeviceID は端末の公開鍵の指紋です（base64url(SHA-256(公開鍵))・43文字）。
func DeviceID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// MachineFingerprint は OS の識別子からマシンの指紋を作ります。識別子そのものは外に出しません。
func MachineFingerprint(osID string) string {
	osID = strings.TrimSpace(osID)
	if osID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("mtb-mid:" + osID))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:22]
}

// RefreshMessage は延長の要求で端末の鍵が署名する文字列です。
func RefreshMessage(did string, ts int64) string {
	return fmt.Sprintf("mtblic-refresh:%s:%d", did, ts)
}

// CodeChallenge は PKCE（S256）の challenge です。
func CodeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Sign はテストと開発の道具のためのトークンの組み立てです（本番の発行は id.mtbcli.com）。
func Sign(c *Claims, priv ed25519.PrivateKey) string {
	body, _ := json.Marshal(c)
	head := Prefix + "." + base64.RawURLEncoding.EncodeToString(body)
	return head + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(head)))
}
