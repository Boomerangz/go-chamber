package nativecore

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrNativeSessionSettingsUnsupported = errors.New("native settings are only supported for Native sessions")

// NativeSessionOverridesRepo persists per-session Native setting overrides.
type NativeSessionOverridesRepo interface {
	LoadNativeSessionOverrides(ctx context.Context, id domain.SessionID) (domain.NativeSessionOverrides, error)
	SaveNativeSessionOverrides(ctx context.Context, id domain.SessionID, overrides domain.NativeSessionOverrides) error
	DeleteNativeSessionOverrides(ctx context.Context, id domain.SessionID) error
}

// SessionSkillLister lists skills for a workspace with project preferences applied.
type SessionSkillLister interface {
	ListSkillsForProject(ctx context.Context, cwd, project string) ([]extensions.Skill, error)
}

// SessionCompactionView reports compaction settings for one session.
type SessionCompactionView struct {
	Default   domain.NativeCompactionConfig    `json:"default"`
	Override  *domain.NativeCompactionOverride `json:"override,omitempty"`
	Effective domain.NativeCompactionConfig    `json:"effective"`
}

// SessionGoalMaxTurnsView reports the goal continuation cap for one session.
type SessionGoalMaxTurnsView struct {
	Default   int  `json:"default"`
	Override  *int `json:"override,omitempty"`
	Effective int  `json:"effective"`
}

// SessionSkillEntry reports a skill's default and session-effective status.
type SessionSkillEntry struct {
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	Scope           string `json:"scope"`
	Source          string `json:"source"`
	DefaultEnabled  bool   `json:"defaultEnabled"`
	SessionOverride *bool  `json:"sessionOverride,omitempty"`
	Enabled         bool   `json:"enabled"`
}

// SessionMCPEntry reports an MCP server's default and session-effective status.
type SessionMCPEntry struct {
	Name            string `json:"name"`
	Scope           string `json:"scope"`
	Transport       string `json:"transport"` // local | remote
	Address         string `json:"address"`
	DefaultEnabled  bool   `json:"defaultEnabled"`
	SessionOverride *bool  `json:"sessionOverride,omitempty"`
	Enabled         bool   `json:"enabled"`
}

// SessionHookEntry reports a hook's default and session-effective status.
type SessionHookEntry struct {
	Key             string           `json:"key"`
	ID              string           `json:"id,omitempty"`
	Name            string           `json:"name"`
	Event           domain.HookEvent `json:"event"`
	Command         string           `json:"command"`
	Tools           []string         `json:"tools,omitempty"`
	Source          string           `json:"source"` // personal | project | preset
	DefaultEnabled  bool             `json:"defaultEnabled"`
	SessionOverride *bool            `json:"sessionOverride,omitempty"`
	Enabled         bool             `json:"enabled"`
}

// NativeSessionSettingsView is the unified snapshot shown in the chat quick popover.
type NativeSessionSettingsView struct {
	SessionID        domain.SessionID              `json:"sessionId"`
	Project          string                        `json:"project,omitempty"`
	Preset           string                        `json:"preset,omitempty"`
	HasOverrides     bool                          `json:"hasOverrides"`
	Overrides        domain.NativeSessionOverrides `json:"overrides"`
	Compaction       SessionCompactionView         `json:"compaction"`
	GoalMaxAutoTurns SessionGoalMaxTurnsView       `json:"goalMaxAutoTurns"`
	Skills           []SessionSkillEntry           `json:"skills"`
	MCP              []SessionMCPEntry             `json:"mcp"`
	Hooks            []SessionHookEntry            `json:"hooks"`
}

// NativeSessionSettings coordinates per-session Native overrides on top of
// Personal, Project, and Preset defaults.
type NativeSessionSettings struct {
	repo        NativeSessionOverridesRepo
	sessions    app.SessionRepo
	projectRoot func(context.Context, string) (string, error)
	runtime     *NativeRuntimeSettings
	compaction  *NativeCompactionSettings
	hooks       *NativeHooksSettings
	mcp         *NativeMCPSettings
	skills      SessionSkillLister
	presets     *extensions.AgentPresets
	onChange    func(domain.SessionID)
}

