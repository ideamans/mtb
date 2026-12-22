package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/ideamans/mtb/internal/catalog"
	"github.com/ideamans/mtb/internal/extension"
	"github.com/ideamans/mtb/internal/fetch"
	"github.com/ideamans/mtb/internal/i18n"
)

// 拡張のカタログ（Claude Code のマーケットプレイスに近いもの）。
//
// カタログは Git のリポジトリの根に置いた mtb-catalog.json で、公式（ideamans/mtb-extensions）は最初から登録済み。
// 利用者が足したカタログと、取ってきた中身は設定ディレクトリの catalogs.json に置く（取り直すまでネットに出ない）。
// 拡張は名前（カタログから探す）・Git の URL・手元のディレクトリのどれでも入れられ、入れた元は
// extensions/<名前>/.mtb-install.json に残す（mtb extensions update が使う）。

const (
	catalogsFile = "catalogs.json"
	installFile  = ".mtb-install.json"
)

// catalogRecord は登録したカタログ1つと、最後に取ってきた中身です。
type catalogRecord struct {
	Name      string           `json:"name"`
	Source    fetch.Source     `json:"source"`
	FetchedAt string           `json:"fetchedAt,omitempty"`
	Commit    string           `json:"commit,omitempty"`
	Catalog   *catalog.Catalog `json:"catalog,omitempty"`
}

type catalogsState struct {
	Catalogs []*catalogRecord `json:"catalogs"`
}

// installRecord は拡張をどこから入れたかです。
type installRecord struct {
	Source      fetch.Source `json:"source"`
	Catalog     string       `json:"catalog,omitempty"`
	Commit      string       `json:"commit,omitempty"`
	Version     string       `json:"version"`
	InstalledAt string       `json:"installedAt"`
}

func officialRecord() *catalogRecord {
	return &catalogRecord{Name: catalog.OfficialName, Source: fetch.Source{URL: catalog.OfficialURL}}
}

