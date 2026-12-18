package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrTerminalNotFound    = errors.New("terminal not found")
	ErrInvalidTerminalSize = errors.New("invalid terminal size")
	ErrTerminalsClosed     = errors.New("terminals are shut down")
)

const (
	defaultScrollback = 1 << 20
	defaultCols       = 80
	defaultRows       = 24
	// defaultLagBytes is how much output a client may lag behind before its
	// backlog is dropped and it is resynced from the scrollback. Counted in
	// bytes: a shell printing line by line yields one tiny pty read per line.
	defaultLagBytes = 4 << 20
	// maxOutputFrame caps one coalesced delivery to a client.
	maxOutputFrame = 256 << 10
)

// PTY is a shell process attached to a pseudo-terminal. Read yields output
// until the process exits; Write sends keyboard input.
type PTY interface {
	io.ReadWriter
	Resize(cols, rows uint16) error
	// Wait blocks until the process exits and returns its exit code.
	Wait() (int, error)
	// Close kills the process and releases the terminal; it is also called
	// after the process exited on its own, and may be called twice.
	Close() error
}

type PTYSpec struct {
	// ID names the terminal; persistent factories key their shell by it.
	ID          string
	PromptHooks bool
	Cwd         string
	Shell       string
	Cols, Rows  uint16
}

// PTYFactory starts shells in pseudo-terminals.
type PTYFactory interface {
	Start(spec PTYSpec) (PTY, error)
}

// Detacher is implemented by a PTY whose shell outlives this process:
// shutdown leaves it running instead of closing it.
type Detacher interface{ Detach() error }

// Rememberer is implemented by a PTY that keeps the terminal's description
// next to its shell, so Restore can bring the terminal back.
type Rememberer interface{ Remember(domain.Terminal) }

// RestoredTerminal is a shell that survived a restart.
type RestoredTerminal struct {
	Term domain.Terminal
	PTY  PTY
}

// PTYRestorer is implemented by a factory whose shells survive a restart.
type PTYRestorer interface {
	// Restore reattaches every surviving shell at the given size. It
	// returns those it reattached even when some failed, with their errors.
	Restore(cols, rows uint16) ([]RestoredTerminal, error)
}