type NativeSessionSettingsConfig struct {
	Repo        NativeSessionOverridesRepo
	Sessions    app.SessionRepo
	ProjectRoot func(context.Context, string) (string, error)
	Runtime     *NativeRuntimeSettings
	Compaction  *NativeCompactionSettings
	Hooks       *NativeHooksSettings
	MCP         *NativeMCPSettings
	Skills      SessionSkillLister
	Presets     *extensions.AgentPresets
	OnChange    func(domain.SessionID)
}

func NewNativeSessionSettings(cfg NativeSessionSettingsConfig) *NativeSessionSettings {
	return &NativeSessionSettings{
		repo:        cfg.Repo,
		sessions:    cfg.Sessions,
		projectRoot: cfg.ProjectRoot,
		runtime:     cfg.Runtime,
		compaction:  cfg.Compaction,
		hooks:       cfg.Hooks,
		mcp:         cfg.MCP,
		skills:      cfg.Skills,
		presets:     cfg.Presets,
		onChange:    cfg.OnChange,
	}
}

func (s *NativeSessionSettings) LoadOverrides(ctx context.Context, id domain.SessionID) (domain.NativeSessionOverrides, error) {
	if s == nil || s.repo == nil || id == "" {
		return domain.NativeSessionOverrides{}, nil
	}
	return s.repo.LoadNativeSessionOverrides(ctx, id)
}

func (s *NativeSessionSettings) Copy(ctx context.Context, from, to domain.SessionID) error {
	if s == nil || s.repo == nil || from == "" || to == "" {
		return nil
	}
	ov, err := s.repo.LoadNativeSessionOverrides(ctx, from)
	if err != nil {
		return err
	}
	if ov.IsEmpty() {
		return nil
	}
	return s.repo.SaveNativeSessionOverrides(ctx, to, ov)
}

func (s *NativeSessionSettings) Delete(ctx context.Context, id domain.SessionID) error {
	if s == nil || s.repo == nil || id == "" {
		return nil
	}
	return s.repo.DeleteNativeSessionOverrides(ctx, id)
}

// EffectiveCompaction returns the resolved auto-compaction config for a session.
func (s *NativeSessionSettings) EffectiveCompaction(ctx context.Context, id domain.SessionID) (domain.NativeCompactionConfig, error) {
	base := domain.DefaultNativeCompactionConfig()
	if s != nil && s.compaction != nil {
		cfg, err := s.compaction.Effective(ctx, id, "")
		if err != nil {
			return base, err
		}
		base = cfg
	}
	if s == nil || s.repo == nil || id == "" {
		return base, nil
	}
	ov, err := s.repo.LoadNativeSessionOverrides(ctx, id)
	if err != nil {
		return base, err
	}
	return base.Apply(ov.Compaction), nil
}

func (s *NativeSessionSettings) EffectiveCompactionForSnapshot(ctx context.Context, snap domain.SessionSnapshot) (domain.NativeCompactionConfig, error) {
	base := domain.DefaultNativeCompactionConfig()
	if s != nil && s.compaction != nil {
		project, err := resolveNativeProject(ctx, s.compaction.sessions, s.compaction.projectRoot, snap.ID, snap.Cwd)
		if errors.Is(err, app.ErrSessionNotFound) {
			project, err = nativeProjectForSnapshot(ctx, s.compaction.projectRoot, snap)
		}
		if err != nil {
			return base, err
		}
		view, err := s.compaction.getProject(ctx, project)
		if err != nil {
			return base, err
		}
		base = view.Effective
	}
	ov, err := s.LoadOverrides(ctx, snap.ID)
	if err != nil {
		return base, err
	}
	return base.Apply(ov.Compaction), nil
}

