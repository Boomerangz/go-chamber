package domain

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	awkUnsafePattern = regexp.MustCompile(`(?i)\bsystem\s*\(|\bgetline\b`)
	sedUnsafePattern = regexp.MustCompile(`(^|[;\n])\s*[0-9$,/\\]*\s*[wWe]\b|/[gip0-9]*[wWe](\s|$|;)`)
)

// ShellSafetyLevel classifies whether a shell command can run automatically
// under Safety Net mode or requires explicit owner approval.
type ShellSafetyLevel string

const (
	ShellSafetySafe  ShellSafetyLevel = "safe"
	ShellSafetyRisky ShellSafetyLevel = "risky"
)

// ShellSafetyAssessment is the result of pure-Go static shell command analysis.
type ShellSafetyAssessment struct {
	Level  ShellSafetyLevel `json:"level"`
	Reason string           `json:"reason,omitempty"`
}

const maxShellSubDepth = 4

// ClassifyShellCommand statically inspects a POSIX shell command string without
// executing a shell. It splits lists/pipelines, inspects command substitutions
// and redirections, and marks destructive, network, privilege-escalating,
// workspace-escaping, or unknown commands as risky.
func ClassifyShellCommand(cmd string) ShellSafetyAssessment {
	return classifyShellCommandDepth(cmd, 0)
}

func classifyShellCommandDepth(cmd string, depth int) ShellSafetyAssessment {
	if depth > maxShellSubDepth {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "nested command substitution exceeds safety limit"}
	}
	if strings.ContainsRune(cmd, 0) {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "command contains NUL byte"}
	}
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "empty command requires approval"}
	}
	segments, errReason := parseShellSegments(trimmed)
	if errReason != "" {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: errReason}
	}
	if len(segments) == 0 {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "empty command requires approval"}
	}

	// Detect pipe-to-interpreter attacks across adjacent piped segments first.
	for i := 0; i+1 < len(segments); i++ {
		if segments[i].op == "|" {
			nextName := segmentCommandName(segments[i+1].words)
			if isShellInterpreter(nextName) || nextName == "python" || nextName == "python3" || nextName == "node" || nextName == "perl" || nextName == "ruby" {
				prevName := segmentCommandName(segments[i].words)
				if prevName == "curl" || prevName == "wget" || prevName == "fetch" {
					return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "remote script execution (pipe to shell)"}
				}
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("piping into interpreter (%s)", nextName)}
			}
		}
	}

	for _, seg := range segments {
		if seg.op == "&" {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "background shell job (&) requires approval"}
		}
		for _, sub := range seg.substitutions {
			subRes := classifyShellCommandDepth(sub, depth+1)
			if subRes.Level != ShellSafetySafe {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "command substitution requires approval: " + subRes.Reason}
			}
		}
		if seg.unsafeRedirect != "" {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: seg.unsafeRedirect}
		}
		if seg.hasProcessSubst {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "process substitution requires approval"}
		}
		if res := classifySimpleSegment(seg.words); res.Level != ShellSafetySafe {
			return res
		}
	}
	return ShellSafetyAssessment{Level: ShellSafetySafe}
}

type shellSegment struct {
	words           []string
	op              string // separator following this segment: "", ";", "&&", "||", "|", "&"
	substitutions   []string
	unsafeRedirect  string
	hasProcessSubst bool
}

