package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testProject = "sipphone-test"
	// Shaped like a real FCM registration token: mixed case, ':' and '-' and '_'.
	testFCMToken = "dQw4w9WgXcQ:APA91bH-Kz_9xYq3LmN0pRsTuVwXyZaBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789" +
		"abcdefGHIJKLmnopQRSTuvwxYZ_-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789abcdefGHIJKLmnopQRSTuv"
)

// fakeGoogle plays both Google's OAuth token endpoint and the FCM v1 API.
type fakeGoogle struct {
	t   *testing.T
	key *rsa.PublicKey

	mu          sync.Mutex
	tokenCalls  int
	oauthStatus int // 0: answer with a token
	sends       []fcmCall
	answers     []fcmReply
}

type fcmCall struct {
	path, auth string
	body       map[string]any
}

type fcmReply struct {
	status int
	body   string
}

func (g *fakeGoogle) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case r.URL.Path == "/token":
		g.tokenCalls++
		if err := g.checkAssertion(r); err != nil {
			g.t.Errorf("token request: %v", err)
		}
		if g.oauthStatus != 0 {
			w.WriteHeader(g.oauthStatus)
			io.WriteString(w, `{"error":"invalid_grant","error_description":"Invalid JWT Signature."}`)
			return
		}
		fmt.Fprintf(w, `{"access_token":"access-%d","expires_in":3599,"token_type":"Bearer"}`, g.tokenCalls)
	case strings.HasSuffix(r.URL.Path, "/messages:send"):
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		g.sends = append(g.sends, fcmCall{r.URL.Path, r.Header.Get("authorization"), body})
		reply := fcmReply{200, `{"name":"projects/sipphone-test/messages/0:1"}`}
		if len(g.answers) > 0 {
			reply, g.answers = g.answers[0], g.answers[1:]
		}
		w.WriteHeader(reply.status)
		io.WriteString(w, reply.body)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// checkAssertion verifies the JWT the relay signed with the service account's key.
func (g *fakeGoogle) checkAssertion(r *http.Request) error {
	r.ParseForm()
	if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		return fmt.Errorf("grant_type %q", r.Form.Get("grant_type"))
	}
	parts := strings.Split(r.Form.Get("assertion"), ".")
	if len(parts) != 3 {
		return fmt.Errorf("assertion has %d parts", len(parts))
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(g.key, crypto.SHA256, digest[:], sig); err != nil {
		return fmt.Errorf("signature: %v", err)
	}
	var claims map[string]any
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	json.Unmarshal(raw, &claims)
	if claims["iss"] != "relay@sipphone-test.iam.gserviceaccount.com" || claims["scope"] != fcmScope ||
		!strings.HasSuffix(fmt.Sprint(claims["aud"]), "/token") {
		return fmt.Errorf("claims %v", claims)
	}
	return nil
}

func (g *fakeGoogle) answer(status int, body string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answers = append(g.answers, fcmReply{status, body})
}

func fcmError(status int, state, code string) string {
	details := ""
	if code != "" {
		details = `,"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"` + code + `"}]`
	}
	return fmt.Sprintf(`{"error":{"code":%d,"message":"x","status":"%s"%s}}`, status, state, details)
}

func testServiceAccountJSON(t *testing.T, key *rsa.PrivateKey, tokenURI string) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": testProject, "private_key_id": "key-1",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "relay@sipphone-test.iam.gserviceaccount.com", "token_uri": tokenURI,
	})
	return data
}

var (
	testRSAOnce sync.Once
	testRSAKey  *rsa.PrivateKey
)

func rsaKey(t *testing.T) *rsa.PrivateKey {
	testRSAOnce.Do(func() {
		var err error
		if testRSAKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			t.Fatal(err)
		}
	})
	return testRSAKey
}

type fcmHarness struct {
	*harness
	google *fakeGoogle
	client *fcmClient
}

