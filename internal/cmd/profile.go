package cmd

import (
	"context"
	"errors"
	"fmt"
	"github.com/ideamans/mtb/internal/api"
	"io"
	"net/url"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ideamans/mtb/internal/config"
	"github.com/ideamans/mtb/internal/i18n"
)

// baseURLExample は聞くときに見せる例です。README とスキルの例に合わせて
// あります（別の形を見せると、どれが正しいのか分からなくなる）。
const baseURLExample = "https://example.com/cgi-bin/mt/mt-data-api.cgi"

// adminURLExample は管理画面の URL を聞くときに見せる例です。
const adminURLExample = "https://example.com/cgi-bin/mt/mt.cgi"

// newProfileCmd は接続先の管理コマンドです。
func (a *App) newProfileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "profile",
		Aliases: []string{"profiles"},
		Short:   i18n.T("接続先プロファイルの管理", "Manage connection profiles"),
		Long: i18n.T(
			"MT の接続先を名前で切り替えます。\n\n"+
				"設定は config.json、認証情報は credentials.json に分けて保存されます。\n"+
				"前者は接続先の一覧、後者はパーミッション 0600 の秘密情報です。",
			"Switch between MT servers by name.\n\n"+
				"Settings live in config.json and credentials in credentials.json.\n"+
				"The former is an address book; the latter is a 0600 secret."),
	}
	cmd.AddCommand(
		a.newProfileListCmd(),
		a.newProfileAddCmd(),
		a.newProfileSetCmd(),
		a.newProfileUseCmd(),
		a.newProfileShowCmd(),
		a.newProfileRemoveCmd(),
	)
	return cmd
}

func (a *App) newProfileListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   i18n.T("プロファイルの一覧", "List the profiles"),
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := a.env.Store.Load()
			if err != nil {
				return err
			}
			if len(f.Profiles) == 0 {
				fmt.Fprintf(a.env.Out, i18n.T("プロファイルがありません（%s）\n", "No profiles yet (%s)\n"), a.env.Store.ConfigPath())
				fmt.Fprintln(a.env.Out, i18n.T(
					"mtb profile add <名前> --base-url <URL> で登録してください",
					"Register one with: mtb profile add <name> --base-url <URL>"))
				return nil
			}
			return a.writeProfileTable(a.env.Out, f)
		},
	}
}