// loadCatalogs は登録済みのカタログです。公式は必ず先頭にあります。
func (a *App) loadCatalogs() (*catalogsState, error) {
	st := &catalogsState{}
	if a.env.Store != nil {
		b, err := a.env.Store.ReadFile(catalogsFile)
		if err == nil {
			if err := json.Unmarshal(b, st); err != nil {
				return nil, fmt.Errorf(i18n.T("%s を読み込めません: %w", "cannot read %s: %w"), a.env.Store.Location(catalogsFile), err)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	// 取ってきた中身は、前の版の mtb が検査せずに残したものかもしれない。読み直して同じ検査
	// （制御文字・版・commit・URL）を通し、通らなければ取り直すまで使わない
	for _, rec := range st.Catalogs {
		if rec.Catalog == nil {
			continue
		}
		raw, _ := json.Marshal(rec.Catalog)
		if c, err := catalog.Parse(raw); err == nil {
			rec.Catalog = c
		} else {
			rec.Catalog = nil
		}
	}
	if st.find(catalog.OfficialName) == nil {
		st.Catalogs = append([]*catalogRecord{officialRecord()}, st.Catalogs...)
	}
	return st, nil
}

func (a *App) saveCatalogs(st *catalogsState) error {
	if a.env.Store == nil {
		return errors.New("no config directory")
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	return a.env.Store.WriteFile(catalogsFile, append(b, '\n'), 0o644)
}

func (st *catalogsState) find(name string) *catalogRecord {
	for _, c := range st.Catalogs {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func (a *App) fetcher() (fetch.Fetcher, error) {
	if a.env.Fetch == nil {
		return nil, errors.New("fetching from Git is not available")
	}
	return a.env.Fetch, nil
}

// fetchSource は元を取ってきます。失敗の理由は人が読める形にします。
func (a *App) fetchSource(ctx context.Context, src fetch.Source) (*fetch.Snapshot, error) {
	f, err := a.fetcher()
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	snap, err := f.Fetch(ctx, src)
	if errors.Is(err, fetch.ErrNotFound) {
		return nil, fmt.Errorf(i18n.T(
			"%s を取得できません（存在しないか、参照する権限がありません。private のリポジトリなら GITHUB_TOKEN を設定するか gh auth login でサインインしてください）: %w",
			"cannot fetch %s (it does not exist or you cannot see it; for a private repository set GITHUB_TOKEN or sign in with gh auth login): %w"),
			src, err)
	}
	if err != nil {
		return nil, fmt.Errorf(i18n.T("%s を取得できません: %w", "cannot fetch %s: %w"), src, err)
	}
	return snap, nil
}

// refreshCatalog はカタログを取り直します。
func (a *App) refreshCatalog(ctx context.Context, rec *catalogRecord) error {
	snap, err := a.fetchSource(ctx, rec.Source)
	if err != nil {
		return err
	}
	raw, err := snap.ReadFile(catalog.File)
	if err != nil {
		return fmt.Errorf(i18n.T("%s に %s がありません（カタログのリポジトリではありません）", "%s has no %s (it is not a catalog repository)"), rec.Source, catalog.File)
	}
	c, err := catalog.Parse(raw)
	if err != nil {
		return err
	}
	rec.Catalog = c
	rec.Commit = snap.Commit
	rec.FetchedAt = a.now().UTC().Format(time.RFC3339)
	return nil
}

// ensureCatalogs はまだ一度も取っていないカタログを取ってきます（公式を初めて使うとき）。
func (a *App) ensureCatalogs(ctx context.Context, st *catalogsState) {
	changed := false
	for _, rec := range st.Catalogs {
		if rec.Catalog != nil {
			continue
		}
		if err := a.refreshCatalog(ctx, rec); err != nil {
			fmt.Fprintf(a.env.Err, i18n.T("警告: カタログ %s: %v\n", "warning: catalog %s: %v\n"), rec.Name, err)
			continue
		}
		changed = true
	}
	if changed {
		if err := a.saveCatalogs(st); err != nil {
			fmt.Fprintf(a.env.Err, i18n.T("警告: %v\n", "warning: %v\n"), err)
		}
	}
}

func (a *App) newExtensionsCatalogCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "catalog",
		Aliases: []string{"catalogs"},
		Short:   i18n.T("拡張のカタログ（導入できる拡張の一覧）を管理する", "Manage extension catalogs (where installable extensions are listed)"),
		Long: i18n.T(
			"カタログは Git のリポジトリのルートに置いた mtb-catalog.json です。公式のカタログ ideamans\n"+
				"（https://github.com/ideamans/mtb-extensions）は最初から登録されており、削除できません。\n"+
				"社内用の private なカタログも追加できます（取得にはローカルの Git の認証を使用します。GitHub なら\n"+
				"GITHUB_TOKEN・GH_TOKEN か gh CLI のサインイン、それ以外は git の SSH 鍵や認証ヘルパー）。",
			"A catalog is mtb-catalog.json at the root of a Git repository. The official catalog\n"+
				"ideamans (https://github.com/ideamans/mtb-extensions) is always registered and cannot be removed.\n"+
				"You can add private catalogs too; they are fetched with your own Git credentials (for GitHub,\n"+
				"GITHUB_TOKEN, GH_TOKEN or the gh CLI sign-in; elsewhere git's SSH keys or credential helper)."),
	}
	cmd.AddCommand(a.newCatalogAddCmd(), a.newCatalogListCmd(), a.newCatalogUpdateCmd(), a.newCatalogRemoveCmd())
	return cmd
}

func (a *App) newCatalogAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <git-url|owner/repo>[@ref]",
		Short: i18n.T("カタログを追加する", "Add a catalog"),
		Long: i18n.T(
			"例: mtb extensions catalog add acme/mtb-catalog\n"+
				"    mtb extensions catalog add git@git.example.com:team/mtb-catalog.git@main\n"+
				"カタログの名前は mtb-catalog.json の name です。",
			"Examples: mtb extensions catalog add acme/mtb-catalog\n"+
				"          mtb extensions catalog add git@git.example.com:team/mtb-catalog.git@main\n"+
				"The catalog is named by the name in its mtb-catalog.json."),
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			src, ok := fetch.Parse(args[0])
			if !ok {
				return &usageError{fmt.Errorf(i18n.T(
					"%s は Git のリポジトリの URL ではありません（owner/repo・https://…・git@host:path.git）",
					"%s is not a Git repository URL (owner/repo, https://..., git@host:path.git)"), args[0])}
			}
			st, err := a.loadCatalogs()
			if err != nil {
				return err
			}
			rec := &catalogRecord{Source: src}
			if err := a.refreshCatalog(cmd.Context(), rec); err != nil {
				return err
			}
			rec.Name = rec.Catalog.Name
			if existing := st.find(rec.Name); existing != nil {
				if existing.Source != src || rec.Name == catalog.OfficialName {
					return &usageError{fmt.Errorf(i18n.T(
						"カタログ %s はすでにあります（%s）",
						"a catalog named %s is already registered (%s)"), rec.Name, existing.Source)}
				}
				*existing = *rec
			} else {
				st.Catalogs = append(st.Catalogs, rec)
			}
			if a.g.dryRun {
				fmt.Fprintf(a.env.Out, i18n.T("カタログ %s を追加します（拡張 %d。--dry-run）\n", "would add catalog %s (%d extensions, --dry-run)\n"), rec.Name, len(rec.Catalog.Extensions))
				return nil
			}
			if err := a.saveCatalogs(st); err != nil {
				return err
			}
			fmt.Fprintf(a.env.Out, i18n.T("カタログ %s を追加しました（%s・拡張 %d）\n", "Added catalog %s (%s, %d extensions)\n"), rec.Name, src, len(rec.Catalog.Extensions))
			fmt.Fprintln(a.env.Out, i18n.T("mtb extensions search で内容を確認できます。", "See what it offers with: mtb extensions search"))
			return nil
		},
	}
}

func (a *App) newCatalogListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   i18n.T("登録済みのカタログの一覧", "List the registered catalogs"),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.loadCatalogs()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(a.env.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tSOURCE\tEXTENSIONS\tUPDATED")
			for _, rec := range st.Catalogs {
				n, updated := "-", i18n.T("未取得", "not fetched")
				if rec.Catalog != nil {
					n = fmt.Sprint(len(rec.Catalog.Extensions))
				}
				if rec.FetchedAt != "" {
					updated = fmtDate(mustTime(rec.FetchedAt))
				}
				name := rec.Name
				if name == catalog.OfficialName {
					name += i18n.T("（公式）", " (official)")
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", name, rec.Source, n, updated)
			}
			return w.Flush()
		},
	}
}

