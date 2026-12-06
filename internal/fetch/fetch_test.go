package fetch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want Source
		ok   bool
	}{
		{"ideamans/mtb-extensions", Source{URL: "https://github.com/ideamans/mtb-extensions"}, true},
		{"ideamans/mtb-plugin-pro@v0.9.0", Source{URL: "https://github.com/ideamans/mtb-plugin-pro", Ref: "v0.9.0"}, true},
		{"https://github.com/owner/repo.git@main#ext/a", Source{URL: "https://github.com/owner/repo", Ref: "main", Subdir: "ext/a"}, true},
		{"git@github.com:corp/cat.git", Source{URL: "git@github.com:corp/cat.git"}, true},
		{"git@gitlab.example.com:team/ext.git@v1.2.0", Source{URL: "git@gitlab.example.com:team/ext.git", Ref: "v1.2.0"}, true},
		{"https://git.example.com/team/ext.git@v2#sub", Source{URL: "https://git.example.com/team/ext.git", Ref: "v2", Subdir: "sub"}, true},
		{"ssh://git@git.example.com/team/ext.git", Source{URL: "ssh://git@git.example.com/team/ext.git"}, true},
		{"mtb-pro", Source{}, false},
		{"mtb-pro@ideamans", Source{}, false},
		{"./dir", Source{}, false},
	}
	for _, c := range cases {
		got, ok := Parse(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("Parse(%q) = %+v %v, want %+v %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if o, r, ok := (Source{URL: "git@github.com:corp/cat.git"}).GitHub(); !ok || o != "corp" || r != "cat" {
		t.Errorf("GitHub ssh: %s %s %v", o, r, ok)
	}
	if _, _, ok := (Source{URL: "https://git.example.com/a/b.git"}).GitHub(); ok {
		t.Error("not GitHub")
	}
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestFetchGitHub(t *testing.T) {
	body := tarball(t, map[string]string{
		"repo-v1/mtb-catalog.json":         `{"name":"x"}`,
		"repo-v1/ext/a/mtb-extension.json": `{}`,
		"repo-v1/.git/config":              "x",
	})
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		switch {
		case r.URL.Path == "/o/private/tar.gz/v1" && r.Header.Get("Authorization") == "":
			http.NotFound(w, r)
		case strings.HasSuffix(r.URL.Path, "/tar.gz/v1"):
			w.Write(body)
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			w.Write([]byte("abc123\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	o := &OS{CodeloadBase: srv.URL, APIBase: srv.URL, Getenv: func(k string) string {
		if k == "GITHUB_TOKEN" {
			return "tok"
		}
		return ""
	}, Run: func(context.Context, string, string, ...string) ([]byte, error) {
		return nil, errors.New("no git here")
	}}

	snap, err := o.Fetch(context.Background(), Source{URL: "https://github.com/o/public", Ref: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Commit != "abc123" || string(snap.Files["mtb-catalog.json"]) != `{"name":"x"}` {
		t.Errorf("snapshot: %+v", snap)
	}
	if _, ok := snap.Files[".git/config"]; ok {
		t.Error(".git should be skipped")
	}
	if auth[0] != "" {
		t.Error("public repo should be fetched without the token first")
	}

	auth = nil
	snap, err = o.Fetch(context.Background(), Source{URL: "https://github.com/o/private", Ref: "v1", Subdir: "ext/a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Files["mtb-extension.json"]; !ok || len(snap.Files) != 1 {
		t.Errorf("subdir: %v", snap.Files)
	}
	if auth[1] != "Bearer tok" {
		t.Errorf("private should retry with the token: %v", auth)
	}

	if _, err := o.Fetch(context.Background(), Source{URL: "https://github.com/o/none", Ref: "v9"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
}

func TestSnapshotReadFile(t *testing.T) {
	s := &Snapshot{Files: map[string][]byte{"a/b.json": []byte("x")}}
	if b, err := s.ReadFile("a/b.json"); err != nil || string(b) != "x" {
		t.Error(err)
	}
	if b, err := s.ReadFile("/a/b.json"); err != nil || string(b) != "x" {
		t.Error("leading slash", err)
	}
	if _, err := s.ReadFile("nope"); !errors.Is(err, ErrNoFile) {
		t.Error(err)
	}
}