func parseShellSegments(src string) ([]shellSegment, string) {
	var segments []shellSegment
	var cur shellSegment
	var word strings.Builder
	inWord := false
	inSingle := false
	inDouble := false
	pendingWriteRedir := false
	pendingReadRedir := false

	flushWord := func() {
		if !inWord {
			return
		}
		w := word.String()
		word.Reset()
		inWord = false
		if pendingWriteRedir {
			pendingWriteRedir = false
			if w != "/dev/null" {
				cur.unsafeRedirect = "output redirection modifies files"
			}
			return
		}
		if pendingReadRedir {
			pendingReadRedir = false
			if isOutsideWorkspacePath(w) {
				cur.unsafeRedirect = "input redirection reads outside workspace"
			}
			return
		}
		cur.words = append(cur.words, w)
	}

	flushSegment := func(op string) {
		flushWord()
		if pendingWriteRedir {
			cur.unsafeRedirect = "incomplete output redirection"
			pendingWriteRedir = false
		}
		if pendingReadRedir {
			cur.unsafeRedirect = "incomplete input redirection"
			pendingReadRedir = false
		}
		cur.op = op
		if len(cur.words) > 0 || cur.unsafeRedirect != "" || len(cur.substitutions) > 0 || cur.hasProcessSubst {
			segments = append(segments, cur)
		}
		cur = shellSegment{}
	}

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			} else {
				word.WriteByte(ch)
			}
			continue
		}
		if inDouble {
			switch ch {
			case '"':
				inDouble = false
			case '\\':
				if i+1 < len(src) {
					i++
					word.WriteByte(src[i])
				} else {
					return nil, "unterminated escape in double quotes"
				}
			case '$':
				if i+1 < len(src) && src[i+1] == '(' {
					sub, nextIdx, ok := extractParenSubst(src, i+2)
					if !ok {
						return nil, "unterminated command substitution"
					}
					cur.substitutions = append(cur.substitutions, sub)
					word.WriteString("$(" + sub + ")")
					i = nextIdx
				} else {
					word.WriteByte(ch)
				}
			case '`':
				sub, nextIdx, ok := extractBacktickSubst(src, i+1)
				if !ok {
					return nil, "unterminated backtick command substitution"
				}
				cur.substitutions = append(cur.substitutions, sub)
				word.WriteString("`" + sub + "`")
				i = nextIdx
			default:
				word.WriteByte(ch)
			}
			continue
		}

		// Outside quotes
		switch ch {
		case ' ', '\t', '\r':
			flushWord()
		case '\n':
			flushSegment(";")
		case '#':
			if !inWord {
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) && src[i] == '\n' {
					flushSegment(";")
				}
			} else {
				word.WriteByte(ch)
			}
		case '\'':
			inSingle = true
			inWord = true
		case '"':
			inDouble = true
			inWord = true
		case '\\':
			if i+1 < len(src) {
				i++
				inWord = true
				word.WriteByte(src[i])
			} else {
				return nil, "trailing backslash"
			}
		case ';':
			flushSegment(";")
		case '|':
			if i+1 < len(src) && src[i+1] == '|' {
				i++
				flushSegment("||")
			} else {
				flushSegment("|")
			}
		case '&':
			switch {
			case i+1 < len(src) && src[i+1] == '&':
				i++
				flushSegment("&&")
			case i+1 < len(src) && src[i+1] == '>':
				flushWord()
				i++
				if i+1 < len(src) && src[i+1] == '>' {
					i++
				}
				pendingWriteRedir = true
			default:
				flushSegment("&")
			}
		case '$':
			if i+1 < len(src) && src[i+1] == '\'' {
				return nil, "ANSI-C quoting ($'...') requires approval"
			}
			if i+1 < len(src) && src[i+1] == '"' {
				return nil, "locale quoting ($\"...\") requires approval"
			}
			if i+1 < len(src) && src[i+1] == '(' {
				sub, nextIdx, ok := extractParenSubst(src, i+2)
				if !ok {
					return nil, "unterminated command substitution"
				}
				inWord = true
				cur.substitutions = append(cur.substitutions, sub)
				word.WriteString("$(" + sub + ")")
				i = nextIdx
			} else {
				inWord = true
				word.WriteByte(ch)
			}
		case '`':
			sub, nextIdx, ok := extractBacktickSubst(src, i+1)
			if !ok {
				return nil, "unterminated backtick command substitution"
			}
			inWord = true
			cur.substitutions = append(cur.substitutions, sub)
			word.WriteString("`" + sub + "`")
			i = nextIdx
		case '>':
			// Check for fd-prefixed redirect like 2>/dev/null or 2>&1
			if inWord && isAllDigits(word.String()) {
				word.Reset()
				inWord = false
			} else {
				flushWord()
			}
			if i+1 < len(src) && src[i+1] == '(' {
				cur.hasProcessSubst = true
				return []shellSegment{cur}, "process substitution requires approval"
			}
			if i+1 < len(src) && src[i+1] == '&' {
				// Allow 2>&1 or 1>&2 fd duplication only when followed by a word/operator boundary.
				i++
				if i+1 < len(src) && (src[i+1] == '1' || src[i+1] == '2') && isShellWordBoundary(src, i+2) {
					i++
				} else {
					cur.unsafeRedirect = "output redirection modifies files"
				}
				continue
			}
			if i+1 < len(src) && (src[i+1] == '>' || src[i+1] == '|') {
				i++
			}
			pendingWriteRedir = true
		case '<':
			flushWord()
			if i+1 < len(src) && src[i+1] == '(' {
				cur.hasProcessSubst = true
				return []shellSegment{cur}, "process substitution requires approval"
			}
			if i+1 < len(src) && src[i+1] == '>' {
				i++
				cur.unsafeRedirect = "read-write redirection modifies files"
				continue
			}
			if i+1 < len(src) && src[i+1] == '<' {
				i++
				if i+1 < len(src) && src[i+1] == '<' {
					i++
				}
				// Here-doc / here-string: leave target word unflagged as file read
				continue
			}
			pendingReadRedir = true
		case '(', ')':
			return nil, "subshell grouping requires approval"
		default:
			inWord = true
			word.WriteByte(ch)
		}
	}

	if inSingle || inDouble {
		return nil, "unterminated quote in command"
	}
	flushSegment("")
	return segments, ""
}

