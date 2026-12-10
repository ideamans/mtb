package cmd

import (
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/ideamans/mtb/internal/api"
	"github.com/ideamans/mtb/internal/config"
	"github.com/ideamans/mtb/internal/prompt"
)

func TestExitCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"成功", nil, ExitOK},
		{"未認証", api.ErrNotAuthenticated, ExitAuth},
		{"401", &api.Error{Status: http.StatusUnauthorized}, ExitAuth},
		{"403", &api.Error{Status: http.StatusForbidden}, ExitForbidden},
		{"404", &api.Error{Status: http.StatusNotFound}, ExitNotFound},
		{"400", &api.Error{Status: http.StatusBadRequest}, ExitUsage},
		{"500", &api.Error{Status: http.StatusInternalServerError}, ExitServer},
		{"使い方の誤り", usagef("bad"), ExitUsage},
		{"対話できない", prompt.ErrNotInteractive, ExitUsage},
		{"接続先未設定", config.ErrNoProfile, ExitUsage},
		{"プロファイルが無い", config.ErrNoSuchProfile, ExitUsage},
		{"分類できない", errors.New("boom"), ExitError},
		// *url.Error（net.Error）に包まれても 6（送り直せば直る）にしない
		{"別のオリジンへのリダイレクト", &url.Error{Op: "Post", URL: "https://a", Err: &api.RedirectError{From: "https://a", To: "https://b"}}, ExitError},
	}
	for _, tt := range tests {
		if got := ExitCode(tt.err); got != tt.want {
			t.Errorf("%s: ExitCode = %d, want %d", tt.name, got, tt.want)
		}
	}
}

// 包まれていても取り出せること（describeError が助言を付けて包むため）。
func TestExitCodeThroughWrapping(t *testing.T) {
	wrapped := errors.Join(errors.New("前置き"), &api.Error{Status: http.StatusForbidden})
	if got := ExitCode(wrapped); got != ExitForbidden {
		t.Errorf("ExitCode = %d, want %d", got, ExitForbidden)
	}
}
