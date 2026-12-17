package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/url"
	"time"
)

// recordSize is the one record's size in the aes128gcm header; a notification is far smaller.
const recordSize = 4096

// encrypt is RFC 8291's aes128gcm message for a browser with public key ua and auth secret auth:
// a key agreed with a fresh key pair of ours, its public half in the header for the browser.
func encrypt(payload, ua, auth []byte) ([]byte, error) {
	if len(payload) > recordSize-16-1-86 {
		return nil, errors.New("notification too long")
	}
	curve := ecdh.P256()
	theirs, err := curve.NewPublicKey(ua)
	if err != nil {
		return nil, err
	}
	ours, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := ours.ECDH(theirs)
	if err != nil {
		return nil, err
	}
	public := ours.PublicKey().Bytes()
	info := append(append([]byte("WebPush: info\x00"), ua...), public...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// The one and last record ends in a 2, with no padding after it.
	plain := append(append([]byte{}, payload...), 2)
	head := make([]byte, 0, 16+4+1+len(public))
	head = append(head, salt...)
	head = binary.BigEndian.AppendUint32(head, recordSize)
	head = append(head, byte(len(public)))
	head = append(head, public...)
	return gcm.Seal(head, nonce, plain, nil), nil
}

// vapid is the Authorization header for a push to endpoint (RFC 8292): a JWT for the push
// service's origin, signed with the office's key, and that key.
func (p *Push) vapid(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	head := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": contact})
	signed := head + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, p.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signed + "." + b64.EncodeToString(sig) + ", k=" + p.public, nil
}
