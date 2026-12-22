package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/ideamans/mtb/internal/i18n"
)

// MT への送信は、別のオリジン（scheme・ホスト・ポートのどれかが違う先）へのリダイレクトを追いません。
//
// Go の http.Client は別ホストへ移るときに Authorization と Cookie は落としますが、
// X-MT-Authorization（アクセストークン・セッションID）はそのまま付け直し、307/308 なら
// サインインのパスワードを含む本文も送り直します。接続先が乗っ取られたり書き損じられたりして
// いると、それらを第三者へ渡してしまう。同じオリジンの中のリダイレクト（末尾のスラッシュなど）は追います。

type sameOriginKey struct{}

// sameOriginOnly は、この ctx で送るリクエストが別のオリジンへのリダイレクトを追わないようにします。
func sameOriginOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, sameOriginKey{}, true)
}

// RedirectError は、別のオリジンへのリダイレクトを断ったことです。
type RedirectError struct {
	From, To string
}

func (e *RedirectError) Error() string {
	return fmt.Sprintf(i18n.T(
		"%s が別の接続先 %s へリダイレクトしました。認証情報を送信しないよう、リダイレクトには従いませんでした。プロファイルの URL（base URL）をリダイレクト先に合わせて修正してください",
		"%s redirected to another origin %s; mtb did not follow it so as not to hand over credentials. Fix the profile's base URL to point at the final location"),
		e.From, e.To)
}

// ErrTooManyRedirects はリダイレクトが続きすぎたことです。
var ErrTooManyRedirects = i18n.Error("リダイレクトが10回を超えました", "stopped after 10 redirects")

// checkRedirect は http.Client.CheckRedirect です。別のオリジンへ移るのを、MT への送信
// （sameOriginOnly の印）・X-MT-Authorization を付けたもの・GET/HEAD 以外では断ります。
// それ以外（mtb upgrade のリリースの取得など、認証の無い GET）は追います。
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return ErrTooManyRedirects
	}
	first := via[0]
	if sameOrigin(first.URL, req.URL) {
		return nil
	}
	guarded := first.Context().Value(sameOriginKey{}) != nil ||
		first.Header.Get(authHeader) != "" ||
		(first.Method != http.MethodGet && first.Method != http.MethodHead)
	if guarded {
		return &RedirectError{From: origin(first.URL), To: origin(req.URL)}
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

func origin(u *url.URL) string {
	return strings.ToLower(u.Scheme) + "://" + u.Host
}