func newFCMHarness(t *testing.T) *fcmHarness {
	t.Helper()
	h := newHarness(t)
	google, client := fakeFCM(t)
	h.relay.fcm = client
	return &fcmHarness{harness: h, google: google, client: client}
}

// fakeFCM is a fake Google and an FCM client that sends to it.
func fakeFCM(t *testing.T) (*fakeGoogle, *fcmClient) {
	t.Helper()
	key := rsaKey(t)
	google := &fakeGoogle{t: t, key: &key.PublicKey}
	server := httptest.NewServer(google)
	t.Cleanup(server.Close)

	account, parsed, err := loadServiceAccount(string(testServiceAccountJSON(t, key, server.URL+"/token")), "")
	if err != nil {
		t.Fatal(err)
	}
	return google, newFCMClient(account, parsed, server.URL, server.Client())
}

func fcmRequest(fields map[string]any) string {
	return request(merge(map[string]any{
		"provider": "fcm", "token": testFCMToken, "project": testProject, "environment": nil,
	}, fields))
}

func merge(a, b map[string]any) map[string]any {
	for k, v := range b {
		a[k] = v
	}
	return a
}

func TestFCMPushIsForwarded(t *testing.T) {
	h := newFCMHarness(t)
	if status, reason := h.post(fcmRequest(nil)); status != 200 || reason != "" {
		t.Fatalf("got %d %q, want 200", status, reason)
	}
	if status, _ := h.post(fcmRequest(map[string]any{"type": "cancel"})); status != 200 {
		t.Fatalf("cancel: status %d", status)
	}
	if len(h.google.sends) != 2 || h.google.tokenCalls != 1 {
		t.Fatalf("%d sends, %d token requests; want 2 sends on one access token", len(h.google.sends), h.google.tokenCalls)
	}
	call := h.google.sends[0]
	if call.path != "/v1/projects/sipphone-test/messages:send" || call.auth != "Bearer access-1" {
		t.Errorf("path %q, authorization %q", call.path, call.auth)
	}
	message, _ := call.body["message"].(map[string]any)
	if message["token"] != testFCMToken {
		t.Errorf("token changed on the way: %v", message["token"])
	}
	data, _ := message["data"].(map[string]any)
	want := map[string]any{"v": "1", "type": "call", "callId": "1703412345.123", "enc": testEnc}
	if len(data) != len(want) {
		t.Errorf("data %v, want %v", data, want)
	}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("data[%s] = %v, want %v", k, data[k], v)
		}
	}
	android, _ := message["android"].(map[string]any)
	if android["priority"] != "HIGH" || android["ttl"] != "30s" {
		t.Errorf("android options %v", android)
	}
	if _, ok := message["notification"]; ok {
		t.Error("a notification block would let Android show it without waking the app")
	}
	if len(h.prod.calls)+len(h.sandbox.calls) != 0 {
		t.Error("an FCM push reached APNs")
	}
}

func TestFCMAccessTokenIsRenewedBeforeItExpires(t *testing.T) {
	h := newFCMHarness(t)
	now := time.Now()
	h.client.now = func() time.Time { return now }
	h.post(fcmRequest(nil))
	now = now.Add(50 * time.Minute)
	h.post(fcmRequest(nil))
	if h.google.tokenCalls != 1 {
		t.Fatalf("token renewed after 50 minutes (%d requests)", h.google.tokenCalls)
	}
	now = now.Add(5 * time.Minute) // 55 minutes: within 5 minutes of the hour
	h.post(fcmRequest(nil))
	if h.google.tokenCalls != 2 || h.google.sends[2].auth != "Bearer access-2" {
		t.Fatalf("%d token requests, last authorization %q", h.google.tokenCalls, h.google.sends[2].auth)
	}
}