// writeProfileTable は一覧を1つ書き出します。追加のときにも同じものを
// 見せるので、描き方を1か所に持ちます。
func (a *App) writeProfileTable(out io.Writer, f *config.File) error {
	creds, err := a.env.Store.LoadCredentials()
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "\tNAME\tENDPOINT\tSITE\tAUTH")
	for _, name := range f.Names() {
		p := f.Profiles[name]
		marker := " "
		if name == f.Current {
			marker = "*"
		}
		base, version := config.NormalizeBaseURL(p.BaseURL, p.APIVersion)
		auth := i18n.T("未サインイン", "signed out")
		if c, ok := creds[name]; ok && c != nil && (c.SessionID != "" || c.AccessToken != "") {
			auth = i18n.T("サインイン済み", "signed in")
			if c.Expired(a.env.now()) && c.SessionID == "" {
				auth = i18n.T("要サインイン", "sign-in required")
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s/%s\t%s\t%s\n", marker, name, base, version, dash(p.DefaultSiteID), auth)
	}
	return w.Flush()
}

func (a *App) newProfileAddCmd() *cobra.Command {
	var (
		username   string
		apiVersion string
		siteID     string
		adminURL   string
		use        bool
	)
	cmd := &cobra.Command{
		Use:   i18n.T("add <名前>", "add <name>"),
		Short: i18n.T("プロファイルを追加する", "Add a profile"),
		Long: i18n.T(
			"接続先を登録します。\n\n"+
				"対話可能な端末で --base-url を省略すると、管理画面の URL から順に案内します。\n"+
				"  1. 管理画面の URL（ブラウザのアドレスバーからそのまま貼り付けられます）\n"+
				"  2. MT に mtb Connect プラグイン（無料・MT 9 以上）が導入されていれば、管理画面で\n"+
				"     許可してサインインするか確認します。許可すると、Webサービスパスワードなしで\n"+
				"     サインインが完了し、Data API の URL もプラグインから取得します\n"+
				"     （プラグインに設定が無ければ管理画面の URL から推測します）\n"+
				"  3. mtb Connect が無い場合は、管理画面の URL から推測した Data API の URL を確認します\n"+
				"  4. Data API のバージョンを確認し、このサーバの最新のバージョンを使用します。\n"+
				"     接続できなければ、正しい URL の入力を求めます\n"+
				"  5. mtb Connect を使わなかった場合は、ユーザー名と Webサービスパスワードでサインインします\n\n"+
				"名前を省略すると、既存のプロファイルを一覧表示してから名前の入力を求めます。\n\n"+
				"フラグで指定する場合、--base-url は mt-data-api.cgi までの URL です。末尾に /v7 などの\n"+
				"バージョンが付いていれば、それを除いてそのバージョンを使用します。--api-version を省略すると、\n"+
				"サーバに v7 から v1 へ順に問い合わせ（GET /vN/endpoints。サインイン不要）、\n"+
				"対応している最新のバージョンを使用します。確認できなければ v7 で登録します\n"+
				"（MT 6.2 は v3。そのバージョンで使えない操作は、送信前に mtb が中止します）。\n"+
				"Data API のバージョンはプロファイルごとに決まり、コマンドごとに変える手段はありません。\n"+
				"対話できない環境で --admin-url だけを指定すると、Data API の URL は推測した値を使用します。\n"+
				"管理画面の URL は、mtb admin-url が操作したオブジェクトの管理画面を案内する際にも使用します。\n\n"+
				"--base-url / --client-id / --insecure は共通フラグです。\n\n"+
				"例: mtb profile add prod\n"+
				"    mtb profile add prod --base-url https://example.com/cgi-bin/mt/mt-data-api.cgi",
			"Register a server.\n\n"+
				"On a terminal without --base-url, you are guided from the admin screen URL:\n"+
				"  1. The admin screen URL (paste it from the browser's address bar)\n"+
				"  2. If the mtb Connect plugin (free, MT 9 or later) is installed, you are asked whether\n"+
				"     to sign in by approving in the admin screen. Approve and you are signed in without\n"+
				"     a Web Services Password, and the Data API URL comes from the plugin (guessed from\n"+
				"     the admin screen URL if the plugin has none set)\n"+
				"  3. Without mtb Connect, you confirm the Data API URL guessed from the admin screen URL\n"+
				"  4. The Data API version is checked and the newest the server supports is used;\n"+
				"     if it cannot connect, you are asked for the right URL\n"+
				"  6. Without mtb Connect, you sign in with your username and Web Services Password\n\n"+
				"Leave the name off and the existing profiles are listed before you are asked for one.\n\n"+
				"With flags, --base-url is the URL up to mt-data-api.cgi. A trailing version such as /v7\n"+
				"is stripped and that version is used. Without --api-version the server is asked from v7\n"+
				"down to v1 (GET /vN/endpoints, no sign-in needed) and the newest version it supports is\n"+
				"used; if it cannot be checked, v7 is registered (MT 6.2 speaks v3; mtb stops operations\n"+
				"the version lacks before sending them). The Data API version belongs to the profile and\n"+
				"cannot be changed per command. With only --admin-url where there is no terminal, the\n"+
				"guessed Data API URL is used. mtb admin-url also uses the admin screen URL to point at\n"+
				"the objects you worked on.\n\n"+
				"--base-url / --client-id / --insecure are the global flags.\n\n"+
				"Example: mtb profile add prod\n"+
				"         mtb profile add prod --base-url https://example.com/cgi-bin/mt/mt-data-api.cgi"),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := a.env.Store.Load()
			if err != nil {
				return err
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				if name, err = a.askProfileName(f); err != nil {
					return err
				}
			}
			if _, exists := f.Profiles[name]; exists {
				return fmt.Errorf(i18n.T(
					"プロファイル %q はすでにあります。変更は mtb profile set --profile %s を使ってください",
					"profile %q already exists; change it with mtb profile set --profile %s"), name, name)
			}
			draft := config.Profile{
				ClientID:           a.g.clientID,
				Username:           username,
				DefaultSiteID:      siteID,
				InsecureSkipVerify: a.g.insecure,
			}
			baseURL := a.g.baseURL
			adminURL = config.NormalizeAdminURL(adminURL)
			if baseURL == "" && a.env.Prompt != nil && a.env.Prompt.Interactive() {
				return a.profileAddGuided(cmd.Context(), f, name, adminURL, apiVersion, draft, use)
			}
			if baseURL == "" && adminURL != "" {
				// 対話できない場面で管理画面の URL だけ渡されたら、推測したものを使い、そう伝える
				if baseURL = config.GuessDataAPIURL(adminURL); baseURL != "" {
					fmt.Fprintf(a.env.Err, i18n.T(
						"Data API の URL は管理画面の URL から推測しました: %s（異なる場合は --base-url で指定してください）\n",
						"The Data API URL was guessed from the admin screen URL: %s (pass --base-url if it differs)\n"), baseURL)
				}
			}
			if baseURL == "" {
				return errors.New(i18n.T(
					"接続先の URL が必要です（--base-url でも指定できます）",
					"the connection URL is required (you can also pass --base-url)"))
			}
			base, version := config.NormalizeBaseURL(baseURL, apiVersion)
			if apiVersion == "" && !urlHasVersion(baseURL) {
				// バージョンを指定されていなければ、サーバに問い合わせて決めます。
				if version, err = a.decideVersion(cmd.Context(), base); err != nil {
					return err
				}
			}
			if config.VersionNumber(version) < 1 {
				return invalidVersion(version)
			}
			p := draft
			p.BaseURL, p.AdminURL, p.APIVersion = base, adminURL, version
			if err := a.saveNewProfile(f, name, &p, use); err != nil {
				return err
			}
			// 登録の次はサインイン、というのが普通の流れです。ここで
			// 「次は mtb auth login を実行してください」と突き放すと、
			// 入力し直しが1回増えるだけで誰も得をしません。
			return a.offerSignIn(cmd, name)
		},
	}
	f := cmd.Flags()
	f.StringVar(&apiVersion, "api-version", "", i18n.T("Data API のバージョン v1〜v7（省略するとサーバに問い合わせて決定。MT 6.2 は v3）", "Data API version v1 to v7 (leave it off to ask the server; MT 6.2 speaks v3)"))
	f.StringVar(&adminURL, "admin-url", "", i18n.T("管理画面の URL（例: "+adminURLExample+"。mtb admin-url が使用。--base-url を省略するとここから推測）", "admin screen URL (e.g. "+adminURLExample+"; used by mtb admin-url; without --base-url the Data API URL is guessed from it)"))
	f.StringVar(&username, "username", "", i18n.T("サインイン名（サインイン時の入力を省略するため）", "sign-in name (so you are not asked for it at sign-in)"))
	f.StringVar(&siteID, "site-id", "", i18n.T("既定のサイトID", "default site ID"))
	f.BoolVar(&use, "use", false, i18n.T("追加したプロファイルを既定にする", "make the new profile the default"))
	return cmd
}

