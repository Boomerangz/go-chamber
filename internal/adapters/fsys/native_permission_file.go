package fsys

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const nativePermissionPath = ".agents/native-permissions.json"

func ReadNativePermissionFile(ctx context.Context, project string) (nativecore.NativePermissionFile, error) {
	for _, path := range []string{nativePermissionPath, "opencode.jsonc", "opencode.json"} {
		raw, err := ReadWorkspaceFile(ctx, project, path, 256<<10)
		if errors.Is(err, app.ErrFileNotFound) {
			continue
		}
		if err != nil {
			return nativecore.NativePermissionFile{}, fmt.Errorf("%w: %s: %w", nativecore.ErrNativePermissionRule, path, err)
		}
		file := nativecore.NativePermissionFile{Source: path, Version: fmt.Sprintf("%x", sha256.Sum256(append([]byte(path+"\x00"), raw...)))}
		if path == nativePermissionPath {
			err = readNativeRuleDocument(raw, &file)
		} else {
			err = readOpenCodeRuleDocument(raw, &file)
		}
		if errors.Is(err, app.ErrFileNotFound) {
			continue
		}
		if err != nil {
			return nativecore.NativePermissionFile{}, fmt.Errorf("%w: %s: %w", nativecore.ErrNativePermissionRule, path, err)
		}
		if file.Rules == nil {
			file.Rules = []domain.NativePermissionRule{}
		}
		return file, nil
	}
	return nativecore.NativePermissionFile{}, fmt.Errorf("%w: no repository permission file found", app.ErrFileNotFound)
}

func readNativeRuleDocument(raw []byte, file *nativecore.NativePermissionFile) error {
	var document struct {
		Rules []domain.NativePermissionRule `json:"rules"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	if document.Rules == nil {
		return errors.New("expected a rules array")
	}
	for _, rule := range document.Rules {
		file.Rules = append(file.Rules, domain.NativePermissionRule{
			Tool: rule.Tool, Resource: rule.Resource, Literal: rule.Literal, Effect: rule.Effect,
		})
	}
	return nil
}

type openCodeRule struct {
	Action   string                        `json:"action"`
	Resource string                        `json:"resource"`
	Effect   domain.NativePermissionEffect `json:"effect"`
}

func readOpenCodeRuleDocument(raw []byte, file *nativecore.NativePermissionFile) error {
	raw, err := permissionJSONC(raw)
	if err != nil {
		return err
	}
	var document struct {
		Permissions json.RawMessage `json:"permissions"`
		Permission  json.RawMessage `json:"permission"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return err
	}
	var rules []openCodeRule
	switch {
	case document.Permissions != nil:
		if err := json.Unmarshal(document.Permissions, &rules); err != nil || rules == nil {
			return errors.New("expected a permissions array")
		}
	case document.Permission != nil:
		rules, err = legacyOpenCodeRules(document.Permission)
		if err != nil {
			return err
		}
	default:
		return app.ErrFileNotFound
	}
	for i, rule := range rules {
		if rule.Effect != domain.NativePermissionAllow && rule.Effect != domain.NativePermissionAsk && rule.Effect != domain.NativePermissionDeny {
			return fmt.Errorf("rule %d has an invalid effect", i+1)
		}
		tools := nativePermissionTools(rule.Action)
		if len(tools) == 0 {
			file.Warnings = append(file.Warnings, fmt.Sprintf("Rule %d: %q is unavailable in Native.", i+1, rule.Action))
			continue
		}
		literal := !strings.ContainsAny(rule.Resource, "*?")
		for _, tool := range tools {
			if tool == "bash" && rule.Effect == domain.NativePermissionAllow && !literal && !domain.ValidBashAllowPattern(rule.Resource) {
				file.Warnings = append(file.Warnings, fmt.Sprintf("Rule %d: Bash Allow pattern must begin with a concrete command without shell operators.", i+1))
				continue
			}
			file.Rules = append(file.Rules, domain.NativePermissionRule{
				Tool: tool, Resource: rule.Resource, Effect: rule.Effect, Literal: literal && tool == "bash" && rule.Effect == domain.NativePermissionAllow,
			})
		}
	}
	return nil
}

func nativePermissionTools(action string) []string {
	switch action {
	case "read", "write", "grep", "ls", "*":
		return []string{action}
	case "edit":
		return []string{"edit", "write"}
	case "glob":
		return []string{"find"}
	case "list":
		return []string{"ls"}
	case "bash", "shell":
		return []string{"bash"}
	default:
		return nil
	}
}

func legacyOpenCodeRules(raw json.RawMessage) ([]openCodeRule, error) {
	var effect string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &effect) == nil {
		return []openCodeRule{{Action: "*", Resource: "*", Effect: domain.NativePermissionEffect(effect)}}, nil
	}
	var rules []openCodeRule
	err := orderedPermissionObject(raw, func(action string, value json.RawMessage) error {
		if len(value) > 0 && value[0] == '"' && json.Unmarshal(value, &effect) == nil {
			rules = append(rules, openCodeRule{Action: action, Resource: "*", Effect: domain.NativePermissionEffect(effect)})
			return nil
		}
		return orderedPermissionObject(value, func(resource string, rawEffect json.RawMessage) error {
			if err := json.Unmarshal(rawEffect, &effect); err != nil || len(rawEffect) == 0 || rawEffect[0] != '"' {
				return fmt.Errorf("expected an effect for %s", action)
			}
			rules = append(rules, openCodeRule{Action: action, Resource: resource, Effect: domain.NativePermissionEffect(effect)})
			return nil
		})
	})
	return rules, err
}

func orderedPermissionObject(raw json.RawMessage, visit func(string, json.RawMessage) error) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return errors.New("expected a permission object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		if err := visit(key.(string), value); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}
