package cmd

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ideamans/mtb/internal/extension"
	"github.com/ideamans/mtb/internal/fetch"
	"github.com/ideamans/mtb/internal/prompt"
)

// fakeFetcher はリポジトリの中身をメモリに持ちます（キーは Source.URL + "@" + Ref）。
type fakeFetcher struct {
	repos   map[string]map[string]string
	commits map[string]string
	fetched []fetch.Source
}

func (f *fakeFetcher) Fetch(ctx context.Context, s fetch.Source) (*fetch.Snapshot, error) {
	f.fetched = append(f.fetched, s)
	files, ok := f.repos[s.URL+"@"+s.Ref]
	if !ok {
		return nil, fetch.ErrNotFound
	}
	snap := &fetch.Snapshot{Files: map[string][]byte{}, Commit: f.commits[s.URL+"@"+s.Ref]}
	for name, body := range files {
		if s.Subdir != "" {
			if !strings.HasPrefix(name, s.Subdir+"/") {
				continue
			}
			name = strings.TrimPrefix(name, s.Subdir+"/")
		}
		snap.Files[name] = []byte(body)
	}
	if len(snap.Files) == 0 {
		return nil, fetch.ErrNoFile
	}
	return snap, nil
}

func extRepo(manifest string) map[string]string {
	return map[string]string{
		"mtb-extension.json": manifest,
		"spec.json":          testExtSpec,
		"plugins/mtb-entry-author/.claude-plugin/plugin.json": `{"name":"mtb-entry-author"}`,
	}
}

func manifestVersion(v string) string {
	return strings.Replace(testExtManifest, `"version":"0.1.0","description"`, `"version":"`+v+`","description"`, 1)
}

const officialCatalog = `{"name":"ideamans","extensions":[
 {"name":"entry-author","version":"0.1.0","description":"Change the author","source":{"git":"https://github.com/ideamans/entry-author","ref":"v0.1.0"}}]}`

func catalogHarness(t *testing.T) (*harness, *fakeFetcher) {
	h := newHarness(t)
	f := &fakeFetcher{repos: map[string]map[string]string{
		"https://github.com/ideamans/mtb-extensions@":     {"mtb-catalog.json": officialCatalog},
		"https://github.com/ideamans/entry-author@v0.1.0": extRepo(testExtManifest),
	}, commits: map[string]string{}}
	h.env.Fetch = f
	return h, f
}

// written を手元のファイルとして読めるようにします（入れたものを次の実行で読む）。
func (h *harness) settle() {
	for name, b := range h.written {
		h.files[name] = string(b)
	}
}

func TestInstallFromOfficialCatalogByName(t *testing.T) {
	h, _ := catalogHarness(t)
	out := h.mustRun("extensions", "install", "entry-author")
	if !strings.Contains(out, "entry-author 0.1.0") {
		t.Errorf("install output: %s", out)
	}
	if _, ok := h.written["/config/extensions/entry-author/spec.json"]; !ok {
		t.Errorf("files not written: %v", writtenNames(h.written))
	}
	var rec installRecord
	if err := json.Unmarshal(h.written["/config/extensions/entry-author/"+installFile], &rec); err != nil || rec.Catalog != "ideamans" || rec.Source.Ref != "v0.1.0" {
		t.Errorf("install record: %+v %v", rec, err)
	}
	// 公式のカタログからなら確かめない（対話できない環境でも入る）
	if strings.Contains(h.errOut.String(), "公式") {
		t.Errorf("asked about the official catalog: %s", h.errOut.String())
	}
	// 取ってきたカタログは残る
	if _, err := h.mem.Read(catalogsFile); err != nil {
		t.Error("catalog cache not saved")
	}
}

