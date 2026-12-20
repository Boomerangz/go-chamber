package rtcsignal

import (
	"errors"
	"testing"
	"time"
)

func TestSealOpenAndValidation(t *testing.T) {
	now := time.Unix(1734690000, 0)
	secret := "super-secret-token"
	room := DeriveRoomID(secret)
	if len(room) != 64 {
		t.Fatalf("room id length = %d, want 64", len(room))
	}
	if room == secret {
		t.Fatal("room id must not equal raw secret")
	}

	offerID, err := RandomOfferID()
	if err != nil || len(offerID) != 32 {
		t.Fatalf("RandomOfferID: %q %v", offerID, err)
	}
	want := SDPMessage{Type: "offer", SDP: "v=0\r\no=- 123 2 IN IP4 127.0.0.1\r\n", TS: now.Unix()}
	env, err := Seal(secret, room, RoleOffer, offerID, want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open(secret, room, RoleOffer, offerID, env, now)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	// Wrong secret fails authentication.
	if _, err := Open("wrong-secret", room, RoleOffer, offerID, env, now); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong secret: got %v, want ErrDecrypt", err)
	}
	// Wrong role fails AAD check.
	if _, err := Open(secret, room, RoleAnswer, offerID, env, now); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong role: got %v, want ErrDecrypt", err)
	}
	// Wrong offerID fails.
	if _, err := Open(secret, room, RoleOffer, "other-id", env, now); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("wrong offerID: got %v, want ErrDecrypt", err)
	}
	// Tampered ciphertext fails.
	tampered := env
	tampered.Ciphertext = "AAAA" + tampered.Ciphertext[4:]
	if _, err := Open(secret, room, RoleOffer, offerID, tampered, now); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("tampered ciphertext: got %v, want ErrDecrypt", err)
	}
	// Expired timestamp fails.
	if _, err := Open(secret, room, RoleOffer, offerID, env, now.Add(MaxClockSkew+10*time.Second)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired: got %v, want ErrExpired", err)
	}
	// Empty secret rejected.
	if _, err := Seal("", room, RoleOffer, offerID, want); !errors.Is(err, ErrEmptySecret) {
		t.Fatalf("empty secret: got %v, want ErrEmptySecret", err)
	}
	if _, err := Open("", room, RoleOffer, offerID, env, now); !errors.Is(err, ErrEmptySecret) {
		t.Fatalf("open empty secret: got %v", err)
	}
	badNonce := env
	badNonce.Nonce = "not-base64!!!"
	if _, err := Open(secret, room, RoleOffer, offerID, badNonce, now); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("bad nonce encoding: got %v", err)
	}
	shortNonce := env
	shortNonce.Nonce = "AAAA"
	if _, err := Open(secret, room, RoleOffer, offerID, shortNonce, now); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("short nonce: got %v", err)
	}
	badCT := env
	badCT.Ciphertext = "not-base64!!!"
	if _, err := Open(secret, room, RoleOffer, offerID, badCT, now); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("bad ct encoding: got %v", err)
	}
}

func TestReplayCache(t *testing.T) {
	c := NewReplayCache(time.Minute)
	t0 := time.Unix(1000, 0)
	if err := c.Check("id1", t0); err != nil {
		t.Fatalf("first check: %v", err)
	}
	if err := c.Check("id1", t0.Add(10*time.Second)); !errors.Is(err, ErrReplay) {
		t.Fatalf("duplicate check: %v, want ErrReplay", err)
	}
	if err := c.Check("id1", t0.Add(2*time.Minute)); err != nil {
		t.Fatalf("after ttl expiry: %v", err)
	}
}