// SessionLookup finds a session to open a terminal in its directory.
type SessionLookup interface {
	Get(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
}

type TerminalsConfig struct {
	PTYs PTYFactory
	// Screens enables authoritative screen attachments for protocol v2.
	// Keep nil until the emulator's xterm compatibility gate passes.
	Screens  TerminalScreenFactory
	Sessions SessionLookup
	// Home is the directory of terminals opened without a cwd.
	Home string
	// Folders optionally checks the shell's folder exists.
	Folders app.FolderProbe
	// Shell is the program to run; /bin/sh when empty.
	Shell string
	// ScrollbackBytes bounds replayed output per terminal; 1 MiB when zero.
	ScrollbackBytes int
	// LagBytes bounds output queued for one client; 4 MiB when zero.
	LagBytes int
	NewID    func() string
	Now      func() time.Time
}

// OpenTerminal describes a terminal to open. SessionID, when set, opens it in
// that session's directory and takes precedence over Cwd.
type OpenTerminal struct {
	Cwd        string           `json:"cwd"`
	SessionID  domain.SessionID `json:"sessionId"`
	Cols, Rows uint16
}

// Terminals runs interactive shells independently of agent sessions.
type Terminals struct {
	cfg    TerminalsConfig
	mu     sync.Mutex
	terms  map[domain.TerminalID]*runningTerminal
	closed bool
}

func NewTerminals(cfg TerminalsConfig) *Terminals {
	if cfg.Shell == "" {
		cfg.Shell = "/bin/sh"
	}
	if cfg.ScrollbackBytes == 0 {
		cfg.ScrollbackBytes = defaultScrollback
	}
	if cfg.LagBytes == 0 {
		cfg.LagBytes = defaultLagBytes
	}
	if cfg.NewID == nil {
		cfg.NewID = app.RandomID
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Terminals{cfg: cfg, terms: map[domain.TerminalID]*runningTerminal{}}
}

func (t *Terminals) TerminalProtocol() int {
	if t.cfg.Screens != nil {
		return 2
	}
	return 1
}

// checkFolder refuses a shell in a folder that is not there; a session's
// folder is one that went away.
func (t *Terminals) checkFolder(cwd string, session bool) error {
	if t.cfg.Folders == nil {
		return nil
	}
	ok, err := t.cfg.Folders.FolderExists(cwd)
	switch {
	case err != nil:
		return err
	case ok:
		return nil
	case session:
		return domain.FolderGone(cwd)
	}
	return domain.NoFolder(cwd)
}

func (t *Terminals) Open(ctx context.Context, req OpenTerminal) (domain.Terminal, error) {
	t.mu.Lock()
	closed := t.closed
	t.mu.Unlock()
	if closed {
		return domain.Terminal{}, ErrTerminalsClosed
	}
	cwd := req.Cwd
	if req.SessionID != "" {
		s, err := t.cfg.Sessions.Get(ctx, req.SessionID)
		if err != nil {
			return domain.Terminal{}, err
		}
		cwd = s.Cwd
	}
	if cwd == "" {
		cwd = t.cfg.Home
	}
	if err := t.checkFolder(cwd, req.SessionID != ""); err != nil {
		return domain.Terminal{}, err
	}
	id := domain.TerminalID(t.cfg.NewID())
	term, err := domain.NewTerminal(id, cwd, t.cfg.Shell, req.SessionID, t.cfg.Now())
	if err != nil {
		return domain.Terminal{}, err
	}
	cols, rows := req.Cols, req.Rows
	if cols == 0 || rows == 0 {
		cols, rows = defaultCols, defaultRows
	}
	pty, err := t.cfg.PTYs.Start(PTYSpec{ID: string(id), Cwd: cwd, Shell: term.Shell, Cols: cols, Rows: rows, PromptHooks: t.cfg.Screens != nil})
	if err != nil {
		return domain.Terminal{}, fmt.Errorf("start shell: %w", err)
	}
	rt := t.newRunning(term, pty, cols, rows)
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		_ = pty.Close()
		if rt.screen != nil {
			rt.screen.Close()
		}
		return domain.Terminal{}, ErrTerminalsClosed
	}
	taken := make([]string, 0, len(t.terms))
	for _, other := range t.terms {
		taken = append(taken, other.snapshot().Title)
	}
	rt.term.Title = domain.UniqueTitle(term.Title, taken)
	term = rt.term
	t.terms[id] = rt
	t.mu.Unlock()
	rt.remember()
	go rt.pump()
	return term, nil
}

func (t *Terminals) newRunning(term domain.Terminal, pty PTY, cols, rows uint16) *runningTerminal {
	rt := &runningTerminal{
		term: term, pty: pty,
		scroll:   newScrollback(t.cfg.ScrollbackBytes),
		subs:     map[*subscriber]struct{}{},
		lagBytes: t.cfg.LagBytes,
	}
	if t.cfg.Screens != nil {
		rt.screen = t.cfg.Screens.New(cols, rows)
	}
	return rt
}

// Restore adopts the shells that survived a restart. Call it once, before
// serving.
func (t *Terminals) Restore() error {
	r, ok := t.cfg.PTYs.(PTYRestorer)
	if !ok {
		return nil
	}
	// Shells that came back are adopted even when others failed to.
	survivors, err := r.Restore(defaultCols, defaultRows)
	for _, s := range survivors {
		rt := t.newRunning(s.Term, s.PTY, defaultCols, defaultRows)
		t.mu.Lock()
		t.terms[s.Term.ID] = rt
		t.mu.Unlock()
		go rt.pump()
	}
	return err
}

// remember lets a persistent PTY record the terminal's current description.
func (rt *runningTerminal) remember() {
	if r, ok := rt.pty.(Rememberer); ok {
		r.Remember(rt.snapshot())
	}
}

// List returns all terminals, including exited ones, oldest first.
func (t *Terminals) List() []domain.Terminal {
	t.mu.Lock()
	out := make([]domain.Terminal, 0, len(t.terms))
	for _, rt := range t.terms {
		out = append(out, rt.snapshot())
	}
	t.mu.Unlock()
	slices.SortFunc(out, func(a, b domain.Terminal) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return compareIDs(a.ID, b.ID)
	})
	return out
}

