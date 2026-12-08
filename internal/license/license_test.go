package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"
)

var now = time.Unix(1_800_000_000, 0)

func kit(t *testing.T) (ed25519.PrivateKey, map[string]ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv, map[string]ed25519.PublicKey{"k": pub}
}

func claims() *Claims {
	return &Claims{
		V: 1, Kid: "k", Type: TypeDevice, Subject: "u1", Email: "a@example.com",
		Issued: now.Unix(), Expires: now.Add(7 * 24 * time.Hour).Unix(),
		Device: "dev1", Machine: "m1",
		Ents: []Ent{{Product: "mtb-pro", Seat: "s1"}, {Product: "acme", Seat: "trial", Expires: now.Add(24 * time.Hour).Unix()}},
	}
}

func TestVerifyAndCheck(t *testing.T) {
	priv, trusted := kit(t)
	tok := Sign(claims(), priv)
	if !strings.HasPrefix(tok, Prefix+".") {
		t.Fatalf("prefix: %s", tok)
	}
	c, err := Verify(tok, trusted, now)
	if err != nil {
		t.Fatal(err)
	}
	local := Local{Device: "dev1", Machine: "m1"}
	if err := Check(c, "mtb-pro", local, now); err != nil {
		t.Errorf("mtb-pro: %v", err)
	}
	if err := Check(c, "acme", local, now); err != nil {
		t.Errorf("acme trial: %v", err)
	}
	if err := Check(c, "acme", local, now.Add(25*time.Hour)); !errors.Is(err, ErrEntExpired) {
		t.Errorf("trial should end before the token: %v", err)
	}
	if err := Check(c, "other", local, now); !errors.Is(err, ErrNotEntitled) {
		t.Errorf("other: %v", err)
	}
	if err := Check(c, "mtb-pro", Local{Device: "dev2", Machine: "m1"}, now); !errors.Is(err, ErrDevice) {
		t.Errorf("device: %v", err)
	}
	if err := Check(c, "mtb-pro", Local{Device: "dev1", Machine: "m2"}, now); !errors.Is(err, ErrMachine) {
		t.Errorf("machine: %v", err)
	}
	// マシンの指紋が取れない環境では照合しない
	if err := Check(c, "mtb-pro", Local{Device: "dev1"}, now); err != nil {
		t.Errorf("no local machine id: %v", err)
	}
}

func TestCITokenIsNotBound(t *testing.T) {
	priv, trusted := kit(t)
	c := claims()
	c.Type, c.Device, c.Machine = TypeCI, "", ""
	got, err := Verify(Sign(c, priv), trusted, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(got, "mtb-pro", Local{}, now); err != nil {
		t.Errorf("ci token on any machine: %v", err)
	}
}

func TestVerifyFailures(t *testing.T) {
	priv, trusted := kit(t)
	tok := Sign(claims(), priv)

	if _, err := Verify("", trusted, now); !errors.Is(err, ErrMissing) {
		t.Errorf("empty: %v", err)
	}
	if _, err := Verify("mtbpro1.e30.x", trusted, now); !errors.Is(err, ErrMalformed) {
		t.Errorf("old prefix: %v", err)
	}
	_, other := kit(t)
	if _, err := Verify(tok, other, now); !errors.Is(err, ErrSignature) {
		t.Errorf("other key: %v", err)
	}
	if _, err := Verify(tok, map[string]ed25519.PublicKey{}, now); !errors.Is(err, ErrUntrusted) {
		t.Errorf("untrusted: %v", err)
	}
	// 期限切れでも中身は返す（延長に使う）
	_, err := Verify(tok, trusted, now.Add(8*24*time.Hour))
	var le *Error
	if !errors.As(err, &le) || !errors.Is(err, ErrExpired) || le.Claims == nil || le.Claims.Device != "dev1" {
		t.Errorf("expired: %v", err)
	}
	// 中身を書き換えると署名が合わない
	parts := strings.Split(tok, ".")
	forged := Sign(&Claims{V: 1, Kid: "k", Expires: now.Add(time.Hour).Unix()}, priv)
	tampered := parts[0] + "." + strings.Split(forged, ".")[1] + "." + parts[2]
	if _, err := Verify(tampered, trusted, now); !errors.Is(err, ErrSignature) {
		t.Errorf("tampered: %v", err)
	}
}

func TestFingerprints(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	if id := DeviceID(pub); len(id) != 43 {
		t.Errorf("device id length %d", len(id))
	}
	if MachineFingerprint("") != "" {
		t.Error("empty os id should give no fingerprint")
	}
	a, b := MachineFingerprint("UUID-1"), MachineFingerprint(" UUID-1\n")
	if a != b || len(a) != 22 || strings.Contains(a, "UUID") {
		t.Errorf("fingerprint %q %q", a, b)
	}
	if RefreshMessage("d", 12) != "mtblic-refresh:d:12" {
		t.Error(RefreshMessage("d", 12))
	}
	// RFC 7636 の例
	if got := CodeChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"); got != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Errorf("challenge %s", got)
	}
}

func TestEmbeddedKeys(t *testing.T) {
	if _, ok := Trusted()["l1"]; !ok {
		t.Error("l1 missing")
	}
	if _, ok := Trusted()["t2"]; ok && AcceptTest != "1" {
		t.Error("t2 must not be trusted by release builds")
	}
}
