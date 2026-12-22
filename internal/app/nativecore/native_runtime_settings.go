package nativecore

import (
	"context"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	nativeDefaultTurnStepLimit    = 100
	nativeMaxTurnStepLimit        = 1000
	nativeDefaultRetryMaxAttempts = 3
	nativeMaxRetryMaxAttempts     = 5
	nativeDefaultGoalMaxAutoTurns = domain.GoalMaxAutoTurns
	nativeMaxGoalMaxAutoTurns     = domain.GoalMaxAutoTurnsMax
)

var (
	ErrNativeTurnStepLimit    = fmt.Errorf("turn step limit must be an integer from 1 to %d", nativeMaxTurnStepLimit)
	ErrNativeRetryMaxAttempts = fmt.Errorf("retry max attempts must be an integer from 1 to %d", nativeMaxRetryMaxAttempts)
	ErrNativeGoalMaxAutoTurns = fmt.Errorf("goal max continuations must be an integer from 1 to %d", nativeMaxGoalMaxAutoTurns)
)

type NativeRuntimeSettingsRepo interface {
	LoadTurnStepLimit(context.Context) (int, error)
	SaveTurnStepLimit(context.Context, int) error
	LoadPersistentShell(context.Context) (bool, error)
	SavePersistentShell(context.Context, bool) error
	LoadRetryMaxAttempts(context.Context) (int, error)
	SaveRetryMaxAttempts(context.Context, int) error
	LoadGoalMaxAutoTurns(context.Context) (int, error)
	SaveGoalMaxAutoTurns(context.Context, int) error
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

func (s *NativeRuntimeSettings) RetryMaxAttempts(ctx context.Context) (int, error) {
	n, err := s.repo.LoadRetryMaxAttempts(ctx)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		n = nativeDefaultRetryMaxAttempts
	}
	return n, nil
}

func (s *NativeRuntimeSettings) SetRetryMaxAttempts(ctx context.Context, n int) error {
	if n < 1 || n > nativeMaxRetryMaxAttempts {
		return ErrNativeRetryMaxAttempts
	}
	return s.repo.SaveRetryMaxAttempts(ctx, n)
}

func (s *NativeRuntimeSettings) GoalMaxAutoTurns(ctx context.Context) (int, error) {
	n, err := s.repo.LoadGoalMaxAutoTurns(ctx)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		n = nativeDefaultGoalMaxAutoTurns
	}
	return n, nil
}

func (s *NativeRuntimeSettings) SetGoalMaxAutoTurns(ctx context.Context, n int) error {
	if n < 1 || n > nativeMaxGoalMaxAutoTurns {
		return ErrNativeGoalMaxAutoTurns
	}
	return s.repo.SaveGoalMaxAutoTurns(ctx, n)
}