func (a *App) newProfileSetCmd() *cobra.Command {
	var (
		username   string
		apiVersion string
		siteID     string
		adminURL   string
	)
	cmd := &cobra.Command{
		Use:   "set",
		Short: i18n.T("現在のプロファイルの設定を変更する", "Change the settings of the current profile"),
		Long: i18n.T(
			"--profile を付けなければ既定のプロファイルを変更します。\n"+
				"指定したフラグの項目だけを変更します。\n\n"+
				"--base-url / --client-id / --insecure は共通フラグを使います。\n"+
				"Data API のバージョンは --api-version で変更します（バージョンはプロファイルごとに保持します）。",
			"Without --profile this changes the default profile.\n"+
				"Only the flags you pass are rewritten.\n\n"+
				"--base-url / --client-id / --insecure are the global flags.\n"+
				"Change the Data API version with --api-version (only profiles carry it)."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.resolve()
			if err != nil {
				return err
			}
			if !r.FromFile {
				return errors.New(i18n.T(
					"設定ファイルにプロファイルがありません。mtb profile add で作成してください",
					"the configuration file has no profiles; create one with mtb profile add"))
			}
			if cmd.Flags().Changed("api-version") && config.VersionNumber(apiVersion) < 1 {
				return invalidVersion(apiVersion)
			}
			// 接続先を変えるなら、保存した認証情報は元の接続先のものとして記録しておく
			// （発行元の記録が無い古いファイルを、新しい URL に結び付けないため）。
			var cred *config.Credential
			if cmd.Flags().Changed("base-url") {
				if cred, err = a.env.Store.Credential(r.Name); err != nil {
					return err
				}
				if !cred.Empty() && cred.Origin == "" {
					cred.Origin = config.CanonicalBaseURL(r.ProfileBaseURL)
					if err := a.env.Store.PutCredential(r.Name, cred); err != nil {
						return err
					}
				}
			}
			changed := false
			err = a.updateProfile(r.Name, func(p *config.Profile) {
				if cmd.Flags().Changed("base-url") {
					p.BaseURL, p.APIVersion = config.NormalizeBaseURL(a.g.baseURL, p.APIVersion)
					changed = true
				}
				if cmd.Flags().Changed("api-version") {
					p.APIVersion = apiVersion
					changed = true
				}
				if cmd.Flags().Changed("client-id") {
					p.ClientID = a.g.clientID
					changed = true
				}
				if cmd.Flags().Changed("admin-url") {
					p.AdminURL = config.NormalizeAdminURL(adminURL)
					changed = true
				}
				if cmd.Flags().Changed("username") {
					p.Username = username
					changed = true
				}
				if cmd.Flags().Changed("site-id") {
					p.DefaultSiteID = siteID
					changed = true
				}
				if cmd.Flags().Changed("insecure") {
					p.InsecureSkipVerify = a.g.insecure
					changed = true
				}
			})
			if err != nil {
				return err
			}
			if !changed {
				return errors.New(i18n.T(
					"変更するフラグを指定してください（--site-id など）",
					"pass at least one flag to change (--site-id and so on)"))
			}
			fmt.Fprintf(a.env.Out, i18n.T("プロファイル %s を更新しました\n", "Updated profile %s\n"), r.Name)
			if !cred.Empty() && config.CanonicalBaseURL(cred.Origin) != config.CanonicalBaseURL(a.g.baseURL) {
				fmt.Fprintf(a.env.Err, i18n.T(
					"注意: 保存した認証情報は %s で発行したもので、新しい接続先には送信しません。mtb auth login でサインインし直してください\n",
					"note: the stored credentials were issued by %s and are not sent to the new server; sign in again with mtb auth login\n"),
					cred.Origin)
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&apiVersion, "api-version", "", i18n.T("Data API のバージョン v1〜v7（MT 6.2 は v3）", "Data API version v1 to v7 (MT 6.2 speaks v3)"))
	f.StringVar(&adminURL, "admin-url", "", i18n.T("管理画面の URL（例: "+adminURLExample+"。空にすると削除）", "admin screen URL (e.g. "+adminURLExample+"; empty to remove it)"))
	f.StringVar(&username, "username", "", i18n.T("サインイン名", "sign-in name"))
	f.StringVar(&siteID, "site-id", "", i18n.T("既定のサイトID", "default site ID"))
	return cmd
}

func (a *App) newProfileUseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   i18n.T("use <名前>", "use <name>"),
		Short: i18n.T("既定のプロファイルを切り替える", "Switch the default profile"),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := a.env.Store.Load()
			if err != nil {
				return err
			}
			if _, ok := f.Profiles[args[0]]; !ok {
				return fmt.Errorf(i18n.T("プロファイル %q がありません（%s）", "no such profile: %q (%s)"), args[0], joinNames(f.Names()))
			}
			f.Current = args[0]
			if err := a.env.Store.Save(f); err != nil {
				return err
			}
			fmt.Fprintf(a.env.Out, i18n.T("既定のプロファイルを %s にしました\n", "The default profile is now %s\n"), args[0])
			return nil
		},
	}
}