func TestFCMErrorsBecomeAPNsAnswers(t *testing.T) {
	h := newFCMHarness(t)
	cases := []struct {
		status      int
		state, code string
		wantStatus  int
		wantReason  string
	}{
		{404, "NOT_FOUND", "UNREGISTERED", 410, "Unregistered"},
		{400, "INVALID_ARGUMENT", "INVALID_ARGUMENT", 400, "BadDeviceToken"},
		{403, "PERMISSION_DENIED", "SENDER_ID_MISMATCH", 400, "DeviceTokenNotForTopic"},
		{429, "RESOURCE_EXHAUSTED", "QUOTA_EXCEEDED", 429, "TooManyRequests"},
		{503, "UNAVAILABLE", "UNAVAILABLE", 503, "ServiceUnavailable"},
		{500, "INTERNAL", "INTERNAL", 503, "InternalServerError"},
		// The relay's key can't send: the module must not forget the phone for it.
		{403, "PERMISSION_DENIED", "", 502, "FCMAuthFailed"},
		{404, "NOT_FOUND", "", 404, "FCM NOT_FOUND"},
	}
	for _, c := range cases {
		h.google.answer(c.status, fcmError(c.status, c.state, c.code))
		if status, reason := h.post(fcmRequest(nil)); status != c.wantStatus || reason != c.wantReason {
			t.Errorf("FCM %d %s/%s: got %d %q, want %d %q", c.status, c.state, c.code, status, reason, c.wantStatus, c.wantReason)
		}
	}
}

func TestFCMRevokedAccessTokenIsReplaced(t *testing.T) {
	h := newFCMHarness(t)
	h.google.answer(401, fcmError(401, "UNAUTHENTICATED", ""))
	if status, _ := h.post(fcmRequest(nil)); status != 200 {
		t.Fatalf("status %d, want 200 after a new access token", status)
	}
	if h.google.tokenCalls != 2 || len(h.google.sends) != 2 || h.google.sends[1].auth != "Bearer access-2" {
		t.Fatalf("%d token requests, %d sends", h.google.tokenCalls, len(h.google.sends))
	}

	h.google.answer(401, fcmError(401, "UNAUTHENTICATED", ""))
	h.google.answer(401, fcmError(401, "UNAUTHENTICATED", ""))
	if status, reason := h.post(fcmRequest(nil)); status != 502 || reason != "FCMAuthFailed" {
		t.Fatalf("refused twice: got %d %q, want 502 FCMAuthFailed", status, reason)
	}
}

func TestFCMRefusedServiceAccount(t *testing.T) {
	h := newFCMHarness(t)
	h.google.oauthStatus = 400
	if status, reason := h.post(fcmRequest(nil)); status != 502 || reason != "FCMAuthFailed" {
		t.Fatalf("got %d %q, want 502 FCMAuthFailed", status, reason)
	}
	if len(h.google.sends) != 0 || h.google.tokenCalls != 1 {
		t.Fatalf("%d sends, %d token requests", len(h.google.sends), h.google.tokenCalls)
	}
}

func TestFCMOtherProjectIsRefused(t *testing.T) {
	h := newFCMHarness(t)
	status, reason := h.post(fcmRequest(map[string]any{"project": "someone-elses-app"}))
	if status != 400 || reason != "DeviceTokenNotForTopic" {
		t.Fatalf("got %d %q, want 400 DeviceTokenNotForTopic", status, reason)
	}
	if len(h.google.sends) != 0 {
		t.Fatal("sent to FCM anyway")
	}
}

func TestFCMWithoutServiceAccount(t *testing.T) {
	h := newHarness(t)
	if status, reason := h.post(fcmRequest(nil)); status != 503 || reason != "FCMNotConfigured" {
		t.Fatalf("got %d %q, want 503 FCMNotConfigured", status, reason)
	}
	if status, _ := h.post(request(nil)); status != 200 || len(h.prod.calls) != 1 {
		t.Fatalf("APNs push: status %d, %d calls", status, len(h.prod.calls))
	}
}

