package license

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestLoopbackCallback(t *testing.T) {
	cb, err := OSSystem{}.Listen()
	if err != nil {
		t.Skip("cannot listen:", err)
	}
	defer cb.Close()
	// 先に来た無関係の問い合わせで口が埋まっても、後から来た本物を落とさない
	go func() {
		for _, q := range []string{"?state=X", "?code=C1&state=S1"} {
			resp, err := http.Get(cb.RedirectURI() + q)
			if err == nil {
				resp.Body.Close()
			}
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	q, err := cb.Wait(ctx)
	if err != nil || q.Get("state") != "X" {
		t.Errorf("first: %v %v", q, err)
	}
	q, err = cb.Wait(ctx)
	if err != nil || q.Get("code") != "C1" || q.Get("state") != "S1" {
		t.Errorf("callback: %v %v", q, err)
	}
}

func TestOSMachineIDIsStable(t *testing.T) {
	a, _ := OSMachineID()
	b, _ := OSMachineID()
	if a != b {
		t.Error("machine id changes between calls")
	}
	if a == "" {
		t.Log("no machine id on this system")
	}
}