func (a *App) newProfileShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: i18n.T("現在使用される接続先の設定を表示する", "Show the resolved connection settings"),
		Long: i18n.T(
			"フラグ・環境変数・プロファイルを重ねた結果を表示します。\n"+
				"どのサーバに接続しようとしているのかを確認するときに使います。\n"+
				"カレントディレクトリの .env を読み込んだ場合は、そのパスも表示します。",
			"Show the result of layering flags, environment variables and the profile.\n"+
				"Use it when you have lost track of which server you are about to call.\n"+
				"If a .env in the current directory was read, its path is shown too."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.resolve()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(a.env.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintf(w, i18n.T("プロファイル\t%s\n", "Profile\t%s\n"), r.Name)
			fmt.Fprintf(w, i18n.T("ベースURL\t%s\n", "Base URL\t%s\n"), r.BaseURL)
			fmt.Fprintf(w, i18n.T("管理画面\t%s\n", "Admin screen\t%s\n"), describeAdminURL(r))
			fmt.Fprintf(w, i18n.T("APIバージョン\t%s\n", "API version\t%s\n"), config.DescribeVersion(r.APIVersion))
			fmt.Fprintf(w, i18n.T("クライアントID\t%s\n", "Client ID\t%s\n"), r.ClientID)
			fmt.Fprintf(w, i18n.T("既定サイトID\t%s\n", "Default site ID\t%s\n"), dash(r.SiteID))
			fmt.Fprintf(w, i18n.T("ユーザー名\t%s\n", "Username\t%s\n"), dash(r.Username))
			fmt.Fprintf(w, i18n.T("設定ファイル\t%s\n", "Configuration file\t%s\n"), a.env.Store.ConfigPath())
			fmt.Fprintf(w, i18n.T("認証情報\t%s\n", "Credentials\t%s\n"), a.env.Store.CredentialsPath())
			// .env は置いてあるだけで接続先を変えられるので、ここに出す。
			// 「どのサーバを叩こうとしているのか」を答えるのがこのコマンドの
			// 役目なのに、根拠のひとつが見えないのでは答えたことにならない。
			if a.env.DotEnvPath != "" {
				fmt.Fprintf(w, i18n.T("読み込んだ .env\t%s\n", "Loaded .env\t%s\n"), a.env.DotEnvPath)
			}
			return w.Flush()
		},
	}
}