// EffectiveGoalMaxAutoTurns returns the resolved goal continuation cap for a session.
func (s *NativeSessionSettings) EffectiveGoalMaxAutoTurns(ctx context.Context, id domain.SessionID) (int, error) {
	base := domain.GoalMaxAutoTurns
	if s != nil && s.runtime != nil {
		n, err := s.runtime.GoalMaxAutoTurns(ctx)
		if err != nil {
			return base, err
		}
		base = n
	}
	if s == nil || s.repo == nil || id == "" {
		return base, nil
	}
	ov, err := s.repo.LoadNativeSessionOverrides(ctx, id)
	if err != nil {
		return base, err
	}
	if ov.GoalMaxAutoTurns != nil {
		return *ov.GoalMaxAutoTurns, nil
	}
	return base, nil
}

// EffectiveCommandHooks returns all enabled command hooks for a Native session
// in deterministic order: personal standalone → project standalone → preset hooks,
// with per-session hook overrides applied.
func (s *NativeSessionSettings) EffectiveCommandHooks(ctx context.Context, id domain.SessionID, cwd string, preset domain.AgentPreset) ([]domain.PresetHook, error) {
	return s.effectiveCommandHooks(ctx, id, preset, func() ([]NativeHookEntry, error) { return s.hooks.Effective(ctx, id, cwd) })
}

func (s *NativeSessionSettings) EffectiveCommandHooksForSnapshot(ctx context.Context, snap domain.SessionSnapshot, preset domain.AgentPreset) ([]domain.PresetHook, error) {
	return s.effectiveCommandHooks(ctx, snap.ID, preset, func() ([]NativeHookEntry, error) { return s.hooks.effectiveForSnapshot(ctx, snap) })
}

func (s *NativeSessionSettings) effectiveCommandHooks(ctx context.Context, id domain.SessionID, preset domain.AgentPreset, load func() ([]NativeHookEntry, error)) ([]domain.PresetHook, error) {
	ov, err := s.LoadOverrides(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []domain.PresetHook
	if s != nil && s.hooks != nil {
		entries, err := load()
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			key := domain.StandaloneHookKey(entry.ID)
			enabled := entry.Enabled
			if v, ok := ov.Hooks[key]; ok {
				enabled = v
			}
			if !enabled {
				continue
			}
			ph := entry.ToPresetHook()
			t := true
			ph.Enabled = &t
			out = append(out, ph)
		}
	}
	for i, hook := range preset.Hooks {
		key := domain.PresetHookKey(preset.ID, hook, i)
		enabled := hook.IsEnabled()
		if v, ok := ov.Hooks[key]; ok {
			enabled = v
		}
		if !enabled {
			continue
		}
		cp := hook
		t := true
		cp.Enabled = &t
		out = append(out, cp)
	}
	return out, nil
}

