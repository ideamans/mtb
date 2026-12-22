package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ideamans/mtb/internal/config"
	"github.com/ideamans/mtb/internal/i18n"
)

// newAuthCmd は認証まわりのコマンドです。
//
// 「気軽に」の中身は3つです。login は足りないものだけを聞く、パスワードは
// 保存せずセッションIDだけを持つ、アクセストークンは失効したら黙って
// 取り直す。日常の操作で auth を意識しなくて済むのが目標です。
func (a *App) newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: i18n.T("認証（サインイン・状態確認・サインアウト）", "Authentication (sign in, status, sign out)"),
	}
	cmd.AddCommand(a.newAuthLoginCmd(), a.newAuthStatusCmd(), a.newAuthRefreshCmd(), a.newAuthLogoutCmd())
	return cmd
}

func (a *App) newAuthLoginCmd() *cobra.Command {
	var (
		username      string
		password      string
		passwordStdin bool
		noRemember    bool
		connect       connectOptions
	)
	cmd := &cobra.Command{
		Use:   "login",
		Short: i18n.T("ユーザー名とパスワードでサインインする", "Sign in with a username and password"),
		Long: i18n.T(
			"ユーザー名とパスワードで認証し、セッションIDとアクセストークンを保存します。\n\n"+
				"パスワードは MT の「Webサービスパスワード」です。サインイン用の\n"+
				"パスワードとは異なり、MT のユーザー情報の編集画面で発行します（MT 9 では\n"+
				"発行時にしか表示されません。不明になった場合は削除して再発行してください）。\n"+
				"ただし Data API v1・v2 ではサインイン用のパスワードを使用します。\n\n"+
				"パスワードは保存しません。保存するのはセッションIDとアクセストークンで、\n"+
				"アクセストークンの有効期限が切れると、セッションIDから自動で再取得します。\n\n"+
				"MT に mtb Connect プラグイン（無料・MT 9 以上）が導入されていれば、Webサービスパスワードは\n"+
				"不要です。ユーザー名もパスワードも指定せずに実行すると、ブラウザで MT の管理画面が\n"+
				"開くので、サインインして [許可する] をクリックするとサインインが完了します。\n"+
				"SSH 接続先・GUI の無いサーバ・端末の無い環境（エージェント）では URL を表示し、許可の\n"+
				"あと画面に表示される接続コード（mtbc-…）を貼り付けます（--no-browser）。端末が無い場合は URL を\n"+
				"表示して終了する（終了コード 2）ので、コードを受け取ってから --code で引き換えます。\n\n"+
				"  mtb auth login --profile prod --no-browser\n"+
				"  mtb auth login --profile prod --code mtbc-…\n\n"+
				"対話できない環境では --username と --password-stdin を使ってください。\n\n"+
				"  pass show mt/prod | mtb auth login --username alice --password-stdin\n\n"+
				"パスワードの指定方法は3つあります。--password-stdin はどこにも残りません。\n"+
				"MTB_PASSWORD は同じホストの他のプロセスから見えます。--password は\n"+
				"プロセス一覧に残るため、ほかに方法が無い場合にだけ使用してください。",
			"Authenticate with a username and password, then store the session ID and access token.\n\n"+
				"The password is the MT Web Services Password. It is separate from the\n"+
				"password you sign in to MT with, and is issued on your user profile screen\n"+
				"in MT (MT 9 shows it only once, when issued; if it is lost, delete it and\n"+
				"issue a new one). Data API v1 and v2, however, take the\n"+
				"sign-in password.\n\n"+
				"The password itself is never stored. What is stored is the session ID and\n"+
				"the access token; when the access token expires it is renewed automatically\n"+
				"from the session ID.\n\n"+
				"If the mtb Connect plugin (free, MT 9 or later) is on the Movable Type, no Web\n"+
				"Services Password is needed. Run this without a username or password and the\n"+
				"admin screen opens in your browser: sign in and press Approve, and you are signed in.\n"+
				"Over SSH, on a server without a display, or without a terminal (agents), the URL is\n"+
				"printed and you paste the connection code (mtbc-...) the page shows after you\n"+
				"approve (--no-browser). Without a terminal it stops after printing the URL (exit\n"+
				"code 2); take the code and redeem it with --code.\n\n"+
				"  mtb auth login --profile prod --no-browser\n"+
				"  mtb auth login --profile prod --code mtbc-...\n\n"+
				"Where there is no terminal to prompt on, use --username with --password-stdin.\n\n"+
				"  pass show mt/prod | mtb auth login --username alice --password-stdin\n\n"+
				"There are three ways to hand over the password. --password-stdin leaves no\n"+
				"trace. MTB_PASSWORD is visible to other processes on the same host.\n"+
				"--password shows up in the process list, so keep it for when nothing else works."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.signIn(signInOptions{
				username:      username,
				password:      password,
				passwordStdin: passwordStdin,
				noRemember:    noRemember,
				connect:       connect,
			})
		},
	}
	cmd.Flags().StringVar(&username, "username", "", i18n.T("サインイン名", "sign-in name"))
	cmd.Flags().StringVar(&password, "password", "", i18n.T("Webサービスパスワード（v1・v2 ではサインインのパスワード。プロセス一覧に残ります。--password-stdin を推奨）", "Web Services Password (the sign-in password on v1 and v2; this stays in the process list; prefer --password-stdin)"))
	cmd.Flags().BoolVar(&passwordStdin, "password-stdin", false, i18n.T("Webサービスパスワード（v1・v2 ではサインインのパスワード）を標準入力から読み込む", "read the Web Services Password (the sign-in password on v1 and v2) from standard input"))
	cmd.Flags().BoolVar(&connect.browser, "browser", false, i18n.T(
		"MT の管理画面をブラウザで開き、[許可する] でサインインする（mtb Connect プラグインが必要）",
		"open the admin screen in a browser and sign in by pressing Approve (needs the mtb Connect plugin)"))
	cmd.Flags().BoolVar(&connect.noBrowser, "no-browser", false, i18n.T(
		"管理画面で許可するための URL を表示し、許可後に表示される接続コードを貼り付ける（SSH 接続先・エージェント向け。mtb Connect プラグインが必要）",
		"print the URL to approve in the admin screen, then paste the connection code it shows (over SSH, agents; needs the mtb Connect plugin)"))
	cmd.Flags().StringVar(&connect.code, "code", "", i18n.T(
		"--no-browser で開始した接続を、画面に表示された接続コード（mtbc-…）で完了する",
		"finish a connection started with --no-browser, with the connection code (mtbc-...) the page showed"))
	cmd.Flags().StringVar(&connect.callbackURL, "callback-url", "", i18n.T(
		"許可の結果を受け取る Web サービスの URL（mtb studio などの連携用。mtb Connect の設定で許可された URL に限る）。許可の URL と確認コードを JSON で出力して終了し、戻り先が受け取った接続コードで --code を実行して完了する。--state が必要",
		"URL of the web service that receives the result of the approval (for integrations such as mtb studio; only URLs allowed in the mtb Connect settings). Prints the approval URL and confirmation code as JSON and exits; finish with --code using the code the callback received. Needs --state"))
	cmd.Flags().StringVar(&connect.state, "state", "", i18n.T(
		"--callback-url に付けて返される値（16〜200文字の英数字と ._~-）。戻り先は、接続を始めたブラウザのものかをこの値で確かめる",
		"value returned to --callback-url (16 to 200 letters, digits or ._~-); the callback checks with it that the browser is the one that started the connection"))
	cmd.Flags().BoolVar(&noRemember, "no-remember", false, i18n.T("永続セッションを作らない（再サインインが頻繁になります）", "do not create a persistent session (you will sign in more often)"))
	return cmd
}

