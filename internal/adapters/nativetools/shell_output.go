package nativetools

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// shellOutputLimit bounds what a command returns to the model: its start
	// and its end, where errors usually are, half each.
	shellOutputLimit    = 8 << 10
	maxShellOutputLimit = 32 << 10
	// savedOutputLimit bounds a saved full output; read opens files this big.
	savedOutputLimit = 4 << 20
	// savedOutputs is how many saved outputs a session keeps.
	savedOutputs = 20
)

// shellOutput collects a command's output. Past the limit it keeps the start
// and the end and, given a folder, saves the whole output there.
type shellOutput struct {
	mu      sync.Mutex
	dir     string
	limit   int
	onCut   func()
	data    []byte // Everything up to the limit, which is then the start.
	tail    []byte // The latest bytes: at least half a limit once past it.
	total   int
	started bool
	file    *os.File
	path    string
	saved   int
}

func (t *Tools) foregroundOutput(command string, limit int) *shellOutput {
	out := &shellOutput{dir: t.OutputDir, limit: limit}
	if t.subagent {
		if previous := t.lastCut.Swap(nil); previous == nil || *previous != command {
			out.limit = shellOutputLimit
		}
		out.onCut = func() { t.lastCut.Store(&command) }
	}
	return out
}

func (o *shellOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	before := o.total
	o.total += len(p)
	if room := o.limit - len(o.data); room > 0 {
		o.data = append(o.data, p[:min(len(p), room)]...)
	}
	o.tail = append(o.tail, p...)
	if len(o.tail) > o.limit {
		o.tail = append(o.tail[:0], o.tail[len(o.tail)-(o.limit+1)/2:]...)
	}
	if o.total > o.limit && o.dir != "" {
		if !o.started {
			o.started = true
			o.open()
			// Until now nothing passed the limit, so data holds all of it.
			o.store(o.data[:before])
		}
		o.store(p)
	}
	return len(p), nil
}

// open starts the saved output and drops the oldest saved outputs beyond
// what a session keeps. A failure only leaves the note without a path.
func (o *shellOutput) open() {
	if err := os.MkdirAll(o.dir, 0700); err != nil {
		return
	}
	name := time.Now().Format("20060102-150405.000000000") + "-" + rand.Text()[:6] + ".txt"
	file, err := os.OpenFile(filepath.Join(o.dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return
	}
	o.file, o.path = file, file.Name()
	entries, err := os.ReadDir(o.dir)
	if err != nil {
		return
	}
	names := []string{}
	for _, entry := range entries {
		if entry.Type().IsRegular() && entry.Name() != name {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names) // Names start with the time they were saved.
	for _, old := range names[:max(0, len(names)-(savedOutputs-1))] {
		_ = os.Remove(filepath.Join(o.dir, old)) // Best-effort pruning of old shell output files.
	}
}

func (o *shellOutput) store(p []byte) {
	n := min(len(p), savedOutputLimit-o.saved)
	if o.file == nil || n <= 0 {
		return
	}
	if _, err := o.file.Write(p[:n]); err != nil {
		o.close()
		_ = os.Remove(o.path) // Best-effort cleanup of partial shell output file.
		o.path = ""
		return
	}
	o.saved += n
}

func (o *shellOutput) close() {
	if o.file != nil {
		if err := o.file.Close(); err != nil {
			o.path = ""
		}
		o.file = nil
	}
}

// text is the whole output, or past the limit its start, a note on what was
// left out and where the whole is saved, and its end. Cuts fall between
// UTF-8 characters.
func (o *shellOutput) text() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.close()
	if o.total <= o.limit {
		return string(o.data)
	}
	if o.onCut != nil {
		o.onCut()
	}
	half := o.limit / 2
	head := o.data[:half]
	for cut := len(head); cut > max(0, len(head)-utf8.UTFMax); cut-- {
		if utf8.RuneStart(o.data[cut]) {
			head = o.data[:cut]
			break
		}
	}
	tail := o.tail[len(o.tail)-(o.limit-half):]
	for i := 0; i < utf8.UTFMax && len(tail) > 0 && !utf8.RuneStart(tail[0]); i++ {
		tail = tail[1:]
	}
	note := fmt.Sprintf("\n[... %d bytes omitted from the middle of %d bytes of output", o.total-len(head)-len(tail), o.total)
	switch {
	case o.path == "":
	case o.saved < o.total:
		note += fmt.Sprintf("; the first 4 MiB saved to %s; inspect it with read or a shell command", o.path)
	default:
		note += fmt.Sprintf("; the full output saved to %s; inspect it with read or a shell command", o.path)
	}
	return string(head) + note + " ...]\n" + string(tail)
}
