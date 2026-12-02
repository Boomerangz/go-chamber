package swiftwire

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/wire"
)

var update = flag.Bool("update", false, "rewrite the committed Swift file")

type Color string

type colorless string

type inner struct {
	Note string `json:"note,omitempty"`
}

type Shared struct {
	Flag bool `json:"flag"`
}

type sample struct {
	Shared
	ID      string              `json:"id"`
	Color   Color               `json:"color"`
	Shade   colorless           `json:"shade"`
	Opt     *int                `json:"opt,omitempty"`
	When    time.Time           `json:"when,omitzero"`
	Raw     json.RawMessage     `json:"raw"`
	Tags    []string            `json:"tags"`
	Answers map[string][]string `json:"answers"`
	Inner   inner               `json:"inner"`
	Size    uint16              `json:"size"`
	Big     int64               `json:"big"`
	Cost    float64             `json:"cost,omitempty"`
	Bytes   []byte              `json:"bytes"`
	Default string              `json:"default"`
	Again   bool                `json:"continue"`
	Skip    string              `json:"-"`
	Untaged string
	private string //nolint:unused // proves unexported fields are skipped
}

const pkg = "github.com/igorzygin/go-chamber/internal/tools/swiftwire"

func generate(t *testing.T, roots ...any) string {
	t.Helper()
	enums := Enums{pkg + ".Color": {"red", "dark_blue", "", "2fa", "default"}}
	out, err := Generate(roots, enums)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStructFieldsFollowEncodingJSON(t *testing.T) {
	out := generate(t, sample{})
	for _, want := range []string{
		"public struct Sample: Codable, Sendable, Equatable {",
		"    public var flag: Bool\n",
		"    public var id: String\n",
		"    public var color: Color\n",
		"    public var shade: Colorless\n",
		"    public var opt: Int?\n",
		"    public var when: Date?\n",
		"    public var raw: JSONValue?\n",
		"    public var tags: [String]?\n",
		"    public var answers: [String: [String]]?\n",
		"    public var inner: Inner\n",
		"    public var size: UInt16\n",
		"    public var big: Int\n",
		"    public var cost: Double?\n",
		"    public var bytes: Data?\n",
		"    public var `default`: String\n",
		"    public var `continue`: Bool\n",
		"        self.`continue` = `continue`\n",
		"    public var Untaged: String\n",
		"public struct Inner: Codable, Sendable, Equatable {",
		"    public var note: String?\n",
		"public typealias Colorless = String\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	for _, absent := range []string{"skip", "Skip", "private", "public struct Shared"} {
		if strings.Contains(out, absent) {
			t.Errorf("unexpected %q in\n%s", absent, out)
		}
	}
}

// Fields keep the order encoding/json writes them in, embedded ones first
// where they sit.
func TestFieldOrderIsDeclarationOrder(t *testing.T) {
	out := generate(t, sample{})
	if strings.Index(out, "var flag") > strings.Index(out, "var id") ||
		strings.Index(out, "var id") > strings.Index(out, "var color") {
		t.Fatalf("fields out of order:\n%s", out)
	}
}

func TestStringEnumsKeepUnknownValues(t *testing.T) {
	out := generate(t, sample{})
	for _, want := range []string{
		"public enum Color: RawRepresentable, Codable, Sendable, Hashable {",
		"    case red\n",
		"    case darkBlue\n",
		"    case empty\n",
		"    case v2fa\n",
		"    case `default`\n",
		"    case unknown(String)\n",
		`        case "dark_blue": self = .darkBlue`,
		`        case "": self = .empty`,
		`        case .darkBlue: "dark_blue"`,
		"        case .unknown(let value): value",
		"        default: self = .unknown(rawValue)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
}

func TestOutputIsStable(t *testing.T) {
	if generate(t, sample{}, inner{}) != generate(t, inner{}, sample{}) {
		t.Fatal("output depends on root order")
	}
}

type Error struct {
	Message string `json:"message"`
}

func TestRefusesNamesThatShadowSwift(t *testing.T) {
	if _, err := Generate([]any{Error{}}, nil); err == nil || !strings.Contains(err.Error(), "Error") {
		t.Fatalf("err = %v, want a refusal naming Error", err)
	}
}

type twinA struct {
	Twin struct{ A int } `json:"twin"`
}

type collide struct {
	One Shared  `json:"one"`
	Two *Shared `json:"two"`
}

func TestSameTypeReachedTwiceIsOneDeclaration(t *testing.T) {
	out := generate(t, collide{})
	if strings.Count(out, "public struct Shared:") != 1 {
		t.Fatalf("Shared declared %d times:\n%s", strings.Count(out, "public struct Shared:"), out)
	}
}

func TestRefusesAnonymousStructs(t *testing.T) {
	if _, err := Generate([]any{twinA{}}, nil); err == nil {
		t.Fatal("an anonymous struct field must be named first")
	}
}

type badMap struct {
	ByNumber map[int]string `json:"byNumber"`
}

func TestRefusesNonStringMapKeys(t *testing.T) {
	if _, err := Generate([]any{badMap{}}, nil); err == nil {
		t.Fatal("JSON objects have string keys only")
	}
}

func TestScanEnumsReadsTypedStringConstants(t *testing.T) {
	dir := t.TempDir()
	src := `package p

type Kind string

const (
	KindA Kind = "a"
	KindB Kind = "b_two"
	// Untyped and other-typed constants are not members.
	Loose = "loose"
	Count int = 3
)

const KindC Kind = "c"
const KindAlias = KindA
`
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p_test.go"), []byte("package p\nconst KindT Kind = \"t\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	enums, err := ScanEnums(map[string]string{"example.com/p": dir})
	if err != nil {
		t.Fatal(err)
	}
	want := Enums{"example.com/p.Kind": {"a", "b_two", "c"}}
	if !reflect.DeepEqual(enums, want) {
		t.Fatalf("enums = %v, want %v", enums, want)
	}
}

func TestCatalogNamesEachGoldenType(t *testing.T) {
	out, err := Catalog(map[string]any{"thing": sample{}, "bit": inner{}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"import ChamberWire\n",
		"let publishedGoldens: [String: any (Codable & Sendable & Equatable).Type] = [\n",
		`    "bit": Inner.self,` + "\n",
		`    "thing": Sample.self,` + "\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if strings.Index(out, `"bit"`) > strings.Index(out, `"thing"`) {
		t.Fatalf("goldens not sorted:\n%s", out)
	}
}

func TestScanConstantsReadsUntypedLiterals(t *testing.T) {
	dir := t.TempDir()
	src := `package p

// Version grows with the API.
const Version = 3

const (
	// CodeGone says the folder is gone.
	CodeGone = "folder_gone"
	HeaderRun = "X-Run"
)

type Kind string

const KindA Kind = "a"

const hidden = "no"

const Computed = Version + 1
`
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p_test.go"), []byte("package p\n\nconst InTest = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ScanConstants(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Constant{
		{Name: "Version", Value: "3", Doc: "Version grows with the API."},
		{Name: "CodeGone", Value: `"folder_gone"`, Doc: "CodeGone says the folder is gone."},
		{Name: "HeaderRun", Value: `"X-Run"`},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestConstantsRendersANamespace(t *testing.T) {
	got := Constants([]Constant{
		{Name: "ProtocolVersion", Value: "1", Doc: "ProtocolVersion grows.\nSecond line."},
		{Name: "CodeCLIMissing", Value: `"cli_missing"`},
	})
	for _, want := range []string{
		"public enum Wire {\n",
		"    /// ProtocolVersion grows.\n    /// Second line.\n    public static let protocolVersion = 1\n",
		"    public static let codeCLIMissing = \"cli_missing\"\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

const regenerate = "regenerate: go test ./internal/tools/swiftwire -run TestCommittedSwiftIsCurrent -update"

// The committed Swift types are what the client compiles against; a change
// to the Go types without regenerating them fails here.
func TestCommittedSwiftIsCurrent(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	published := wire.Published()
	var roots []any
	for _, v := range published {
		roots = append(roots, v)
	}
	enums, err := ScanEnums(map[string]string{
		"github.com/igorzygin/go-chamber/internal/domain": filepath.Join(root, "internal", "domain"),
		"github.com/igorzygin/go-chamber/internal/app":    filepath.Join(root, "internal", "app"),
		"github.com/igorzygin/go-chamber/internal/wire":   filepath.Join(root, "internal", "wire"),
	})
	if err != nil {
		t.Fatal(err)
	}
	types, err := Generate(roots, enums)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := Catalog(published)
	if err != nil {
		t.Fatal(err)
	}
	consts, err := ScanConstants(filepath.Join(root, "internal", "wire"))
	if err != nil {
		t.Fatal(err)
	}
	if len(consts) == 0 {
		t.Fatal("internal/wire declares no constants")
	}
	for path, got := range map[string]string{
		filepath.Join(root, "desk", "Sources", "ChamberWire", "Types.generated.swift"):        types,
		filepath.Join(root, "desk", "Sources", "ChamberWire", "Constants.generated.swift"):    Constants(consts),
		filepath.Join(root, "desk", "Tests", "ChamberWireTests", "Published.generated.swift"): catalog,
	} {
		if *update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (%s)", err, regenerate)
		}
		if got != string(want) {
			t.Fatalf("%s is stale; %s", path, regenerate)
		}
	}
}