// signInOptions は mtb auth login の入力です。
type signInOptions struct {
	username      string
	password      string
	passwordStdin bool
	noRemember    bool
	connect       connectOptions
	// skipConnect は mtb Connect を確かめない（mtb profile add で、もう確かめたか断られたとき）
	skipConnect bool
}

// signIn はサインインの本体です。**mtb profile add からも呼びます**——
// 接続先を登録した直後にサインインするのが普通の流れで、そこで
// 「次は mtb auth login を実行してください」と突き放す理由がありません。
func (a *App) signIn(opts signInOptions) error {
	username, password := opts.username, opts.password
	r, err := a.resolve()
	if err != nil {
		return err
	}

	// 管理画面で許可する（mtb Connect）。フラグで頼まれたとき、またはユーザー名もパスワードも
	// 渡されていない（聞くしかない）ときに、MT にプラグインがあれば使う
	if opts.connect.requested() {
		if opts.username != "" || opts.password != "" || opts.passwordStdin {
			return usagef("%s", i18n.T(
				"--browser・--no-browser・--code は、--username・--password・--password-stdin と同時に指定できません",
				"--browser, --no-browser and --code cannot be used with --username, --password or --password-stdin"))
		}
		if opts.connect.callbackURL != "" || opts.connect.state != "" {
			if opts.connect.callbackURL == "" || !connectStateRE.MatchString(opts.connect.state) {
				return usagef("%s", i18n.T(
					"--callback-url と --state（16〜200文字の英数字と ._~-）は組みで指定してください",
					"--callback-url and --state (16 to 200 letters, digits or ._~-) go together"))
			}
			if err := checkCallbackURL(opts.connect.callbackURL); err != nil {
				return err
			}
			if opts.connect.browser || opts.connect.noBrowser || opts.connect.code != "" {
				return usagef("%s", i18n.T(
					"--callback-url は --browser・--no-browser・--code と同時に指定できません",
					"--callback-url cannot be used with --browser, --no-browser or --code"))
			}
		}
		if opts.connect.browser && opts.connect.noBrowser {
			return usagef("%s", i18n.T("--browser と --no-browser は同時に指定できません", "--browser and --no-browser cannot be used together"))
		}
		return a.connectSignIn(context.Background(), r, opts.connect, nil, nil)
	}
	if !opts.skipConnect && opts.username == "" && password == "" && !opts.passwordStdin && a.env.Store.Env("MTB_PASSWORD") == "" &&
		!config.UsesSignInPassword(r.APIVersion) && a.env.Store.Env("MTB_ACCESS_TOKEN") == "" {
		if adminURL, _ := connectAdminURL(r); adminURL != "" {
			conn := a.newConnector(adminURL, r.Insecure)
			if info, ierr := conn.Info(context.Background()); ierr == nil {
				fmt.Fprintln(a.env.Err, i18n.T(
					"この MT には mtb Connect が導入されているため、管理画面で許可してサインインします（Webサービスパスワードを使う場合は --username と --password-stdin を指定してください）。",
					"This Movable Type has mtb Connect, so you sign in by approving in the admin screen (to use the Web Services Password instead, pass --username and --password-stdin)."))
				return a.connectSignIn(context.Background(), r, opts.connect, conn, info)
			}
		}
	}

	if username == "" {
		username = r.Username
	}
	if username == "" && a.env.Prompt != nil && a.env.Prompt.Interactive() {
		username, err = a.env.Prompt.Line(i18n.T("ユーザー名", "Username"), "")
		if err != nil {
			return err
		}
	}
	if username == "" {
		return errors.New(i18n.T(
			"ユーザー名が必要です。--username で指定してください",
			"a username is required; pass it with --username"))
	}

	if opts.passwordStdin {
		if password != "" {
			return usagef("%s", i18n.T(
				"--password と --password-stdin は同時に指定できません",
				"--password and --password-stdin cannot be used together"))
		}
		if password, err = a.readPasswordFromStdin(); err != nil {
			return err
		}
	}
	if password == "" {
		password = a.env.Store.Env("MTB_PASSWORD")
	}
	if password == "" && a.env.Prompt != nil && a.env.Prompt.Interactive() {
		label := i18n.T("Webサービスパスワード", "Web Services Password")
		if config.UsesSignInPassword(r.APIVersion) {
			label = i18n.T("パスワード（サインイン用）", "Password (the one you sign in with)")
		}
		password, err = a.env.Prompt.Secret(label)
		if err != nil {
			return err
		}
	}
	if password == "" {
		return errors.New(i18n.T(
			"パスワードが必要です。--password-stdin か MTB_PASSWORD で指定してください",
			"a password is required; pass it with --password-stdin or via MTB_PASSWORD"))
	}

	client, err := a.client()
	if err != nil {
		return err
	}
	cred, err := client.Login(context.Background(), username, password, !opts.noRemember)
	if err != nil {
		return err
	}

	// 次回の入力を省けるように、ユーザー名だけプロファイルに控えます。
	if r.FromFile && r.Username != username {
		if err := a.updateProfile(r.Name, func(p *config.Profile) { p.Username = username }); err != nil {
			return err
		}
	}

	fmt.Fprintf(a.env.Out, i18n.T(
		"%s にサインインしました（プロファイル %s / ユーザー %s）\n",
		"Signed in to %s (profile %s, user %s)\n"),
		client.Endpoint(), r.Name, username)
	a.printExpiry(cred)
	return nil
}

