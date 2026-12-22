package internal_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
)

const modulePrefix = "github.com/igorzygin/go-chamber/"

type goListPkg struct {
	ImportPath string   `json:"ImportPath"`
	Standard   bool     `json:"Standard"`
	Imports    []string `json:"Imports"`
}

func listPackages(t *testing.T, patterns ...string) []goListPkg {
	t.Helper()
	args := append([]string{"list", "-json"}, patterns...)
	cmd := exec.Command("go", args...)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("go %v failed: %v\n%s", args, err, ee.Stderr)
		}
		t.Fatalf("go %v failed: %v", args, err)
	}
	var pkgs []goListPkg
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goListPkg
		err := dec.Decode(&p)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("decode go list json: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

func isStdlib(imp string) bool {
	if imp == "C" || imp == "unsafe" {
		return true
	}
	first, _, _ := strings.Cut(imp, "/")
	return !strings.Contains(first, ".")
}

// TestArchitectureBoundaries enforces the DDD layer boundaries and acyclic
// app subpackage DAG documented in AGENTS.md and PLAN12.md.
func TestArchitectureBoundaries(t *testing.T) {
	pkgs := listPackages(t, modulePrefix+"internal/...")
	if len(pkgs) == 0 {
		t.Fatal("expected internal packages, got 0")
	}

	// Allowed cross-imports between internal/app/* subpackages (strict DAG).
	allowedSubpkgEdges := map[string]map[string]bool{
		"internal/app/nativecore": {
			"internal/app/extensions": true,
		},
	}

	for _, pkg := range pkgs {
		rel := strings.TrimPrefix(pkg.ImportPath, modulePrefix)

		for _, imp := range pkg.Imports {
			impRel := strings.TrimPrefix(imp, modulePrefix)
			isInternal := strings.HasPrefix(imp, modulePrefix)

			// Production code in internal/... must never import cmd/... or testutil/...
			if isInternal && (strings.HasPrefix(impRel, "cmd/") || strings.HasPrefix(impRel, "testutil/")) {
				t.Errorf("%s must not import %s", rel, impRel)
			}

			switch {
			case rel == "internal/domain" || strings.HasPrefix(rel, "internal/domain/"):
				if !isStdlib(imp) {
					t.Errorf("domain package %s must import only stdlib, got %s", rel, imp)
				}

			case rel == "internal/app":
				if isInternal {
					if impRel != "internal/domain" && !strings.HasPrefix(impRel, "internal/domain/") {
						t.Errorf("root app package %s must import only domain (no adapters or app subpackages), got %s", rel, impRel)
					}
				} else if !isStdlib(imp) {
					t.Errorf("root app package %s must not import external package %s", rel, imp)
				}

			case strings.HasPrefix(rel, "internal/app/"):
				if isInternal {
					switch {
					case impRel == "internal/domain" || strings.HasPrefix(impRel, "internal/domain/"):
						// allowed
					case impRel == "internal/app":
						// allowed: subpackage -> core app ports
					case strings.HasPrefix(impRel, "internal/app/"):
						if rel == "internal/app/apptest" {
							// apptest is the shared contract-test harness for adapters.
							continue
						}
						if !allowedSubpkgEdges[rel][impRel] {
							t.Errorf("app subpackage %s has disallowed sibling import %s (use a consumer-side interface instead)", rel, impRel)
						}
					default:
						t.Errorf("app subpackage %s must not import %s", rel, impRel)
					}
				} else if !isStdlib(imp) {
					t.Errorf("app subpackage %s must not import external package %s", rel, imp)
				}
			}
		}
	}
}

// TestChamberCLIDoesNotImportServerAdapters ensures the standalone cmd/chamber
// binary stays lightweight and never pulls in SQLite, web assets, PTYs, or
// server-side agent runtimes.
func TestChamberCLIDoesNotImportServerAdapters(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", modulePrefix+"cmd/chamber")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps cmd/chamber: %v", err)
	}
	forbidden := []string{
		modulePrefix + "web",
		modulePrefix + "internal/adapters/sqlite",
		modulePrefix + "internal/adapters/http",
		modulePrefix + "internal/adapters/pty",
		modulePrefix + "internal/adapters/claude",
		modulePrefix + "internal/adapters/codex",
		modulePrefix + "internal/adapters/opencode",
		modulePrefix + "internal/adapters/antigravity",
		modulePrefix + "internal/adapters/native",
		modulePrefix + "internal/adapters/mcp",
		modulePrefix + "internal/adapters/oauth",
		modulePrefix + "internal/adapters/webpush",
		"modernc.org/sqlite",
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		imp := strings.TrimSpace(line)
		for _, bad := range forbidden {
			if imp == bad || strings.HasPrefix(imp, bad+"/") {
				t.Errorf("cmd/chamber must not depend on server package %s (got %s)", bad, imp)
			}
		}
	}
}
