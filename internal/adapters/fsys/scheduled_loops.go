package fsys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
)

const loopDirectory = ".agents/loops"
const maxLoopBytes = 1 << 20

// ScheduledLoops keeps portable definitions in Markdown and leaves their runtime state to the scheduler.
type ScheduledLoops struct {
	Home     string
	Toplevel func(context.Context, string) (string, error)
}

func (l ScheduledLoops) Scan(ctx context.Context, cwd string) (string, []scheduler.LoopFile, error) {
	if !filepath.IsAbs(cwd) {
		return "", nil, invalidLoop("choose an absolute project folder")
	}
	project, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", nil, fmt.Errorf("%w: project folder: %w", app.ErrInvalidScheduledTask, err)
	}
	info, err := os.Stat(project)
	if err != nil || !info.IsDir() {
		return "", nil, invalidLoop("project folder is unavailable")
	}
	root, err := l.worktreeRoot(ctx, project)
	if err != nil {
		return "", nil, err
	}
	home, _ := filepath.EvalSymlinks(l.Home)
	var files []scheduler.LoopFile
	for dir := project; ; dir = filepath.Dir(dir) {
		if dir != home {
			found, err := scanLoopDir(dir, true)
			if err != nil {
				return "", nil, err
			}
			files = append(files, found...)
		}
		if dir == root {
			break
		}
	}
	if home != "" && l.Home != "" {
		personal, err := scanLoopDir(home, false)
		if err != nil {
			return "", nil, err
		}
		files = append(files, personal...)
	}
	return project, files, nil
}

func (l ScheduledLoops) worktreeRoot(ctx context.Context, project string) (string, error) {
	if l.Toplevel == nil {
		return project, nil
	}
	root, err := l.Toplevel(ctx, project)
	if errors.Is(err, app.ErrNotRepository) {
		return project, nil
	}
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(root, project); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return project, nil
	}
	return root, nil
}

func scanLoopDir(base string, project bool) ([]scheduler.LoopFile, error) {
	root, err := openLoopDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // closing a read-only directory
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var files []scheduler.LoopFile
	for _, entry := range entries {
		if !entry.Type().IsRegular() || filepath.Ext(entry.Name()) != ".md" {
			continue
		}
		document, _, err := readLoopDocument(root, entry.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil && !errors.Is(err, app.ErrInvalidScheduledTask) {
			return nil, err
		}
		files = append(files, scheduler.LoopFile{Path: filepath.Join(base, loopDirectory, entry.Name()), Project: project, LoopDocument: document})
	}
	return files, nil
}

func openLoopDir(base string) (*os.Root, error) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // the subdirectory has its own descriptor
	for _, dir := range []string{".agents", loopDirectory} {
		info, err := root.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fs.ErrNotExist
		}
	}
	return root.OpenRoot(loopDirectory)
}

func openLoopFile(path string) (*os.Root, string, error) {
	dir, name := filepath.Dir(path), filepath.Base(path)
	base := filepath.Dir(filepath.Dir(dir))
	if dir != filepath.Join(base, loopDirectory) || !filepath.IsAbs(path) || filepath.Ext(name) != ".md" {
		return nil, "", invalidLoop("invalid loop path")
	}
	if resolved, err := filepath.EvalSymlinks(base); err != nil || resolved != base {
		return nil, "", app.ErrScheduledTaskChanged
	}
	root, err := openLoopDir(base)
	return root, name, err
}

func (ScheduledLoops) Read(path string) (scheduler.LoopDocument, error) {
	root, name, err := openLoopFile(path)
	if err != nil {
		return scheduler.LoopDocument{}, err
	}
	defer root.Close() //nolint:errcheck // closing a read-only directory
	doc, _, err := readLoopDocument(root, name)
	return doc, err
}

func readLoopDocument(root *os.Root, name string) (scheduler.LoopDocument, fs.FileMode, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return scheduler.LoopDocument{}, 0, err
	}
	if !info.Mode().IsRegular() {
		return scheduler.LoopDocument{}, 0, invalidLoop("expected a regular Markdown file")
	}
	f, err := root.Open(name)
	if err != nil {
		return scheduler.LoopDocument{}, 0, err
	}
	defer f.Close() //nolint:errcheck // closing a read-only file
	body, err := io.ReadAll(io.LimitReader(f, maxLoopBytes+1))
	if err != nil {
		return scheduler.LoopDocument{}, 0, err
	}
	if len(body) > maxLoopBytes {
		return scheduler.LoopDocument{}, 0, invalidLoop("loop file exceeds 1 MiB")
	}
	return scheduler.LoopDocument{Markdown: string(body), Version: fmt.Sprintf("%x", sha256.Sum256(body))}, info.Mode().Perm(), nil
}

