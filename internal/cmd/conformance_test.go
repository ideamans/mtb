package cmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ideamans/mtb/internal/api"
	"github.com/ideamans/mtb/internal/extension"
	"github.com/ideamans/mtb/internal/license"
	"github.com/ideamans/mtb/internal/prompt"
	"github.com/ideamans/mtb/internal/spec"
)

// conformance/ の抽象要件を CLI で実施する。ここは「頼み方を CLI の言葉に直し、起きたことを書き留める」だけで、
// 合っているかは conformance/verify.py が決める（MCP の側も同じ判定を通る）。
//
// CONFORMANCE_OUT に置き場所を渡すと、観測をそこへ残す。MTB_PRO_DIR は拡張 mtb-pro（既定は隣の ../mtb-plugin-pro。
// 無ければ、mtb-pro の操作の事例は実施できないので飛ばす＝判定も部分になる）。

type confFile struct {
	Name   string `json:"name"`
	Base64 string `json:"base64"`
}

type confCase struct {
	ID   string `json:"id"`
	Op   string `json:"op"`
	Call struct {
		Operation                        string            `json:"operation"`
		Params                           map[string]any    `json:"params"`
		Body                             map[string]any    `json:"body"`
		Set                              map[string]any    `json:"set"`
		SetFile                          map[string]string `json:"setFile"`
		Extra                            map[string]any    `json:"extra"`
		File                             *confFile         `json:"file"`
		Files                            []confFile        `json:"files"`
		Fields                           string            `json:"fields"`
		Extract                          *string           `json:"extract"`
		Confirm                          string            `json:"confirm"`
		Note                             string            `json:"note"`
		Endpoint                         string            `json:"endpoint"`
		CLIGuide                         string            `json:"cliGuide"`
		AdminURL                         map[string]any    `json:"adminUrl"`
		All, Wait, Replace, Intent, Save bool
		DryRun                           bool `json:"dry_run"`
		VerifyPublish                    bool `json:"verify_publish"`
	} `json:"call"`
	Replies []confReply `json:"replies"`
	Want    struct {
		CLIPrelude []confReply `json:"cliPrelude"`
	} `json:"want"`
}

type confReply struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
	Base64 string `json:"base64"`
	Type   string `json:"type"`
}

func confText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any, []any:
		b, _ := json.Marshal(x)
		return string(b)
	default:
		return fmt.Sprint(x)
	}
}

func confKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func confBytes(t *testing.T, s string) string {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestConformance(t *testing.T) {
	// 事例は生成物（mtb-pro の資料の引用を含むのでコミットしない）。無ければここで作る
	proDir := firstNonEmptyString(os.Getenv("MTB_PRO_DIR"), "../../../mtb-plugin-pro")
	raw, err := os.ReadFile("../../conformance/cases.json")
	if os.IsNotExist(err) {
		if _, e := os.Stat(filepath.Join(proDir, "spec.json")); e != nil {
			t.Skip("拡張 mtb-pro（../mtb-plugin-pro）が無いので、事例を作れません")
		}
		if msg, e := exec.Command("python3", "../../conformance/generate.py", filepath.Join(proDir, "spec.json")).CombinedOutput(); e != nil {
			t.Fatalf("事例を作れません: %v %s", e, msg)
		}
		raw, err = os.ReadFile("../../conformance/cases.json")
	}
	if err != nil {
		t.Fatal(err)
	}
	var cases []confCase
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&cases); err != nil {
		t.Fatal(err)
	}

	pro, proErr := extension.Load(os.ReadFile, proDir)
	kit := newLicenseKit(t)

	flags := map[string]map[string]string{} // 操作 → 引数の名前 → フラグ
	isPro := map[string]bool{}
	index := func(s *spec.Spec, p bool) {
		for _, c := range s.Commands {
			for _, o := range c.Ops {
				key := o.Method + " " + o.Path
				flags[key], isPro[key] = map[string]string{}, p
				for _, g := range [][]*spec.Param{o.PathParams, o.Query, o.Body} {
					for _, x := range g {
						flags[key][x.Name] = x.Flag
					}
				}
			}
		}
	}
	index(spec.MustLoad(), false)
	if proErr == nil {
		index(pro.Spec, true)
	}

	observed := []map[string]any{}
	skipped := 0
	for _, c := range cases {
		needsPro := strings.HasPrefix(c.Call.CLIGuide, "拡張:") || (c.Op != "" && (flags[c.Op] == nil || isPro[c.Op]))
		if needsPro && proErr != nil {
			skipped++
			continue
		}
		observed = append(observed, confRun(t, kit, pro, needsPro, flags[c.Op], c))
	}

	doc := map[string]any{"implementation": "CLI（Go）", "cases": fmt.Sprintf("%x", sha256.Sum256(raw)), "observed": observed, "surface": confSurface(t)}
	out := os.Getenv("CONFORMANCE_OUT")
	if out == "" {
		out = filepath.Join(t.TempDir(), "cli.json")
	}
	b, _ := json.Marshal(doc)
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if skipped > 0 {
		t.Skipf("拡張 mtb-pro が無いので %d 事例を実施できず、判定しません（%v）", skipped, proErr)
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 が無いので判定しません")
	}
	if msg, err := exec.Command(py, "../../conformance/verify.py", out).CombinedOutput(); err != nil {
		t.Fatalf("%s", msg)
	}
}

