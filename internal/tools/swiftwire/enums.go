package swiftwire

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ScanEnums reads the string constants declared with an explicit named type
// in each package directory (keyed by import path), skipping tests.
func ScanEnums(dirs map[string]string) (Enums, error) {
	enums := Enums{}
	paths := make([]string, 0, len(dirs))
	for p := range dirs {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, pkg := range paths {
		files, err := filepath.Glob(filepath.Join(dirs[pkg], "*.go"))
		if err != nil {
			return nil, err
		}
		sort.Strings(files)
		fset := token.NewFileSet()
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			collect(f, pkg, enums)
		}
	}
	return enums, nil
}

func collect(f *ast.File, pkg string, enums Enums) {
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			typ, ok := vs.Type.(*ast.Ident)
			if !ok || len(vs.Values) != len(vs.Names) {
				continue
			}
			for _, v := range vs.Values {
				lit, ok := v.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					continue
				}
				key := pkg + "." + typ.Name
				enums[key] = append(enums[key], value)
			}
		}
	}
}