func TestFCMTokensKeepTheirCaseInTheLimit(t *testing.T) {
	h := newFCMHarness(t)
	h.relay.perToken = newLimiter(1, 0.001) // one push, then about one a day
	lower := strings.ToLower(testFCMToken)
	if status, _ := h.post(fcmRequest(nil)); status != 200 {
		t.Fatalf("first token: %d", status)
	}
	if status, _ := h.post(fcmRequest(map[string]any{"token": lower})); status != 200 {
		t.Fatalf("the same token in lower case is another phone's, with its own limit: %d", status)
	}
	if status, _ := h.post(fcmRequest(nil)); status != 429 {
		t.Fatalf("first token again: %d, want 429", status)
	}
	if h.google.sends[1].body["message"].(map[string]any)["token"] != lower {
		t.Fatal("token case changed")
	}
}

func TestInvalidFCMRequestsAreRefused(t *testing.T) {
	h := newFCMHarness(t)
	cases := map[string]string{
		"unknown provider":    fcmRequest(map[string]any{"provider": "hms"}),
		"short token":         fcmRequest(map[string]any{"token": "abc:def"}),
		"token characters":    fcmRequest(map[string]any{"token": strings.Repeat("a", 60) + "/" + strings.Repeat("b", 60)}),
		"no project":          fcmRequest(map[string]any{"project": nil}),
		"project characters":  fcmRequest(map[string]any{"project": "Sipphone_Test"}),
		"environment for FCM": fcmRequest(map[string]any{"environment": "production"}),
		"project for APNs":    request(map[string]any{"project": testProject}),
		"hex token as APNs":   request(map[string]any{"token": testFCMToken}),
	}
	for name, body := range cases {
		if status, reason := h.post(body); status != 400 || !strings.HasPrefix(reason, "BadRequest") {
			t.Errorf("%s: got %d %q, want 400 BadRequest", name, status, reason)
		}
	}
	if len(h.google.sends) != 0 || len(h.prod.calls) != 0 {
		t.Errorf("invalid requests were sent: %d FCM, %d APNs", len(h.google.sends), len(h.prod.calls))
	}
}

func TestLoadServiceAccount(t *testing.T) {
	data := testServiceAccountJSON(t, rsaKey(t), "https://oauth2.googleapis.com/token")
	dir := t.TempDir()
	file := filepath.Join(dir, "key.json")
	os.WriteFile(file, data, 0o600)

	for name, load := range map[string]func() (*serviceAccount, *rsa.PrivateKey, error){
		"JSON": func() (*serviceAccount, *rsa.PrivateKey, error) { return loadServiceAccount(string(data), "") },
		"base64": func() (*serviceAccount, *rsa.PrivateKey, error) {
			return loadServiceAccount(base64.StdEncoding.EncodeToString(data), "")
		},
		"file": func() (*serviceAccount, *rsa.PrivateKey, error) { return loadServiceAccount("", file) },
	} {
		account, key, err := load()
		if err != nil || account == nil || key == nil || account.ProjectID != testProject {
			t.Errorf("%s: %v %v", name, account, err)
		}
	}
	if account, _, err := loadServiceAccount("", filepath.Join(dir, "missing.json")); account != nil || err != nil {
		t.Errorf("no key should leave Android off without an error: %v %v", account, err)
	}
	for name, value := range map[string]string{
		"not base64":    "###",
		"not JSON":      base64.StdEncoding.EncodeToString([]byte("hello")),
		"wrong type":    strings.Replace(string(data), `"service_account"`, `"authorized_user"`, 1),
		"APNs key":      "-----BEGIN PRIVATE KEY-----\nMIGT\n-----END PRIVATE KEY-----",
		"no project id": strings.Replace(string(data), `"project_id":"sipphone-test"`, `"project_id":""`, 1),
	} {
		if _, _, err := loadServiceAccount(value, ""); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