func (a *App) newProfileRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     i18n.T("remove <名前>", "remove <name>"),
		Aliases: []string{"rm"},
		Short:   i18n.T("プロファイルとその認証情報を削除する", "Delete a profile and its credentials"),
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			f, err := a.env.Store.Load()
			if err != nil {
				return err
			}
			if _, ok := f.Profiles[name]; !ok {
				return fmt.Errorf(i18n.T("プロファイル %q がありません", "no such profile: %q"), name)
			}
			ok, err := a.confirm(fmt.Sprintf(i18n.T(
				"プロファイル %s と保存済みの認証情報を削除します。よろしいですか？",
				"This deletes profile %s and its stored credentials. Continue?"), name))
			if err != nil {
				return err
			}
			if !ok {
				return errAborted()
			}
			delete(f.Profiles, name)
			if f.Current == name {
				f.Current = ""
				if names := f.Names(); len(names) > 0 {
					f.Current = names[0]
				}
			}
			if err := a.env.Store.Save(f); err != nil {
				return err
			}
			if err := a.env.Store.DeleteCredential(name); err != nil {
				return err
			}
			fmt.Fprintf(a.env.Out, i18n.T("プロファイル %s を削除しました\n", "Deleted profile %s\n"), name)
			return nil
		},
	}
}

// updateProfile は1つのプロファイルを読み書きします。
func (a *App) updateProfile(name string, mutate func(*config.Profile)) error {
	f, err := a.env.Store.Load()
	if err != nil {
		return err
	}
	p, ok := f.Profiles[name]
	if !ok {
		return fmt.Errorf(i18n.T("プロファイル %q がありません", "no such profile: %q"), name)
	}
	mutate(p)
	return a.env.Store.Save(f)
}

// urlHasVersion は URL の末尾に /v3 のような版が付いているかです。
func urlHasVersion(u string) bool {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	i := strings.LastIndex(u, "/")
	return i >= 0 && config.VersionNumber(u[i+1:]) >= 1
}

// decideVersion は、バージョンを指定されずにプロファイルを追加するときのバージョンを決めます
// （URL をフラグで渡されたとき。対話で聞く流れは settleDataAPI）。
//
// サーバに v7 から v1 へ順に問い合わせ、通ったいちばん新しいバージョンを**聞かずに使います**。
// 古いバージョンをあえて使う理由はまず無いので、選ばせない（12-22 決定。必要なら
// mtb profile set --api-version か設定ファイルで変える）。**確認できなくても登録は止めません**
// ——手元からまだ届かないサーバを先に登録することもあるためです。その場合は
// v7 にして、あとで変更できることを伝えます。
func (a *App) decideVersion(ctx context.Context, base string) (string, error) {
	top, err := a.probeVersion(ctx, base)
	if err != nil {
		fmt.Fprintf(a.env.Err, i18n.T(
			"Data API のバージョンを確認できませんでした: %v\n%s として登録します。あとで mtb profile set --api-version で変更できます\n",
			"Could not check the Data API version: %v\nRegistering it as %s; change it later with mtb profile set --api-version\n"),
			err, config.DefaultAPIVersion)
	}
	return fmt.Sprintf("v%d", top), nil
}