func extractParenSubst(src string, start int) (string, int, bool) {
	depth := 1
	inSingle := false
	inDouble := false
	for i := start; i < len(src); i++ {
		ch := src[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' && i+1 < len(src) {
				i++
				continue
			}
			if ch == '"' {
				inDouble = false
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '\\':
			if i+1 < len(src) {
				i++
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return src[start:i], i, true
			}
		}
	}
	return "", 0, false
}

func extractBacktickSubst(src string, start int) (string, int, bool) {
	for i := start; i < len(src); i++ {
		if src[i] == '\\' && i+1 < len(src) {
			if src[i+1] == '`' {
				// Nested escaped backticks inside backticks are ambiguous/dangerous.
				return "", 0, false
			}
			i++
			continue
		}
		if src[i] == '`' {
			return src[start:i], i, true
		}
	}
	return "", 0, false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isEnvAssignment(word string) bool {
	eq := strings.IndexByte(word, '=')
	if eq <= 0 {
		return false
	}
	name := word[:eq]
	for i := 0; i < len(name); i++ {
		c := name[i]
		isLetter := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}

func stripLeadingAssignments(words []string) []string {
	i := 0
	for i < len(words) && isEnvAssignment(words[i]) {
		i++
	}
	return words[i:]
}

func segmentCommandName(words []string) string {
	rest := stripLeadingAssignments(words)
	if len(rest) == 0 {
		return ""
	}
	return path.Base(rest[0])
}

func isShellInterpreter(name string) bool {
	switch name {
	case "sh", "bash", "zsh", "dash", "fish", "ksh", "csh", "tcsh", "ash":
		return true
	}
	return false
}

func isOutsideWorkspacePath(arg string) bool {
	if arg == "" || strings.HasPrefix(arg, "-") {
		return false
	}
	if arg == "/dev/null" {
		return false
	}
	if strings.HasPrefix(arg, "/") || strings.HasPrefix(arg, "~") || strings.Contains(arg, "$HOME") || strings.Contains(arg, "${HOME}") {
		return true
	}
	cleaned := path.Clean(arg)
	return cleaned == ".." || strings.HasPrefix(cleaned, "../")
}

func isShellWordBoundary(src string, idx int) bool {
	if idx >= len(src) {
		return true
	}
	switch src[idx] {
	case ' ', '\t', '\r', '\n', ';', '|', '&':
		return true
	}
	return false
}

func isAllowedDevEnvVar(word string) bool {
	eq := strings.IndexByte(word, '=')
	if eq <= 0 {
		return false
	}
	switch word[:eq] {
	case "GOOS", "GOARCH", "CGO_ENABLED", "CI", "NODE_ENV", "TZ", "LANG", "LC_ALL", "NO_COLOR", "FORCE_COLOR", "TERM", "COLORTERM":
		return true
	}
	return false
}

func classifySimpleSegment(rawWords []string) ShellSafetyAssessment {
	i := 0
	for i < len(rawWords) && isEnvAssignment(rawWords[i]) {
		if !isAllowedDevEnvVar(rawWords[i]) {
			name := rawWords[i][:strings.IndexByte(rawWords[i], '=')]
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("environment override %s requires approval", name)}
		}
		i++
	}
	words := rawWords[i:]
	if len(words) == 0 {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "shell variable assignment without command"}
	}
	cmdRaw := words[0]
	args := words[1:]
	if strings.Contains(cmdRaw, "/") && !strings.HasPrefix(cmdRaw, "./node_modules/.bin/") {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("explicit binary path %q requires approval", cmdRaw)}
	}
	cmd := path.Base(cmdRaw)

	// Explicitly classified destructive / high-risk commands with clear reasons.
	switch cmd {
	case "sudo", "su", "doas", "pkexec":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("privilege escalation (%s)", cmd)}
	case "rm", "rmdir", "unlink", "shred":
		for _, a := range args {
			if a == "-rf" || a == "-fr" || a == "-r" || a == "-R" || a == "--recursive" || strings.HasPrefix(a, "-") && strings.ContainsAny(a[1:], "rRf") {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "destructive recursive delete (rm -rf)"}
			}
			if isOutsideWorkspacePath(a) {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "file deletion outside workspace"}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("file deletion (%s)", cmd)}
	case "chmod", "chown", "chgrp", "chattr":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("permission or ownership change (%s)", cmd)}
	case "dd", "mkfs", "mkfs.ext4", "mkfs.xfs", "fdisk", "parted", "mount", "umount", "shutdown", "reboot", "halt", "poweroff", "kill", "killall", "pkill":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("system or disk modification (%s)", cmd)}
	case "eval", "exec", "source", ".":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("dynamic shell evaluation (%s)", cmd)}
	case "curl", "wget", "nc", "netcat", "ncat", "ssh", "scp", "rsync", "sftp", "ftp", "telnet":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("network or remote command (%s)", cmd)}
	case "xargs", "tee":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("command %q requires approval", cmd)}
	case "mv", "cp", "ln", "mkdir", "touch", "truncate", "install":
		for _, a := range args {
			if isOutsideWorkspacePath(a) {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("%s targets path outside workspace", cmd)}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("filesystem mutation (%s)", cmd)}
	}
	if isShellInterpreter(cmd) {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("shell interpreter execution (%s)", cmd)}
	}

	switch cmd {
	case "git":
		return classifyGitCommand(args)
	case "go":
		return classifyGoCommand(args)
	case "npm", "pnpm", "yarn", "bun":
		return classifyJSRunnerCommand(cmd, args)
	case "cargo":
		return classifyCargoCommand(args)
	case "make":
		return classifyMakeCommand(args)
	case "find":
		return classifyFindCommand(args)
	case "sed":
		return classifySedCommand(args)
	case "awk", "gawk", "mawk":
		return classifyAwkCommand(args)
	case "gofmt":
		for _, a := range args {
			if a == "-w" || strings.HasPrefix(a, "-") && strings.Contains(a, "w") {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "gofmt -w modifies files"}
			}
		}
		return checkSafeArgsReadOnly(cmd, args)
	}

	if isSafeReadOnlyOrCheckTool(cmd) {
		return checkSafeArgsReadOnly(cmd, args)
	}
	return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("command %q requires approval", cmd)}
}

