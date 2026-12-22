package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ideamans/mtb/internal/extension"
	"github.com/ideamans/mtb/internal/i18n"
	"github.com/ideamans/mtb/internal/license"
)

// 拡張の contributes（本体が決めた口への宣言の差し込み）。
//
//	commands  本体の手書きコマンドへの別名（mtb pro activate → mtb license activate）。行き先は
//	          extension.AliasTargets に絞る（拡張が DELETE などに別名を付けて取り違えを誘えないように）
//	about     mtb version に出す1行
//
// コードは走らない。拡張に処理を持たせるのは、要るものが出たときに WebAssembly で足す（harness の plans/ の 2章）。

// aliasTarget は別名の行き先のコマンドを新しく作ります（別名ごとに別の実体。フラグの状態を分けるため）。
func (a *App) aliasTarget(run []string) *cobra.Command {
	switch strings.Join(run, " ") {
	case "license activate":
		return a.newLicenseActivateCmd()
	case "license status":
		return a.newLicenseStatusCmd()
	case "license deactivate":
		return a.newLicenseDeactivateCmd()
	}
	return nil
}

// checkAliases は別名が既存のコマンドとぶつからないかです。
func (a *App) checkAliases(e *extension.Extension, ours func(*cobra.Command) bool, declared map[string]bool) error {
	if e.Contributes == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, al := range e.Contributes.Commands {
		key := strings.Join(al.Command, " ")
		if seen[key] || declared[key] {
			return fmt.Errorf(i18n.T("拡張 %s に %s が2回あります", "extension %s defines %s twice"), e.Name, key)
		}
		seen[key] = true
		if c := findCommand(a.root, al.Command); c != nil && !ours(c) {
			return &extensionConflict{ext: e.Name, path: key, with: c.CommandPath()}
		}
		// 途中のグループが本体の実行できるコマンドなら、その下には足せない
		for i := 1; i < len(al.Command); i++ {
			if c := findCommand(a.root, al.Command[:i]); c != nil && c.Runnable() && !ours(c) {
				return &extensionConflict{ext: e.Name, path: key, with: c.CommandPath()}
			}
		}
		if a.aliasTarget(al.Run) == nil {
			return fmt.Errorf(i18n.T("拡張 %s の別名 %s の参照先がありません", "extension %s: alias %s has no target"), e.Name, key)
		}
	}
	return nil
}

// attachAliases は別名をツリーに足します。途中のグループが無ければ拡張のものとして作ります。
func (a *App) attachAliases(e *extension.Extension, groups map[string]*cobra.Command) {
	if e.Contributes == nil {
		return
	}
	for _, al := range e.Contributes.Commands {
		for i := 1; i < len(al.Command); i++ {
			p := al.Command[:i]
			key := strings.Join(p, " ")
			if _, ok := groups[key]; ok {
				continue
			}
			if existing := findCommand(a.root, p); existing != nil {
				groups[key] = existing
				continue
			}
			g := &cobra.Command{
				Use:   p[len(p)-1],
				Short: fmt.Sprintf(i18n.T("拡張 %s のコマンド", "Commands from the extension %s"), e.Name),
			}
			a.attachUnder(groups, p, g)
			groups[key] = g
			a.extensionOf[g] = e
		}
		c := a.aliasTarget(al.Run)
		c.Use = al.Command[len(al.Command)-1]
		c.Aliases = nil
		if s := al.Describe(); s != "" {
			c.Short = s
		}
		c.Long = strings.TrimSpace(c.Long) + "\n\n" + fmt.Sprintf(i18n.T(
			"これは拡張 %s が追加した mtb %s の別名です。",
			"This is an alias of mtb %s added by the extension %s."), e.Name, strings.Join(al.Run, " "))
		a.attachUnder(groups, al.Command, c)
		a.extensionOf[c] = e
	}
}

// extLicense は拡張のライセンスの状態です（mtb version 用。ネットにはつながない）。
type extLicense struct {
	Product string `json:"product"`
	// Status は active・trial・inactive・unlicensed・trialEnded・expired・otherDevice・invalid のどれか。
	Status  string `json:"status"`
	Email   string `json:"email,omitempty"`
	Expires string `json:"expiresAt,omitempty"`
}

func (a *App) extLicenseState(product string) *extLicense {
	st := &extLicense{Product: product}
	tok, _ := a.licenseToken()
	if tok == "" {
		st.Status = "inactive"
		return st
	}
	c, err := a.currentLicense(product, false)
	if c != nil {
		st.Email = c.Email
	}
	switch {
	case err == nil:
		ent := c.Ent(product)
		st.Status = "active"
		if ent.Trial() {
			st.Status = "trial"
			st.Expires = c.EntExpiresAt(ent).UTC().Format("2006-01-02T15:04:05Z")
		}
	case errors.Is(err, license.ErrNotEntitled):
		st.Status = "unlicensed"
	case errors.Is(err, license.ErrEntExpired):
		st.Status = "trialEnded"
	case errors.Is(err, license.ErrExpired):
		// 端末のトークンは次にコマンドを使ったときに延長する
		st.Status = "expired"
	case errors.Is(err, license.ErrDevice), errors.Is(err, license.ErrMachine):
		st.Status = "otherDevice"
	default:
		st.Status = "invalid"
	}
	return st
}