// readPasswordFromStdin は標準入力からパスワードを読みます。
//
// 末尾の改行だけを落とします。`echo pw |` は改行を付けますが、
// パスワードの先頭や途中の空白は落としません（消してよいものか
// こちらでは判断できないため）。
func (a *App) readPasswordFromStdin() (string, error) {
	if a.env.In == nil {
		return "", errors.New(i18n.T("標準入力を読み込めません", "cannot read standard input"))
	}
	buf, err := io.ReadAll(a.env.In)
	if err != nil {
		return "", err
	}
	password := strings.TrimRight(string(buf), "\r\n")
	if password == "" {
		return "", errors.New(i18n.T(
			"標準入力が空です",
			"standard input was empty"))
	}
	return password, nil
}

func (a *App) newAuthStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: i18n.T("現在の接続先と認証状態を表示する", "Show the current server and authentication state"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.resolve()
			if err != nil {
				return err
			}
			fmt.Fprintf(a.env.Out, i18n.T("プロファイル: %s\n", "Profile: %s\n"), r.Name)
			fmt.Fprintf(a.env.Out, i18n.T("エンドポイント: %s/%s\n", "Endpoint: %s/%s\n"), r.BaseURL, r.APIVersion)
			if r.SiteID != "" {
				fmt.Fprintf(a.env.Out, i18n.T("既定サイトID: %s\n", "Default site ID: %s\n"), r.SiteID)
			}
			if token := a.env.Store.Env("MTB_ACCESS_TOKEN"); token != "" {
				fmt.Fprintln(a.env.Out, i18n.T(
					"認証: MTB_ACCESS_TOKEN（設定ファイルは使いません）",
					"Authentication: MTB_ACCESS_TOKEN (the configuration file is not used)"))
				return nil
			}
			cred, err := a.env.Store.Credential(r.Name)
			if err != nil {
				return err
			}
			if cred.SessionID == "" && cred.AccessToken == "" {
				fmt.Fprintln(a.env.Out, i18n.T(
					"認証: 未サインイン（mtb auth login）",
					"Authentication: not signed in (mtb auth login)"))
				return nil
			}
			if cred.Username != "" {
				fmt.Fprintf(a.env.Out, i18n.T("ユーザー: %s\n", "User: %s\n"), cred.Username)
			}
			fmt.Fprintf(a.env.Out, i18n.T("セッション: %s\n", "Session: %s\n"), presence(cred.SessionID != ""))
			a.printExpiry(cred)
			// 発行元（記録が無い古いファイルはプロファイルの URL とみなす。書き戻しは送るときにする）
			origin := cred.Origin
			if origin == "" && r.FromFile {
				origin = r.ProfileBaseURL
			}
			if origin != "" {
				fmt.Fprintf(a.env.Out, i18n.T("発行元: %s\n", "Issued by: %s\n"), config.CanonicalBaseURL(origin))
			}
			if origin == "" || config.CanonicalBaseURL(origin) != config.CanonicalBaseURL(r.BaseURL) {
				fmt.Fprintln(a.env.Out, i18n.T(
					"注意: この認証情報は発行元が異なるため、現在の接続先には送信しません。この接続先で mtb auth login を実行してください",
					"note: these credentials are not sent to the current server (issued by another one); sign in for this server with mtb auth login"))
			}
			return nil
		},
	}
}

