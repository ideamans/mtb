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
	go func() {
		resp, err := http.Get(cb.RedirectURI() + "?code=C1&state=S1")
		if err == nil {
			resp.Body.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	q, err := cb.Wait(ctx)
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