func compareIDs(a, b domain.TerminalID) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (t *Terminals) Get(id domain.TerminalID) (domain.Terminal, error) {
	rt, err := t.find(id)
	if err != nil {
		return domain.Terminal{}, err
	}
	return rt.snapshot(), nil
}

// TerminalOutput is one delivery to a client. A Resync frame replaces
// everything the client showed: Data is the whole scrollback, sent after the
// client fell too far behind and its backlog was dropped.
type TerminalOutput struct {
	Data   []byte
	Resync bool
	// Position is the PTY byte offset immediately following this delivery.
	Position            uint64
	Cols, Rows          uint16
	PromptID, CommandID uint64
	Prompt              bool
}

// TerminalAttachment is one client's view of a terminal: the buffered
// scrollback followed by live output. Output delivers queued output coalesced
// into frames of at most maxOutputFrame bytes; a client that falls too far
// behind gets a Resync frame instead of its backlog. Output is closed when
// the terminal exits or is closed, or on Detach.
type TerminalAttachment struct {
	Scrollback        []byte
	Screen            TerminalScreenSnapshot
	ResyncPending     func() bool
	ReportOutstanding func(int)
	Output            <-chan TerminalOutput
	detach            func()
}

func (a *TerminalAttachment) Detach() {
	if a.detach != nil {
		a.detach()
	}
}

func (t *Terminals) Attach(id domain.TerminalID) (*TerminalAttachment, error) {
	rt, err := t.find(id)
	if err != nil {
		return nil, err
	}
	return rt.attach(false), nil
}

func (t *Terminals) AttachScreen(id domain.TerminalID) (*TerminalAttachment, error) {
	rt, err := t.find(id)
	if err != nil {
		return nil, err
	}
	if rt.screen == nil {
		return nil, errors.New("terminal screen is not enabled")
	}
	return rt.attach(true), nil
}

func (t *Terminals) Write(id domain.TerminalID, p []byte) error {
	rt, err := t.running(id)
	if err != nil {
		return err
	}
	rt.inputMu.Lock()
	defer rt.inputMu.Unlock()
	_, err = rt.pty.Write(p)
	return err
}

func (t *Terminals) Resize(id domain.TerminalID, cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return fmt.Errorf("%w: %dx%d", ErrInvalidTerminalSize, cols, rows)
	}
	rt, err := t.running(id)
	if err != nil {
		return err
	}
	rt.inputMu.Lock()
	defer rt.inputMu.Unlock()
	return rt.resize(cols, rows)
}

// resize is called with inputMu held, for both legacy and owned clients.
func (rt *runningTerminal) resize(cols, rows uint16) error {
	// Hold the display lock across the PTY resize too: SIGWINCH output must
	// not be interpreted using the old grid before the display is resized.
	rt.mu.Lock()
	if err := rt.pty.Resize(cols, rows); err != nil {
		rt.mu.Unlock()
		return err
	}
	var replies []byte
	if rt.screen != nil {
		replies = rt.screen.Resize(cols, rows)
	}
	rt.mu.Unlock()
	if len(replies) > 0 {
		_, err := rt.pty.Write(replies)
		return err
	}
	return nil
}

// Close kills the shell and forgets the terminal.
func (t *Terminals) Close(id domain.TerminalID) error {
	t.mu.Lock()
	rt, ok := t.terms[id]
	delete(t.terms, id)
	t.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrTerminalNotFound, id)
	}
	return rt.pty.Close()
}

// CloseWithin kills and forgets the shells working in dir or below it and
// says how many there were: a folder that goes leaves no shell in it.
func (t *Terminals) CloseWithin(dir string) int {
	t.mu.Lock()
	var doomed []*runningTerminal
	for id, rt := range t.terms {
		if rt.snapshot().Within(dir) {
			doomed = append(doomed, rt)
			delete(t.terms, id)
		}
	}
	t.mu.Unlock()
	for _, rt := range doomed {
		_ = rt.pty.Close()
	}
	return len(doomed)
}

// Unbind forgets that shells were opened for the given sessions; the
// shells keep running as ordinary terminals in their folders.
func (t *Terminals) Unbind(ids ...domain.SessionID) {
	t.mu.Lock()
	var changed []*runningTerminal
	for _, rt := range t.terms {
		rt.mu.Lock()
		for _, id := range ids {
			if rt.term.OpenedFor(id) {
				rt.term.Unbind()
				changed = append(changed, rt)
			}
		}
		rt.mu.Unlock()
	}
	t.mu.Unlock()
	for _, rt := range changed {
		rt.remember()
	}
}

