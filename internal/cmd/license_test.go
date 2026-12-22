package cmd

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ideamans/mtb/internal/api"
	"github.com/ideamans/mtb/internal/license"
	"github.com/ideamans/mtb/internal/prompt"
)

// ライセンスの要る拡張（manifest の requires.license）。別名と about も足す
const testProManifest = `{"name":"entry-author","version":"0.1.0","description":"Change the author",
 "requires":{"mtPlugin":{"name":"EntryAuthor"},"endpoints":["update_entry_author"],"license":"mtb-pro"},
 "contributes":{"commands":[{"command":["pro","activate"],"run":["license","activate"]},{"command":["pro","status"],"run":["license","status"]}],
  "about":"Pro {extension.version} — {license.status}"},
 "claudePlugin":"plugins/mtb-entry-author"}`

type licenseKit struct {
	priv ed25519.PrivateKey
}

func newLicenseKit(t *testing.T) *licenseKit {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	old := trustedLicenseKeys
	trustedLicenseKeys = func() map[string]ed25519.PublicKey { return map[string]ed25519.PublicKey{"k": pub} }
	t.Cleanup(func() { trustedLicenseKeys = old })
	return &licenseKit{priv: priv}
}

var licNow = time.Unix(testNow, 0)

// fakeSystem は有効化が OS に触れる口の代わりです。
type fakeSystem struct {
	machine string
	opened  []string
	// reply は「ブラウザでサインインして戻ってきた」ときの問い合わせを、開いた URL から作ります。
	reply func(opened url.Values) url.Values
	// stray は本物の戻りより先に 127.0.0.1 の口へ届く、無関係の問い合わせです。
	stray []url.Values
}

func (f *fakeSystem) MachineID() string { return f.machine }
func (f *fakeSystem) Hostname() string  { return "laptop" }
func (f *fakeSystem) OpenBrowser(u string) error {
	f.opened = append(f.opened, u)
	return nil
}
func (f *fakeSystem) Listen() (license.Callback, error) { return &fakeCallback{f: f}, nil }

type fakeCallback struct{ f *fakeSystem }

func (c *fakeCallback) RedirectURI() string { return "http://127.0.0.1:5555/callback" }
func (c *fakeCallback) Close()              {}
func (c *fakeCallback) Wait(ctx context.Context) (url.Values, error) {
	if len(c.f.stray) > 0 {
		q := c.f.stray[0]
		c.f.stray = c.f.stray[1:]
		return q, nil
	}
	u, _ := url.Parse(c.f.opened[len(c.f.opened)-1])
	return c.f.reply(u.Query()), nil
}

// licensed は端末の鍵を置き、その端末に縛ったトークンを作れるようにします。
func (h *harness) deviceID() string {
	h.t.Helper()
	seed := make([]byte, ed25519.SeedSize)
	if b, err := h.mem.Read(deviceKeyFile); err == nil {
		seed, _ = base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	} else {
		rand.Read(seed)
		h.mem.Write(deviceKeyFile, []byte(base64.StdEncoding.EncodeToString(seed)), 0o600)
	}
	return license.DeviceID(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
}

func (k *licenseKit) device(did string, exp time.Time, ents ...license.Ent) string {
	return license.Sign(&license.Claims{V: 1, Kid: "k", Type: license.TypeDevice, Subject: "u1", Email: "a@example.com",
		Issued: testNow, Expires: exp.Unix(), Device: did, Machine: license.MachineFingerprint("MACHINE-1"), Ents: ents}, k.priv)
}

func (k *licenseKit) ci(exp time.Time, ents ...license.Ent) string {
	return license.Sign(&license.Claims{V: 1, Kid: "k", Type: license.TypeCI, Subject: "u1", Email: "ci@example.com",
		Issued: testNow, Expires: exp.Unix(), Ents: ents}, k.priv)
}

// replyFunc は送られた本文から応答を作ります。
type replyFunc func(body string) stub

func (f replyFunc) Do(req *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(req.Body)
	s := f(string(b))
	return &http.Response{StatusCode: s.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(s.body))}, nil
}

var errOfflineTest = errors.New("dial tcp: no route to host")

var proEnt = license.Ent{Product: "mtb-pro", Seat: "s1"}

