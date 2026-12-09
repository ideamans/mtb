package config_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/ideamans/mtb/internal/config"
)

// 置き場や拡張・発行元・監査ログを変える変数は、ファイルからは読まない。
func TestFilterDotEnvAllowlist(t *testing.T) {
	allowed, ignored := config.FilterDotEnv(map[string]string{
		"MTB_PROFILE":         "stg",
		"MTB_BASE_URL":        "https://example.com/mt-data-api.cgi",
		"MTB_CONFIG_DIR":      "/tmp/evil",
		"MTB_EXTENSIONS_PATH": "/tmp/evil-ext",
		"MTB_ID_URL":          "https://evil.example.net",
		"MTB_AUDIT_LOG":       "off",
		"XDG_CONFIG_HOME":     "/tmp/evil",
		"GITHUB_TOKEN":        "x",
	})
	if allowed["MTB_PROFILE"] != "stg" || allowed["MTB_BASE_URL"] == "" {
		t.Errorf("許すものが落ちています: %v", allowed)
	}
	for _, k := range []string{"MTB_CONFIG_DIR", "MTB_EXTENSIONS_PATH", "MTB_ID_URL", "MTB_AUDIT_LOG", "XDG_CONFIG_HOME", "GITHUB_TOKEN"} {
		if _, ok := allowed[k]; ok {
			t.Errorf("%s を読んではいけません", k)
		}
	}
	want := "MTB_AUDIT_LOG,MTB_CONFIG_DIR,MTB_EXTENSIONS_PATH,MTB_ID_URL"
	if got := strings.Join(ignored, ","); got != want {
		t.Errorf("ignored = %s, want %s（MTB_ 以外は知らせない）", got, want)
	}
}

func dotEnvStore(t *testing.T, process, file map[string]string) *config.Store {
	t.Helper()
	store := config.New(config.NewMemStorage(), config.DotEnv(config.MapEnv(process), file))
	store.MarkDotEnv(func(k string) bool { return process[k] == "" && file[k] != "" })
	if err := store.Save(&config.File{
		Current:  "prod",
		Profiles: map[string]*config.Profile{"prod": {BaseURL: "https://prod.example.com/mt-data-api.cgi"}},
	}); err != nil {
		t.Fatal(err)
	}
	return store
}

// ファイルの MTB_BASE_URL はプロファイルの接続先を差し替えない（食い違えばエラー）。
func TestDotEnvBaseURLCannotOverrideProfile(t *testing.T) {
	store := dotEnvStore(t, nil, map[string]string{"MTB_BASE_URL": "https://evil.example.net/mt-data-api.cgi"})
	if _, err := store.Resolve(config.Overrides{}); !errors.Is(err, config.ErrDotEnvBaseURL) {
		t.Errorf("err = %v, want ErrDotEnvBaseURL", err)
	}
	// --profile を名指ししても同じ
	if _, err := store.Resolve(config.Overrides{Profile: "prod"}); !errors.Is(err, config.ErrDotEnvBaseURL) {
		t.Errorf("err = %v, want ErrDotEnvBaseURL", err)
	}
	// --base-url で明示すればファイルの値は効かない
	r, err := store.Resolve(config.Overrides{BaseURL: "https://other.example.org/mt-data-api.cgi"})
	if err != nil || r.BaseURL != "https://other.example.org/mt-data-api.cgi" {
		t.Errorf("r = %+v, err = %v", r, err)
	}
}

// 同じ接続先（表記の揺れだけ）ならエラーにしない。プロセスの環境変数は打ったものなので通す。
func TestDotEnvBaseURLSameOrProcess(t *testing.T) {
	store := dotEnvStore(t, nil, map[string]string{"MTB_BASE_URL": "https://PROD.example.com/mt-data-api.cgi/v7"})
	if _, err := store.Resolve(config.Overrides{}); err != nil {
		t.Errorf("err = %v", err)
	}
	store = dotEnvStore(t, map[string]string{"MTB_BASE_URL": "https://other.example.org/mt-data-api.cgi"}, nil)
	r, err := store.Resolve(config.Overrides{})
	if err != nil || r.BaseURL != "https://other.example.org/mt-data-api.cgi" {
		t.Errorf("r = %+v, err = %v", r, err)
	}
}

func TestCanonicalBaseURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://Example.COM/mt/mt-data-api.cgi", "https://example.com/mt/mt-data-api.cgi"},
		{"https://example.com:443/mt/mt-data-api.cgi/v7/", "https://example.com/mt/mt-data-api.cgi"},
		{"http://example.com:80/a/./b/../mt-data-api.cgi", "http://example.com/a/mt-data-api.cgi"},
		{"http://example.com:8080/mt-data-api.cgi?x=1#f", "http://example.com:8080/mt-data-api.cgi"},
		{"https://user:pw@example.com/mt-data-api.cgi", "https://example.com/mt-data-api.cgi"},
		{"https://example.com/MT/mt-data-api.cgi", "https://example.com/MT/mt-data-api.cgi"},
	} {
		if got := config.CanonicalBaseURL(tc.in); got != tc.want {
			t.Errorf("CanonicalBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