func (a *App) newAuthRefreshCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "refresh",
		Short: i18n.T("アクセストークンを再取得する", "Renew the access token"),
		Long: i18n.T(
			"セッションIDから新しいアクセストークンを取得します。\n"+
				"通常は失効時に自動で行われるため、明示的に実行する必要はありません。",
			"Obtain a new access token from the session ID.\n"+
				"This normally happens automatically on expiry, so you rarely need to run it."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client()
			if err != nil {
				return err
			}
			cred, err := client.Refresh(context.Background())
			if err != nil {
				return err
			}
			fmt.Fprintln(a.env.Out, i18n.T("アクセストークンを更新しました", "Renewed the access token"))
			a.printExpiry(cred)
			return nil
		},
	}
}

func (a *App) newAuthLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: i18n.T("サインアウトしてセッションを無効にする", "Sign out and invalidate the session"),
		Long: i18n.T(
			"MT 側のセッションを無効にし、保存済みの認証情報を削除します。\n"+
				"同じセッションから発行された他のアクセストークンもまとめて無効になります。",
			"Invalidate the session on the MT side and delete the stored credentials.\n"+
				"Every other access token issued from the same session is invalidated too."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := a.resolve()
			if err != nil {
				return err
			}
			client, err := a.client()
			if err != nil {
				return err
			}
			if err := client.Logout(context.Background()); err != nil {
				return err
			}
			if err := a.env.Store.DeleteCredential(r.Name); err != nil {
				return err
			}
			fmt.Fprintf(a.env.Out, i18n.T("プロファイル %s からサインアウトしました\n", "Signed out of profile %s\n"), r.Name)
			return nil
		},
	}
}

