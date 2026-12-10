// Package termsafe は、外から来た文字列（カタログ・拡張の定義）を端末に出せる形にします。
//
// カタログや拡張の説明に ESC などの制御文字が入っていると、端末に出した時点で
// 画面を書き換えたり（前の行を消して別の文を見せる）、タイトルやクリップボードを
// 操作したりできます。表示の直前ではなく読み込んだ時点で落とし、以後のどの表示
// （一覧・確認・--help・mtb llm）にも残らないようにします。
package termsafe

import "strings"

// unsafe は落とす文字です。C0・DEL・C1 の制御文字と、表示の向きを入れ替える書式文字
// （見た目と中身が違う文を作れる）。
func unsafe(r rune) bool {
	switch {
	case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f:
		return true
	}
	return false
}

// Line は1行の文字列にします。改行とタブは空白に、ほかの制御文字は落とします。
func Line(s string) string {
	if !Has(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\r', r == '\t':
			return ' '
		case unsafe(r):
			return -1
		}
		return r
	}, s)
}

// Text は複数行の文字列（--help の説明・mtb llm の章）にします。改行とタブは残します。
func Text(s string) string {
	if !Has(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unsafe(r) {
			return -1
		}
		return r
	}, s)
}

// Has は s に Line が落とす文字（改行・タブを含む）があるかです。名前のように、
// 落とすのではなく断るべきものの検査に使います。
func Has(s string) bool {
	for _, r := range s {
		if unsafe(r) {
			return true
		}
	}
	return false
}
