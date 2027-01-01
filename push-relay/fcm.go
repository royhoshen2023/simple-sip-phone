package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// The Android app is woken through Firebase Cloud Messaging (FCM). Google's HTTP v1 API wants an
// OAuth access token, which the relay gets by signing a JWT with the Firebase project's service
// account key: the Android counterpart of the APNs .p8 key, and kept the same way (NAS .env only).

const (
	fcmScope = "https://www.googleapis.com/auth/firebase.messaging"
	// Google's access tokens last an hour; a new one is fetched 5 minutes before that.
	fcmTokenMargin = 5 * time.Minute
)

// serviceAccount is the key file Firebase's console downloads (Project settings, Service accounts).
type serviceAccount struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id"`
	PrivateKeyID string `json:"private_key_id"`
	PrivateKey   string `json:"private_key"`
	ClientEmail  string `json:"client_email"`
	TokenURI     string `json:"token_uri"`
}

// loadServiceAccount reads the key from FCM_SERVICE_ACCOUNT (the JSON, or base64 of it) if set,
// else from the file. No key at all is not an error: the relay then sends only to iPhones.
func loadServiceAccount(value, path string) (*serviceAccount, *rsa.PrivateKey, error) {
	var data []byte
	source := "FCM_SERVICE_ACCOUNT"
	if v := strings.TrimSpace(value); v != "" {
		if strings.HasPrefix(v, "{") {
			data = []byte(v)
		} else {
			decoded, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), ""))
			if err != nil {
				return nil, nil, errors.New("FCM_SERVICE_ACCOUNT: neither the key file's JSON nor base64 of it")
			}
			data = decoded
		}
	} else {
		read, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("Firebase key file %s: %w", path, err)
		}
		data, source = read, path
	}

	var account serviceAccount
	if err := json.Unmarshal(data, &account); err != nil {
		return nil, nil, fmt.Errorf("%s: not a service account key file: %w", source, err)
	}
	switch {
	case account.Type != "service_account":
		return nil, nil, fmt.Errorf(`%s: "type" is %q, not "service_account"`, source, account.Type)
	case account.ProjectID == "" || account.ClientEmail == "" || account.PrivateKey == "":
		return nil, nil, fmt.Errorf("%s: project_id, client_email or private_key is missing", source)
	}
	if account.TokenURI == "" {
		account.TokenURI = "https://oauth2.googleapis.com/token"
	}
	block, _ := pem.Decode([]byte(account.PrivateKey))
	if block == nil {
		return nil, nil, fmt.Errorf("%s: private_key isn't a PEM key", source)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: private_key: %w", source, err)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, nil, fmt.Errorf("%s: private_key isn't an RSA key", source)
	}
	return &account, key, nil
}

// fcmSender is what the relay needs from FCM; tests replace the real client's servers.
type fcmSender interface {
	send(ctx context.Context, project, deviceToken string, data map[string]string) (apnsResult, error)
}

// fcmClient sends data messages for one Firebase project.
type fcmClient struct {
	account *serviceAccount
	key     *rsa.PrivateKey
	baseURL string // https://fcm.googleapis.com
	http    *http.Client
	now     func() time.Time

	mu      sync.Mutex
	access  string
	expires time.Time
}

func newFCMClient(account *serviceAccount, key *rsa.PrivateKey, baseURL string, client *http.Client) *fcmClient {
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.ForceAttemptHTTP2 = true
		transport.IdleConnTimeout = 10 * time.Minute
		client = &http.Client{Timeout: 8 * time.Second, Transport: transport}
	}
	return &fcmClient{account: account, key: key, baseURL: strings.TrimRight(baseURL, "/"), http: client, now: time.Now}
}

// errFCMAuth means Google refused the service account (a revoked key, a deleted account).
type errFCMAuth struct{ detail string }

func (e errFCMAuth) Error() string { return "Google refused the service account: " + e.detail }

// accessToken returns the cached OAuth token, or gets a new one with a signed JWT.
func (c *fcmClient) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.access != "" && now.Before(c.expires.Add(-fcmTokenMargin)) {
		return c.access, nil
	}

	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": c.account.PrivateKeyID})
	claims, _ := json.Marshal(map[string]any{
		"iss": c.account.ClientEmail, "scope": fcmScope, "aud": c.account.TokenURI,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	input := b64url(header) + "." + b64url(claims)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {input + "." + b64url(sig)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.account.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var parsed struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &parsed)
	if resp.StatusCode != http.StatusOK || parsed.AccessToken == "" {
		detail := strings.TrimSpace(parsed.Error + " " + parsed.Description)
		if detail == "" {
			detail = resp.Status
		}
		return "", errFCMAuth{detail}
	}
	if parsed.ExpiresIn <= 0 {
		parsed.ExpiresIn = 3600
	}
	c.access = parsed.AccessToken
	c.expires = now.Add(time.Duration(parsed.ExpiresIn) * time.Second)
	return c.access, nil
}

// dropToken forgets the access token if it's still the one FCM refused.
func (c *fcmClient) dropToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.access == token {
		c.access = ""
	}
}