func (a *App) printExpiry(cred *config.Credential) {
	if cred == nil || cred.AccessToken == "" {
		return
	}
	if cred.ExpiresAt == 0 {
		fmt.Fprintln(a.env.Out, i18n.T(
			"アクセストークン: あり（失効時刻は不明）",
			"Access token: present (expiry unknown)"))
		return
	}
	if cred.SessionID != "" {
		// 1時間で切れるのはアクセストークンだけで、セッションから自動で再取得する。期限の時刻を見せると、
		// 1時間後にサインインし直すものと受け取られる（実際にそう読まれた）ので、時刻は出さない
		fmt.Fprintln(a.env.Out, i18n.T(
			"サインインの状態: 有効（アクセストークンはセッションから自動で再取得するため、サインインし直す必要はありません）",
			"Sign-in: active (the access token is renewed from the session automatically, so there is no need to sign in again)"))
		return
	}
	left := cred.ExpiresIn(a.env.now())
	until := time.Unix(cred.ExpiresAt, 0).Format(time.RFC3339)
	fmt.Fprintf(a.env.Out, i18n.T(
		"アクセストークン: %s まで有効（残り %s。期限が切れたら mtb auth login で再度サインインしてください）\n",
		"Access token: valid until %s (%s left; when it expires, sign in again with mtb auth login)\n"),
		until, left.Round(time.Second))
}

func presence(ok bool) string {
	if ok {
		return i18n.T("あり", "yes")
	}
	return i18n.T("なし", "no")
}
