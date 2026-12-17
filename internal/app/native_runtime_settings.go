package app

import (
	"context"
	"fmt"
)

const (
	nativeDefaultTurnStepLimit = 100
	nativeMaxTurnStepLimit     = 1000
)

var ErrNativeTurnStepLimit = fmt.Errorf("turn step limit must be an integer from 1 to %d", nativeMaxTurnStepLimit)

type NativeRuntimeSettingsRepo interface {
	LoadTurnStepLimit(context.Context) (int, error)
	SaveTurnStepLimit(context.Context, int) error
	LoadPersistentShell(context.Context) (bool, error)
	SavePersistentShell(context.Context, bool) error
}

type NativeRuntimeSettings struct {
	repo NativeRuntimeSettingsRepo
}

func NewNativeRuntimeSettings(repo NativeRuntimeSettingsRepo) *NativeRuntimeSettings {
	return &NativeRuntimeSettings{repo: repo}
}

func (s *NativeRuntimeSettings) TurnStepLimit(ctx context.Context) (int, error) {
	limit, err := s.repo.LoadTurnStepLimit(ctx)
	if err != nil {
		return 0, err
	}
	if limit == 0 {
		limit = nativeDefaultTurnStepLimit
	}
	return limit, nil
}

func (s *NativeRuntimeSettings) SetTurnStepLimit(ctx context.Context, limit int) error {
	if limit < 1 || limit > nativeMaxTurnStepLimit {
		return ErrNativeTurnStepLimit
	}
	return s.repo.SaveTurnStepLimit(ctx, limit)
}

func (s *NativeRuntimeSettings) PersistentShell(ctx context.Context) (bool, error) {
	return s.repo.LoadPersistentShell(ctx)
}

func (s *NativeRuntimeSettings) SetPersistentShell(ctx context.Context, on bool) error {
	return s.repo.SavePersistentShell(ctx, on)
}