// probeVersion はサーバが使える Data API のいちばん新しいバージョンを調べます。
// 調べられなければ既定（v7）とエラーを返します。
func (a *App) probeVersion(ctx context.Context, base string) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	latest := config.VersionNumber(config.DefaultAPIVersion)
	probe := &api.Client{
		BaseURL:   base,
		ClientID:  firstNonEmptyString(a.g.clientID, config.DefaultClientID),
		HTTP:      a.env.NewDoer(a.g.insecure, a.g.timeout),
		Now:       a.env.now,
		UserAgent: "mtb/" + Version,
	}
	if a.g.verbose {
		probe.Trace = a.env.Err
	}
	fmt.Fprintln(a.env.Err, i18n.T("Data API のバージョンを確認しています…", "Checking which Data API versions the server supports..."))
	detected, err := probe.DetectVersion(ctx, latest)
	if err != nil {
		return latest, err
	}
	fmt.Fprintf(a.env.Err, i18n.T("このサーバは Data API %sまで対応しています。このバージョンを使用します\n", "This server supports Data API up to %s; using that version\n"),
		config.DescribeVersion(fmt.Sprintf("v%d", detected)))
	return detected, nil
}

// settleDataAPI は対話で Data API の URL とバージョンを決めます。
//
// 先にバージョンを確認し、**接続できなければ URL の訂正を求めます。** 誤った URL のまま登録すると、
// 症状は以後のすべてのコマンドの 404 になり、原因が分かりにくいためです。
// まだ届かないサーバを先に登録したいこともあるので、URL を変えずに Enter を押せば、
// 確認しないまま既定のバージョンで登録します。
func (a *App) settleDataAPI(ctx context.Context, raw, apiVersion string) (string, string, error) {
	for {
		base, version := config.NormalizeBaseURL(raw, apiVersion)
		if apiVersion != "" || urlHasVersion(raw) {
			return base, version, nil
		}
		top, err := a.probeVersion(ctx, base)
		if err == nil {
			return base, fmt.Sprintf("v%d", top), nil
		}
		fmt.Fprintf(a.env.Err, i18n.T(
			"Data API に接続できませんでした: %v\n",
			"Could not connect to the Data API: %v\n"), err)
		next, err := a.env.Prompt.Line(i18n.T(
			"正しい Data API の URL（変更せずに Enter を押すと、確認せずに "+config.DefaultAPIVersion+" で登録します）",
			"Correct Data API URL (press Enter without changing it to register it unchecked as "+config.DefaultAPIVersion+")"), raw)
		if err != nil {
			return "", "", err
		}
		next = strings.TrimSpace(next)
		if next == "" || config.CanonicalBaseURL(next) == config.CanonicalBaseURL(raw) {
			fmt.Fprintf(a.env.Err, i18n.T(
				"確認せずに %s で登録します。あとで mtb profile set --base-url・--api-version で変更できます\n",
				"Registering it unchecked as %s; change it later with mtb profile set --base-url / --api-version\n"),
				config.DefaultAPIVersion)
			return base, config.DefaultAPIVersion, nil
		}
		raw = next
	}
}