func confRun(t *testing.T, kit *licenseKit, pro *extension.Extension, needsPro bool, flag map[string]string, c confCase) map[string]any {
	t.Helper()
	h := newHarness(t)
	h.prompt = &prompt.Scripted{NotInteractive: true}
	h.env.Prompt = h.prompt
	p, _ := h.store.Load()
	p.Profiles["prod"].AdminURL = "https://example.com/mt/admin"
	if err := h.store.Save(p); err != nil {
		t.Fatal(err)
	}
	if needsPro {
		e := *pro
		e.Source = extension.SourceInstalled
		h.env.Extensions = append(h.env.Extensions, &e)
		h.envVars["MTB_LICENSE"] = kit.ci(time.Unix(testNow, 0).Add(1000*time.Hour), license.Ent{Product: "mtb-pro"})
	}

	k := c.Call
	var args []string
	add := func(a ...string) { args = append(args, a...) }
	switch {
	case k.CLIGuide != "":
		add("llm", "--section", k.CLIGuide)
	case k.AdminURL != nil:
		add("admin-url", confText(k.AdminURL["kind"]))
		if v, ok := k.AdminURL["id"]; ok {
			add(confText(v))
		}
		for n, f := range map[string]string{"site_id": "--site-id", "content_type_id": "--content-type-id"} {
			if v, ok := k.AdminURL[n]; ok {
				add(f, confText(v))
			}
		}
	case k.Endpoint != "":
		add("call", k.Endpoint)
		for _, n := range confKeys(k.Params) {
			add("--path", n+"="+confText(k.Params[n]))
		}
		kind := "--form"
		if strings.HasPrefix(c.Want.CLIPrelude[0].Body, "") && strings.Contains(c.Want.CLIPrelude[0].Body, `"GET"`) {
			kind = "--query"
		}
		for _, n := range confKeys(k.Extra) {
			add(kind, n+"="+confText(k.Extra[n]))
		}
	default:
		add(strings.Split(k.Operation, ".")...)
		for _, m := range []map[string]any{k.Params, k.Body} {
			for _, n := range confKeys(m) {
				f, ok := flag[n]
				if !ok {
					t.Fatalf("%s: 引数 %s のフラグが無い", c.ID, n)
				}
				add("--"+f, confText(m[n]))
			}
		}
		for _, n := range confKeys(k.Set) {
			target, rest, _ := strings.Cut(n, ".")
			if f, ok := flag[target]; ok {
				target = f
			}
			if rest != "" || strings.Contains(n, ".") {
				target += "." + rest
			}
			if s, ok := k.Set[n].(string); ok {
				add("--set", target+"="+s)
			} else {
				b, _ := json.Marshal(k.Set[n])
				add("--set-json", target+"="+string(b))
			}
		}
		for _, n := range confKeys(k.SetFile) {
			target, rest, _ := strings.Cut(n, ".")
			h.files["/w/set.txt"] = k.SetFile[n]
			add("--set", flag[target]+"."+rest+"=@/w/set.txt")
		}
		kind := "--form"
		if strings.HasPrefix(c.Op, "GET ") {
			kind = "--query"
		}
		for _, n := range confKeys(k.Extra) {
			add(kind, n+"="+confText(k.Extra[n]))
		}
		if k.File != nil {
			h.files["/w/"+k.File.Name] = confBytes(t, k.File.Base64)
			add("--file", "/w/"+k.File.Name)
		}
		if k.Files != nil {
			for _, f := range k.Files {
				h.files["/w/"+f.Name] = confBytes(t, f.Base64)
			}
			add("--dir", "/w")
		}
	}
	if k.Fields != "" {
		add("--fields", k.Fields)
	}
	if k.Extract != nil {
		add("--extract", *k.Extract)
	}
	if k.Confirm != "" {
		add("--confirm", k.Confirm)
	}
	if k.Note != "" {
		add("--audit-note", k.Note)
	}
	for f, on := range map[string]bool{"--all": k.All, "--wait": k.Wait, "--replace": k.Replace, "--yes": k.Intent, "--dry-run": k.DryRun, "--verify-publish": k.VerifyPublish} {
		if on {
			add(f)
		}
	}
	if k.Save {
		add("--format", "raw", "--out", "/w/saved")
	}

	for _, r := range append(append([]confReply(nil), c.Want.CLIPrelude...), c.Replies...) {
		body, ct := r.Body, firstNonEmptyString(r.Type, "application/json")
		if r.Base64 != "" {
			body = confBytes(t, r.Base64)
		}
		h.reply(stub{status: r.Status, contentType: ct, body: body})
	}
	err := h.run(args...)

	o := map[string]any{"id": c.ID, "text": strings.TrimSuffix(h.out.String(), "\n"), "outcome": "ok"}
	if err != nil {
		o["message"] = err.Error()
		switch _, server := api.AsError(err); {
		case ExitCode(err) == ExitPublishFailed:
			o["outcome"] = "publish_failed"
		case server:
			o["outcome"] = "rejected"
		default:
			o["outcome"] = "refused"
		}
	}
	warnings := []string{}
	for _, l := range strings.Split(h.errOut.String(), "\n") {
		if strings.HasPrefix(l, "警告:") {
			warnings = append(warnings, l)
		}
	}
	o["warnings"] = warnings
	if k.AdminURL != nil && err == nil {
		u, _ := url.Parse(strings.TrimSpace(h.out.String()))
		q := map[string]string{}
		for n := range u.Query() {
			q[n] = u.Query().Get(n)
		}
		o["query"] = q
	}
	if b, ok := h.written["/w/saved"]; ok {
		o["savedSha256"] = fmt.Sprintf("%x", sha256.Sum256(b))
	}
	sent := h.doer.sent
	reqs := []map[string]any{}
	if n := len(c.Want.CLIPrelude); len(sent) >= n {
		sent = sent[n:]
	}
	for _, s := range sent {
		reqs = append(reqs, confRequest(t, s))
	}
	o["requests"] = reqs
	return o
}

