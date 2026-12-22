package domain

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
)

const (
	AutoCompactDefaultEnabled          = true
	AutoCompactDefaultThresholdPercent = 60
	AutoCompactMinThresholdPercent     = 50
	AutoCompactMaxThresholdPercent     = 95
	AutoCompactDefaultClearToolOutputs = true

	NativeHooksMaxPerScope = 32
)

var (
	ErrInvalidNativeCompaction       = errors.New("invalid native compaction settings")
	ErrInvalidNativeHook             = errors.New("invalid native hook")
	ErrInvalidNativeSessionOverrides = errors.New("invalid native session overrides")

	nativeHookIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)
	nativeOverrideKey   = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128}$`)
)

// NativeCompactionConfig controls automatic context compaction for Native turns.
type NativeCompactionConfig struct {
	Enabled          bool `json:"enabled"`
	ThresholdPercent int  `json:"thresholdPercent"`
	ClearToolOutputs bool `json:"clearToolOutputs"`
}

// DefaultNativeCompactionConfig returns the standard compaction defaults.
func DefaultNativeCompactionConfig() NativeCompactionConfig {
	return NativeCompactionConfig{
		Enabled:          AutoCompactDefaultEnabled,
		ThresholdPercent: AutoCompactDefaultThresholdPercent,
		ClearToolOutputs: AutoCompactDefaultClearToolOutputs,
	}
}

// Validate checks compaction invariants.
func (c NativeCompactionConfig) Validate() error {
	if c.ThresholdPercent < AutoCompactMinThresholdPercent || c.ThresholdPercent > AutoCompactMaxThresholdPercent {
		return fmt.Errorf("%w: thresholdPercent must be between %d and %d",
			ErrInvalidNativeCompaction, AutoCompactMinThresholdPercent, AutoCompactMaxThresholdPercent)
	}
	return nil
}

// NativeCompactionOverride holds optional partial compaction overrides for project or session scope.
type NativeCompactionOverride struct {
	Enabled          *bool `json:"enabled,omitempty"`
	ThresholdPercent *int  `json:"thresholdPercent,omitempty"`
	ClearToolOutputs *bool `json:"clearToolOutputs,omitempty"`
}

// IsEmpty reports whether no fields are overridden.
func (o NativeCompactionOverride) IsEmpty() bool {
	return o.Enabled == nil && o.ThresholdPercent == nil && o.ClearToolOutputs == nil
}

// Validate checks any populated override fields.
func (o NativeCompactionOverride) Validate() error {
	if o.ThresholdPercent != nil {
		pct := *o.ThresholdPercent
		if pct < AutoCompactMinThresholdPercent || pct > AutoCompactMaxThresholdPercent {
			return fmt.Errorf("%w: thresholdPercent must be between %d and %d",
				ErrInvalidNativeCompaction, AutoCompactMinThresholdPercent, AutoCompactMaxThresholdPercent)
		}
	}
	return nil
}

// Clone returns a deep copy of the override.
func (o *NativeCompactionOverride) Clone() *NativeCompactionOverride {
	if o == nil {
		return nil
	}
	cp := &NativeCompactionOverride{}
	if o.Enabled != nil {
		v := *o.Enabled
		cp.Enabled = &v
	}
	if o.ThresholdPercent != nil {
		v := *o.ThresholdPercent
		cp.ThresholdPercent = &v
	}
	if o.ClearToolOutputs != nil {
		v := *o.ClearToolOutputs
		cp.ClearToolOutputs = &v
	}
	return cp
}

// Apply returns a copy of c with any non-nil fields from override applied.
func (c NativeCompactionConfig) Apply(override *NativeCompactionOverride) NativeCompactionConfig {
	if override == nil {
		return c
	}
	out := c
	if override.Enabled != nil {
		out.Enabled = *override.Enabled
	}
	if override.ThresholdPercent != nil {
		out.ThresholdPercent = *override.ThresholdPercent
	}
	if override.ClearToolOutputs != nil {
		out.ClearToolOutputs = *override.ClearToolOutputs
	}
	return out
}

// NativeHook is a standalone personal or project command hook for Native sessions.
type NativeHook struct {
	ID             string    `json:"id"`
	Name           string    `json:"name,omitempty"`
	Event          HookEvent `json:"event"`
	Command        string    `json:"command"`
	Args           []string  `json:"args,omitempty"`
	TimeoutSeconds int       `json:"timeoutSeconds,omitempty"` // 1..60, default 10
	Tools          []string  `json:"tools,omitempty"`          // optional glob patterns for tool.before/tool.after
	Enabled        bool      `json:"enabled"`
}

// ValidNativeHookID reports whether id can name a stored standalone hook.
func ValidNativeHookID(id string) bool { return nativeHookIDPattern.MatchString(id) }

// ToPresetHook converts a standalone hook into a PresetHook for hook runners.
func (h NativeHook) ToPresetHook() PresetHook {
	enabled := h.Enabled
	return PresetHook{
		ID:             h.ID,
		Name:           h.Name,
		Event:          h.Event,
		Command:        h.Command,
		Args:           append([]string(nil), h.Args...),
		TimeoutSeconds: h.TimeoutSeconds,
		Tools:          append([]string(nil), h.Tools...),
		Enabled:        &enabled,
	}
}

// Validate checks standalone hook invariants.
func (h NativeHook) Validate() error {
	if !ValidNativeHookID(h.ID) {
		return fmt.Errorf("%w: use 1-32 lowercase letters, digits, hyphens or underscores for the id", ErrInvalidNativeHook)
	}
	if err := ValidateHook(h.ToPresetHook()); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidNativeHook, err)
	}
	return nil
}

// StandaloneHookKey returns the stable session-override key for a standalone hook.
func StandaloneHookKey(id string) string {
	return "hook:" + id
}

// PresetHookKey returns the stable session-override key for a preset hook.
func PresetHookKey(presetID PresetID, hook PresetHook, index int) string {
	pid := strings.TrimSpace(string(presetID))
	if pid == "" {
		pid = "default"
	}
	if strings.TrimSpace(hook.ID) != "" {
		return "preset:" + pid + ":" + strings.TrimSpace(hook.ID)
	}
	return "preset:" + pid + ":" + strconv.Itoa(index)
}

// NativeSessionOverrides stores per-session Native setting overrides on top of
// Personal and Project defaults.
type NativeSessionOverrides struct {
	Compaction       *NativeCompactionOverride `json:"compaction,omitempty"`
	GoalMaxAutoTurns *int                      `json:"goalMaxAutoTurns,omitempty"`
	Skills           map[string]bool           `json:"skills,omitempty"`
	MCP              map[string]bool           `json:"mcp,omitempty"`
	Hooks            map[string]bool           `json:"hooks,omitempty"`
}

// IsEmpty reports whether no session overrides are active.
func (o NativeSessionOverrides) IsEmpty() bool {
	return (o.Compaction == nil || o.Compaction.IsEmpty()) &&
		o.GoalMaxAutoTurns == nil &&
		len(o.Skills) == 0 &&
		len(o.MCP) == 0 &&
		len(o.Hooks) == 0
}

// Clone returns a deep copy of the session overrides.
func (o NativeSessionOverrides) Clone() NativeSessionOverrides {
	out := NativeSessionOverrides{
		Compaction: o.Compaction.Clone(),
	}
	if o.GoalMaxAutoTurns != nil {
		v := *o.GoalMaxAutoTurns
		out.GoalMaxAutoTurns = &v
	}
	if len(o.Skills) > 0 {
		out.Skills = maps.Clone(o.Skills)
	}
	if len(o.MCP) > 0 {
		out.MCP = maps.Clone(o.MCP)
	}
	if len(o.Hooks) > 0 {
		out.Hooks = maps.Clone(o.Hooks)
	}
	return out
}

// Validate checks that all session override keys and values are valid.
func (o NativeSessionOverrides) Validate() error {
	if o.Compaction != nil {
		if err := o.Compaction.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidNativeSessionOverrides, err)
		}
	}
	if o.GoalMaxAutoTurns != nil {
		n := *o.GoalMaxAutoTurns
		if n < GoalMaxAutoTurnsMin || n > GoalMaxAutoTurnsMax {
			return fmt.Errorf("%w: goalMaxAutoTurns must be between %d and %d",
				ErrInvalidNativeSessionOverrides, GoalMaxAutoTurnsMin, GoalMaxAutoTurnsMax)
		}
	}
	if err := validateOverrideMap("skills", o.Skills); err != nil {
		return err
	}
	if err := validateOverrideMap("mcp", o.MCP); err != nil {
		return err
	}
	if err := validateOverrideMap("hooks", o.Hooks); err != nil {
		return err
	}
	return nil
}

func validateOverrideMap(kind string, entries map[string]bool) error {
	if len(entries) > 256 {
		return fmt.Errorf("%w: too many %s overrides", ErrInvalidNativeSessionOverrides, kind)
	}
	for key := range entries {
		if !nativeOverrideKey.MatchString(key) {
			return fmt.Errorf("%w: invalid %s override key %q", ErrInvalidNativeSessionOverrides, kind, key)
		}
	}
	return nil
}
