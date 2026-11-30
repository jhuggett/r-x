// Package webpush sends Web Push messages: RFC 8291 message encryption (aes128gcm, RFC 8188)
// with an RFC 8292 VAPID JWT, on the standard library alone (crypto/ecdh, crypto/hkdf,
// crypto/aes and crypto/ecdsa).
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// RecordSize is the aes128gcm record size used for every message: one record, so a payload can
// be at most MaxPayload bytes.
const RecordSize = 4096

// MaxPayload is the largest plaintext Encrypt takes (the record size less the padding delimiter
// and the GCM tag).
const MaxPayload = RecordSize - 17

// Keys are a subscription's keys, base64url as PushSubscription.toJSON() gives them.
type Keys struct {
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// Subscription is what a browser's PushManager.subscribe() returns.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     Keys   `json:"keys"`
}

// B64 decodes base64url with or without padding (browsers send it without; some with).
func B64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	s = strings.NewReplacer("+", "-", "/", "_").Replace(s)
	return base64.RawURLEncoding.DecodeString(s)
}

func enc(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// GenerateKey makes a VAPID key pair (ECDSA P-256).
func GenerateKey() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// EncodePrivate is the private key's 32-byte scalar, base64url.
func EncodePrivate(k *ecdsa.PrivateKey) (string, error) {
	b, err := k.Bytes()
	if err != nil {
		return "", err
	}
	return enc(b), nil
}

// DecodePrivate reverses EncodePrivate.
func DecodePrivate(s string) (*ecdsa.PrivateKey, error) {
	b, err := B64(s)
	if err != nil {
		return nil, err
	}
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), b)
}

// PublicKey is the uncompressed public point (65 bytes), base64url: the applicationServerKey
// browsers subscribe with.
func PublicKey(k *ecdsa.PrivateKey) string {
	b, _ := k.PublicKey.Bytes()
	return enc(b)
}

// Encrypt encrypts a push message for a subscription's keys (RFC 8291), with a fresh salt and
// ephemeral key. The result is the request body for Content-Encoding: aes128gcm.
func Encrypt(plaintext []byte, keys Keys) ([]byte, error) {
	ua, err := B64(keys.P256dh)
	if err != nil {
		return nil, fmt.Errorf("p256dh: %w", err)
	}
	auth, err := B64(keys.Auth)
	if err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return encrypt(plaintext, ua, auth, salt, as)
}

// encrypt is Encrypt with the salt and the application server's ephemeral key given, for the
// RFC's test vector.
func encrypt(plaintext, uaPublic, authSecret, salt []byte, as *ecdh.PrivateKey) ([]byte, error) {
	if len(plaintext) > MaxPayload {
		return nil, fmt.Errorf("payload is %d bytes, over %d", len(plaintext), MaxPayload)
	}
	if len(authSecret) != 16 {
		return nil, errors.New("auth secret must be 16 bytes")
	}
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("p256dh: %w", err)
	}
	cek, nonce, err := deriveKeys(as, ua, ua.Bytes(), as.PublicKey().Bytes(), authSecret, salt)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(cek)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	header := make([]byte, 0, 21+len(asPub))
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, RecordSize)
	header = append(header, byte(len(asPub)))
	header = append(header, asPub...)
	padded := append(append([]byte{}, plaintext...), 0x02) // the last record's delimiter, no padding
	return gcm.Seal(header, nonce, padded, nil), nil
}

// Decrypt is the user agent's side of Encrypt: it opens a message body with the subscription's
// private key and auth secret. rux uses it in tests and in its local test push service.
func Decrypt(body []byte, ua *ecdh.PrivateKey, authSecret []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("short body")
	}
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if len(body) < 21+idlen {
		return nil, errors.New("short header")
	}
	asPub, ct := body[21:21+idlen], body[21+idlen:]
	if rs < 18 || uint32(len(ct)) > rs {
		return nil, errors.New("only single-record messages are supported")
	}
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		return nil, fmt.Errorf("key id: %w", err)
	}
	cek, nonce, err := deriveKeys(ua, as, ua.PublicKey().Bytes(), asPub, authSecret, salt)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(cek)
	if err != nil {
		return nil, err
	}
	pt, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, err
	}
	pt = bytes.TrimRight(pt, "\x00")
	if len(pt) == 0 || pt[len(pt)-1] != 0x02 {
		return nil, errors.New("bad padding delimiter")
	}
	return pt[:len(pt)-1], nil
}