func (ScheduledLoops) Write(path, version, markdown string) error {
	root, name, err := openLoopFile(path)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // no open file writes remain
	doc, mode, err := readLoopDocument(root, name)
	if err != nil {
		return err
	}
	if doc.Version != version {
		return app.ErrScheduledTaskChanged
	}
	if doc.Markdown == markdown {
		return nil
	}
	temp := ".loop-" + rand.Text()
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer root.Remove(temp) //nolint:errcheck // already removed on successful rename
	_, writeErr := io.WriteString(f, markdown)
	if err := errors.Join(writeErr, f.Chmod(mode), f.Close()); err != nil {
		return err
	}
	return root.Rename(temp, name)
}

func (ScheduledLoops) Remove(path, version string) error {
	root, name, err := openLoopFile(path)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // no open file writes remain
	doc, _, err := readLoopDocument(root, name)
	if err != nil {
		return err
	}
	if doc.Version != version {
		return app.ErrScheduledTaskChanged
	}
	return root.Remove(name)
}

func (l ScheduledLoops) SetEnabled(path, version string, enabled bool) error {
	doc, err := l.Read(path)
	if err != nil {
		return err
	}
	if doc.Version != version {
		return app.ErrScheduledTaskChanged
	}
	definition, err := l.Parse(doc.Markdown)
	if err != nil || definition.Enabled == enabled {
		return err
	}
	node, prompt, err := loopFrontmatter(doc.Markdown)
	if err != nil {
		return err
	}
	changeLoopEnabled(node, enabled)
	header, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	return l.Write(path, version, "---\n"+string(header)+"---\n"+prompt)
}

func changeLoopEnabled(document *yaml.Node, enabled bool) {
	fields := document.Content[0]
	value := strconv.FormatBool(enabled)
	for i := 0; i < len(fields.Content); i += 2 {
		if fields.Content[i].Value == "enabled" {
			field := fields.Content[i+1]
			field.Kind, field.Tag, field.Value, field.Style = yaml.ScalarNode, "!!bool", value, 0
			return
		}
	}
	fields.Content = append(fields.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "enabled"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: value})
}

func (ScheduledLoops) Parse(markdown string) (scheduler.LoopDefinition, error) {
	node, prompt, err := loopFrontmatter(markdown)
	if err != nil {
		return scheduler.LoopDefinition{}, err
	}
	var fields struct {
		Name, Schedule, Timezone, Agent, Model string
		Enabled                                bool
	}
	if err := node.Decode(&fields); err != nil {
		return scheduler.LoopDefinition{}, invalidLoop("%v", err)
	}
	return scheduler.LoopDefinition{Name: fields.Name, Prompt: prompt, Schedule: fields.Schedule, Timezone: fields.Timezone,
		Agent: strings.TrimSpace(fields.Agent), Model: fields.Model, Enabled: fields.Enabled}, nil
}

func loopFrontmatter(markdown string) (*yaml.Node, string, error) {
	if len(markdown) > maxLoopBytes || !utf8.ValidString(markdown) {
		return nil, "", invalidLoop("expected a UTF-8 loop file no larger than 1 MiB")
	}
	first, rest, _ := strings.Cut(strings.TrimPrefix(markdown, "\uFEFF"), "\n")
	if strings.TrimSuffix(first, "\r") != "---" {
		return nil, "", invalidLoop("expected YAML frontmatter")
	}
	var offset int
	for line := range strings.SplitAfterSeq(rest, "\n") {
		if strings.TrimRight(line, "\r\n") == "---" {
			var header yaml.Node
			if err := yaml.Unmarshal([]byte(rest[:offset]), &header); err != nil {
				return nil, "", invalidLoop("%v", err)
			}
			if len(header.Content) != 1 || header.Content[0].Kind != yaml.MappingNode {
				return nil, "", invalidLoop("expected a YAML mapping")
			}
			return &header, rest[offset+len(line):], nil
		}
		offset += len(line)
	}
	return nil, "", invalidLoop("expected closing YAML delimiter")
}

func invalidLoop(format string, args ...any) error {
	return fmt.Errorf("%w: %s", app.ErrInvalidScheduledTask, fmt.Sprintf(format, args...))
}
