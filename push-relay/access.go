package main

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Cloudflare Access signs in whoever opens the admin panel, and adds a signed token (a JWT) to every
// request it passes on, in Cf-Access-Jwt-Assertion. The panel checks it itself, so a mistake in
// Cloudflare's settings can't open the panel: the signature with the team's keys, the application
// (aud), the team (iss), the time, and that the email is one of ADMIN_EMAILS.
//
// https://developers.cloudflare.com/cloudflare-one/access-controls/applications/http-apps/authorization-cookie/validating-json/

const (
	accessKeysFresh = time.Hour        // the team's keys are fetched again after this
	accessRetry     = time.Minute      // at most one fetch a minute for an unknown key
	accessLeeway    = time.Minute      // clock difference allowed for exp and nbf
	accessTokenMax  = 16 * 1024        // a longer header isn't a token
	accessKeysMax   = 1024 * 1024      // the certs answer is a few KB
	accessFetchWait = 10 * time.Second // for the certs endpoint
)

// accessHeader carries Cloudflare Access's token to the relay.
const accessHeader = "Cf-Access-Jwt-Assertion"

type accessVerifier struct {
	issuer   string // https://<team>.cloudflareaccess.com
	audience string // the Access application's AUD tag
	certsURL string
	emails   map[string]bool // lower case
	client   *http.Client
	now      func() time.Time

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time // when keys were fetched
	tried   time.Time // the last fetch, even one that failed
}

// accessTeamURL turns ACCESS_TEAM ("team", "team.cloudflareaccess.com" or its https:// address)
// into the team's address.
func accessTeamURL(team string) (string, error) {
	team = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(team), "https://"), "/")
	if team == "" || strings.ContainsAny(team, "/:@ ") {
		return "", fmt.Errorf("ACCESS_TEAM %q should be your Cloudflare Zero Trust team domain, e.g. yourteam.cloudflareaccess.com", team)
	}
	if !strings.Contains(team, ".") {
		team += ".cloudflareaccess.com"
	}
	return "https://" + strings.ToLower(team), nil
}

func newAccessVerifier(teamURL, audience string, emails []string) *accessVerifier {
	v := &accessVerifier{
		issuer:   teamURL,
		audience: audience,
		certsURL: teamURL + "/cdn-cgi/access/certs",
		emails:   map[string]bool{},
		client:   &http.Client{Timeout: accessFetchWait},
		now:      time.Now,
	}
	for _, e := range emails {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			v.emails[e] = true
		}
	}
	return v
}

// verify returns the email of whoever signed in, or why the token isn't good.
func (v *accessVerifier) verify(ctx context.Context, token string) (string, error) {
	if token == "" {
		return "", errors.New("no Access token: the panel must be reached through Cloudflare Access")
	}
	if len(token) > accessTokenMax {
		return "", errors.New("the Access token is too long")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("the Access token isn't a JWT")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decodeSegment(parts[0], &header); err != nil {
		return "", fmt.Errorf("the Access token's header: %w", err)
	}
	if header.Alg != "RS256" {
		return "", fmt.Errorf("the Access token uses %q, not RS256", header.Alg)
	}
	key, err := v.key(ctx, header.Kid)
	if err != nil {
		return "", err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", errors.New("the Access token's signature isn't base64url")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig); err != nil {
		return "", errors.New("the Access token's signature doesn't match the team's key")
	}

	var claims struct {
		Aud   json.RawMessage `json:"aud"` // a string or a list
		Iss   string          `json:"iss"`
		Exp   *int64          `json:"exp"`
		Nbf   *int64          `json:"nbf"`
		Email string          `json:"email"`
	}
	if err := decodeSegment(parts[1], &claims); err != nil {
		return "", fmt.Errorf("the Access token's claims: %w", err)
	}
	if claims.Iss != v.issuer {
		return "", fmt.Errorf("the Access token is from %q, not %s", claims.Iss, v.issuer)
	}
	if !audienceHas(claims.Aud, v.audience) {
		return "", errors.New("the Access token is for another Access application (aud)")
	}
	now := v.now()
	if claims.Exp == nil || now.After(time.Unix(*claims.Exp, 0).Add(accessLeeway)) {
		return "", errors.New("the Access token has expired")
	}
	if claims.Nbf != nil && now.Add(accessLeeway).Before(time.Unix(*claims.Nbf, 0)) {
		return "", errors.New("the Access token isn't valid yet")
	}
	email := strings.ToLower(claims.Email)
	if email == "" || !v.emails[email] {
		return "", errors.New("the signed-in address isn't in ADMIN_EMAILS")
	}
	return email, nil
}

func decodeSegment(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return errors.New("not base64url")
	}
	return json.Unmarshal(b, v)
}

func audienceHas(raw json.RawMessage, want string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == want
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, a := range list {
			if a == want {
				return true
			}
		}
	}
	return false
}

// key is the team's key with this id. The keys are fetched when they're over an hour old, or for an
// id they don't have (at most once a minute). If a fetch fails, keys fetched earlier still work.
func (v *accessVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	key, ok := v.keys[kid]
	stale := now.Sub(v.fetched) > accessKeysFresh
	if (!ok || stale) && now.Sub(v.tried) >= accessRetry {
		v.tried = now
		keys, err := v.fetch(ctx)
		if err != nil {
			if !ok {
				return nil, fmt.Errorf("fetching Cloudflare Access's keys: %w", err)
			}
		} else {
			v.keys, v.fetched = keys, now
			key, ok = keys[kid]
		}
	}
	if !ok {
		return nil, errors.New("the Access token is signed with a key the team doesn't have")
	}
	return key, nil
}

func (v *accessVerifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.certsURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", v.certsURL, resp.Status)
	}
	var body struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, accessKeysMax)).Decode(&body); err != nil {
		return nil, fmt.Errorf("%s: %w", v.certsURL, err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range body.Keys {
		if k.Kty != "RSA" || k.Kid == "" {
			continue
		}
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		exp := int(new(big.Int).SetBytes(e).Int64())
		if exp < 3 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exp}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s has no RSA keys", v.certsURL)
	}
	return keys, nil
}
