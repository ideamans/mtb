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
		msg := "mtb に戻ってください。このタブは閉じてかまいません。 / Return to mtb. You can close this tab."
		if e := q.Get("error"); e != "" {
			msg = "有効化できませんでした / Activation failed: " + html.EscapeString(e)
		}
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>mtb</title><body style="font-family:sans-serif;padding:3em"><h1>mtb</h1><p>%s</p>`, msg)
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
