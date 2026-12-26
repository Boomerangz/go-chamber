package antigravity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/procgroup"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

const (
	maxImageBytes      = 20 << 20
	closeTermGrace     = 150 * time.Millisecond
	closeKillGrace     = 200 * time.Millisecond
	closePipeDrainWait = 200 * time.Millisecond
)

type pendingPerm struct {
	rpcID   string
	params  permRequestParams
	grant   string
	replyCh chan app.RequestAnswer
}

// Runtime drives one attached `agy acp` process for a single dsx session.
type Runtime struct {
	factory    *Factory
	session    domain.SessionID
	fullAccess bool

	cmd     *exec.Cmd
	stdin   io.Closer
	stdoutR *os.File
	stderr  *boundedStderr
	conn    *acpConn
	mapper  *mapper
	events  chan domain.Event

	loading atomic.Bool

	waitMu   sync.Mutex
	reaped   bool
	waitDone chan error

	mu             sync.Mutex
	nativeID       string
	closed         bool
	turnActive     bool
	turnStopped    bool
	turnCancel     context.CancelFunc
	model          string
	effort         string
	permissionMode string
	pendingPerms   map[domain.RequestID]*pendingPerm

	stopOnce     sync.Once
	stopCh       chan struct{}
	procDone     chan struct{}
	eventsClosed chan struct{}
	closeOnce    sync.Once
	wg           sync.WaitGroup
}

func (r *Runtime) NativeID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.nativeID
}

func (r *Runtime) setNativeID(id string) {
	r.mu.Lock()
	r.nativeID = id
	r.mu.Unlock()
}

func (r *Runtime) Events() <-chan domain.Event { return r.events }

// supervise closes r.events whenever the underlying `agy acp` process exits
// (whether via Close() or unexpected crash) after any active turn settles, so
// Manager.consume always detaches dead runtimes cleanly.
func (r *Runtime) supervise() {
	<-r.procDone
	r.wg.Wait()
	close(r.events)
	close(r.eventsClosed)
}

func (r *Runtime) isProcDone() bool {
	select {
	case <-r.procDone:
		return true
	default:
		return false
	}
}

func (r *Runtime) isTurnActive() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.turnActive
}

func (r *Runtime) SetModel(ctx context.Context, model, effort string) error {
	baseModel, resolvedEffort := splitModelAndEffort(model, effort)
	r.mu.Lock()
	prevModel, prevEffort := r.model, r.effort
	r.mu.Unlock()

	// Resetting to the CLI's unconfigured default model or effort requires a
	// clean ACP session reload via session/load.
	if baseModel == "" {
		if prevModel == "" && prevEffort == "" && resolvedEffort == "" {
			return nil
		}
		return app.ErrRestartRequired
	}
	if resolvedEffort == "" && prevEffort != "" && baseModel == prevModel {
		return app.ErrRestartRequired
	}

	sid := r.NativeID()
	if err := r.conn.Call(ctx, "session/set_config_option", setConfigParams{
		SessionID: sid, ConfigID: "model", Value: baseModel,
	}, &setConfigResult{}); err != nil {
		return err
	}
	if resolvedEffort != "" {
		if err := r.conn.Call(ctx, "session/set_config_option", setConfigParams{
			SessionID: sid, ConfigID: "thought_level", Value: resolvedEffort,
		}, &setConfigResult{}); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.model = baseModel
	r.effort = resolvedEffort
	r.mu.Unlock()
	return nil
}

func (r *Runtime) SetPermissionMode(ctx context.Context, mode string) error {
	if (mode == "full-access") != r.fullAccess {
		return app.ErrRestartRequired
	}
	if r.fullAccess {
		return nil
	}
	wireMode := mode
	if wireMode == "" {
		wireMode = "default"
	}
	if err := r.conn.Call(ctx, "session/set_config_option", setConfigParams{
		SessionID: r.NativeID(), ConfigID: "mode", Value: wireMode,
	}, &setConfigResult{}); err != nil {
		return err
	}
	r.mu.Lock()
	r.permissionMode = mode
	r.mu.Unlock()
	return nil
}

func (r *Runtime) Send(ctx context.Context, turn domain.TurnID, text string) error {
	return r.startPrompt(ctx, turn, []contentBlock{{Type: "text", Text: text}})
}

func (r *Runtime) SendImages(ctx context.Context, turn domain.TurnID, text string, images []app.Image) error {
	blocks := make([]contentBlock, 0, len(images)+1)
	for _, img := range images {
		f, err := os.Open(img.Path)
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
		_ = f.Close()
		if err != nil {
			return err
		}
		if len(raw) > maxImageBytes {
			return errors.New("image exceeds 20 MiB limit")
		}
		blocks = append(blocks, contentBlock{
			Type:     "image",
			Data:     base64.StdEncoding.EncodeToString(raw),
			MimeType: img.MimeType,
		})
	}
	blocks = append(blocks, contentBlock{Type: "text", Text: text})
	return r.startPrompt(ctx, turn, blocks)
}

func (r *Runtime) startPrompt(_ context.Context, turn domain.TurnID, blocks []contentBlock) error {
	r.mu.Lock()
	if r.closed || r.isProcDone() {
		r.mu.Unlock()
		return errors.New("antigravity runtime is closed")
	}
	if r.turnActive {
		r.mu.Unlock()
		return errors.New("antigravity turn already running")
	}
	sid := r.nativeID
	turnCtx, cancel := context.WithCancel(context.Background())
	r.turnActive = true
	r.turnStopped = false
	r.turnCancel = cancel
	r.mu.Unlock()

	r.emitAll(r.mapper.beginTurn(turn))

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer cancel()

		var res promptResult
		err := r.conn.Call(turnCtx, "session/prompt", promptParams{
			SessionID: sid,
			Prompt:    blocks,
		}, &res)

		r.mu.Lock()
		stopped := r.turnStopped
		closing := r.closed
		r.turnActive = false
		r.turnStopped = false
		r.turnCancel = nil
		for id, p := range r.pendingPerms {
			close(p.replyCh)
			delete(r.pendingPerms, id)
		}
		r.mu.Unlock()

		// Explicit owner Stop or runtime retirement via Close().
		if stopped || closing {
			r.emitAll(r.mapper.endTurn(res, nil, true))
			return
		}

		// Unexpected child process crash / stdout EOF mid-turn.
		if err != nil && (errors.Is(err, io.EOF) || r.isProcDone()) {
			evs := r.mapper.endTurn(res, nil, false)
			tail := ""
			if r.stderr != nil {
				tail = r.stderr.String()
			}
			for i := range evs {
				if evs[i].Type == domain.EventTurnEnded && evs[i].Result != nil {
					evs[i].Result.InterruptionReason = domain.ExitCrashed
					if tail != "" {
						evs[i].Result.Error = tail
					}
				}
			}
			r.emitAll(evs)
			return
		}

		// Subscription quota exhaustion: refresh live reset window for AutoContinue.
		if err != nil && isQuotaError(err) && r.factory != nil {
			qCtx, qCancel := context.WithTimeout(context.Background(), 3*time.Second)
			if q, qErr := r.factory.RateLimits(qCtx, domain.AgentAntigravity); qErr == nil {
				q.Reached = true
				r.emitAll([]domain.Event{{
					SessionID: r.session,
					Type:      domain.EventQuota,
					Quota:     &q,
				}})
			}
			qCancel()
		}

		r.emitAll(r.mapper.endTurn(res, err, false))
	}()
	return nil
}