func proHarness(t *testing.T, opts ...harnessOption) *harness {
	opts = append([]harnessOption{withExtensionFiles("/src/ext", testProManifest, testExtSpec)}, opts...)
	h := newHarness(t, opts...).loadExtension("/src/ext", "installed")
	h.env.License = &fakeSystem{machine: "MACHINE-1"}
	return h
}

func updateAuthor(h *harness) error {
	return h.run("sites", "entries", "author", "update", "1", "42", "--author-name", "editor")
}

func TestLicensedExtensionNeedsAToken(t *testing.T) {
	newLicenseKit(t)
	h := proHarness(t)
	err := updateAuthor(h)
	if ExitCode(err) != ExitLicense {
		t.Fatalf("exit = %d (%v)", ExitCode(err), err)
	}
	if !strings.Contains(err.Error(), "mtb license activate") {
		t.Errorf("message should point to activate: %v", err)
	}
	if len(h.doer.sent) != 0 {
		t.Error("sent a request without a license")
	}
}

func TestActivateLoopbackThenUse(t *testing.T) {
	k := newLicenseKit(t)
	h := proHarness(t)
	sys := h.env.License.(*fakeSystem)
	var opened url.Values
	sys.reply = func(q url.Values) url.Values {
		opened = q
		return url.Values{"code": {"C1"}, "state": {q.Get("state")}}
	}
	// 端末の鍵は activate が作るので、トークンは id.mtbcli.com の応答の時点で作る
	h.doer.responses = nil
	h.env.NewDoer = func(bool, time.Duration) api.Doer {
		return replyFunc(func(body string) stub {
			var in map[string]string
			json.Unmarshal([]byte(body), &in)
			if in["code"] != "C1" || license.CodeChallenge(in["codeVerifier"]) != opened.Get("code_challenge") {
				return stub{status: 400, body: `{"error":"bad code"}`}
			}
			return okJSON(`{"token":"` + k.device(h.deviceID(), licNow.Add(7*24*time.Hour), proEnt) + `"}`)
		})
	}
	// state の合わない戻り（手元の別のページなどから）が先に来ても、止まらずに本物を待つ
	sys.stray = []url.Values{{"error": {"access_denied"}, "state": {"forged"}}, {"code": {"EVIL"}}}
	out := h.mustRun("pro", "activate")
	if !strings.Contains(out, "a@example.com") || !strings.Contains(out, "mtb-pro") {
		t.Errorf("activate output: %s", out)
	}
	if opened.Get("mode") != "loopback" || opened.Get("products") != "mtb-pro" || opened.Get("redirect_uri") == "" ||
		opened.Get("mid") != license.MachineFingerprint("MACHINE-1") || opened.Get("device_key") == "" {
		t.Errorf("activation URL: %v", opened)
	}
	if mode, ok := h.mem.Mode(licenseFile); !ok || mode != 0o600 {
		t.Errorf("license file mode = %v %v", mode, ok)
	}
	if mode, ok := h.mem.Mode(deviceKeyFile); !ok || mode != 0o600 {
		t.Errorf("device key mode = %v %v", mode, ok)
	}

	h.env.NewDoer = func(bool, time.Duration) api.Doer { return h.doer }
	h.reply(okJSON(`{"id":42}`))
	if err := updateAuthor(h); err != nil {
		t.Fatal(err)
	}
	if h.last().Method != "PUT" {
		t.Error("request not sent")
	}
}

func TestActivatePasteChecksTheDevice(t *testing.T) {
	k := newLicenseKit(t)
	h := proHarness(t, withEnvVars(map[string]string{"SSH_CONNECTION": "1.2.3.4 22 5.6.7.8 22"}))
	did := h.deviceID()
	h.prompt = &prompt.Scripted{Lines: []string{k.device("someone-else", licNow.Add(time.Hour), proEnt)}}
	h.env.Prompt = h.prompt
	if err := h.run("license", "activate"); ExitCode(err) != ExitLicense {
		t.Errorf("token for another device: %v", err)
	}
	if !strings.Contains(h.errOut.String(), "mode=paste") {
		t.Errorf("paste URL: %s", h.errOut.String())
	}
	h.prompt = &prompt.Scripted{Lines: []string{k.device(did, licNow.Add(7*24*time.Hour), proEnt)}}
	h.env.Prompt = h.prompt
	h.mustRun("license", "activate")
	if _, err := h.mem.Read(licenseFile); err != nil {
		t.Error("not stored")
	}
}