// CloseAll refuses new shells and releases every one: it kills them, except
// persistent shells, which are left running to be restored; used on shutdown.
func (t *Terminals) CloseAll() {
	t.mu.Lock()
	t.closed = true
	terms := t.terms
	t.terms = map[domain.TerminalID]*runningTerminal{}
	t.mu.Unlock()
	for _, rt := range terms {
		if d, ok := rt.pty.(Detacher); ok {
			_ = d.Detach()
			continue
		}
		_ = rt.pty.Close()
	}
}

func (t *Terminals) find(id domain.TerminalID) (*runningTerminal, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	rt, ok := t.terms[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrTerminalNotFound, id)
	}
	return rt, nil
}

func (t *Terminals) running(id domain.TerminalID) (*runningTerminal, error) {
	rt, err := t.find(id)
	if err != nil {
		return nil, err
	}
	if rt.snapshot().Status == domain.TerminalExited {
		return nil, fmt.Errorf("%w: %s", domain.ErrTerminalExited, id)
	}
	return rt, nil
}

// subscriber queues output for one client. publish appends to pending; the
// forward goroutine hands it to out in coalesced frames.
type subscriber struct {
	unacked int
	out     chan TerminalOutput
	wake    chan struct{}
	done    chan struct{}
	once    sync.Once
	// guarded by runningTerminal.mu
	pending []byte
	held    int // bytes of the frame forward is delivering
	ended   bool
	// resync: the backlog was dropped; forward sends the scrollback next,
	// which also holds whatever is published meanwhile.
	resync bool
	screen bool
}

func (s *subscriber) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// end stops delivery after what is already queued. Callers hold rt.mu.
func (s *subscriber) end() {
	s.ended = true
	s.notify()
}

func (s *subscriber) detach() { s.once.Do(func() { close(s.done) }) }

func (rt *runningTerminal) forward(s *subscriber) {
	defer close(s.out)
	for {
		select {
		case <-s.wake:
		case <-s.done:
			return
		}
		for {
			rt.mu.Lock()
			frame := rt.nextFrame(s)
			ended := s.ended
			rt.mu.Unlock()
			if len(frame.Data) == 0 && !frame.Resync {
				if ended {
					return
				}
				break
			}
			select {
			case s.out <- frame:
			case <-s.done:
				return
			}
			rt.mu.Lock()
			s.held = 0
			rt.mu.Unlock()
		}
	}
}

// nextFrame takes what s should be sent next: the scrollback after a
// resync, else up to maxOutputFrame bytes of its queue. Callers hold rt.mu.
func (rt *runningTerminal) nextFrame(s *subscriber) TerminalOutput {
	if s.resync {
		s.resync = false
		s.pending = nil
		// The scrollback is bounded on its own; only what queues after it
		// counts towards the client's lag.
		s.held = 0
		data := rt.scroll.Bytes()
		var cols, rows uint16
		if s.screen {
			snap := rt.screen.Snapshot()
			data, cols, rows = snap.Data, snap.Cols, snap.Rows
		}
		out := TerminalOutput{Data: data, Resync: true, Position: rt.outputBytes, Cols: cols, Rows: rows}
		rt.promptState(&out)
		return out
	}
	frame := s.pending
	limit := maxOutputFrame
	if s.screen {
		limit = (16 << 10) - 9
	}
	if len(frame) > limit {
		frame = slices.Clone(frame[:limit])
		s.pending = s.pending[limit:]
	} else {
		s.pending = nil
	}
	s.held = len(frame)
	out := TerminalOutput{Data: frame, Position: rt.outputBytes - uint64(len(s.pending))}
	if len(s.pending) == 0 {
		rt.promptState(&out)
	}
	return out
}

func (rt *runningTerminal) promptState(out *TerminalOutput) {
	if screen, ok := rt.screen.(interface{ PromptState() (uint64, uint64, bool) }); ok {
		out.PromptID, out.CommandID, out.Prompt = screen.PromptState()
	}
}

