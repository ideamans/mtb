package cmd

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// 事例の表は mtb MCP（Perl のプラグイン）と共有している。片方だけ挙動を変えないためのもの。
type sharedCases struct {
	Set []struct {
		Name  string                     `json:"name"`
		Body  map[string]json.RawMessage `json:"body"`
		Set   map[string]json.RawMessage `json:"set"`
		Want  map[string]any             `json:"want"`
		Error bool                       `json:"error"`
	} `json:"set"`
	Extract []struct {
		Name  string `json:"name"`
		Doc   any    `json:"doc"`
		Path  string `json:"path"`
		Want  any    `json:"want"`
		Error bool   `json:"error"`
	} `json:"extract"`
	Fields []struct {
		Name      string          `json:"name"`
		Doc       json.RawMessage `json:"doc"`
		Fields    string          `json:"fields"`
		Want      any             `json:"want"`
		Available []string        `json:"available"`
	} `json:"fields"`
}

func TestSharedSetExtractCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/set-extract-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases sharedCases
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}

	for _, c := range cases.Set {
		t.Run("set/"+c.Name, func(t *testing.T) {
			h := newHarness(t)
			h.reply(okJSON(`{"id":1}`))
			args := []string{"sites", "entries", "create", "--site-id", "1"}
			for name, body := range c.Body {
				args = append(args, "--"+name, string(body))
			}
			keys := make([]string, 0, len(c.Set))
			for k := range c.Set {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				// 文字列は --set、それ以外は --set-json（MCP では JSON の型がそのまま届く）
				var s string
				if string(c.Set[k]) != "null" && json.Unmarshal(c.Set[k], &s) == nil {
					args = append(args, "--set", k+"="+s)
				} else {
					args = append(args, "--set-json", k+"="+string(c.Set[k]))
				}
			}
			err := h.run(args...)
			if c.Error {
				if err == nil {
					t.Fatal("断るはずが通った")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range c.Want {
				var got any
				if err := json.Unmarshal([]byte(formField(t, h.last().Body, name)), &got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", name, got, want)
				}
			}
		})
	}

	for _, c := range cases.Extract {
		t.Run("extract/"+c.Name, func(t *testing.T) {
			got, err := walkPath(c.Doc, strings.Split(c.Path, "."))
			if (err != nil) != c.Error {
				t.Fatalf("err = %v, want error %v", err, c.Error)
			}
			if !c.Error && !reflect.DeepEqual(got, c.Want) {
				t.Errorf("got %#v, want %#v", got, c.Want)
			}
		})
	}

	for _, c := range cases.Fields {
		t.Run("fields/"+c.Name, func(t *testing.T) {
			body, available, err := pickFields(c.Doc, splitFields(c.Fields))
			if err != nil {
				t.Fatal(err)
			}
			var got any
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.Want) {
				t.Errorf("got %#v, want %#v", got, c.Want)
			}
			if strings.Join(available, ",") != strings.Join(c.Available, ",") {
				t.Errorf("available = %v, want %v", available, c.Available)
			}
		})
	}
}
