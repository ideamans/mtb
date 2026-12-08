package cmd

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ideamans/mtb/internal/license"
)

// 鍵を入れ替えたとき、利用者に促す操作が1つに決まること（mtb upgrade か mtb license activate か）。

func TestRefreshSendsTrustedKids(t *testing.T) {
	k := newLicenseKit(t)
	h := proHarness(t)
	did := h.deviceID()
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(-time.Hour), proEnt)), 0o600)
	h.reply(okJSON(`{"token":"`+k.device(did, licNow.Add(7*24*time.Hour), proEnt)+`"}`), okJSON(`{"id":42}`))
	if err := updateAuthor(h); err != nil {
		t.Fatal(err)
	}
	var body struct {
		Kids []string `json:"kids"`
		Mtb  string   `json:"mtb"`
	}
	json.Unmarshal([]byte(h.doer.sent[0].Body), &body)
	if strings.Join(body.Kids, ",") != "k" || body.Mtb == "" {
		t.Errorf("refresh body: %s", h.doer.sent[0].Body)
	}
}

func TestUpgradeRequiredOnRefresh(t *testing.T) {
	k := newLicenseKit(t)
	upgrade := stub{status: 426, body: `{"error":"old","code":"upgrade_required","minVersion":"0.6.0"}`, contentType: "application/json"}

	// 期限切れ: 9 で止め、mtb upgrade を促す（activate ではない）
	h := proHarness(t)
	did := h.deviceID()
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(-time.Hour), proEnt)), 0o600)
	h.reply(upgrade)
	err := updateAuthor(h)
	if ExitCode(err) != ExitLicense || !strings.Contains(err.Error(), "mtb upgrade") || !strings.Contains(err.Error(), "0.6.0") ||
		strings.Contains(err.Error(), "mtb license activate") {
		t.Errorf("expired + upgrade_required: %v", err)
	}

	// まだ期限内（延長の時期）: そのまま使い、標準エラーで知らせる
	h = proHarness(t)
	did = h.deviceID()
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(24*time.Hour), proEnt)), 0o600)
	h.reply(upgrade, okJSON(`{"id":42}`))
	if err := updateAuthor(h); err != nil {
		t.Fatalf("valid + upgrade_required: %v", err)
	}
	if !strings.Contains(h.errOut.String(), "mtb upgrade") {
		t.Errorf("no upgrade note: %q", h.errOut.String())
	}
}

func TestUntrustedKeyTellsWhatToDo(t *testing.T) {
	newLicenseKit(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	sign := func(kid string) string {
		return license.Sign(&license.Claims{V: 1, Kid: kid, Type: license.TypeCI, Subject: "u1", Email: "ci@example.com",
			Issued: testNow, Expires: licNow.Add(time.Hour).Unix(), Ents: []license.Ent{proEnt}}, other)
	}
	for name, c := range map[string]struct{ tok, want, not string }{
		"知らない本番の鍵（mtb が古い）": {sign("l9"), "mtb upgrade", "mtb license activate"},
		"サンドボックスの鍵":         {sign("t9"), "サンドボックス", "mtb upgrade"},
		"知っている鍵で署名が違う":      {sign("k"), "mtb license activate", "mtb upgrade"},
	} {
		h := proHarness(t, withEnvVars(map[string]string{"MTB_LICENSE": c.tok}))
		err := updateAuthor(h)
		if ExitCode(err) != ExitLicense || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), c.not) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestActivateUpgradeRequired(t *testing.T) {
	newLicenseKit(t)
	h := proHarness(t)
	sys := h.env.License.(*fakeSystem)
	var opened url.Values
	sys.reply = func(q url.Values) url.Values {
		opened = q
		return url.Values{"error": {"upgrade_required"}, "min_version": {"0.6.0"}, "state": {q.Get("state")}}
	}
	err := h.run("pro", "activate")
	if ExitCode(err) != ExitLicense || !strings.Contains(err.Error(), "mtb upgrade") || !strings.Contains(err.Error(), "0.6.0") {
		t.Errorf("activate: %v", err)
	}
	if opened.Get("kids") != "k" || opened.Get("mtb") == "" {
		t.Errorf("activation URL: %v", opened)
	}
}