// profileAddGuided は対話でプロファイルを追加します（--base-url を渡されなかったとき）。
//
// 利用者が知っているのはブラウザで開いている管理画面の URL なので、そこから始めます。
//
//  1. 管理画面の URL を聞く
//  2. mtb Connect があれば、管理画面で許可してサインインするか聞く
//     → 許可を受ける。Data API の URL はプラグインが教える（設定が無ければ推測）
//  3. 無ければ（断られたら）Data API の URL を推測して聞く
//  4. どちらも、Data API のバージョンを確認して最新を使う（選ばせない）。接続できなければ URL の訂正を求める
//  5. 登録し、mtb Connect ならセッションを保存、そうでなければユーザー名と Webサービスパスワードを聞く
func (a *App) profileAddGuided(ctx context.Context, f *config.File, name, adminURL, apiVersion string, draft config.Profile, use bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var err error
	if adminURL == "" {
		adminURL, err = a.env.Prompt.Line(i18n.T(
			"管理画面の URL（例: "+adminURLExample+"。不明な場合は空欄のまま Enter）",
			"Admin screen URL (e.g. "+adminURLExample+"; leave it empty if you do not know it)"), "")
		if err != nil {
			return err
		}
		adminURL = config.NormalizeAdminURL(adminURL)
	}
	dataURL := ""
	if config.IsDataAPIURL(adminURL) {
		// Data API の URL が入力された。それを使い、管理画面の URL は推測する
		fmt.Fprintln(a.env.Err, i18n.T(
			"入力された URL は Data API の URL と判断しました。そのまま使用し、管理画面の URL は推測します",
			"That looks like the Data API URL; it is used as is and the admin screen URL is guessed"))
		dataURL, adminURL = adminURL, config.GuessAdminURL(adminURL)
	}

	var res *api.ConnectResult
	if adminURL != "" && dataURL == "" {
		conn := a.newConnector(adminURL, a.g.insecure)
		info, ierr := conn.Info(ctx)
		switch {
		case ierr == nil:
			ok, err := a.env.Prompt.Confirm(i18n.T(
				"この MT には mtb Connect が導入されています。管理画面で許可してサインインしますか？（Webサービスパスワードは不要です）",
				"This Movable Type has mtb Connect. Sign in by approving in the admin screen? (no Web Services Password needed)"), true)
			if err != nil {
				return err
			}
			if ok {
				if res, err = a.connectAuthorize(ctx, name, conn, info, connectOptions{}); err != nil {
					return err
				}
			}
		case !errors.Is(ierr, api.ErrConnectUnavailable):
			fmt.Fprintf(a.env.Err, i18n.T("管理画面に接続できませんでした: %v\n", "Could not reach the admin screen: %v\n"), ierr)
		}
	}

	switch {
	case dataURL != "":
	case res != nil && res.DataAPIURL != "" && sameOriginURL(adminURL, res.DataAPIURL):
		dataURL = res.DataAPIURL
		fmt.Fprintf(a.env.Err, i18n.T("Data API の URL: %s（mtb Connect から取得）\n", "Data API URL: %s (from mtb Connect)\n"), dataURL)
	case res != nil && res.DataAPIURL != "":
		// 管理画面と別のホスト（または https から http）を指している。そのまま採ると、以後のトークンが
		// その先へ送られる（プラグインの設定を書き換えられた MT なら攻撃者のホスト）。自動では採らず、
		// 推測した URL を既定値にして聞く
		fmt.Fprintf(a.env.Err, i18n.T(
			"注意: mtb Connect に設定された Data API の URL（%s）は、管理画面と別のホストまたはプロトコルを指しているため、自動では使用しません。正しい場合は入力してください\n",
			"Note: the Data API URL set in mtb Connect (%s) points at another host or protocol than the admin screen, so it is not used automatically. Enter it if it is correct\n"),
			printable(res.DataAPIURL))
		if dataURL, err = a.env.Prompt.Line(i18n.T("Data API の URL", "Data API URL"), config.GuessDataAPIURL(adminURL)); err != nil {
			return err
		}
	case res != nil && config.GuessDataAPIURL(adminURL) != "":
		dataURL = config.GuessDataAPIURL(adminURL)
		fmt.Fprintf(a.env.Err, i18n.T("Data API の URL: %s（管理画面の URL から推測）\n", "Data API URL: %s (guessed from the admin screen URL)\n"), dataURL)
	default:
		guess := config.GuessDataAPIURL(adminURL)
		label := i18n.T("Data API の URL（例: "+baseURLExample+"）", "Data API URL (e.g. "+baseURLExample+")")
		if guess != "" {
			label = i18n.T("Data API の URL（管理画面の URL から推測。異なる場合は修正してください）",
				"Data API URL (guessed from the admin screen URL; correct it if it differs)")
		}
		if dataURL, err = a.env.Prompt.Line(label, guess); err != nil {
			return err
		}
	}
	if strings.TrimSpace(dataURL) == "" {
		return errors.New(i18n.T(
			"Data API の URL が必要です（--base-url でも指定できます）",
			"the Data API URL is required (you can also pass --base-url)"))
	}

	base, version, err := a.settleDataAPI(ctx, dataURL, apiVersion)
	if err != nil {
		return err
	}
	if config.VersionNumber(version) < 1 {
		return invalidVersion(version)
	}
	p := draft
	p.BaseURL, p.AdminURL, p.APIVersion = base, adminURL, version
	if res != nil && res.Credential.Username != "" {
		p.Username = res.Credential.Username
	}
	if err := a.saveNewProfile(f, name, &p, use); err != nil {
		return err
	}

	a.g.profile = name
	a.resolved = nil
	if res == nil {
		return a.signIn(signInOptions{skipConnect: true})
	}
	r, err := a.resolve()
	if err != nil {
		return err
	}
	conn := a.newConnector(adminURL, a.g.insecure)
	return a.connectSave(r, conn, res)
}