func (l *extLicense) label() string {
	switch l.Status {
	case "active":
		return i18n.T("有効", "active")
	case "trial":
		return fmt.Sprintf(i18n.T("試用中（%s まで）", "trial (until %s)"), fmtDate(mustTime(l.Expires)))
	case "inactive":
		return i18n.T("未有効化（mtb license activate）", "not activated (mtb license activate)")
	case "unlicensed":
		return i18n.T("ライセンスなし（mtb license activate）", "no license (mtb license activate)")
	case "trialEnded":
		return i18n.T("試用終了", "trial ended")
	case "expired":
		return i18n.T("トークン期限切れ（次の実行で延長）", "token expired (renews on next use)")
	case "otherDevice":
		return i18n.T("別の端末のトークン", "token from another device")
	}
	return i18n.T("確認できません", "cannot verify")
}

// aboutLine は拡張の about を埋めます。無ければ「名前 版」と、ライセンスの状態です。
func (a *App) aboutLine(e *extension.Extension, lic *extLicense) string {
	status, email, expires := "-", "-", "-"
	if lic != nil {
		status = lic.label()
		if lic.Email != "" {
			email = lic.Email
		}
		if lic.Expires != "" {
			expires = fmtDate(mustTime(lic.Expires))
		}
	}
	if e.Contributes == nil || strings.TrimSpace(e.Contributes.About) == "" {
		line := e.Name + " " + e.Version
		if lic != nil {
			line += fmt.Sprintf(i18n.T(" — ライセンス: %s", " — license: %s"), status)
		}
		return line
	}
	return strings.NewReplacer(
		"{extension.name}", e.Name,
		"{extension.version}", e.Version,
		"{license.status}", status,
		"{license.email}", email,
		"{license.expires}", expires,
	).Replace(strings.TrimSpace(e.Contributes.About))
}

type versionInfo struct {
	Version    string             `json:"version"`
	OS         string             `json:"os"`
	Arch       string             `json:"arch"`
	Extensions []versionExtension `json:"extensions"`
}

type versionExtension struct {
	Name    string      `json:"name"`
	Version string      `json:"version"`
	Source  string      `json:"source"`
	Loaded  bool        `json:"loaded"`
	About   string      `json:"about"`
	License *extLicense `json:"license,omitempty"`
}

func (a *App) newVersionCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: i18n.T("mtb と導入済みの拡張のバージョンを表示する（有料の拡張はライセンスの状態も）", "Show the version of mtb and its extensions (and the license of paid ones)"),
		Long: i18n.T(
			"mtb のバージョンと OS、導入済みの拡張のバージョンを一覧表示します。拡張は manifest の contributes.about で\n"+
				"表示する1行を指定できます。ネットワークには接続しません（ライセンスの延長も行いません）。",
			"Prints mtb's version and OS, and the version of each extension. An extension can write\n"+
				"its own line in contributes.about of its manifest. Does not go online (no license renewal)."),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			info := versionInfo{Version: Version, OS: a.goos(), Arch: a.goarch(), Extensions: []versionExtension{}}
			for _, e := range a.env.Extensions {
				var lic *extLicense
				if e.Requires != nil && e.Requires.License != "" {
					lic = a.extLicenseState(e.Requires.License)
				}
				info.Extensions = append(info.Extensions, versionExtension{
					Name: e.Name, Version: e.Version, Source: e.Source, Loaded: a.isLoaded(e),
					About: a.aboutLine(e, lic), License: lic,
				})
			}
			if asJSON {
				b, _ := json.MarshalIndent(info, "", "  ")
				fmt.Fprintln(a.env.Out, string(b))
				return nil
			}
			fmt.Fprintf(a.env.Out, "mtb %s (%s/%s)\n", info.Version, info.OS, info.Arch)
			if len(info.Extensions) == 0 {
				return nil
			}
			fmt.Fprintln(a.env.Out, "\n"+i18n.T("拡張:", "Extensions:"))
			for _, x := range info.Extensions {
				line := "  " + x.About
				if !x.Loaded {
					line += i18n.T("（読み込めない）", " (not loaded)")
				}
				fmt.Fprintln(a.env.Out, line)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, i18n.T("JSON で出力する", "Print as JSON"))
	return cmd
}