// deriveKeys is RFC 8291 section 3.4 and RFC 8188 section 2.2: the content encryption key and
// nonce from the ECDH secret, the auth secret and the salt. priv and peer are either side's keys.
func deriveKeys(priv *ecdh.PrivateKey, peer *ecdh.PublicKey, uaPub, asPub, authSecret, salt []byte) (cek, nonce []byte, err error) {
	secret, err := priv.ECDH(peer)
	if err != nil {
		return nil, nil, err
	}
	keyInfo := append(append([]byte("WebPush: info\x00"), uaPub...), asPub...)
	prkKey, err := hkdf.Extract(sha256.New, secret, authSecret)
	if err != nil {
		return nil, nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(keyInfo), 32)
	if err != nil {
		return nil, nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	if nonce, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12); err != nil {
		return nil, nil, err
	}
	return cek, nonce, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// VAPIDAuth is the Authorization header for a push to endpoint (RFC 8292): "vapid t=JWT, k=KEY",
// where the JWT is ES256 over {aud: the endpoint's origin, exp, sub}.
func VAPIDAuth(endpoint string, key *ecdsa.PrivateKey, subject string, exp time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("bad endpoint %q", endpoint)
	}
	head := enc([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": exp.Unix(), "sub": subject})
	signing := head + "." + enc(claims)
	h := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + enc(sig) + ", k=" + PublicKey(key), nil
}

// Urgency is the Urgency header (RFC 8030 section 5.3).
type Urgency string

const (
	UrgencyVeryLow Urgency = "very-low"
	UrgencyLow     Urgency = "low"
	UrgencyNormal  Urgency = "normal"
	UrgencyHigh    Urgency = "high"
)

// Options for Send.
type Options struct {
	Key     *ecdsa.PrivateKey // the VAPID key
	Subject string            // the JWT's sub: a mailto: or https: contact
	TTL     time.Duration     // how long the push service keeps an undelivered message (default 12h)
	Urgency Urgency           // default normal
	Topic   string            // replaces an undelivered message with the same topic (≤32 base64url characters)
	Client  *http.Client      // default http.DefaultClient
}

// ErrGone is returned (wrapped) when the push service says the subscription no longer exists
// (404 or 410): the caller should forget it.
var ErrGone = errors.New("subscription is gone")

// Send encrypts payload and posts it to the subscription's endpoint. It returns the push
// service's status code; an error for anything but 2xx, wrapping ErrGone for 404 and 410.
func Send(ctx context.Context, sub Subscription, payload []byte, o Options) (int, error) {
	if o.Key == nil {
		return 0, errors.New("no VAPID key")
	}
	body, err := Encrypt(payload, sub.Keys)
	if err != nil {
		return 0, err
	}
	auth, err := VAPIDAuth(sub.Endpoint, o.Key, o.Subject, time.Now().Add(12*time.Hour))
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	ttl := o.TTL
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl/time.Second)))
	req.Header.Set("Urgency", string(cmp(o.Urgency, UrgencyNormal)))
	if t := Topic(o.Topic); t != "" {
		req.Header.Set("Topic", t)
	}
	c := o.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		return resp.StatusCode, fmt.Errorf("%w (%s)", ErrGone, resp.Status)
	case resp.StatusCode/100 != 2:
		return resp.StatusCode, fmt.Errorf("push service: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return resp.StatusCode, nil
}

// Topic makes s a valid Topic header: at most 32 characters of the base64url alphabet. Anything
// else is hashed. "" stays "".
func Topic(s string) string {
	if s == "" {
		return ""
	}
	ok := len(s) <= 32
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			ok = false
		}
	}
	if ok {
		return s
	}
	h := sha256.Sum256([]byte(s))
	return enc(h[:])[:32]
}

func cmp[T comparable](a, b T) T {
	var zero T
	if a != zero {
		return a
	}
	return b
}