// saveNewProfile はプロファイルを登録して、登録した内容を表示します。
func (a *App) saveNewProfile(f *config.File, name string, p *config.Profile, use bool) error {
	f.Profiles[name] = p
	if use || f.Current == "" {
		f.Current = name
	}
	if err := a.env.Store.Save(f); err != nil {
		return err
	}
	fmt.Fprintf(a.env.Out, i18n.T("プロファイル %s を追加しました（%s/%s）\n", "Added profile %s (%s/%s)\n"), name, p.BaseURL, p.APIVersion)
	if p.AdminURL != "" {
		fmt.Fprintf(a.env.Out, i18n.T("管理画面: %s\n", "Admin screen: %s\n"), p.AdminURL)
	}
	if f.Current == name {
		fmt.Fprintln(a.env.Out, i18n.T("既定のプロファイルに設定しました", "Made it the default profile"))
	}
	return nil
}

// offerSignIn は追加したプロファイルで、そのままサインインするか聞きます。
//
// **対話できない場面では聞きません。** エージェントや CI では黙って止まる
// のが一番たちが悪いので、次にやることだけ伝えて終わります。
func (a *App) offerSignIn(cmd *cobra.Command, name string) error {
	if a.env.Prompt == nil || !a.env.Prompt.Interactive() {
		fmt.Fprintln(a.env.Out, i18n.T("次の手順: mtb auth login --profile ", "Next: mtb auth login --profile ")+name)
		return nil
	}
	ok, err := a.env.Prompt.Confirm(i18n.T(
		"このままサインインしますか？", "Sign in now?"), true)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Fprintln(a.env.Out, i18n.T("次の手順: mtb auth login --profile ", "Next: mtb auth login --profile ")+name)
		return nil
	}
	// 追加したプロファイルを相手にします。--profile が付いていても、
	// いま作ったものにサインインするのが意図のはずです。
	a.g.profile = name
	a.resolved = nil
	return a.signIn(signInOptions{})
}

// askProfileName は名前を省いたときに聞きます。
//
// 先に既存の一覧を見せるのは、名前を思いつくためだけではありません。
// 「もう prod がある」「いま向いているのは stg だ」が同時に分かるので、
// 同じサーバを二重に登録したり、本番に向いたまま作業を続けたりしにくくなります。
func (a *App) askProfileName(f *config.File) (string, error) {
	if len(f.Profiles) > 0 {
		fmt.Fprintln(a.env.Out, i18n.T("既存のプロファイル:", "Profiles you already have:"))
		if err := a.writeProfileTable(a.env.Out, f); err != nil {
			return "", err
		}
		fmt.Fprintln(a.env.Out)
	}
	if a.env.Prompt == nil || !a.env.Prompt.Interactive() {
		return "", errors.New(i18n.T(
			"プロファイル名が必要です（例: mtb profile add prod）",
			"a profile name is required (for example: mtb profile add prod)"))
	}
	name, err := a.env.Prompt.Line(i18n.T(
		"プロファイル名（例: prod）",
		"Profile name (e.g. prod)"), "")
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", errors.New(i18n.T("プロファイル名が必要です", "a profile name is required"))
	}
	return name, nil
}

// describeAdminURL は管理画面の URL を表示用にします。登録が無ければ推測を添えます。
func describeAdminURL(r *config.Resolved) string {
	if r.AdminURL != "" {
		return r.AdminURL
	}
	if g := config.GuessAdminURL(r.BaseURL); g != "" {
		return fmt.Sprintf(i18n.T("-（未登録。推測: %s）", "- (not registered; guessed: %s)"), g)
	}
	return "-"
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func joinNames(names []string) string {
	if len(names) == 0 {
		return i18n.T("登録なし", "none registered")
	}
	sort.Strings(names)
	out := i18n.T("登録済み: ", "registered: ")
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

func invalidVersion(v string) error {
	return usagef(i18n.T(
		"Data API のバージョン %q は使用できません（v1〜v7 の形式で指定してください）",
		"Data API version %q is not valid (give it as v1 to v7)"), v)
}

// sameOriginURL は2つの URL のスキーム・ホスト・ポートが同じかです。b は制御文字を含まない http(s) の URL に限ります。
func sameOriginURL(a, b string) bool {
	if printable(b) != b {
		return false
	}
	ua, err := url.Parse(strings.TrimSpace(a))
	if err != nil {
		return false
	}
	ub, err := url.Parse(strings.TrimSpace(b))
	if err != nil || (ub.Scheme != "http" && ub.Scheme != "https") {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

// printable はサーバーから受け取った文字列から制御文字を取り除きます（端末の制御を流し込ませない）。
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}