func isSafeReadOnlyOrCheckTool(cmd string) bool {
	switch cmd {
	case "ls", "cat", "head", "tail", "wc", "pwd", "echo", "printf", "which", "type",
		"uname", "date", "true", "false", "test", "[", "stat", "file", "du", "df",
		"realpath", "dirname", "basename", "sort", "uniq", "cut", "tr", "grep",
		"egrep", "fgrep", "rg", "ag", "fd", "tree", "diff", "cmp", "jq", "less",
		"more", "nl", "rev", "fold", "column", "comm", "paste", "join", "md5",
		"md5sum", "shasum", "sha256sum", "cksum", "strings", "hexdump", "od", "xxd",
		"readlink", "vitest", "jest", "pytest", "tsc", "eslint", "oxlint",
		"golangci-lint", "ruff", "mypy", "flake8":
		return true
	}
	return false
}

func checkSafeArgsReadOnly(cmd string, args []string) ShellSafetyAssessment {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			continue
		}
		if cmd == "sort" && (strings.HasPrefix(a, "-o") || a == "--output" || strings.HasPrefix(a, "--output=")) {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("%s with %s modifies files", cmd, a)}
		}
		if cmd == "rg" && (a == "--pre" || strings.HasPrefix(a, "--pre=")) {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "rg --pre executes external preprocessor command"}
		}
		if (cmd == "eslint" || cmd == "ruff" || cmd == "golangci-lint") && (a == "--fix" || a == "--fix-only") {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("%s with %s modifies files", cmd, a)}
		}
		if strings.HasPrefix(a, "-") {
			if _, val, hasEq := strings.Cut(a, "="); hasEq && isOutsideWorkspacePath(val) {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("%s targets path outside workspace", cmd)}
			}
			continue
		}
		if isOutsideWorkspacePath(a) {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("%s targets path outside workspace", cmd)}
		}
	}
	return ShellSafetyAssessment{Level: ShellSafetySafe}
}

