package sqlite

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestOAuthClientsAreKeptAcrossARestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "gc.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 9, 12, 0, 0, 500, time.UTC)
	c := app.OAuthClient{ID: "c1", Name: "Agent", RedirectURIs: []string{"https://a.example/cb", "http://127.0.0.1:9/cb"}, Created: at}
	if err := s.OAuthTokens().PutClient(ctx, c); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	repo := s.OAuthTokens()
	got, ok, err := repo.Client(ctx, "c1")
	if err != nil || !ok || got.Name != "Agent" || !slices.Equal(got.RedirectURIs, c.RedirectURIs) || !got.Created.Equal(at) {
		t.Fatalf("client = %+v %v %v", got, ok, err)
	}
	if all, err := repo.ListClients(ctx); err != nil || len(all) != 1 || all[0].ID != "c1" {
		t.Fatalf("list = %+v %v", all, err)
	}
	if err := repo.DeleteClient(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := repo.Client(ctx, "c1"); ok {
		t.Fatal("deleted client found")
	}
}

func TestOAuthLinkedClientsAndTheirTokens(t *testing.T) {
	ctx := context.Background()
	repo := openTest(t).OAuthTokens()
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	put := func(key, client string, left time.Duration) {
		if err := repo.PutToken(ctx, key, app.OAuthGrant{Client: client, Resource: "r", Expires: now.Add(left)}); err != nil {
			t.Fatal(err)
		}
	}
	put("access:a1", "a", time.Hour)
	put("refresh:a1", "a", 90*24*time.Hour)
	put("access:b1", "b", time.Hour)
	put("access:gone", "gone", -time.Second)
	if got, err := repo.LinkedClients(ctx, now); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("linked = %v %v", got, err)
	}
	if err := repo.DeleteClientTokens(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"access:a1", "refresh:a1"} {
		if _, ok, _ := repo.Token(ctx, key); ok {
			t.Fatalf("%s kept", key)
		}
	}
	if _, ok, _ := repo.Token(ctx, "access:b1"); !ok {
		t.Fatal("another client's token went too")
	}
}