func (r *Runtime) Steer(_ context.Context, _ string) error {
	r.mu.Lock()
	active := r.turnActive
	r.mu.Unlock()
	if !active {
		return app.ErrNoActiveTurn
	}
	return errors.New("antigravity does not support mid-turn steering; wait for the turn to finish or stop it first")
}

func (r *Runtime) Interrupt(_ context.Context) error {
	r.mu.Lock()
	if !r.turnActive {
		r.mu.Unlock()
		return nil
	}
	r.turnStopped = true
	sid := r.nativeID
	r.mu.Unlock()
	return r.conn.Notify("session/cancel", cancelParams{SessionID: sid})
}

func (r *Runtime) StopTask(_ context.Context, _ string) error {
	return nil
}

func (r *Runtime) Respond(_ context.Context, requestID domain.RequestID, answer app.RequestAnswer) error {
	r.mu.Lock()
	p, ok := r.pendingPerms[requestID]
	if ok {
		delete(r.pendingPerms, requestID)
	}
	sid := r.nativeID
	r.mu.Unlock()
	if !ok {
		return app.ErrRequestNotFound
	}
	if answer.Allow && answer.AllowForSession && p.grant != "" && r.factory != nil {
		r.factory.rememberGrant(sid, p.grant)
	}
	r.mapper.notePermissionDecision(requestID, answer)
	select {
	case p.replyCh <- answer:
	default:
	}
	return nil
}

func (r *Runtime) Close() error {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		r.closed = true
		cancel := r.turnCancel
		for id, p := range r.pendingPerms {
			close(p.replyCh)
			delete(r.pendingPerms, id)
		}
		r.mu.Unlock()

		// Signal stopCh first so any goroutine blocked on full r.events unblocks
		// immediately and conn.Serve can exit without circular waiting.
		r.stopOnce.Do(func() { close(r.stopCh) })

		if cancel != nil {
			cancel()
		}
		if r.stdin != nil {
			_ = r.stdin.Close()
		}
		if r.cmd != nil && r.cmd.Process != nil {
			signalGroup := func(sig syscall.Signal) {
				r.waitMu.Lock()
				defer r.waitMu.Unlock()
				if r.reaped {
					return
				}
				_ = procgroup.Kill(r.cmd.Process, sig)
			}
			select {
			case <-r.procDone:
			case <-time.After(closeTermGrace):
				signalGroup(syscall.SIGTERM)
				select {
				case <-r.procDone:
				case <-time.After(closeKillGrace):
					signalGroup(syscall.SIGKILL)
					select {
					case <-r.procDone:
					case <-time.After(closePipeDrainWait):
						if r.stdoutR != nil {
							_ = r.stdoutR.Close()
						}
					}
				}
			}
		}
		<-r.eventsClosed
	})
	return nil
}