type runningTerminal struct {
	pty        PTY
	inputMu    sync.Mutex
	screen     TerminalScreen
	inputState terminalClients

	mu            sync.Mutex
	term          domain.Terminal
	scroll        *scrollback
	subs          map[*subscriber]struct{}
	lagBytes      int
	outputBytes   uint64
	laggedClients uint64
}

func (rt *runningTerminal) snapshot() domain.Terminal {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.term
}

// pump copies shell output to the scrollback and subscribers until the
// shell exits, then records the exit code.
func (rt *runningTerminal) pump() {
	buf := make([]byte, 32<<10)
	for {
		n, err := rt.pty.Read(buf)
		if n > 0 {
			replies := rt.publish(slices.Clone(buf[:n]))
			if len(replies) > 0 {
				rt.inputMu.Lock()
				_, _ = rt.pty.Write(replies)
				rt.inputMu.Unlock()
			}
		}
		if err != nil {
			break
		}
	}
	code, err := rt.pty.Wait()
	if err != nil {
		code = -1
	}
	// Release the terminal device now; the scrollback stays viewable until
	// the terminal is closed.
	_ = rt.pty.Close()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.screen != nil {
		rt.screen.Close()
	}
	_ = rt.term.Exit(code)
	for s := range rt.subs {
		s.end()
	}
	clear(rt.subs)
}

func (rt *runningTerminal) publish(chunk []byte) []byte {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	var replies []byte
	if rt.screen != nil {
		replies = rt.screen.Feed(chunk)
	}
	rt.outputBytes += uint64(len(chunk))
	rt.scroll.Write(chunk)
	for s := range rt.subs {
		if s.resync {
			continue
		}
		if len(s.pending)+s.held+len(chunk) > rt.lagBytes {
			rt.laggedClients++
			s.resync = true
			s.pending = nil
			s.notify()
			continue
		}
		s.pending = append(s.pending, chunk...)
		s.notify()
	}
	return replies
}

func (rt *runningTerminal) attach(screen bool) *TerminalAttachment {
	s := &subscriber{out: make(chan TerminalOutput), wake: make(chan struct{}, 1), done: make(chan struct{}), screen: screen}
	go rt.forward(s)
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.term.Status == domain.TerminalExited {
		s.end()
	} else {
		rt.subs[s] = struct{}{}
	}
	a := &TerminalAttachment{
		ReportOutstanding: func(n int) { rt.mu.Lock(); s.unacked = max(0, n); rt.mu.Unlock() },
		ResyncPending:     func() bool { rt.mu.Lock(); defer rt.mu.Unlock(); return s.resync },
		Scrollback:        rt.scroll.Bytes(),
		Output:            s.out,
		detach: func() {
			rt.mu.Lock()
			delete(rt.subs, s)
			rt.mu.Unlock()
			s.detach()
		},
	}
	if screen {
		a.Screen = rt.screen.Snapshot()
		a.Screen.Position = rt.outputBytes
		a.Scrollback = nil
	}
	return a
}

// TerminalDiagnostic contains counters only, never shell input or output.
// LaggedClients counts resyncs of clients that fell too far behind.
type TerminalDiagnostic struct {
	UnackedOutputBytes int               `json:"unackedOutputBytes,omitempty"`
	ID                 domain.TerminalID `json:"id"`
	Clients            int               `json:"clients"`
	QueuedBytes        int               `json:"queuedBytes"`
	OutputBytes        uint64            `json:"outputBytes"`
	LaggedClients      uint64            `json:"laggedClients"`
}

func (t *Terminals) Diagnostics() []TerminalDiagnostic {
	t.mu.Lock()
	defer t.mu.Unlock()
	reports := make([]TerminalDiagnostic, 0, len(t.terms))
	for id, rt := range t.terms {
		rt.mu.Lock()
		report := TerminalDiagnostic{ID: id, Clients: len(rt.subs), OutputBytes: rt.outputBytes, LaggedClients: rt.laggedClients}
		for sub := range rt.subs {
			report.UnackedOutputBytes += sub.unacked
			report.QueuedBytes += len(sub.pending) + sub.held
		}
		rt.mu.Unlock()
		reports = append(reports, report)
	}
	slices.SortFunc(reports, func(a, b TerminalDiagnostic) int { return compareIDs(a.ID, b.ID) })
	return reports
}