// confRequest は送った HTTP を、MT が受け取る形（クエリと本文を区別しない引数の集まりとファイル）に直す。
func confRequest(t *testing.T, s recorded) map[string]any {
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	params := map[string][]string{}
	for n, v := range u.Query() {
		params[n] = append(params[n], v...)
	}
	r := map[string]any{"method": s.Method, "path": strings.TrimPrefix(u.Path, "/mt/mt-data-api.cgi/v7"), "params": params}
	ct, ctp, _ := mime.ParseMediaType(s.Header.Get("Content-Type"))
	switch ct {
	case "application/x-www-form-urlencoded":
		q, err := url.ParseQuery(s.Body)
		if err != nil {
			t.Fatal(err)
		}
		for n, v := range q {
			params[n] = append(params[n], v...)
		}
	case "multipart/form-data":
		mr := multipart.NewReader(strings.NewReader(s.Body), ctp["boundary"])
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(p)
			if p.FileName() != "" {
				r["file"] = map[string]any{"name": p.FileName(), "sha256": fmt.Sprintf("%x", sha256.Sum256(b))}
			} else {
				params[p.FormName()] = append(params[p.FormName()], string(b))
			}
		}
	}
	if n := s.Header.Get(api.AuditNoteHeader); n != "" {
		r["note"], _ = url.PathUnescape(n)
	}
	return r
}

// confSurface は CLI の機能の全部（手書きのコマンド・共通のフラグ・生成コマンドに足したフラグ）。要件への分類漏れを見つける母集合。
func confSurface(t *testing.T) map[string][]string {
	h := newHarness(t)
	a := New(h.env)
	gen := map[string]map[string]bool{}
	for _, c := range h.env.Spec.Commands {
		m := map[string]bool{}
		for _, p := range allParams(c) {
			m[p.Flag] = true
		}
		gen[strings.Join(c.Command, " ")] = m
	}
	global, extra, cmds := map[string]bool{}, map[string]bool{}, []string{}
	a.root.PersistentFlags().VisitAll(func(f *pflag.Flag) { global[f.Name] = true })
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		name := strings.TrimPrefix(c.CommandPath(), "mtb ")
		if own, ok := gen[name]; ok {
			c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if !own[f.Name] && f.Name != "help" {
					extra[f.Name] = true
				}
			})
		} else if c.Runnable() && c != a.root {
			cmds = append(cmds, name)
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(a.root)
	sort.Strings(cmds)
	return map[string][]string{"commands": cmds, "globalFlags": confKeys(global), "generatedFlags": confKeys(extra)}
}
