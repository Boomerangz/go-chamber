package nativecore

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrNativePermissionFileChanged = errors.New("repository permission file changed; review it again")

type NativePermissionFile struct {
	Source   string                        `json:"source"`
	Version  string                        `json:"version"`
	Rules    []domain.NativePermissionRule `json:"rules"`
	Warnings []string                      `json:"warnings,omitempty"`
}

func (s *NativePermissionRules) WithProjectFile(read func(context.Context, string) (NativePermissionFile, error), checkoutRoot func(context.Context, string) (string, error)) *NativePermissionRules {
	s.readProjectFile = read
	s.checkoutRoot = checkoutRoot
	return s
}

func (s *NativePermissionRules) PreviewProjectFile(ctx context.Context, id domain.SessionID) (NativePermissionFile, error) {
	project, err := s.scope(ctx, id, "project")
	if err != nil {
		return NativePermissionFile{}, err
	}
	return s.projectFile(ctx, project)
}

func (s *NativePermissionRules) projectFile(ctx context.Context, project string) (NativePermissionFile, error) {
	if s.readProjectFile == nil {
		return NativePermissionFile{}, fmt.Errorf("%w: repository rules are unavailable", ErrNativePermissionRule)
	}
	file, err := s.readProjectFile(ctx, project)
	if err != nil {
		return NativePermissionFile{}, err
	}
	if len(file.Rules) > 512 {
		return NativePermissionFile{}, fmt.Errorf("%w: repository file can contain up to 512 effective rules", ErrNativePermissionRule)
	}
	for i, rule := range file.Rules {
		if err := validateNativePermissionRule(rule); err != nil {
			return NativePermissionFile{}, fmt.Errorf("%s, rule %d: %w", file.Source, i+1, err)
		}
	}
	return file, nil
}

func (s *NativePermissionRules) ApplyProjectFile(ctx context.Context, id domain.SessionID, expected string) error {
	project, err := s.scope(ctx, id, "project")
	if err != nil {
		return err
	}
	file, err := s.projectFile(ctx, project)
	if errors.Is(err, app.ErrFileNotFound) || errors.Is(err, ErrNativePermissionRule) {
		return ErrNativePermissionFileChanged
	}
	if err != nil {
		return err
	}
	if expected == "" || file.Version != expected {
		return ErrNativePermissionFileChanged
	}
	return s.repo.SaveNativePermissionFile(ctx, project, &file)
}

func (s *NativePermissionRules) ClearProjectFile(ctx context.Context, id domain.SessionID) error {
	project, err := s.scope(ctx, id, "project")
	if err != nil {
		return err
	}
	return s.repo.SaveNativePermissionFile(ctx, project, nil)
}