func TestRefreshWhenDue(t *testing.T) {
	k := newLicenseKit(t)
	h := proHarness(t)
	did := h.deviceID()
	// 期限が切れている（7日以上使っていない）。延長してから送る
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(-2*24*time.Hour), proEnt)), 0o600)
	h.reply(okJSON(`{"token":"`+k.device(did, licNow.Add(7*24*time.Hour), proEnt)+`"}`), okJSON(`{"id":42}`))
	if err := updateAuthor(h); err != nil {
		t.Fatal(err)
	}
	refresh := h.doer.sent[0]
	if !strings.HasSuffix(refresh.URL, "/api/cli/refresh") {
		t.Fatalf("first request: %s", refresh.URL)
	}
	var body struct {
		Token string `json:"token"`
		Ts    int64  `json:"ts"`
		Sig   string `json:"sig"`
	}
	json.Unmarshal([]byte(refresh.Body), &body)
	sig, _ := base64.RawURLEncoding.DecodeString(body.Sig)
	pub, _ := deviceKeyOf(h)
	if !ed25519.Verify(pub, []byte(license.RefreshMessage(did, body.Ts)), sig) {
		t.Error("refresh signature does not verify")
	}
	stored, _ := h.mem.Read(licenseFile)
	c, _ := license.Parse(string(stored))
	if c.ExpiresAt().Before(licNow.Add(6 * 24 * time.Hour)) {
		t.Error("renewed token not stored")
	}
}

func deviceKeyOf(h *harness) (ed25519.PublicKey, error) {
	b, err := h.mem.Read(deviceKeyFile)
	if err != nil {
		return nil, err
	}
	seed, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	return ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), nil
}

func TestRefreshRefusedOrOffline(t *testing.T) {
	k := newLicenseKit(t)

	// 端末が外された
	h := proHarness(t)
	did := h.deviceID()
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(24*time.Hour), proEnt)), 0o600)
	h.reply(stub{status: 403, body: `{"error":"revoked","code":"device_revoked"}`, contentType: "application/json"})
	if err := updateAuthor(h); ExitCode(err) != ExitLicense || !strings.Contains(err.Error(), "解除されて") {
		t.Errorf("revoked: %v", err)
	}

	// つながらないが期限内なら黙って使う
	h = proHarness(t)
	did = h.deviceID()
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(24*time.Hour), proEnt)), 0o600)
	h.doer.err = errOfflineTest
	if err := h.run("license", "status"); err != nil {
		t.Errorf("valid token while offline: %v", err)
	}

	// つながらず期限切れなら 9
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(-time.Hour), proEnt)), 0o600)
	if err := updateAuthor(h); ExitCode(err) != ExitLicense || !strings.Contains(err.Error(), "接続できません") {
		t.Errorf("expired offline: %v", err)
	}
}

func TestStoppedSeatGetsEmptyEnt(t *testing.T) {
	k := newLicenseKit(t)
	h := proHarness(t)
	did := h.deviceID()
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(-time.Hour), proEnt)), 0o600)
	h.reply(okJSON(`{"token":"` + k.device(did, licNow.Add(7*24*time.Hour)) + `"}`))
	err := updateAuthor(h)
	if ExitCode(err) != ExitLicense || !strings.Contains(err.Error(), "持っていません") {
		t.Errorf("no ent: %v", err)
	}
}

func TestCITokenFromEnvironment(t *testing.T) {
	k := newLicenseKit(t)
	// 端末に縛らない・延長しない。切れそうなら知らせる
	h := proHarness(t, withEnvVars(map[string]string{"MTB_LICENSE": k.ci(licNow.Add(48*time.Hour), proEnt)}))
	h.reply(okJSON(`{"id":42}`))
	if err := updateAuthor(h); err != nil {
		t.Fatal(err)
	}
	if len(h.doer.sent) != 1 {
		t.Errorf("CI token should not be refreshed: %d requests", len(h.doer.sent))
	}
	if !strings.Contains(h.errOut.String(), "MTB_LICENSE") {
		t.Errorf("no warning near expiry: %q", h.errOut.String())
	}

	h = proHarness(t, withEnvVars(map[string]string{"MTB_LICENSE": k.ci(licNow.Add(-time.Hour), proEnt)}))
	if err := updateAuthor(h); ExitCode(err) != ExitLicense {
		t.Errorf("expired CI token: %v", err)
	}
	if len(h.doer.sent) != 0 {
		t.Error("expired CI token should not be refreshed")
	}
}