func writtenNames(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestInstallFromGitURLNeedsConfirmation(t *testing.T) {
	h, f := catalogHarness(t)
	f.repos["https://github.com/acme/ext@v2"] = extRepo(testExtManifest)
	if err := h.run("extensions", "install", "acme/ext@v2"); err == nil || ExitCode(err) != ExitUsage {
		t.Fatalf("non-interactive install from a third party should need --yes: %v", err)
	}
	if len(h.written) != 0 {
		t.Error("wrote files before confirming")
	}
	h.prompt = &prompt.Scripted{Confirms: []bool{true}}
	h.env.Prompt = h.prompt
	h.mustRun("extensions", "install", "acme/ext@v2")
	if _, ok := h.written["/config/extensions/entry-author/mtb-extension.json"]; !ok {
		t.Error("not installed after confirming")
	}
}

func TestInstallFromSubdirWithYes(t *testing.T) {
	h, f := catalogHarness(t)
	repo := map[string]string{}
	for k, v := range extRepo(testExtManifest) {
		repo["exts/author/"+k] = v
	}
	f.repos["git@git.example.com:team/ext.git@main"] = repo
	h.mustRun("extensions", "install", "git@git.example.com:team/ext.git@main#exts/author", "--yes")
	if _, ok := h.written["/config/extensions/entry-author/spec.json"]; !ok {
		t.Errorf("subdir install: %v", writtenNames(h.written))
	}
}

const (
	pinA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	pinB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestInstallRejectsCommitMismatch(t *testing.T) {
	h, f := catalogHarness(t)
	f.repos["https://github.com/ideamans/mtb-extensions@"] = map[string]string{"mtb-catalog.json": strings.Replace(officialCatalog,
		`"ref":"v0.1.0"`, `"ref":"v0.1.0","commit":"`+pinA+`"`, 1)}
	f.commits["https://github.com/ideamans/entry-author@v0.1.0"] = pinB
	if err := h.run("extensions", "install", "entry-author"); err == nil || !strings.Contains(err.Error(), pinA) {
		t.Errorf("commit mismatch: %v", err)
	}
	// 固定したコミットは取ってくる側にも渡す（名前ではなくそのコミットを取らせる）
	if last := f.fetched[len(f.fetched)-1]; last.Commit != pinA {
		t.Errorf("pinned commit not passed to the fetcher: %+v", last)
	}
	// コミットが分からないときも断る（素通りさせない）
	f.commits["https://github.com/ideamans/entry-author@v0.1.0"] = ""
	if err := h.run("extensions", "install", "entry-author"); err == nil || !strings.Contains(err.Error(), pinA) {
		t.Errorf("unknown commit must fail closed: %v", err)
	}
	if len(h.written) != 0 {
		t.Errorf("wrote files: %v", writtenNames(h.written))
	}
	f.commits["https://github.com/ideamans/entry-author@v0.1.0"] = pinA
	h.mustRun("extensions", "install", "entry-author")
}

func TestUpdateFromThirdPartyConfirmsTheCommitChange(t *testing.T) {
	h, f := catalogHarness(t)
	f.repos["https://github.com/acme/ext@main"] = extRepo(testExtManifest)
	f.commits["https://github.com/acme/ext@main"] = pinA
	h.mustRun("extensions", "install", "acme/ext@main", "--yes")
	h.settle()
	e, err := extension.Load(h.env.ReadFile, "/config/extensions/entry-author")
	if err != nil {
		t.Fatal(err)
	}
	e.Source = extension.SourceInstalled
	h.env.Extensions = []*extension.Extension{e}

	// 中身が同じなら聞かない
	h.mustRun("extensions", "update", "entry-author")
	// 中身が変わったら、前後のコミットを見せて確かめる（対話できなければ --yes が要る）
	f.repos["https://github.com/acme/ext@main"] = extRepo(manifestVersion("0.2.0"))
	f.commits["https://github.com/acme/ext@main"] = pinB
	h.written = map[string][]byte{}
	err = h.run("extensions", "update", "entry-author")
	if err == nil || !strings.Contains(h.errOut.String(), pinA[:12]) || !strings.Contains(h.errOut.String(), pinB[:12]) {
		t.Errorf("update from a third party should confirm with the commits: %v\n%s", err, h.errOut.String())
	}
	if len(h.written) != 0 {
		t.Errorf("wrote files before confirming: %v", writtenNames(h.written))
	}
	if out := h.mustRun("extensions", "update", "entry-author", "--yes"); !strings.Contains(out, "0.2.0") {
		t.Errorf("update with --yes: %s", out)
	}
}

func TestInstallNeedsNewerMTB(t *testing.T) {
	h, f := catalogHarness(t)
	f.repos["https://github.com/ideamans/entry-author@v0.1.0"] = extRepo(strings.Replace(testExtManifest,
		`"requires":{`, `"requires":{"mtb":"99.0.0",`, 1))
	if err := h.run("extensions", "install", "entry-author"); err == nil || !strings.Contains(err.Error(), "99.0.0") {
		t.Errorf("requires.mtb: %v", err)
	}
}

func TestCatalogAddSearchAndAmbiguousName(t *testing.T) {
	h, f := catalogHarness(t)
	f.repos["https://github.com/acme/catalog@"] = map[string]string{"mtb-catalog.json": `{"name":"acme","extensions":[
	 {"name":"entry-author","version":"0.2.0","description":"Acme fork","source":{"path":"ext"}},
	 {"name":"backup","description":"Back up a site","source":{"path":"backup"}}]}`,
		"ext/mtb-extension.json": manifestVersion("0.2.0"), "ext/spec.json": testExtSpec,
		"ext/plugins/mtb-entry-author/.claude-plugin/plugin.json": `{}`}
	h.mustRun("extensions", "catalog", "add", "acme/catalog")
	if out := h.mustRun("extensions", "catalog", "list"); !strings.Contains(out, "acme") || !strings.Contains(out, "ideamans（公式）") {
		t.Errorf("catalog list: %s", out)
	}
	if out := h.mustRun("extensions", "search", "back"); !strings.Contains(out, "backup") || strings.Contains(out, "entry-author") {
		t.Errorf("search: %s", out)
	}
	err := h.run("extensions", "install", "entry-author")
	if ExitCode(err) != ExitUsage || !strings.Contains(err.Error(), "entry-author@acme") {
		t.Errorf("ambiguous: %v", err)
	}
	h.mustRun("extensions", "install", "entry-author@acme", "--yes")
	if !strings.Contains(string(h.written["/config/extensions/entry-author/mtb-extension.json"]), "0.2.0") {
		t.Error("path source from the acme catalog not installed")
	}
	if err := h.run("extensions", "catalog", "remove", "ideamans"); ExitCode(err) != ExitUsage {
		t.Errorf("official catalog removed: %v", err)
	}
	h.mustRun("extensions", "catalog", "remove", "acme")
}

func TestUpdateFollowsTheCatalog(t *testing.T) {
	h, f := catalogHarness(t)
	h.mustRun("extensions", "install", "entry-author")
	h.settle()
	e, err := extension.Load(h.env.ReadFile, "/config/extensions/entry-author")
	if err != nil {
		t.Fatal(err)
	}
	e.Source = extension.SourceInstalled
	h.env.Extensions = []*extension.Extension{e}

	if out := h.mustRun("extensions", "update", "--all"); !strings.Contains(out, "最新") {
		t.Errorf("up to date: %s", out)
	}
	f.repos["https://github.com/ideamans/mtb-extensions@"] = map[string]string{"mtb-catalog.json": strings.NewReplacer(
		`"version":"0.1.0"`, `"version":"0.2.0"`, `"ref":"v0.1.0"`, `"ref":"v0.2.0"`).Replace(officialCatalog)}
	f.repos["https://github.com/ideamans/entry-author@v0.2.0"] = extRepo(manifestVersion("0.2.0"))
	if out := h.mustRun("extensions", "update", "entry-author"); !strings.Contains(out, "0.1.0 → 0.2.0") {
		t.Errorf("update: %s", out)
	}
	if err := h.run("extensions", "update"); ExitCode(err) != ExitUsage {
		t.Errorf("update without a name or --all: %v", err)
	}
}

func TestPrivateRepoHint(t *testing.T) {
	h, _ := catalogHarness(t)
	err := h.run("extensions", "install", "acme/secret", "--yes")
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Errorf("hint: %v", err)
	}
}

func TestSearchStripsControlCharactersFromTheCache(t *testing.T) {
	h, _ := catalogHarness(t)
	// 前の版の mtb が検査せずに残したカタログの中身
	h.mem.Write(catalogsFile, []byte(`{"catalogs":[{"name":"ideamans","source":{"url":"https://github.com/ideamans/mtb-extensions"},
	 "catalog":{"name":"ideamans","extensions":[{"name":"entry-author","version":"0.1.0","description":"ok\u001b[2Kfake",
	 "source":{"git":"https://github.com/ideamans/entry-author","ref":"v0.1.0"}}]}}]}`), 0o644)
	out := h.mustRun("extensions", "search")
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "ok[2Kfake") {
		t.Errorf("search output: %q", out)
	}
}