// Resolve builds the complete effective Native settings view for one session.
func (s *NativeSessionSettings) Resolve(ctx context.Context, id domain.SessionID) (NativeSessionSettingsView, error) {
	snap, err := s.requireNativeSession(ctx, id)
	if err != nil {
		return NativeSessionSettingsView{}, err
	}
	project, err := resolveNativeProject(ctx, s.sessions, s.projectRoot, id, snap.Cwd)
	if err != nil {
		return NativeSessionSettingsView{}, err
	}
	ov, err := s.LoadOverrides(ctx, id)
	if err != nil {
		return NativeSessionSettingsView{}, err
	}

	// Compaction
	compDefault := domain.DefaultNativeCompactionConfig()
	if s.compaction != nil {
		compDefault, err = s.compaction.Effective(ctx, id, snap.Cwd)
		if err != nil {
			return NativeSessionSettingsView{}, err
		}
	}
	var compOv *domain.NativeCompactionOverride
	if ov.Compaction != nil && !ov.Compaction.IsEmpty() {
		compOv = ov.Compaction.Clone()
	}
	compView := SessionCompactionView{
		Default:   compDefault,
		Override:  compOv,
		Effective: compDefault.Apply(compOv),
	}

	// Goal max continuations
	goalDefault := domain.GoalMaxAutoTurns
	if s.runtime != nil {
		if n, err := s.runtime.GoalMaxAutoTurns(ctx); err == nil {
			goalDefault = n
		}
	}
	var goalOv *int
	goalEff := goalDefault
	if ov.GoalMaxAutoTurns != nil {
		v := *ov.GoalMaxAutoTurns
		goalOv = &v
		goalEff = v
	}
	goalView := SessionGoalMaxTurnsView{
		Default:   goalDefault,
		Override:  goalOv,
		Effective: goalEff,
	}

	// Skills
	skillEntries := []SessionSkillEntry{}
	if s.skills != nil {
		skillCwd := snap.Cwd
		if snap.ChatWorkspace != "" {
			skillCwd = ""
		}
		discovered, err := s.skills.ListSkillsForProject(ctx, skillCwd, project)
		if err != nil {
			return NativeSessionSettingsView{}, err
		}
		for _, sk := range discovered {
			eff := sk.Enabled
			var sessOv *bool
			if v, ok := ov.Skills[sk.Name]; ok {
				b := v
				sessOv = &b
				eff = v
			}
			skillEntries = append(skillEntries, SessionSkillEntry{
				Name:            sk.Name,
				Description:     sk.Description,
				Scope:           sk.Scope,
				Source:          sk.Source,
				DefaultEnabled:  sk.Enabled,
				SessionOverride: sessOv,
				Enabled:         eff,
			})
		}
	}

	// MCP
	mcpEntries := []SessionMCPEntry{}
	if s.mcp != nil {
		list, err := s.mcp.List(ctx, id)
		if err != nil {
			return NativeSessionSettingsView{}, err
		}
		merged := map[string]NativeMCPEntry{}
		for _, entry := range list.Servers {
			merged[entry.Name] = entry
		}
		names := make([]string, 0, len(merged))
		for name := range merged {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			entry := merged[name]
			eff := entry.Enabled
			var sessOv *bool
			if v, ok := ov.MCP[name]; ok {
				b := v
				sessOv = &b
				eff = v
			}
			transport := "local"
			address := entry.Command
			if entry.URL != "" {
				transport = "remote"
				address = entry.URL
			}
			mcpEntries = append(mcpEntries, SessionMCPEntry{
				Name:            entry.Name,
				Scope:           entry.Scope,
				Transport:       transport,
				Address:         address,
				DefaultEnabled:  entry.Enabled,
				SessionOverride: sessOv,
				Enabled:         eff,
			})
		}
	}

	// Hooks (standalone personal/project + active preset hooks)
	hookEntries := []SessionHookEntry{}
	if s.hooks != nil {
		entries, err := s.hooks.Effective(ctx, id, snap.Cwd)
		if err != nil {
			return NativeSessionSettingsView{}, err
		}
		for _, entry := range entries {
			key := domain.StandaloneHookKey(entry.ID)
			eff := entry.Enabled
			var sessOv *bool
			if v, ok := ov.Hooks[key]; ok {
				b := v
				sessOv = &b
				eff = v
			}
			name := entry.Name
			if name == "" {
				name = entry.ID
			}
			hookEntries = append(hookEntries, SessionHookEntry{
				Key:             key,
				ID:              entry.ID,
				Name:            name,
				Event:           entry.Event,
				Command:         entry.Command,
				Tools:           append([]string(nil), entry.Tools...),
				Source:          entry.Scope,
				DefaultEnabled:  entry.Enabled,
				SessionOverride: sessOv,
				Enabled:         eff,
			})
		}
	}
	if s.presets != nil && snap.Preset != "" {
		if preset, err := s.presets.ResolveFor(ctx, snap, snap.Preset); err == nil {
			for i, hook := range preset.Hooks {
				key := domain.PresetHookKey(preset.ID, hook, i)
				defEnabled := hook.IsEnabled()
				eff := defEnabled
				var sessOv *bool
				if v, ok := ov.Hooks[key]; ok {
					b := v
					sessOv = &b
					eff = v
				}
				name := hook.Name
				if name == "" {
					if hook.ID != "" {
						name = hook.ID
					} else {
						name = fmt.Sprintf("%s #%d", hook.Event, i+1)
					}
				}
				hookEntries = append(hookEntries, SessionHookEntry{
					Key:             key,
					ID:              hook.ID,
					Name:            name,
					Event:           hook.Event,
					Command:         hook.Command,
					Tools:           append([]string(nil), hook.Tools...),
					Source:          "preset",
					DefaultEnabled:  defEnabled,
					SessionOverride: sessOv,
					Enabled:         eff,
				})
			}
		}
	}

	return NativeSessionSettingsView{
		SessionID:        id,
		Project:          project,
		Preset:           snap.Preset,
		HasOverrides:     !ov.IsEmpty(),
		Overrides:        ov,
		Compaction:       compView,
		GoalMaxAutoTurns: goalView,
		Skills:           skillEntries,
		MCP:              mcpEntries,
		Hooks:            hookEntries,
	}, nil
}

