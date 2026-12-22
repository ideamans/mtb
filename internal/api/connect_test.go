package api

import "testing"

// 確認コードは MtbConnect（Code.pm の verify_code）と同じ計算でなければならない。値は Perl 側で出したもの
func TestVerifyCodeMatchesPlugin(t *testing.T) {
	if got := VerifyCode("E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"); got != "RCTN-CQQC" {
		t.Errorf("VerifyCode = %s, want RCTN-CQQC", got)
	}
}
