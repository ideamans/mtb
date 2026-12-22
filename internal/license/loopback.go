package license

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// Callback はブラウザから戻ってくるのを待つ口です（mtb license activate の loopback）。
type Callback interface {
	// RedirectURI は id.mtbcli.com に渡す戻り先（http://127.0.0.1:<番号>/callback）。
	RedirectURI() string
	// Wait は戻ってきたときの問い合わせ（code・state）を返します。
	Wait(ctx context.Context) (url.Values, error)
	Close()
}

// System は有効化が OS に触れる口です。cmd.Env がこれを持ち、テストでは差し替えます。
type System interface {
	MachineID() string
	Hostname() string
	OpenBrowser(u string) error
	Listen() (Callback, error)
}

// OSSystem は実際の OS を相手にする System です。
type OSSystem struct{}

// MachineID は OS の識別子です（取れなければ空）。
func (OSSystem) MachineID() string {
	id, _ := OSMachineID()
	return id
}

// Hostname はホスト名です（表示のためだけに送る。縛りには使わない）。
func (OSSystem) Hostname() string {
	h, _ := os.Hostname()
	return h
}

// OpenBrowser は既定のブラウザで u を開きます。
func (OSSystem) OpenBrowser(u string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", u)
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		c = exec.Command("xdg-open", u)
	}
	return c.Start()
}

// Listen は 127.0.0.1 の空いている番号で待ち受けます。
func (OSSystem) Listen() (Callback, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	cb := &httpCallback{ln: ln, got: make(chan url.Values), done: make(chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		mark, title, msg := "✓", "ブラウザでの操作が完了しました", "mtb に戻ってください。このタブは閉じてかまいません。<br>Done in the browser. Return to mtb; you can close this tab."
		if e := q.Get("error"); e != "" {
			mark, title, msg = "×", "キャンセルしました", "mtb に戻ってください。このタブは閉じてかまいません。<br>Cancelled ("+html.EscapeString(e)+"). Return to mtb."
		}
		fmt.Fprintf(w, callbackPage, title, mark, title, msg)
		// 待っている側（Wait）が state を見て選ぶので、ここでは捨てずに順に渡す。
		// 先に来た無関係の戻りで口が埋まり、本物の戻りを落とすことがないように
		select {
		case cb.got <- q:
		case <-cb.done:
		case <-r.Context().Done():
		}
	})
	cb.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go cb.srv.Serve(ln)
	return cb, nil
}

type httpCallback struct {
	ln   net.Listener
	srv  *http.Server
	got  chan url.Values
	done chan struct{}
	once sync.Once
}

func (c *httpCallback) RedirectURI() string {
	return fmt.Sprintf("http://127.0.0.1:%d/callback", c.ln.Addr().(*net.TCPAddr).Port)
}

func (c *httpCallback) Wait(ctx context.Context) (url.Values, error) {
	select {
	case q := <-c.got:
		return q, nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, errors.New("timed out waiting for the browser")
		}
		return nil, ctx.Err()
	}
}

func (c *httpCallback) Close() {
	c.once.Do(func() { close(c.done) })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c.srv.Shutdown(ctx)
}

// callbackPage はブラウザに戻ってきたときの画面です（MtbConnect の許可・ライセンスの有効化で共通）。
// 外部のものを読まない（戻りの URL に載ったコードを、Referer などで外へ漏らさない）。
const callbackPage = `<!doctype html><html lang="ja"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>mtb — %s</title>
<body style="margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#f6f8fa;font-family:-apple-system,'Hiragino Sans',sans-serif;color:#1f2328">
<div style="background:#fff;border:1px solid #d0d7de;border-radius:12px;padding:40px 48px;max-width:520px;text-align:center">
<div style="width:56px;height:56px;margin:0 auto 16px;border-radius:50%%;background:#2ea043;color:#fff;font-size:32px;line-height:56px;font-weight:bold">%s</div>
<h1 style="font-size:22px;margin:0 0 12px">%s</h1>
<p style="margin:0;line-height:1.8;color:#59636e">%s</p>
<p style="margin:24px 0 0;font:bold 14px ui-monospace,monospace;color:#2ea043">mtb</p>
</div></body></html>`
