// Package rtcsignal implements zero-trust end-to-end encrypted WebRTC signaling
// through an untrusted rendezvous broker (HTTP offer + WebSocket host).
package rtcsignal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

const (
	roomDomain = "chamber-rtc-room-v1"
	hkdfSalt   = "chamber-rtc-v1"
	hkdfInfo   = "sdp-aead"

	RoleOffer  = "offer"
	RoleAnswer = "answer"

	MaxClockSkew = 60 * time.Second
)

var (
	ErrEmptySecret = errors.New("empty signaling secret")
	ErrDecrypt     = errors.New("signaling decryption or authentication failed")
	ErrReplay      = errors.New("duplicate signaling offer id")
	ErrExpired     = errors.New("signaling message timestamp outside allowed window")
)

// Envelope is the only structure visible to the untrusted rendezvous relay.
type Envelope struct {
	OfferID    string `json:"offerId"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
	Error      string `json:"error,omitempty"`
}

// SDPMessage is the authenticated plaintext inside Envelope.
type SDPMessage struct {
	Type string `json:"type"`
	SDP  string `json:"sdp"`
	TS   int64  `json:"ts"`
}

// DeriveRoomID derives an opaque hex room identifier from the shared secret.
// The relay sees only this derived value and cannot recover the secret.
func DeriveRoomID(secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(roomDomain))
	return hex.EncodeToString(mac.Sum(nil))
}

func deriveKey(secret string) ([]byte, error) {
	if secret == "" {
		return nil, ErrEmptySecret
	}
	return hkdf.Key(sha256.New, []byte(secret), []byte(hkdfSalt), hkdfInfo, 32)
}

func aadFor(roomID, role, offerID string) []byte {
	return []byte(roomID + "|" + role + "|" + offerID)
}

// Seal encrypts and authenticates msg for the given room, role, and offerID.
func Seal(secret, roomID, role, offerID string, msg SDPMessage) (Envelope, error) {
	key, err := deriveKey(secret)
	if err != nil {
		return Envelope{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return Envelope{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return Envelope{}, err
	}
	plain, err := json.Marshal(msg)
	if err != nil {
		return Envelope{}, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return Envelope{}, err
	}
	ct := aead.Seal(nil, nonce, plain, aadFor(roomID, role, offerID))
	return Envelope{
		OfferID:    offerID,
		Nonce:      base64.RawStdEncoding.EncodeToString(nonce),
		Ciphertext: base64.RawStdEncoding.EncodeToString(ct),
	}, nil
}

// Open verifies and decrypts env for the given room, role, and offerID.
func Open(secret, roomID, role, offerID string, env Envelope, now time.Time) (SDPMessage, error) {
	key, err := deriveKey(secret)
	if err != nil {
		return SDPMessage{}, err
	}
	if env.OfferID != offerID || offerID == "" {
		return SDPMessage{}, fmt.Errorf("%w: offer id mismatch", ErrDecrypt)
	}
	nonce, err := base64.RawStdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return SDPMessage{}, fmt.Errorf("%w: invalid nonce", ErrDecrypt)
	}
	ct, err := base64.RawStdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return SDPMessage{}, fmt.Errorf("%w: invalid ciphertext", ErrDecrypt)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return SDPMessage{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return SDPMessage{}, err
	}
	if len(nonce) != aead.NonceSize() {
		return SDPMessage{}, fmt.Errorf("%w: bad nonce length", ErrDecrypt)
	}
	plain, err := aead.Open(nil, nonce, ct, aadFor(roomID, role, offerID))
	if err != nil {
		return SDPMessage{}, fmt.Errorf("%w: %w", ErrDecrypt, err)
	}
	var msg SDPMessage
	if err := json.Unmarshal(plain, &msg); err != nil {
		return SDPMessage{}, fmt.Errorf("%w: invalid payload", ErrDecrypt)
	}
	if !now.IsZero() {
		skew := time.Duration(math.Abs(float64(now.Unix()-msg.TS))) * time.Second
		if skew > MaxClockSkew {
			return SDPMessage{}, fmt.Errorf("%w: skew %s", ErrExpired, skew)
		}
	}
	return msg, nil
}

// RandomOfferID returns a 128-bit random hex offer identifier.
func RandomOfferID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// ReplayCache remembers recently seen offerIDs within a bounded TTL window.
type ReplayCache struct {
	mu   sync.Mutex
	ttl  time.Duration
	seen map[string]time.Time
}

func NewReplayCache(ttl time.Duration) *ReplayCache {
	if ttl <= 0 {
		ttl = 2 * MaxClockSkew
	}
	return &ReplayCache{ttl: ttl, seen: make(map[string]time.Time)}
}

// Check records offerID at now and returns ErrReplay if already seen.
func (c *ReplayCache) Check(offerID string, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, exp := range c.seen {
		if now.After(exp) {
			delete(c.seen, id)
		}
	}
	if _, exists := c.seen[offerID]; exists {
		return ErrReplay
	}
	c.seen[offerID] = now.Add(c.ttl)
	return nil
}