func classifyGitCommand(args []string) ShellSafetyAssessment {
	// Skip global git flags before subcommand, rejecting -c / --git-dir / --work-tree overrides.
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		flag := args[i]
		switch flag {
		case "-C":
			if i+1 >= len(args) || isOutsideWorkspacePath(args[i+1]) {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git -C outside workspace"}
			}
			i += 2
		case "--no-pager", "-p", "--paginate", "--bare":
			i++
		default:
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("git global flag %q requires approval", flag)}
		}
	}
	if i >= len(args) {
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	}
	sub := args[i]
	rest := args[i+1:]
	switch sub {
	case "status", "diff", "log", "show", "rev-parse", "describe", "shortlog", "blame", "ls-files", "ls-tree", "grep", "merge-base", "name-rev", "cat-file", "for-each-ref":
		for _, a := range rest {
			if a == "--output" || strings.HasPrefix(a, "--output=") || a == "--ext-diff" || a == "--textconv" {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("git %s flag %q requires approval", sub, a)}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	case "branch":
		for _, a := range rest {
			if a == "-D" || a == "-d" || a == "--delete" || a == "-m" || a == "-M" || a == "--move" || a == "-f" || a == "--force" || a == "-c" || a == "-C" {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "destructive git branch modification"}
			}
		}
		// Listing branches (`git branch`, `git branch -a`, `git branch --list`, `git branch --show-current`) is safe; creating a branch is mutating.
		for _, a := range rest {
			if !strings.HasPrefix(a, "-") {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git branch mutation requires approval"}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	case "tag":
		for _, a := range rest {
			if a == "-d" || a == "--delete" || a == "-f" || a == "--force" {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "destructive git tag modification"}
			}
			if !strings.HasPrefix(a, "-") {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git tag mutation requires approval"}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	case "stash":
		if len(rest) > 0 && (rest[0] == "list" || rest[0] == "show") {
			return ShellSafetyAssessment{Level: ShellSafetySafe}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git stash mutation requires approval"}
	case "remote":
		if len(rest) == 0 || (len(rest) == 1 && (rest[0] == "-v" || rest[0] == "--verbose")) {
			return ShellSafetyAssessment{Level: ShellSafetySafe}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git remote mutation requires approval"}
	case "config":
		readMode := false
		positional := 0
		for j := 0; j < len(rest); j++ {
			a := rest[j]
			switch {
			case a == "--get" || a == "--get-all" || a == "--list" || a == "-l":
				readMode = true
			case a == "--local" || a == "--show-origin" || a == "--show-scope" || a == "--name-only":
			case a == "-f" || a == "--file":
				if j+1 >= len(rest) || isOutsideWorkspacePath(rest[j+1]) {
					return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git config --file outside workspace"}
				}
				j++
			case strings.HasPrefix(a, "--file="):
				if isOutsideWorkspacePath(strings.TrimPrefix(a, "--file=")) {
					return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git config --file outside workspace"}
				}
			case strings.HasPrefix(a, "-"):
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git config modification requires approval"}
			default:
				positional++
			}
		}
		if readMode && positional <= 1 {
			return ShellSafetyAssessment{Level: ShellSafetySafe}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git config modification requires approval"}
	case "reset":
		for _, a := range rest {
			if a == "--hard" || a == "--merge" {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "destructive git reset"}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git reset requires approval"}
	case "push":
		for _, a := range rest {
			if a == "--force" || a == "-f" || a == "--force-with-lease" || strings.HasPrefix(a, "--force-with-lease=") || a == "--delete" || a == "--mirror" {
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "force git push"}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "git push requires approval"}
	case "clean":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "destructive git clean"}
	case "rebase", "filter-branch", "filter-repo", "update-ref":
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("git history rewrite (%s)", sub)}
	default:
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("git %s requires approval", sub)}
	}
}

func classifyGoCommand(args []string) ShellSafetyAssessment {
	if len(args) == 0 {
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	}
	sub := args[0]
	switch sub {
	case "test", "vet", "list", "version", "env", "doc", "build":
		for i := 1; i < len(args); i++ {
			a := args[i]
			flagName, flagVal, hasEq := strings.Cut(a, "=")
			norm := strings.TrimPrefix(flagName, "--")
			norm = strings.TrimPrefix(norm, "-")
			switch norm {
			case "exec", "toolexec", "vettool":
				return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("go -%s runs arbitrary binary", norm)}
			case "o", "coverprofile", "cpuprofile", "memprofile", "blockprofile", "mutexprofile", "trace":
				target := flagVal
				if !hasEq && i+1 < len(args) {
					target = args[i+1]
					i++
				}
				if target == "" || isOutsideWorkspacePath(target) {
					return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("go -%s writes outside workspace", norm)}
				}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	default:
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("go %s requires approval", sub)}
	}
}

func classifyJSRunnerCommand(cmd string, args []string) ShellSafetyAssessment {
	if len(args) == 0 {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: cmd + " requires approval"}
	}
	switch args[0] {
	case "test", "--version", "-v", "ls", "list":
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	case "run":
		if len(args) >= 2 {
			switch args[1] {
			case "test", "lint", "typecheck", "build", "check", "format:check":
				return ShellSafetyAssessment{Level: ShellSafetySafe}
			}
		}
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("%s run script requires approval", cmd)}
	default:
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("%s %s requires approval", cmd, args[0])}
	}
}