// send posts a high-priority data message and answers the way APNs would (see fcmAnswer), so the
// module handles both the same way. A project other than the relay's can't be served.
func (c *fcmClient) send(ctx context.Context, project, deviceToken string, data map[string]string) (apnsResult, error) {
	if project != c.account.ProjectID {
		return apnsResult{status: http.StatusBadRequest, reason: "DeviceTokenNotForTopic"}, nil
	}
	res, err := c.post(ctx, deviceToken, data)
	if err == nil && res.status == http.StatusUnauthorized {
		// The cached access token was revoked early: get a new one and try once more.
		res, err = c.post(ctx, deviceToken, data)
	} else if err != nil && ctx.Err() == nil && !errors.As(err, new(errFCMAuth)) {
		// A pooled connection Google has closed fails once; try again on a new one.
		res, err = c.post(ctx, deviceToken, data)
	}
	var auth errFCMAuth
	if errors.As(err, &auth) {
		return apnsResult{status: http.StatusBadGateway, reason: "FCMAuthFailed"}, nil
	}
	if err == nil && res.status == http.StatusUnauthorized {
		return apnsResult{status: http.StatusBadGateway, reason: "FCMAuthFailed"}, nil
	}
	return res, err
}

func (c *fcmClient) post(ctx context.Context, deviceToken string, data map[string]string) (apnsResult, error) {
	access, err := c.accessToken(ctx)
	if err != nil {
		return apnsResult{}, err
	}
	message := map[string]any{"message": map[string]any{
		"token": deviceToken,
		"data":  data,
		// HIGH wakes the phone at once and lets the app start its call service; a call is worth
		// nothing after 30 seconds, so FCM drops it rather than deliver it late.
		"android": map[string]any{"priority": "HIGH", "ttl": "30s"},
	}}
	payload, _ := json.Marshal(message)
	endpoint := c.baseURL + "/v1/projects/" + url.PathEscape(c.account.ProjectID) + "/messages:send"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return apnsResult{}, err
	}
	req.Header.Set("authorization", "Bearer "+access)
	req.Header.Set("content-type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return apnsResult{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode == http.StatusOK {
		return apnsResult{status: http.StatusOK}, nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		// Refused access token: send() gets a new one and tries once more.
		c.dropToken(access)
		return apnsResult{status: http.StatusUnauthorized}, nil
	}
	return fcmAnswer(resp.StatusCode, body), nil
}

// fcmAnswer turns FCM's error into the APNs answer the module already acts on:
// 410 forgets the phone, BadDeviceToken and DeviceTokenNotForTopic forget the token.
func fcmAnswer(status int, body []byte) apnsResult {
	var parsed struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				Type      string `json:"@type"`
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &parsed)
	code := parsed.Error.Status
	for _, d := range parsed.Error.Details {
		if strings.HasSuffix(d.Type, "google.firebase.fcm.v1.FcmError") && d.ErrorCode != "" {
			code = d.ErrorCode
		}
	}
	switch code {
	case "UNREGISTERED":
		return apnsResult{status: http.StatusGone, reason: "Unregistered"}
	case "INVALID_ARGUMENT":
		// The message itself is fixed and checked, so it's the token.
		return apnsResult{status: http.StatusBadRequest, reason: "BadDeviceToken"}
	case "SENDER_ID_MISMATCH":
		return apnsResult{status: http.StatusBadRequest, reason: "DeviceTokenNotForTopic"}
	case "PERMISSION_DENIED", "UNAUTHENTICATED", "THIRD_PARTY_AUTH_ERROR":
		// The relay's key can't send (the FCM API is off, or the account lacks the role): not the phone's fault.
		return apnsResult{status: http.StatusBadGateway, reason: "FCMAuthFailed"}
	case "QUOTA_EXCEEDED", "RESOURCE_EXHAUSTED":
		return apnsResult{status: http.StatusTooManyRequests, reason: "TooManyRequests"}
	case "UNAVAILABLE":
		return apnsResult{status: http.StatusServiceUnavailable, reason: "ServiceUnavailable"}
	case "INTERNAL":
		return apnsResult{status: http.StatusServiceUnavailable, reason: "InternalServerError"}
	}
	if code == "" {
		code = http.StatusText(status)
	}
	return apnsResult{status: status, reason: "FCM " + code}
}
