package catalog

import (
	"strings"
	"testing"

	"github.com/ideamans/mtb/internal/fetch"
)

func TestParse(t *testing.T) {
	c, err := Parse([]byte(`{"name":"ideamans","extensions":[
	 {"name":"mtb-pro","version":"0.9.0","source":{"git":"https://github.com/ideamans/mtb-plugin-pro.git","ref":"v0.9.0"},"license":"mtb-pro"},
	 {"name":"local","source":{"path":"extensions/local"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Find("mtb-pro").License != "mtb-pro" || c.Find("nope") != nil {
		t.Error("find")
	}
	src := fetch.Source{URL: "https://github.com/ideamans/mtb-extensions", Ref: "main"}
	if got := c.Find("local").Source.Resolve(src); got.URL != src.URL || got.Ref != "main" || got.Subdir != "extensions/local" {
		t.Errorf("path resolve: %+v", got)
	}
	if got := c.Find("mtb-pro").Source.Resolve(src); got.URL != "https://github.com/ideamans/mtb-plugin-pro.git" || got.Ref != "v0.9.0" {
		t.Errorf("git resolve: %+v", got)
	}
}

func TestParseRejects(t *testing.T) {
	for _, raw := range []string{
		`{"name":"Bad Name","extensions":[]}`,
		`{"name":"x","extensions":[{"name":"a","source":{}}]}`,
		`{"name":"x","extensions":[{"name":"a","source":{"git":"g","path":"p"}}]}`,
		`{"name":"x","extensions":[{"name":"a","source":{"path":"../outside"}}]}`,
		`{"name":"x","extensions":[{"name":"a","source":{"path":"a"}},{"name":"a","source":{"path":"b"}}]}`,
		`not json`,
		// git は https・ssh・git@ だけ（file:// や ext:: は git に任意の手元のものを読ませ、コマンドを走らせる）
		`{"name":"x","extensions":[{"name":"a","source":{"git":"file:///tmp/repo"}}]}`,
		`{"name":"x","extensions":[{"name":"a","source":{"git":"ext::sh -c id"}}]}`,
		`{"name":"x","extensions":[{"name":"a","source":{"git":"http://github.com/a/b"}}]}`,
		`{"name":"x","extensions":[{"name":"a","source":{"git":"/srv/repo"}}]}`,
		// commit は40桁の16進だけ（短い形は前方一致で別のコミットに合いうる）
		`{"name":"x","extensions":[{"name":"a","source":{"git":"https://github.com/a/b","commit":"abc123"}}]}`,
		`{"name":"x","extensions":[{"name":"a","source":{"git":"https://github.com/a/b","ref":"v1\u001b[2K"}}]}`,
		`{"name":"x","extensions":[{"name":"a","version":"1.0\u001b[2K","source":{"path":"a"}}]}`,
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("should reject: %s", raw)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Error("empty error")
		}
	}
}

func TestParseStripsControlCharacters(t *testing.T) {
	c, err := Parse([]byte(`{"name":"x","description":"cat\u001b]0;t\u0007","extensions":[
	 {"name":"a","version":"1.2.3-beta.1","description":"ok\u001b[2Kfake","descriptionJa":"説明\u202e","source":{"path":"a",
	  "commit":"0123456789abcdef0123456789abcdef01234567"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	e := c.Find("a")
	if c.Description != "cat]0;t" || e.Description != "ok[2Kfake" || e.DescriptionJa != "説明" {
		t.Errorf("not stripped: %q %q %q", c.Description, e.Description, e.DescriptionJa)
	}
	if got := e.Source.Resolve(fetch.Source{URL: "https://github.com/o/r"}); got.Commit != e.Source.Commit {
		t.Errorf("commit must be passed to the fetcher: %+v", got)
	}
}
