package prompt

import (
	"fmt"
	"io"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// 入力欄の色。差し色は mtb のロゴの「端末の色」の緑（mtb-brand の #2EA043・明るい側 #7EE787）だけにして、
// ほかは灰色の濃淡で抑える。白黒だけでは寂しいが、色数を増やすと業務の道具らしさが薄れる。
// 色は明るい背景と暗い背景で出し分ける（AdaptiveColor）。NO_COLOR や色の無い端末では lipgloss が色を落とす。
var (
	accent = lipgloss.AdaptiveColor{Light: "#1F6F33", Dark: "#7EE787"}
	strong = lipgloss.AdaptiveColor{Light: "#2EA043", Dark: "#2EA043"}
	normal = lipgloss.AdaptiveColor{Light: "235", Dark: "252"}
	muted  = lipgloss.AdaptiveColor{Light: "245", Dark: "244"}
	faint  = lipgloss.AdaptiveColor{Light: "250", Dark: "238"}
	danger = lipgloss.AdaptiveColor{Light: "#CF222E", Dark: "#FF7B72"}
	onBtn  = lipgloss.AdaptiveColor{Light: "#FFFFFF", Dark: "#0D1117"}
)

// theme は huh の入力欄の見た目です。
func theme() *huh.Theme {
	t := huh.ThemeBase()

	f := &t.Focused
	f.Base = f.Base.BorderForeground(strong)
	f.Card = f.Base
	f.Title = f.Title.Foreground(accent).Bold(true)
	f.NoteTitle = f.NoteTitle.Foreground(accent).Bold(true).MarginBottom(1)
	f.Description = f.Description.Foreground(muted)
	f.ErrorIndicator = f.ErrorIndicator.Foreground(danger)
	f.ErrorMessage = f.ErrorMessage.Foreground(danger)
	f.SelectSelector = f.SelectSelector.Foreground(accent).Bold(true)
	f.NextIndicator = f.NextIndicator.Foreground(accent)
	f.PrevIndicator = f.PrevIndicator.Foreground(accent)
	f.Option = f.Option.Foreground(normal)
	f.MultiSelectSelector = f.MultiSelectSelector.Foreground(accent)
	f.SelectedOption = f.SelectedOption.Foreground(accent)
	f.SelectedPrefix = lipgloss.NewStyle().Foreground(accent).SetString("✓ ")
	f.UnselectedPrefix = lipgloss.NewStyle().Foreground(muted).SetString("• ")
	f.UnselectedOption = f.UnselectedOption.Foreground(normal)
	f.FocusedButton = f.FocusedButton.Foreground(onBtn).Background(strong).Bold(true)
	f.Next = f.FocusedButton
	f.BlurredButton = f.BlurredButton.Foreground(muted).Background(lipgloss.AdaptiveColor{Light: "254", Dark: "236"})
	f.TextInput.Cursor = f.TextInput.Cursor.Foreground(accent)
	f.TextInput.Placeholder = f.TextInput.Placeholder.Foreground(faint)
	f.TextInput.Prompt = f.TextInput.Prompt.Foreground(accent)
	f.TextInput.Text = f.TextInput.Text.Foreground(normal)

	t.Blurred = t.Focused
	t.Blurred.Base = t.Focused.Base.BorderStyle(lipgloss.HiddenBorder())
	t.Blurred.Card = t.Blurred.Base
	t.Blurred.NextIndicator = lipgloss.NewStyle()
	t.Blurred.PrevIndicator = lipgloss.NewStyle()

	t.Help.ShortKey = t.Help.ShortKey.Foreground(muted)
	t.Help.ShortDesc = t.Help.ShortDesc.Foreground(faint)
	t.Help.ShortSeparator = t.Help.ShortSeparator.Foreground(faint)
	t.Help.FullKey = t.Help.FullKey.Foreground(muted)
	t.Help.FullDesc = t.Help.FullDesc.Foreground(faint)
	t.Help.FullSeparator = t.Help.FullSeparator.Foreground(faint)

	t.Group.Title = t.Focused.Title
	t.Group.Description = t.Focused.Description
	return t
}

// answered は確定した答えの1行（✔ 項目: 値）を、緑の印・灰色の項目名・ふつうの値で書きます。
// 書き先の端末に合わせて色を決める（色の無い出力先なら素の文字だけになる）。
func answered(w io.Writer, label, value string) {
	r := lipgloss.NewRenderer(w)
	mark := r.NewStyle().Foreground(strong).Bold(true).Render("✔")
	name := r.NewStyle().Foreground(muted).Render(label + ":")
	fmt.Fprintf(w, "%s %s %s\n", mark, name, value)
}

// 確認コードの色。MtbConnect の許可画面も同じ色で出す（tmpl/authorize.tmpl）。端末と画面で同じ色の札を見比べれば、
// 何を照らし合わせるのかが説明を読まなくても分かる。差し色の緑（成功・選択）とぶつからない黄色にした。
// 片方だけ変えないこと
const (
	VerifyCodeBackground = "#FFD33D"
	VerifyCodeForeground = "#1F2328"
)

// VerifyBadge は確認コードを黄色の札にして返します。色の無い出力先（パイプ・NO_COLOR）では素の文字だけを返します。
func VerifyBadge(w io.Writer, code string) string {
	r := lipgloss.NewRenderer(w)
	if r.ColorProfile() == termenv.Ascii {
		return code
	}
	return r.NewStyle().
		Background(lipgloss.Color(VerifyCodeBackground)).
		Foreground(lipgloss.Color(VerifyCodeForeground)).
		Bold(true).Padding(0, 1).Render(code)
}

// Link は利用者がいま開くべき URL を、差し色の緑・下線で目立たせます。色の無い出力先では素の文字のままです。
// 折り返しや空白の足し込みはしない（端末からそのままコピーできるように）。
func Link(w io.Writer, url string) string {
	r := lipgloss.NewRenderer(w)
	if r.ColorProfile() == termenv.Ascii {
		return url
	}
	// lipgloss の Underline は1文字ずつ制御コードで囲むので（端末によっては URL として認識されない）、下線は全体に1組だけ付ける
	return "\x1b[4m" + r.NewStyle().Foreground(accent).Render(url) + "\x1b[24m"
}

// Strong は利用者がいま確かめるべき値（サインインしたユーザーなど）を太字の差し色にします。色の無い出力先では素の文字のままです。
func Strong(w io.Writer, s string) string {
	r := lipgloss.NewRenderer(w)
	if r.ColorProfile() == termenv.Ascii {
		return s
	}
	return r.NewStyle().Foreground(accent).Bold(true).Render(s)
}
