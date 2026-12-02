package wire

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var update = flag.Bool("update", false, "rewrite testdata/*.json from the current types")

// Every published type, filled in completely so that each optional field
// shows up in its golden: clients decode these files to prove they read the
// whole shape the server sends.
func catalog() map[string]any {
	return map[string]any{
		// Responses.
		"session":              domain.SessionSnapshot{},
		"event":                domain.Event{},
		"request":              domain.Request{},
		"quota":                domain.QuotaSnapshot{},
		"terminal":             domain.Terminal{},
		"health":               Health{},
		"error":                Error{},
		"image_upload":         ImageUpload{},
		"push_key":             PushKey{},
		"history_page":         HistoryPage{},
		"search_hit":           SearchHit{},
		"model_info":           ModelInfo{},
		"account_info":         AccountInfo{},
		"login_challenge":      LoginChallenge{},
		"folder_listing":       FolderListing{},
		"command":              Command{},
		"file_match":           FileMatch{},
		"external_session":     ExternalSession{},
		"cli_status":           CLIStatus{},
		"changes":              Changes{},
		"diff":                 Diff{},
		"unmerged_response":    UnmergedResponse{},
		"terminal_history":     TerminalHistoryPage{},
		"server_version_frame": ServerVersionFrame{},
		"presence_frame":       PresenceFrame{},
		"terminal_control":     TerminalControl{},
		"terminal_exit":        TerminalExit{},
		// Requests.
		"create_session":      CreateSession{},
		"send_message":        SendMessage{},
		"steer":               Steer{},
		"set_model":           SetModel{},
		"set_permission_mode": SetPermissionMode{},
		"set_reviewer":        SetApprovalReviewer{},
		"set_auto_continue":   SetAutoContinue{},
		"fork":                Fork{},
		"respond_request":     RespondRequest{},
		"import_history":      ImportHistory{},
		"create_worktree":     CreateWorktree{},
		"open_terminal":       OpenTerminal{},
		"title":               Title{},
		"pin":                 Pin{},
		"seen":                Seen{},
		"push_unsubscribe":    PushUnsubscribe{},
	}
}

func TestGoldensMatchTypes(t *testing.T) {
	for name, zero := range catalog() {
		t.Run(name, func(t *testing.T) {
			v := reflect.New(reflect.TypeOf(zero)).Elem()
			fill(v, name)
			got, err := json.MarshalIndent(v.Interface(), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')
			path := filepath.Join("testdata", name+".json")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run go test ./internal/wire -update)", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("%s is stale: the published shape changed; run go test ./internal/wire -update and rerun make check-web\n got: %s", path, got)
			}
		})
	}
}

func TestEveryGoldenHasAType(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	known := catalog()
	for _, f := range files {
		if _, ok := known[strings.TrimSuffix(filepath.Base(f), ".json")]; !ok {
			t.Errorf("%s has no type in the catalog; delete it", f)
		}
	}
}

// A type added to this package without a golden would reach clients
// unchecked.
func TestEveryPublishedTypeHasAGolden(t *testing.T) {
	inCatalog := map[string]bool{}
	for _, v := range catalog() {
		inCatalog[reflect.TypeOf(v).Name()] = true
	}
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts := spec.(*ast.TypeSpec)
				if !ts.Name.IsExported() || inCatalog[ts.Name.Name] || !isStruct(ts) {
					continue
				}
				missing = append(missing, ts.Name.Name)
			}
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("published types without a golden: %v", missing)
	}
}

// isStruct reports whether a declaration is a struct or an alias of one;
// named strings and ints are enums, covered through the structs using them.
func isStruct(ts *ast.TypeSpec) bool {
	switch ts.Type.(type) {
	case *ast.StructType, *ast.SelectorExpr:
		return true
	}
	return false
}

var stamp = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)

// fill sets every field to a deterministic non-zero value derived from its
// path, so omitempty fields are present and goldens stay stable.
func fill(v reflect.Value, path string) {
	switch {
	case v.Type() == reflect.TypeOf(time.Time{}):
		v.Set(reflect.ValueOf(stamp))
		return
	case v.Type() == reflect.TypeOf(json.RawMessage{}):
		v.SetBytes([]byte(`{"key":"value"}`))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(path)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(len(path)))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(len(path)))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(len(path)) + 0.5)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), path)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), path+"[0]")
	case reflect.Array:
		for i := range v.Len() {
			fill(v.Index(i), path)
		}
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		key := reflect.New(v.Type().Key()).Elem()
		fill(key, "key")
		val := reflect.New(v.Type().Elem()).Elem()
		fill(val, path+"[key]")
		v.SetMapIndex(key, val)
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if f.IsExported() {
				fill(v.Field(i), path+"."+f.Name)
			}
		}
	case reflect.Interface:
		v.Set(reflect.ValueOf(path))
	}
}
