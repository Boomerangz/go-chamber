package app

import (
	"context"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type originKey struct{}

// WithOrigin marks what is sent or answered with ctx as coming from
// someone other than the owner: it is labelled so, and it is not taken as
// the owner having looked at the session.
func WithOrigin(ctx context.Context, o domain.Origin) context.Context {
	return context.WithValue(ctx, originKey{}, o)
}

// OriginOf is the origin WithOrigin put on ctx, empty for the owner.
func OriginOf(ctx context.Context) domain.Origin {
	o, _ := ctx.Value(originKey{}).(domain.Origin)
	return o
}

type senderKey struct{}

// WithSender attaches the sending session ID for cross-session messages.
func WithSender(ctx context.Context, id domain.SessionID) context.Context {
	return context.WithValue(ctx, senderKey{}, id)
}

// SenderOf returns the sending session ID attached by WithSender, if any.
func SenderOf(ctx context.Context) domain.SessionID {
	id, _ := ctx.Value(senderKey{}).(domain.SessionID)
	return id
}