func classifyCargoCommand(args []string) ShellSafetyAssessment {
	if len(args) == 0 {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "cargo requires approval"}
	}
	switch args[0] {
	case "test", "check", "clippy", "build", "metadata", "tree", "--version":
		return ShellSafetyAssessment{Level: ShellSafetySafe}
	default:
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("cargo %s requires approval", args[0])}
	}
}

func classifyMakeCommand(args []string) ShellSafetyAssessment {
	if len(args) == 0 {
		return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "make default target requires approval"}
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") || strings.Contains(a, "=") {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "make flags or overrides require approval"}
		}
		switch a {
		case "test", "check", "build", "lint", "vet", "fmt", "typecheck":
		default:
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("make target %q requires approval", a)}
		}
	}
	return ShellSafetyAssessment{Level: ShellSafetySafe}
}

func classifyFindCommand(args []string) ShellSafetyAssessment {
	for _, a := range args {
		switch a {
		case "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls":
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: fmt.Sprintf("find with mutating action (%s)", a)}
		}
		if isOutsideWorkspacePath(a) {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "find targets path outside workspace"}
		}
	}
	return ShellSafetyAssessment{Level: ShellSafetySafe}
}

func classifySedCommand(args []string) ShellSafetyAssessment {
	for _, a := range args {
		if a == "-i" || strings.HasPrefix(a, "-i") || a == "--in-place" || strings.HasPrefix(a, "--in-place=") {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "in-place file edit (sed -i)"}
		}
		if a == "-f" || strings.HasPrefix(a, "-f") || a == "--file" || strings.HasPrefix(a, "--file=") {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "sed external script (-f) requires approval"}
		}
		if !strings.HasPrefix(a, "-") && isOutsideWorkspacePath(a) {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "sed targets path outside workspace"}
		}
		if sedUnsafePattern.MatchString(a) {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "sed write/execute command requires approval"}
		}
	}
	return ShellSafetyAssessment{Level: ShellSafetySafe}
}