func (a *App) newCatalogUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "update [name]",
		Short: i18n.T("カタログを再取得する（名前を省略するとすべて）", "Fetch catalogs again (all of them without a name)"),
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.loadCatalogs()
			if err != nil {
				return err
			}
			targets := st.Catalogs
			if len(args) == 1 {
				rec := st.find(args[0])
				if rec == nil {
					return &usageError{fmt.Errorf(i18n.T("カタログ %s はありません（mtb extensions catalog list）", "there is no catalog %s (see: mtb extensions catalog list)"), args[0])}
				}
				targets = []*catalogRecord{rec}
			}
			failed := 0
			for _, rec := range targets {
				if err := a.refreshCatalog(cmd.Context(), rec); err != nil {
					failed++
					fmt.Fprintf(a.env.Err, i18n.T("カタログ %s: %v\n", "catalog %s: %v\n"), rec.Name, err)
					continue
				}
				fmt.Fprintf(a.env.Out, i18n.T("カタログ %s: 拡張 %d\n", "catalog %s: %d extensions\n"), rec.Name, len(rec.Catalog.Extensions))
			}
			if err := a.saveCatalogs(st); err != nil {
				return err
			}
			if failed > 0 {
				return fmt.Errorf(i18n.T("%d 個のカタログを再取得できませんでした", "could not fetch %d catalogs"), failed)
			}
			return nil
		},
	}
}

func (a *App) newCatalogRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <name>",
		Aliases: []string{"rm"},
		Short:   i18n.T("カタログを削除する（導入済みの拡張はそのまま）", "Remove a catalog (installed extensions stay)"),
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] == catalog.OfficialName {
				return &usageError{errors.New(i18n.T("公式のカタログは削除できません", "the official catalog cannot be removed"))}
			}
			st, err := a.loadCatalogs()
			if err != nil {
				return err
			}
			keep := st.Catalogs[:0]
			found := false
			for _, rec := range st.Catalogs {
				if rec.Name == args[0] {
					found = true
					continue
				}
				keep = append(keep, rec)
			}
			if !found {
				return &usageError{fmt.Errorf(i18n.T("カタログ %s はありません", "there is no catalog %s"), args[0])}
			}
			st.Catalogs = keep
			if err := a.saveCatalogs(st); err != nil {
				return err
			}
			fmt.Fprintf(a.env.Out, i18n.T("カタログ %s を削除しました\n", "Removed catalog %s\n"), args[0])
			return nil
		},
	}
}

