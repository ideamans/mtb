package cmd

import (
	"fmt"
	"io"
	"strings"

	"github.com/ideamans/go-llm-cli-kit/llmcmd"
	"github.com/spf13/cobra"

	"github.com/ideamans/mtb/internal/extension"
	"github.com/ideamans/mtb/internal/i18n"
	"github.com/ideamans/mtb/internal/llmdocs"
)

// LLMConfig は `mtb llm` サブコマンドの設定です。main からも参照し、
// 非推奨の --llm フラグをコマンドラインのどの位置でも受け付けるために使います。
//
// 読み込めた拡張があれば、その章を足します。拡張のコマンドは生成された
// コマンドカタログ（90-commands.md）に載らないので、拡張が足したことを
// エージェントが知る手段はここしかありません。
func LLMConfig(exts ...*extension.Extension) llmcmd.Config {
	return llmcmd.Config{
		Docs:  llmdocs.WithExtensions(exts),
		Short: i18n.T("AIエージェント向けの詳細リファレンスを表示する", "Print the detailed reference written for AI agents"),
	}
}

// warnExtensionErrors は読み込めなかった拡張を標準エラーに知らせます。
func (a *App) warnExtensionErrors() {
	if a.env.Err == nil {
		return
	}
	for _, err := range append(append([]error(nil), a.env.ExtensionErrors...), a.extensionErrors...) {
		fmt.Fprintln(a.env.Err, i18n.T("警告:", "warning:"), err)
	}
	if len(a.env.DotEnvIgnored) > 0 {
		fmt.Fprintf(a.env.Err, i18n.T(
			"警告: .env の %s は読み込みません（プロセスの環境変数でのみ有効です。%s）\n",
			"warning: %s in .env is ignored (it only takes effect from the process environment; %s)\n"),
			strings.Join(a.env.DotEnvIgnored, ", "), a.env.DotEnvPath)
	}
}

// addLLMCmd は `mtb llm` を足し、章を選んで読む --toc と --section を加えます。
//
// リファレンスは千行を超える。エージェントは長い出力を `head` で頭だけ読むので、
// 後ろにある「失敗モード」が読まれず、書いてある罠を踏み直した（2026-12-14 の
// 再現確認。ページの本文を text で送って空にした）。目次から章を選んで丸ごと読めれば、
// 頭だけ読む理由が無くなる。共通部品（go-llm-cli-kit）に入れるまでは mtb に置く。
func (a *App) addLLMCmd() {
	cfg := LLMConfig(a.loadedExtensions...)
	cmd := llmcmd.AddTo(a.root, cfg)
	var toc bool
	var sections []string
	cmd.Flags().BoolVar(&toc, "toc", false, i18n.T(
		"章の目次（見出しと行数）だけを出力する",
		"print only the table of contents (headings and line counts)"))
	cmd.Flags().StringArrayVar(&sections, "section", nil, i18n.T(
		"見出しにこの語を含む章だけを出力する（繰り返し指定可。例: --section 失敗モード）",
		"print only the chapters whose heading contains this text (repeatable, e.g. --section 失敗モード)"))
	inner := cmd.RunE
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if !toc && len(sections) == 0 {
			return inner(c, args)
		}
		md, err := cfg.Docs.Markdown()
		if err != nil {
			return err
		}
		chapters := splitChapters(md)
		if toc {
			return writeTOC(c.OutOrStdout(), chapters)
		}
		var picked []string
		for _, ch := range chapters {
			for _, want := range sections {
				if want != "" && strings.Contains(strings.ToLower(ch.Title), strings.ToLower(want)) {
					picked = append(picked, ch.Body)
					break
				}
			}
		}
		if len(picked) == 0 {
			return usagef(i18n.T(
				"見出しに %q を含む章がありません。mtb llm --toc で見出しを確認してください",
				"no chapter heading contains %q; see the headings with mtb llm --toc"), strings.Join(sections, `", "`))
		}
		_, err = io.WriteString(c.OutOrStdout(), strings.Join(picked, "\n\n")+"\n")
		return err
	}
}

// llmChapter は見出し（# か ##）から次の同じ深さ以上の見出しまでの一塊です。
type llmChapter struct {
	Level int
	Title string
	Line  int // 全体の中での見出しの行（1 から）
	Body  string
}

// splitChapters は Markdown を # と ## の見出しで分けます。コードブロックの中の
// `# コメント` は見出しではないので、フェンス（```）を数えて飛ばします。
// ## の章は、次の # か ## の手前までを持ちます（### 以下は中に含む）。
func splitChapters(md string) []llmChapter {
	lines := strings.Split(md, "\n")
	var out []llmChapter
	inFence := false
	start := -1
	flush := func(end int) {
		if start >= 0 {
			out[len(out)-1].Body = strings.TrimRight(strings.Join(lines[start:end], "\n"), "\n")
		}
	}
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		level := 0
		switch {
		case strings.HasPrefix(line, "# "):
			level = 1
		case strings.HasPrefix(line, "## "):
			level = 2
		default:
			continue
		}
		flush(i)
		out = append(out, llmChapter{Level: level, Title: strings.TrimSpace(line[level+1:]), Line: i + 1})
		start = i
	}
	flush(len(lines))
	return out
}

func writeTOC(w io.Writer, chapters []llmChapter) error {
	fmt.Fprintln(w, i18n.T(
		"# mtb llm の目次（行・行数・見出し）。章全体は mtb llm --section <見出しの一部> で表示できる",
		"# Contents of mtb llm (line, length, heading). Read a whole chapter with mtb llm --section <part of heading>"))
	for _, ch := range chapters {
		indent := ""
		if ch.Level == 2 {
			indent = "  "
		}
		n := strings.Count(ch.Body, "\n") + 1
		if _, err := fmt.Fprintf(w, "%5d %5d  %s%s\n", ch.Line, n, indent, ch.Title); err != nil {
			return err
		}
	}
	return nil
}
