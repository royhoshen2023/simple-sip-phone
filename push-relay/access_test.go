package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testTeam     = "https://example-team.cloudflareaccess.com"
	testAudience = "4f8d1c0e2b7a9d3e5f6a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f6a"
	testAdmin    = "admin@example.com"
)

var (
	testKeysOnce sync.Once
	testKeys     [2]*rsa.PrivateKey
)

// testKey is one of two RSA keys made once for all tests.
func testKey(i int) *rsa.PrivateKey {
	testKeysOnce.Do(func() {
		for j := range testKeys {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				panic(err)
			}
			testKeys[j] = k
		}
	})
	return testKeys[i]
}

// fakeAccess stands in for Cloudflare Access: it serves the team's keys and signs tokens.
type fakeAccess struct {
	server  *httptest.Server
	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetches atomic.Int32
	down    atomic.Bool
}

func newFakeAccess(t *testing.T) *fakeAccess {
	f := &fakeAccess{keys: map[string]*rsa.PublicKey{"kid-1": &testKey(0).PublicKey}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.fetches.Add(1)
		if f.down.Load() || r.URL.Path != "/cdn-cgi/access/certs" {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var body struct {
			Keys []map[string]string `json:"keys"`
		}
		for kid, k := range f.keys {
			body.Keys = append(body.Keys, map[string]string{"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes())})
		}
		body.Keys = append(body.Keys, map[string]string{"kid": "ec", "kty": "EC", "crv": "P-256"}) // skipped
		json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeAccess) verifier(now func() time.Time) *accessVerifier {
	v := newAccessVerifier(testTeam, testAudience, []string{" Admin@Example.com ", "second@example.com"})
	v.certsURL = f.server.URL + "/cdn-cgi/access/certs"
	v.now = now
	return v
}

func (f *fakeAccess) addKey(kid string, k *rsa.PublicKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys[kid] = k
}

type claims map[string]any

func goodClaims(now time.Time) claims {
	return claims{"aud": []string{testAudience}, "iss": testTeam, "email": testAdmin, "type": "app",
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(24 * time.Hour).Unix(), "sub": "7335d417-61da-459d-899c-0a01c76a2f94"}
}

func signToken(key *rsa.PrivateKey, kid, alg string, c claims) string {
	header, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid, "typ": "JWT"})
	payload, _ := json.Marshal(c)
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestAccessVerifier(t *testing.T) {
	f := newFakeAccess(t)
	clock := &testClock{t: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)}
	v := f.verifier(clock.now)
	now := clock.now()
	ctx := context.Background()

	good := signToken(testKey(0), "kid-1", "RS256", goodClaims(now))
	if email, err := v.verify(ctx, good); err != nil || email != testAdmin {
		t.Fatalf("a good token: %q %v", email, err)
	}

	with := func(change func(claims)) string {
		c := goodClaims(now)
		change(c)
		return signToken(testKey(0), "kid-1", "RS256", c)
	}
	header, _ := json.Marshal(map[string]string{"alg": "none", "kid": "kid-1"})
	payload, _ := json.Marshal(goodClaims(now))
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
	parts := strings.Split(good, ".")

	for name, token := range map[string]string{
		"no token":       "",
		"not a JWT":      "abc.def",
		"alg none":       unsigned,
		"alg HS256":      strings.Replace(good, parts[0], base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","kid":"kid-1"}`)), 1),
		"another key":    signToken(testKey(1), "kid-1", "RS256", goodClaims(now)),
		"changed claims": parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":"admin@example.com"}`)) + "." + parts[2],
		"other audience": with(func(c claims) { c["aud"] = []string{"another-app"} }),
		"no audience":    with(func(c claims) { delete(c, "aud") }),
		"other team":     with(func(c claims) { c["iss"] = "https://other-team.cloudflareaccess.com" }),
		"expired":        with(func(c claims) { c["exp"] = now.Add(-2 * time.Minute).Unix() }),
		"no expiry":      with(func(c claims) { delete(c, "exp") }),
		"not yet":        with(func(c claims) { c["nbf"] = now.Add(2 * time.Minute).Unix() }),
		"other email":    with(func(c claims) { c["email"] = "someone@example.net" }),
		"no email":       with(func(c claims) { delete(c, "email") }),
		"service token":  with(func(c claims) { delete(c, "email"); c["common_name"] = "abc.access" }),
		"unknown key":    signToken(testKey(1), "kid-9", "RS256", goodClaims(now)),
		"too long":       strings.Repeat("a", accessTokenMax+1),
	} {
		if email, err := v.verify(ctx, token); err == nil {
			t.Errorf("%s: accepted for %q", name, email)
		}
	}

	// Within the minute of leeway; a single audience as a string; the email in another case.
	for name, token := range map[string]string{
		"exp a moment ago":  with(func(c claims) { c["exp"] = now.Add(-30 * time.Second).Unix() }),
		"nbf in a moment":   with(func(c claims) { c["nbf"] = now.Add(30 * time.Second).Unix() }),
		"aud as a string":   with(func(c claims) { c["aud"] = testAudience }),
		"email in capitals": with(func(c claims) { c["email"] = "SECOND@example.com" }),
	} {
		if _, err := v.verify(ctx, token); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAccessKeyRotation(t *testing.T) {
	f := newFakeAccess(t)
	clock := &testClock{t: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)}
	v := f.verifier(clock.now)
	ctx := context.Background()
	if _, err := v.verify(ctx, signToken(testKey(0), "kid-1", "RS256", goodClaims(clock.now()))); err != nil {
		t.Fatal(err)
	}
	if n := f.fetches.Load(); n != 1 {
		t.Fatalf("fetches: %d", n)
	}
	// Cached: no fetch for the next tokens.
	for i := 0; i < 3; i++ {
		v.verify(ctx, signToken(testKey(0), "kid-1", "RS256", goodClaims(clock.now())))
	}
	if n := f.fetches.Load(); n != 1 {
		t.Errorf("fetches with the key cached: %d", n)
	}

	// Cloudflare adds a key: a token with its id is refused until the keys are fetched again, at most
	// once a minute.
	newToken := func() string { return signToken(testKey(1), "kid-2", "RS256", goodClaims(clock.now())) }
	clock.advance(30 * time.Second)
	f.addKey("kid-2", &testKey(1).PublicKey)
	if _, err := v.verify(ctx, newToken()); err == nil {
		t.Error("a new key within a minute of the last fetch: accepted without a fetch")
	}
	clock.advance(31 * time.Second)
	if _, err := v.verify(ctx, newToken()); err != nil {
		t.Errorf("a new key: %v", err)
	}
	if n := f.fetches.Load(); n != 2 {
		t.Errorf("fetches after a new key: %d", n)
	}
	for i := 0; i < 5; i++ {
		v.verify(ctx, signToken(testKey(1), "kid-unknown", "RS256", goodClaims(clock.now())))
	}
	if n := f.fetches.Load(); n != 2 {
		t.Errorf("unknown keys fetched %d times within a minute", n)
	}

	// If Cloudflare can't be reached, the keys fetched earlier still work, even when an hour old.
	f.down.Store(true)
	clock.advance(2 * time.Hour)
	if _, err := v.verify(ctx, signToken(testKey(0), "kid-1", "RS256", goodClaims(clock.now()))); err != nil {
		t.Errorf("with Cloudflare down: %v", err)
	}
}

func TestAccessWithoutKeys(t *testing.T) {
	f := newFakeAccess(t)
	f.down.Store(true)
	v := f.verifier(time.Now)
	if _, err := v.verify(context.Background(), signToken(testKey(0), "kid-1", "RS256", goodClaims(time.Now()))); err == nil ||
		!strings.Contains(err.Error(), "fetching Cloudflare Access's keys") {
		t.Errorf("no keys: %v", err)
	}
}

func TestAccessTeamURL(t *testing.T) {
	for in, want := range map[string]string{
		"example-team":                               "https://example-team.cloudflareaccess.com",
		"Example-Team.cloudflareaccess.com":          "https://example-team.cloudflareaccess.com",
		"https://example-team.cloudflareaccess.com/": "https://example-team.cloudflareaccess.com",
	} {
		if got, err := accessTeamURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "https://", "team/path", "user@team", "team:443"} {
		if got, err := accessTeamURL(bad); err == nil {
			t.Errorf("%q: %q", bad, got)
		}
	}
}

func TestLoadPanelConfig(t *testing.T) {
	t.Setenv("LISTEN", ":8080")
	t.Setenv("ADMIN_LISTEN", "")
	if c, err := loadPanelConfig(); err != nil || c.listen != "" {
		t.Errorf("off: %+v %v", c, err)
	}
	t.Setenv("ADMIN_LISTEN", ":8091")
	t.Setenv("ACCESS_TEAM", "example-team")
	if _, err := loadPanelConfig(); err == nil || !strings.Contains(err.Error(), "set ACCESS_AUD, ADMIN_EMAILS too") {
		t.Errorf("missing settings: %v", err)
	}
	t.Setenv("ACCESS_AUD", testAudience)
	t.Setenv("ADMIN_EMAILS", "admin@example.com, second@example.com")
	c, err := loadPanelConfig()
	if err != nil || c.teamURL != "https://example-team.cloudflareaccess.com" || len(c.emails) != 2 {
		t.Errorf("complete: %+v %v", c, err)
	}
	t.Setenv("ADMIN_EMAILS", "admin")
	if _, err := loadPanelConfig(); err == nil {
		t.Error("an address without @")
	}
	t.Setenv("ADMIN_EMAILS", testAdmin)
	t.Setenv("ADMIN_LISTEN", ":8080")
	if _, err := loadPanelConfig(); err == nil {
		t.Error("the panel on the push port")
	}
	t.Setenv("ADMIN_LISTEN", ":8091")
	t.Setenv("ACCOUNTS", "off")
	if _, err := loadPanelConfig(); err == nil {
		t.Error("the panel without accounts")
	}
}
