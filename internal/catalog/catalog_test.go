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
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("should reject: %s", raw)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Error("empty error")
		}
	}
}