func classifyAwkCommand(args []string) ShellSafetyAssessment {
	for _, a := range args {
		if a == "-f" || strings.HasPrefix(a, "-f") || a == "--file" || strings.HasPrefix(a, "--file=") {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "awk external script (-f) requires approval"}
		}
		if !strings.HasPrefix(a, "-") && isOutsideWorkspacePath(a) {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "awk targets path outside workspace"}
		}
		if awkUnsafePattern.MatchString(a) || strings.Contains(a, ">") || strings.Contains(a, "|") {
			return ShellSafetyAssessment{Level: ShellSafetyRisky, Reason: "awk with external command or file output"}
		}
	}
	return ShellSafetyAssessment{Level: ShellSafetySafe}
}

// ValidBashAllowPattern reports whether pattern is a safe non-literal glob/prefix
// allow pattern for bash (must begin with a concrete command token without wildcards
// and must not contain shell chaining/subshell/redirection operators).
func ValidBashAllowPattern(pattern string) bool {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" || len(trimmed) > 8192 || strings.ContainsAny(trimmed, "\r\n\x00") {
		return false
	}
	if hasUnsafeShellMetachars(trimmed) {
		return false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	// First token must be an explicit command name (no wildcards like "*" or "g*" and no env assignments like "FOO=1").
	if strings.ContainsAny(fields[0], "*?") || isEnvAssignment(fields[0]) {
		return false
	}
	return true
}

// hasUnsafeShellMetachars detects chaining, pipes, redirections, command
// substitutions, ANSI-C quoting, NUL bytes, and subshell grouping outside single quotes.
func hasUnsafeShellMetachars(cmd string) bool {
	if strings.ContainsRune(cmd, 0) {
		return true
	}
	inSingle := false
	inDouble := false
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' && i+1 < len(cmd) {
				i++
				continue
			}
			if ch == '"' {
				inDouble = false
				continue
			}
			if ch == '`' || (ch == '$' && i+1 < len(cmd) && cmd[i+1] == '(') {
				return true
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '\\':
			if i+1 < len(cmd) {
				i++
			}
		case ';', '|', '&', '`', '>', '<', '(', ')', '\n', '\r':
			return true
		case '$':
			if i+1 < len(cmd) && (cmd[i+1] == '(' || cmd[i+1] == '\'' || cmd[i+1] == '"') {
				return true
			}
		}
	}
	return inSingle || inDouble
}

// SuggestBashPermissionPattern proposes a safe prefix pattern for a bash command
// (for example, "go test ./internal/app -v" -> "go test *").
func SuggestBashPermissionPattern(cmd string) string {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return ""
	}
	if hasUnsafeShellMetachars(trimmed) {
		return trimmed
	}
	fields := strings.Fields(trimmed)
	if len(fields) <= 1 {
		return trimmed
	}
	// Keep two leading tokens when the second is a subcommand (non-flag, non-path).
	if len(fields) >= 2 && !strings.HasPrefix(fields[1], "-") && !strings.Contains(fields[1], "/") {
		if len(fields) == 2 {
			return fields[0] + " " + fields[1]
		}
		return fields[0] + " " + fields[1] + " *"
	}
	return fields[0] + " *"
}