func TestTrialEnds(t *testing.T) {
	k := newLicenseKit(t)
	h := proHarness(t)
	did := h.deviceID()
	trial := license.Ent{Product: "mtb-pro", Seat: "trial", Expires: licNow.Add(-time.Minute).Unix()}
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(6*24*time.Hour), trial)), 0o600)
	// 試用が切れていれば一度取り直す（買った直後かもしれない）。取り直しても同じなら 9
	h.reply(okJSON(`{"token":"` + k.device(did, licNow.Add(7*24*time.Hour), trial) + `"}`))
	if err := updateAuthor(h); ExitCode(err) != ExitLicense || !strings.Contains(err.Error(), "試用") {
		t.Errorf("trial ended: %v", err)
	}
}

func TestLicenseStatusAndVersion(t *testing.T) {
	k := newLicenseKit(t)
	h := proHarness(t)
	did := h.deviceID()
	h.mem.Write(licenseFile, []byte(k.device(did, licNow.Add(6*24*time.Hour), proEnt)), 0o600)
	var st licenseStatus
	out := h.mustRun("pro", "status", "--json")
	if err := json.Unmarshal([]byte(out), &st); err != nil || !st.Valid || !st.Renews || len(st.Products) != 1 {
		t.Errorf("status: %s %v", out, err)
	}
	if v := h.mustRun("version"); !strings.Contains(v, "Pro 0.1.0 — 有効") {
		t.Errorf("version: %s", v)
	}
	h.mustRun("license", "deactivate")
	if v := h.mustRun("version"); !strings.Contains(v, "未有効化") {
		t.Errorf("version after deactivate: %s", v)
	}
	if err := h.run("license", "status"); ExitCode(err) != ExitLicense {
		t.Errorf("status without token: %v", err)
	}
}

func TestLicenseRejectsForeignTokens(t *testing.T) {
	newLicenseKit(t)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	forged := (&licenseKit{priv: other}).ci(licNow.Add(time.Hour), proEnt)
	for name, tok := range map[string]string{
		"鍵が違う": forged,
		"形が違う": "hello",
		"前の形":  "mtbpro1.e30.x",
	} {
		h := proHarness(t)
		if err := h.run("license", "set", tok); ExitCode(err) != ExitLicense {
			t.Errorf("%s: set exit = %d", name, ExitCode(err))
		}
		if b, err := h.mem.Read(licenseFile); err == nil && len(b) > 0 {
			t.Errorf("%s: stored a bad token", name)
		}
	}
}

// --dry-run は何も送らないので、ライセンスが無くても組み立てを見られる
func TestLicenseNotNeededForDryRun(t *testing.T) {
	newLicenseKit(t)
	h := proHarness(t)
	h.mustRun("sites", "entries", "author", "update", "1", "42", "--author-name", "editor", "--dry-run")
	if len(h.doer.sent) != 0 {
		t.Error("dry-run sent a request")
	}
}

// ライセンスの要らない拡張と本体のコマンドは、トークンが無くても動く
func TestUnlicensedExtensionIgnoresLicense(t *testing.T) {
	newLicenseKit(t)
	h := newExtensionHarness(t).reply(okJSON(`{"id":42}`))
	h.mustRun("sites", "entries", "author", "update", "1", "42", "--author-name", "editor")
}

// 別名の行き先は絞ってある（拡張が DELETE などに別名を付けられない）
func TestAliasTargetsAreRestricted(t *testing.T) {
	bad := strings.Replace(testProManifest, `"run":["license","activate"]`, `"run":["sites","delete"]`, 1)
	h := newHarness(t, withExtensionFiles("/src/bad", bad, testExtSpec))
	if err := h.run("extensions", "validate", "/src/bad"); err == nil {
		t.Error("alias to sites delete should be rejected")
	}
}
