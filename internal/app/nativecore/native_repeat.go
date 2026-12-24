package nativecore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const maxRepeatArgsPreview = 500

var repeatExcludedTools = map[string]bool{
	"update_plan":   true,
	"todo_write":    true,
	"ask_user":      true,
	"get_goal":      true,
	"create_goal":   true,
	"update_goal":   true,
	"schedule_view": true,
	"schedule_list": true,
}

var repeatRestartAfterTools = map[string]bool{
	"wait_agent": true,
	"job_output": true,
	"job_wait":   true,
	"ask_user":   true,
}

type repeatGuard struct {
	lastKey string
	streak  int
}

func (g *repeatGuard) Reset() {
	g.lastKey = ""
	g.streak = 0
}

func (g *repeatGuard) Observe(call domain.ModelToolCall, toolErr error) string {
	if repeatExcludedTools[call.Name] {
		return ""
	}
	if repeatRestartAfterTools[call.Name] && toolErr == nil {
		g.Reset()
		return ""
	}
	canon := canonicalToolArgs(call.Arguments)
	key := call.Name + "\x00" + canon
	if key == g.lastKey {
		g.streak++
	} else {
		g.lastKey = key
		g.streak = 1
	}

	switch g.streak {
	case 3:
		return "<system-reminder>You are repeating the exact same tool call (" + call.Name + ") 3 times in a row. Analyze the previous result and try a different approach or finish.</system-reminder>"
	case 5, 8:
		preview := canon
		if len(preview) > maxRepeatArgsPreview {
			cut := maxRepeatArgsPreview
			for cut > 0 && !utf8.RuneStart(preview[cut]) {
				cut--
			}
			preview = fmt.Sprintf("%s… (+%d more chars)", preview[:cut], len(preview)-cut)
		}
		return fmt.Sprintf("<system-reminder>You have repeated the exact same tool call %q %d times in a row with arguments %s. Stop repeating identical calls; inspect the output, change your approach, or report the blocker.</system-reminder>", call.Name, g.streak, preview)
	default:
		return ""
	}
}

func canonicalToolArgs(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "{}"
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return string(trimmed)
	}
	var buf bytes.Buffer
	writeCanonicalJSON(&buf, v)
	return buf.String()
}

func writeCanonicalJSON(buf *bytes.Buffer, v any) {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSONString(buf, k)
			buf.WriteByte(':')
			writeCanonicalJSON(buf, x[k])
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeCanonicalJSON(buf, item)
		}
		buf.WriteByte(']')
	case json.Number:
		buf.WriteString(x.String())
	case string:
		writeJSONString(buf, x)
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case nil:
		buf.WriteString("null")
	default:
		b, _ := json.Marshal(x)
		buf.Write(b)
	}
}

func writeJSONString(buf *bytes.Buffer, s string) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	buf.WriteString(strings.TrimSuffix(b.String(), "\n"))
}