func (r *Runtime) handleNotification(method string, rawParams json.RawMessage) {
	if method != "session/update" {
		return
	}
	var up updateParams
	if json.Unmarshal(rawParams, &up) != nil {
		return
	}
	sid := r.NativeID()
	if sid != "" && up.SessionID != "" && up.SessionID != sid {
		return
	}
	evs := r.mapper.handleUpdateWithState(up.Update, r.loading.Load(), r.isTurnActive())
	if cmds := r.mapper.commands(); len(cmds) > 0 && r.factory != nil {
		r.factory.cacheCommands(cmds)
	}
	r.emitAll(evs)
}

func (r *Runtime) handleRequest(ctx context.Context, rawID json.RawMessage, method string, rawParams json.RawMessage) (any, error) {
	if method != "session/request_permission" {
		return nil, errors.New("unsupported client method: " + method)
	}
	var pr permRequestParams
	if err := json.Unmarshal(rawParams, &pr); err != nil {
		return nil, err
	}
	sid := r.NativeID()
	if sid != "" && pr.SessionID != "" && pr.SessionID != sid {
		return permResponse{Outcome: permOutcome{Outcome: "cancelled"}}, nil
	}
	allowOpt := pickPermOption(pr.Options, true)
	denyOpt := pickPermOption(pr.Options, false)
	gKey, _, _ := permissionGrantSpec(pr.ToolCall)
	if gKey != "" && r.factory != nil && r.factory.hasGrant(sid, gKey) && allowOpt != "" {
		return permResponse{Outcome: permOutcome{Outcome: "selected", OptionID: allowOpt}}, nil
	}

	rpcID := canonicalRPCID(rawID)
	reqID := domain.RequestID("agy-req-" + rpcID)
	replyCh := make(chan app.RequestAnswer, 1)

	r.mu.Lock()
	if r.closed || !r.turnActive {
		r.mu.Unlock()
		return permResponse{Outcome: permOutcome{Outcome: "cancelled"}}, nil
	}
	r.pendingPerms[reqID] = &pendingPerm{
		rpcID:   rpcID,
		params:  pr,
		grant:   gKey,
		replyCh: replyCh,
	}
	r.mu.Unlock()

	r.emitAllCtx(ctx, r.mapper.openPermission(rpcID, pr))

	select {
	case ans, ok := <-replyCh:
		if !ok {
			return permResponse{Outcome: permOutcome{Outcome: "cancelled"}}, nil
		}
		chosen := denyOpt
		if ans.Allow {
			chosen = allowOpt
		}
		if chosen == "" {
			return permResponse{Outcome: permOutcome{Outcome: "cancelled"}}, nil
		}
		return permResponse{Outcome: permOutcome{Outcome: "selected", OptionID: chosen}}, nil
	case <-r.stopCh:
		return permResponse{Outcome: permOutcome{Outcome: "cancelled"}}, nil
	case <-ctx.Done():
		return permResponse{Outcome: permOutcome{Outcome: "cancelled"}}, nil
	}
}

func (r *Runtime) emitAll(evs []domain.Event) {
	r.emitAllCtx(context.Background(), evs)
}

func (r *Runtime) emitAllCtx(ctx context.Context, evs []domain.Event) {
	for _, ev := range evs {
		select {
		case <-r.stopCh:
			return
		default:
		}
		select {
		case r.events <- ev:
		case <-r.stopCh:
			return
		case <-ctx.Done():
			return
		}
	}
}

func pickPermOption(opts []permOption, allow bool) string {
	for _, o := range opts {
		k := strings.ToLower(o.Kind)
		if allow && (strings.Contains(k, "allow") || strings.EqualFold(o.OptionID, "allow")) {
			return o.OptionID
		}
		if !allow && (strings.Contains(k, "reject") || strings.Contains(k, "deny") || strings.EqualFold(o.OptionID, "deny")) {
			return o.OptionID
		}
	}
	return ""
}

// boundedStderr retains a sliding tail of stderr (up to 16 KiB) for crash
// diagnostics without wiping earlier stack frames on small trailing writes.
type boundedStderr struct {
	mu   sync.Mutex
	data []byte
}

func (b *boundedStderr) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	const maxBytes = 16 << 10
	n := len(p)
	if n >= maxBytes {
		b.data = append(b.data[:0], p[n-maxBytes:]...)
		return n, nil
	}
	if overflow := len(b.data) + n - maxBytes; overflow > 0 {
		copy(b.data, b.data[overflow:])
		b.data = b.data[:len(b.data)-overflow]
	}
	b.data = append(b.data, p...)
	return n, nil
}

func (b *boundedStderr) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(string(b.data))
}

var _ app.AgentRuntime = (*Runtime)(nil)
var _ app.ImageSender = (*Runtime)(nil)
var _ app.ModelSetter = (*Runtime)(nil)
var _ app.PermissionModeSetter = (*Runtime)(nil)