// Update saves per-session overrides for a Native session and refreshes its runtime.
func (s *NativeSessionSettings) Update(ctx context.Context, id domain.SessionID, overrides domain.NativeSessionOverrides) (NativeSessionSettingsView, error) {
	if _, err := s.requireNativeSession(ctx, id); err != nil {
		return NativeSessionSettingsView{}, err
	}
	if err := overrides.Validate(); err != nil {
		return NativeSessionSettingsView{}, err
	}
	normalized := normalizeOverrides(overrides)
	if normalized.IsEmpty() {
		if err := s.repo.DeleteNativeSessionOverrides(ctx, id); err != nil {
			return NativeSessionSettingsView{}, err
		}
	} else {
		if err := s.repo.SaveNativeSessionOverrides(ctx, id, normalized); err != nil {
			return NativeSessionSettingsView{}, err
		}
	}
	if s.onChange != nil {
		s.onChange(id)
	}
	return s.Resolve(ctx, id)
}

// Reset clears all per-session overrides for a Native session and refreshes its runtime.
func (s *NativeSessionSettings) Reset(ctx context.Context, id domain.SessionID) (NativeSessionSettingsView, error) {
	if _, err := s.requireNativeSession(ctx, id); err != nil {
		return NativeSessionSettingsView{}, err
	}
	if err := s.repo.DeleteNativeSessionOverrides(ctx, id); err != nil {
		return NativeSessionSettingsView{}, err
	}
	if s.onChange != nil {
		s.onChange(id)
	}
	return s.Resolve(ctx, id)
}

func (s *NativeSessionSettings) requireNativeSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	snap, err := s.sessions.Get(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if snap.Agent != domain.AgentNative {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: session agent is %s", ErrNativeSessionSettingsUnsupported, snap.Agent)
	}
	return snap, nil
}

func normalizeOverrides(in domain.NativeSessionOverrides) domain.NativeSessionOverrides {
	out := domain.NativeSessionOverrides{}
	if in.Compaction != nil && !in.Compaction.IsEmpty() {
		out.Compaction = in.Compaction.Clone()
	}
	if in.GoalMaxAutoTurns != nil {
		v := *in.GoalMaxAutoTurns
		out.GoalMaxAutoTurns = &v
	}
	if len(in.Skills) > 0 {
		out.Skills = make(map[string]bool, len(in.Skills))
		for k, v := range in.Skills {
			out.Skills[k] = v
		}
	}
	if len(in.MCP) > 0 {
		out.MCP = make(map[string]bool, len(in.MCP))
		for k, v := range in.MCP {
			out.MCP[k] = v
		}
	}
	if len(in.Hooks) > 0 {
		out.Hooks = make(map[string]bool, len(in.Hooks))
		for k, v := range in.Hooks {
			out.Hooks[k] = v
		}
	}
	return out
}
