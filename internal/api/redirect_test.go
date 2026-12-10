package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ideamans/mtb/internal/config"
)

func TestRedirectToAnotherOriginIsRefused(t *testing.T) {
	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		leaked = append(leaked, r.Header.Get(authHeader)+"|"+string(b))
		w.Write([]byte(`{}`))
	}))
	defer other.Close()
	mt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mt-data-api.cgi/v7/authentication", "/mt-data-api.cgi/v7/sites":
			http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
		case "/mt-data-api.cgi/v7/version":
			http.Redirect(w, r, "/mt-data-api.cgi/v7/version/", http.StatusMovedPermanently)
		default:
			w.Write([]byte(`{"endpointVersion":"v7"}`))
		}
	}))
	defer mt.Close()

	c := &Client{BaseURL: mt.URL + "/mt-data-api.cgi", APIVersion: "v7", ClientID: "mtb", HTTP: NewHTTPClient(false, 5*time.Second)}
	_, err := c.Login(context.Background(), "u", "secret-pass", false)
	var re *RedirectError
	if !errors.As(err, &re) || !strings.Contains(err.Error(), other.URL) {
		t.Errorf("login redirected to another host: %v", err)
	}
	c.Tokens = &MemoryTokenStore{Cred: &config.Credential{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour).Unix()}}
	if _, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/sites"}); !errors.As(err, &re) {
		t.Errorf("authenticated GET redirected to another host: %v", err)
	}
	if len(leaked) != 0 {
		t.Errorf("credentials reached the other host: %v", leaked)
	}
	// 同じオリジンの中は追う
	if resp, err := c.Do(context.Background(), Request{Method: http.MethodGet, Path: "/version", NoAuth: true}); err != nil || resp.Status != 200 {
		t.Errorf("same-origin redirect: %v", err)
	}
}

func TestCheckRedirectAllowsAnonymousGETElsewhere(t *testing.T) {
	from, _ := http.NewRequest(http.MethodGet, "https://github.com/x/releases/download/a", nil)
	to, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/a", nil)
	if err := checkRedirect(to, []*http.Request{from}); err != nil {
		t.Errorf("release download should follow: %v", err)
	}
	from = from.WithContext(sameOriginOnly(context.Background()))
	if err := checkRedirect(to, []*http.Request{from}); err == nil {
		t.Error("MT request should not follow")
	}
	a, _ := http.NewRequest(http.MethodGet, "http://mt.example.com/x", nil)
	b, _ := http.NewRequest(http.MethodGet, "https://mt.example.com/x", nil)
	a = a.WithContext(sameOriginOnly(context.Background()))
	if err := checkRedirect(b, []*http.Request{a}); err == nil {
		t.Error("http -> https is another origin")
	}
	c, _ := http.NewRequest(http.MethodGet, "https://MT.example.com:443/y", nil)
	if err := checkRedirect(c, []*http.Request{b.WithContext(sameOriginOnly(context.Background()))}); err != nil {
		t.Errorf("default port and case are the same origin: %v", err)
	}
}
