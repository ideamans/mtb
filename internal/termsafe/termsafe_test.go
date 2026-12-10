package termsafe

import "testing"

func TestLineAndText(t *testing.T) {
	in := "ok\x1b]0;pwned\x07\x1b[2K‮evil\tx\ny\u009b"
	if got := Line(in); got != "ok]0;pwned[2Kevil x y" {
		t.Errorf("Line = %q", got)
	}
	if got := Text(in); got != "ok]0;pwned[2Kevil\tx\ny" {
		t.Errorf("Text = %q", got)
	}
	if Line("日本語 ok") != "日本語 ok" || Has("日本語") || !Has("a\x1bb") {
		t.Error("plain text must pass through")
	}
}
