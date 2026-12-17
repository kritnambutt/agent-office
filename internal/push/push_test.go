package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kritnambutt/agent-office/internal/protocol"
)

// browser is a subscribed browser's half: its key pair and auth secret, and what it decrypts.
type browser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T) browser {
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	return browser{k, auth}
}

func (b browser) p256dh() string { return b64.EncodeToString(b.key.PublicKey().Bytes()) }

// decrypt is the browser's side of RFC 8291.
func (b browser) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != recordSize || idlen != 65 {
		t.Fatalf("header: rs %d idlen %d", rs, idlen)
	}
	server, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := b.key.ECDH(server)
	info := append(append([]byte("WebPush: info\x00"), b.key.PublicKey().Bytes()...), server.Bytes()...)
	ikm, _ := hkdf.Key(sha256.New, shared, b.auth, string(info), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatalf("last record delimiter %d", plain[len(plain)-1])
	}
	return plain[:len(plain)-1]
}

func TestEncryptRoundTrip(t *testing.T) {
	b := newBrowser(t)
	body, err := encrypt([]byte(`{"title":"hi"}`), b.key.PublicKey().Bytes(), b.auth)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(b.decrypt(t, body)); got != `{"title":"hi"}` {
		t.Fatalf("decrypted %q", got)
	}
	if _, err := encrypt(make([]byte, 5000), b.key.PublicKey().Bytes(), b.auth); err == nil {
		t.Fatal("a payload over one record was encrypted")
	}
}

func TestVapidSigns(t *testing.T) {
	p := Open(t.TempDir())
	h, err := p.vapid("https://fcm.googleapis.com/fcm/send/abc", time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	tok, key, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !ok || key != p.Key() {
		t.Fatalf("header %q", h)
	}
	parts := strings.Split(tok, ".")
	claims, _ := b64.DecodeString(parts[1])
	var c map[string]any
	json.Unmarshal(claims, &c)
	if c["aud"] != "https://fcm.googleapis.com" || c["exp"] != float64(1000+12*3600) || c["sub"] != contact {
		t.Fatalf("claims %v", c)
	}
	pub, _ := b64.DecodeString(key)
	pk, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub)
	if err != nil {
		t.Fatal(err)
	}
	sig, _ := b64.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pk, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature doesn't verify")
	}
}

func TestKeyIsKept(t *testing.T) {
	dir := t.TempDir()
	a, b := Open(dir), Open(dir)
	if a.Key() != b.Key() || len(a.Key()) != 87 {
		t.Fatalf("key %q then %q", a.Key(), b.Key())
	}
}

func TestSubscribeRefusesOtherHosts(t *testing.T) {
	p := Open(t.TempDir())
	b := newBrowser(t)
	auth := b64.EncodeToString(b.auth)
	for _, e := range []string{"http://fcm.googleapis.com/x", "https://example.com/x", "https://127.0.0.1/x", "https://fcm.googleapis.com:8443/x", "nonsense"} {
		if p.Subscribe(e, b.p256dh(), auth, "Ann") == "" {
			t.Errorf("%s was taken", e)
		}
	}
	if p.Subscribe("https://web.push.apple.com/x", "short", auth, "Ann") == "" || p.Subscribe("https://web.push.apple.com/x", b.p256dh(), "short", "Ann") == "" {
		t.Error("a bad key was taken")
	}
	if p.Count() != 0 {
		t.Fatalf("%d subscriptions", p.Count())
	}
}

// service is a push service: it hands each push's decrypted message on, and answers with status.
type service struct {
	srv    *httptest.Server
	got    chan Message
	mu     sync.Mutex
	status int
	urgent []string
}

func newService(t *testing.T, b browser) *service {
	s := &service{got: make(chan Message, 10), status: 201}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
			t.Errorf("headers %v", r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		var m Message
		json.Unmarshal(b.decrypt(t, body), &m)
		s.mu.Lock()
		s.urgent = append(s.urgent, r.Header.Get("Urgency"))
		w.WriteHeader(s.status)
		s.mu.Unlock()
		s.got <- m
	}))
	t.Cleanup(s.srv.Close)
	old := allowed
	allowed = func(u *url.URL) bool { return u.Host == strings.TrimPrefix(s.srv.URL, "https://") }
	t.Cleanup(func() { allowed = old })
	return s
}

func (s *service) next(t *testing.T) Message {
	t.Helper()
	select {
	case m := <-s.got:
		return m
	case <-time.After(3 * time.Second):
		t.Fatal("no push came")
	}
	return Message{}
}

func TestWorkerWaitingIsPushed(t *testing.T) {
	old := Settle
	Settle = 20 * time.Millisecond
	t.Cleanup(func() { Settle = old })
	b := newBrowser(t)
	svc := newService(t, b)
	dir := t.TempDir()
	p := Open(dir)
	p.client = svc.srv.Client()
	if why := p.Subscribe(svc.srv.URL+"/sub/1", b.p256dh(), b64.EncodeToString(b.auth), "Ann"); why != "" {
		t.Fatal(why)
	}
	if m := svc.next(t); m.Tag != "agent-office-on" {
		t.Fatalf("first push %+v", m)
	}
	if Open(dir).Count() != 1 {
		t.Fatal("the subscription wasn't kept")
	}

	ask := "May I run the tests?"
	w := protocol.WorkerInfo{Id: "w1", Name: "Bea", Kind: "agent", Status: "working", Task: &protocol.WorkerTask{Name: "Fix login"}}
	p.OnWorker(w, "shop")
	w.Status, w.Activity = "needs_input", &ask
	p.OnWorker(w, "shop")
	m := svc.next(t)
	if m.Title != "🙋 Bea needs you · shop" || m.Body != "Fix login\nMay I run the tests?" || m.Tag != "worker-w1" || m.URL != "/lite?worker=w1" || !m.Sticky {
		t.Fatalf("push %+v", m)
	}
	svc.mu.Lock()
	if svc.urgent[len(svc.urgent)-1] != "high" {
		t.Error("needs input wasn't urgent")
	}
	svc.mu.Unlock()

	// Someone opened its terminal before it settled: no push.
	w.Status = "working"
	p.OnWorker(w, "shop")
	w.Status, w.Viewers = "done", []string{"Ann"}
	p.OnWorker(w, "shop")
	select {
	case m := <-svc.got:
		t.Fatalf("pushed while someone watched: %+v", m)
	case <-time.After(100 * time.Millisecond):
	}

	// The push service says the subscription is gone: it's forgotten.
	svc.mu.Lock()
	svc.status = http.StatusGone
	svc.mu.Unlock()
	w.Status, w.Viewers = "working", nil
	p.OnWorker(w, "shop")
	w.Status = "done"
	p.OnWorker(w, "shop")
	if m := svc.next(t); m.Title != "✅ Bea is done · shop" || m.Sticky {
		t.Fatalf("push %+v", m)
	}
	deadline := time.Now().Add(time.Second)
	for p.Count() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if p.Count() != 0 {
		t.Fatal("a gone subscription was kept")
	}
}