type searchHit struct {
	Catalog string         `json:"catalog"`
	Entry   *catalog.Entry `json:"extension"`
}

func (a *App) newExtensionsSearchCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "search [words]",
		Short: i18n.T("カタログから導入できる拡張を検索する", "Search the catalogs for extensions to install"),
		Long: i18n.T(
			"登録済みのカタログ（取得済みの内容）から検索します。検索語を省略するとすべてを一覧表示します。\n"+
				"最新の内容を確認するには先に mtb extensions catalog update を実行してください。",
			"Searches the registered catalogs (as last fetched). Without words, lists everything.\n"+
				"Run mtb extensions catalog update first to see the latest."),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := a.loadCatalogs()
			if err != nil {
				return err
			}
			a.ensureCatalogs(cmd.Context(), st)
			words := strings.ToLower(strings.Join(args, " "))
			var hits []searchHit
			for _, rec := range st.Catalogs {
				if rec.Catalog == nil {
					continue
				}
				for _, e := range rec.Catalog.Extensions {
					text := strings.ToLower(e.Name + " " + e.Description + " " + e.DescriptionJa)
					if words == "" || allWords(text, strings.Fields(words)) {
						hits = append(hits, searchHit{Catalog: rec.Name, Entry: e})
					}
				}
			}
			if asJSON {
				if hits == nil {
					hits = []searchHit{}
				}
				b, _ := json.MarshalIndent(hits, "", "  ")
				fmt.Fprintln(a.env.Out, string(b))
				return nil
			}
			if len(hits) == 0 {
				fmt.Fprintln(a.env.Out, i18n.T("見つかりません", "Nothing found"))
				return nil
			}
			installed := map[string]string{}
			for _, e := range a.env.Extensions {
				installed[e.Name] = e.Version
			}
			w := tabwriter.NewWriter(a.env.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tCATALOG\tVERSION\tLICENSE\tINSTALLED\tDESCRIPTION")
			for _, h := range hits {
				lic := i18n.T("無料", "free")
				if h.Entry.License != "" {
					lic = h.Entry.License
				}
				inst := "-"
				if v, ok := installed[h.Entry.Name]; ok {
					inst = v
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", h.Entry.Name, h.Catalog, orDash(h.Entry.Version), lic, inst, h.Entry.Describe())
			}
			w.Flush()
			fmt.Fprintln(a.env.Out, "\n"+i18n.T("インストールするには: mtb extensions install <名前>", "To install: mtb extensions install <name>"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, i18n.T("JSON で出力する", "Print as JSON"))
	return cmd
}

func allWords(text string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// resolved は入れるものを決めた結果です。
type resolved struct {
	src      fetch.Source
	catalog  string         // カタログから選んだならその名前
	entry    *catalog.Entry // 同上
	official bool
	// prevCommit は入れ直す前のコミットです（update のとき。分からなければ空）。
	prevCommit string
}

// resolveByName はカタログから名前（name か name@catalog）で探します。
func (a *App) resolveByName(ctx context.Context, arg string) (*resolved, error) {
	name, want := arg, ""
	if i := strings.LastIndex(arg, "@"); i > 0 {
		name, want = arg[:i], arg[i+1:]
	}
	st, err := a.loadCatalogs()
	if err != nil {
		return nil, err
	}
	a.ensureCatalogs(ctx, st)
	var found []*resolved
	for _, rec := range st.Catalogs {
		if rec.Catalog == nil || (want != "" && rec.Name != want) {
			continue
		}
		if e := rec.Catalog.Find(name); e != nil {
			found = append(found, &resolved{
				src: e.Source.Resolve(rec.Source), catalog: rec.Name, entry: e,
				official: rec.Name == catalog.OfficialName && rec.Source.URL == catalog.OfficialURL,
			})
		}
	}
	switch len(found) {
	case 0:
		return nil, &usageError{fmt.Errorf(i18n.T(
			"拡張 %s はカタログにありません（mtb extensions search で検索できます。Git の URL かローカルのディレクトリも指定できます）",
			"extension %s is not in any catalog (search with mtb extensions search; a Git URL or a local directory also works)"), arg)}
	case 1:
		return found[0], nil
	}
	var names []string
	for _, f := range found {
		names = append(names, name+"@"+f.catalog)
	}
	sort.Strings(names)
	return nil, &usageError{fmt.Errorf(i18n.T(
		"拡張 %s は複数のカタログにあります。いずれかを選択してください: %s",
		"extension %s is in more than one catalog; choose one: %s"), name, strings.Join(names, ", "))}
}

// requireMTB は拡張が求める mtb の版を満たすかです。
func requireMTB(e *extension.Extension) error {
	if e.Requires == nil || e.Requires.MTB == "" {
		return nil
	}
	if extension.CompareVersions(Version, e.Requires.MTB) < 0 {
		return fmt.Errorf(i18n.T(
			"拡張 %s には mtb %s 以上が必要です（現在は %s）。mtb upgrade で更新してください",
			"extension %s needs mtb %s or later (this is %s); upgrade with: mtb upgrade"), e.Name, e.Requires.MTB, Version)
	}
	return nil
}

// installFromGit は Git の元から拡張を入れます（入れ直しも同じ）。
func (a *App) installFromGit(ctx context.Context, r *resolved, force, update bool) (*extension.Extension, error) {
	snap, err := a.fetchSource(ctx, r.src)
	if err != nil {
		return nil, err
	}
	// カタログが commit を書いたなら、その中身だと確かめられたものしか入れない（確かめられなければ断る）。
	// Fetcher も r.src.Commit で確かめるが、別の Fetcher でも素通りしないようここでも見る
	if r.entry != nil && r.entry.Source.Commit != "" && snap.Commit != r.entry.Source.Commit {
		return nil, fmt.Errorf(i18n.T(
			"拡張 %s の内容がカタログに記載されたコミット（%s）と一致することを確認できません（取得したのは %q）。カタログを再取得するか、カタログの管理者に連絡してください",
			"extension %s could not be verified against the commit in the catalog (%s; fetched %q); update the catalog or tell its owner"),
			r.entry.Name, r.entry.Source.Commit, snap.Commit)
	}
	e, err := extension.Load(snap.ReadFile, "")
	if err != nil {
		return nil, err
	}
	if r.entry != nil && r.entry.Name != e.Name {
		return nil, fmt.Errorf(i18n.T(
			"カタログの %s が指す先の拡張は %s という名前です（カタログの記述ミス）",
			"the catalog's %s points at an extension named %s (a mistake in the catalog)"), r.entry.Name, e.Name)
	}
	if err := requireMTB(e); err != nil {
		return nil, err
	}
	if !force && !update {
		for _, existing := range a.env.Extensions {
			if existing.Name == e.Name {
				return nil, &usageError{fmt.Errorf(i18n.T(
					"拡張 %s はすでにあります（%s）。更新する場合は mtb extensions update %s、再インストールする場合は --force を指定してください",
					"extension %s is already there (%s); update it with mtb extensions update %s, or add --force to reinstall"), e.Name, existing.Dir, e.Name)}
			}
		}
	}
	if err := a.checkExtension(e, e.Name); err != nil {
		return nil, err
	}
	if !r.official && update && (snap.Commit == "" || snap.Commit != r.prevCommit) {
		// 公式以外は、中身が変わるなら入れ直す前にも確かめる（入れたときの確認は前の中身に対してのもの）
		where := r.src.String()
		if r.catalog != "" {
			where = fmt.Sprintf(i18n.T("カタログ %s（%s）", "catalog %s (%s)"), r.catalog, where)
		}
		ok, err := a.confirm(fmt.Sprintf(i18n.T(
			"拡張 %s を %s に更新します。公式のカタログのものではありません（%s）。コミット %s → %s。信頼できる変更であれば続行してください。更新しますか？",
			"update extension %s to %s? It is not from the official catalog (%s). Commit %s -> %s. Go ahead only if you trust the change."),
			e.Name, e.Version, where, shortCommit(r.prevCommit), shortCommit(snap.Commit)))
		if err != nil {
			return nil, &usageError{err}
		}
		if !ok {
			return nil, errors.New(i18n.T("キャンセルしました", "cancelled"))
		}
	}
	if !r.official && !update {
		where := r.src.String()
		if r.catalog != "" {
			where = fmt.Sprintf(i18n.T("カタログ %s（%s）", "catalog %s (%s)"), r.catalog, where)
		}
		ok, err := a.confirm(fmt.Sprintf(i18n.T(
			"拡張 %s %s は公式のカタログのものではありません（%s）。拡張は MT にコマンドを送信します。信頼できる提供元であればインストールしてください。インストールしますか？",
			"extension %s %s is not from the official catalog (%s). Extensions send commands to MT; install it only if you trust the source. Install?"),
			e.Name, e.Version, where))
		if err != nil {
			return nil, &usageError{err}
		}
		if !ok {
			return nil, errors.New(i18n.T("キャンセルしました", "cancelled"))
		}
	}
	dest := filepath.Join(a.env.ExtensionsDir, e.Name)
	names := make([]string, 0, len(snap.Files))
	for rel := range snap.Files {
		if !skipWhenCopying(rel) && rel != installFile {
			names = append(names, rel)
		}
	}
	sort.Strings(names)
	// 書く先を先に全部確かめる（消してから途中で断ると、入っていたものまで失う）。
	// 取ってくる時点でも見ているが、手元のディレクトリや別の Fetcher から来た名前も通るので、ここでも見る
	paths := make(map[string]string, len(names))
	for _, rel := range names {
		p, err := fetch.SafeJoin(dest, rel)
		if err != nil {
			return nil, fmt.Errorf(i18n.T("拡張 %s をインストールできません: %w", "cannot install extension %s: %w"), e.Name, err)
		}
		paths[rel] = p
	}
	if a.g.dryRun {
		fmt.Fprintf(a.env.Out, i18n.T("%s に %d 個のファイルを書き込みます（%s %s。--dry-run）\n", "would write to %s: %d files (%s %s, --dry-run)\n"), dest, len(names), e.Name, e.Version)
		return nil, nil
	}
	if err := a.env.RemoveAll(dest); err != nil {
		return nil, err
	}
	for _, rel := range names {
		if err := a.env.WriteFile(paths[rel], snap.Files[rel]); err != nil {
			return nil, err
		}
	}
	rec := installRecord{Source: r.src, Catalog: r.catalog, Commit: snap.Commit, Version: e.Version, InstalledAt: a.now().UTC().Format(time.RFC3339)}
	b, _ := json.MarshalIndent(rec, "", "  ")
	if err := a.env.WriteFile(filepath.Join(dest, installFile), append(b, '\n')); err != nil {
		return nil, err
	}
	installed := *e
	installed.Dir = dest
	installed.Source = extension.SourceInstalled
	a.forgetExtension(e.Name)
	if err := a.attachExtension(&installed); err == nil {
		a.loadedExtensions = append(a.loadedExtensions, &installed)
	}
	a.env.Extensions = append(a.env.Extensions, &installed)
	return &installed, nil
}

// shortCommit はコミットを確認の表示に出す形です（分からなければ ?）。
func shortCommit(c string) string {
	switch {
	case c == "":
		return "?"
	case len(c) > 12:
		return c[:12]
	}
	return c
}

// readInstallRecord は入れた元の記録です。手で写したもの・MTB_EXTENSIONS_PATH のものには無い。
func (a *App) readInstallRecord(e *extension.Extension) *installRecord {
	if e.Source != extension.SourceInstalled || a.env.ReadFile == nil {
		return nil
	}
	b, err := a.env.ReadFile(filepath.Join(e.Dir, installFile))
	if err != nil {
		return nil
	}
	var r installRecord
	if json.Unmarshal(b, &r) != nil || r.Source.URL == "" {
		return nil
	}
	return &r
}

func (a *App) newExtensionsUpdateCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "update [name]",
		Short: i18n.T("導入済みの拡張を更新する", "Update installed extensions"),
		Long: i18n.T(
			"カタログからインストールしたものは、カタログを再取得してバージョンが上がっていれば再インストールします。\n"+
				"Git の URL からインストールしたものは、同じ ref から再取得します。ローカルのディレクトリからインストールしたものは対象外です。\n"+
				"名前か --all のどちらかを指定します。\n"+
				"公式のカタログ以外からインストールしたものは、内容（コミット）が変わる場合は前後のコミットを表示して確認を求めます\n"+
				"（対話できない環境では --yes が必要です）。",
			"Extensions installed from a catalog are reinstalled when the refreshed catalog lists a newer version.\n"+
				"Those installed from a Git URL are fetched again from the same source (ref). Those copied from a\n"+
				"local directory are skipped. Give a name or --all.\n"+
				"For extensions not from the official catalog, mtb shows the old and new commits and asks before\n"+
				"updating when the content changes (non-interactive runs need --yes)."),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 0) == !all {
				return &usageError{errors.New(i18n.T("名前か --all のどちらかを指定してください", "give an extension name or --all"))}
			}
			targets := a.env.Extensions
			if len(args) == 1 {
				e, err := a.findExtension(args[0])
				if err != nil {
					return err
				}
				targets = []*extension.Extension{e}
			}
			st, err := a.loadCatalogs()
			if err != nil {
				return err
			}
			refreshed := map[string]bool{}
			failed := 0
			for _, e := range append([]*extension.Extension(nil), targets...) {
				rec := a.readInstallRecord(e)
				if rec == nil {
					if len(args) == 1 {
						return &usageError{fmt.Errorf(i18n.T(
							"拡張 %s はインストール元が不明です（ローカルのディレクトリからインストールしたもの）。mtb extensions install %s --force で再インストールしてください",
							"extension %s has no record of where it came from (copied from a local directory); reinstall it with mtb extensions install %s --force"), e.Name, e.Name)}
					}
					continue
				}
				r := &resolved{src: rec.Source, prevCommit: rec.Commit}
				if rec.Catalog != "" {
					crec := st.find(rec.Catalog)
					if crec == nil {
						fmt.Fprintf(a.env.Err, i18n.T("%s: カタログ %s が削除されています。Git のインストール元から再取得します\n", "%s: catalog %s was removed; fetching from the Git source\n"), e.Name, rec.Catalog)
					} else {
						if !refreshed[crec.Name] {
							if err := a.refreshCatalog(cmd.Context(), crec); err != nil {
								failed++
								fmt.Fprintf(a.env.Err, "%s: %v\n", e.Name, err)
								continue
							}
							refreshed[crec.Name] = true
						}
						entry := crec.Catalog.Find(e.Name)
						if entry == nil {
							fmt.Fprintf(a.env.Out, i18n.T("%s: カタログ %s から削除されています（そのままにします）\n", "%s: no longer in catalog %s (left as is)\n"), e.Name, crec.Name)
							continue
						}
						if entry.Version != "" && extension.CompareVersions(entry.Version, e.Version) <= 0 {
							fmt.Fprintf(a.env.Out, i18n.T("%s: 最新です（%s）\n", "%s: up to date (%s)\n"), e.Name, e.Version)
							continue
						}
						r = &resolved{src: entry.Source.Resolve(crec.Source), catalog: crec.Name, entry: entry,
							official:   crec.Name == catalog.OfficialName && crec.Source.URL == catalog.OfficialURL,
							prevCommit: rec.Commit}
					}
				}
				old := e.Version
				got, err := a.installFromGit(cmd.Context(), r, true, true)
				if err != nil {
					failed++
					fmt.Fprintf(a.env.Err, "%s: %v\n", e.Name, err)
					continue
				}
				if got == nil { // --dry-run
					continue
				}
				if got.Version == old {
					fmt.Fprintf(a.env.Out, i18n.T("%s: 再取得しました（%s）\n", "%s: fetched again (%s)\n"), e.Name, got.Version)
				} else {
					fmt.Fprintf(a.env.Out, i18n.T("%s: %s → %s\n", "%s: %s -> %s\n"), e.Name, old, got.Version)
				}
			}
			if len(refreshed) > 0 {
				if err := a.saveCatalogs(st); err != nil {
					return err
				}
			}
			if failed > 0 {
				return fmt.Errorf(i18n.T("%d 個の拡張を更新できませんでした", "could not update %d extensions"), failed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, i18n.T("導入済みの拡張をすべて", "every installed extension"))
	return cmd
}
