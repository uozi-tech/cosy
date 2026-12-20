package errdef

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uozi-tech/cosy"
)

const cosyPath = "github.com/uozi-tech/cosy"

// parseResult stores mapping of scopeName -> []cosy.Error
type parseResult map[string][]cosy.Error

// parseProject collects the errors defined in the Go files below folder. What
// could be read is returned along with the error about what could not.
func parseProject(folder string, ignoreDirs []string) (parseResult, error) {
	var dirs []string
	files := make(map[string][]string) // directory -> .go files

	err := filepath.Walk(folder, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			for _, d := range ignoreDirs {
				if strings.EqualFold(filepath.Base(path), d) {
					return filepath.SkipDir
				}
			}
			return nil
		}
		// Tests make up errors that the application never returns
		if filepath.Ext(path) == ".go" && !strings.HasSuffix(path, "_test.go") {
			dir := filepath.Dir(path)
			if files[dir] == nil {
				dirs = append(dirs, dir)
			}
			files[dir] = append(files[dir], path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk folder: %w", err)
	}

	res := make(parseResult)
	var errs []error
	for _, dir := range dirs {
		errs = append(errs, parseDir(files[dir], res))
	}
	return res, errors.Join(errs...)
}

// parseDir adds the errors defined in the files of one directory to res.
func parseDir(paths []string, res parseResult) error {
	sources := make([][]byte, len(paths))
	for i, path := range paths {
		var err error
		if sources[i], err = os.ReadFile(path); err != nil {
			return err
		}
	}
	// Leave the other packages alone, whether they compile is not our business
	if !slices.ContainsFunc(sources, func(src []byte) bool { return bytes.Contains(src, []byte("NewErrorScope")) }) {
		return nil
	}

	var (
		errs     []error
		names    []string
		packages = make(map[string][]*ast.File) // a directory may hold a main package that is run on its own
		fset     = token.NewFileSet()
	)
	for i, path := range paths {
		file, err := parser.ParseFile(fset, path, sources[i], parser.SkipObjectResolution)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		name := file.Name.Name
		if packages[name] == nil {
			names = append(names, name)
		}
		packages[name] = append(packages[name], file)
	}
	for _, name := range names {
		errs = append(errs, parsePackage(fset, name, packages[name], res))
	}
	return errors.Join(errs...)
}

// parsePackage adds the errors defined in a package to res.
func parsePackage(fset *token.FileSet, name string, files []*ast.File, res parseResult) error {
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs:  make(map[*ast.Ident]types.Object),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	// Imports are not loaded, so there are always errors. The constants and
	// names of the package itself are resolved regardless.
	conf := types.Config{Error: func(error) {}, FakeImportC: true}
	_, _ = conf.Check(name, fset, files, info)

	scopes := make(map[types.Object]string) // variable -> scope name
	addScope := func(variable, value ast.Expr) {
		ident, isIdent := variable.(*ast.Ident)
		if scope, ok := newErrorScope(info, value); ok && isIdent {
			scopes[info.ObjectOf(ident)] = scope
			if res[scope] == nil {
				res[scope] = []cosy.Error{}
			}
		}
	}
	// scopeOf returns the name of the scope that a method is called on
	scopeOf := func(receiver ast.Expr) (string, bool) {
		if ident, ok := receiver.(*ast.Ident); ok {
			scope, ok := scopes[info.ObjectOf(ident)]
			return scope, ok
		}
		return newErrorScope(info, receiver)
	}
	for _, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				for i := range min(len(n.Names), len(n.Values)) {
					addScope(n.Names[i], n.Values[i])
				}
			case *ast.AssignStmt:
				for i := range min(len(n.Lhs), len(n.Rhs)) {
					addScope(n.Lhs[i], n.Rhs[i])
				}
			}
			return true
		})
	}

	var errs []error
	for _, file := range files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || method.Sel.Name != "New" && method.Sel.Name != "NewWithParams" {
				return true
			}
			scope, ok := scopeOf(method.X)
			if !ok {
				return true
			}

			code, isNumber := int32Value(info.Types[call.Args[0]].Value)
			message := info.Types[call.Args[1]].Value
			switch {
			case message == nil || message.Kind() != constant.String, !isNumber && usesVariable(info, call.Args[0]):
				// Made up at run time, there is nothing to write down
				log.Printf("[Skipped] %s: the error code or message is not a constant\n", fset.Position(call.Pos()))
			case !isNumber:
				errs = append(errs, fmt.Errorf("%s: the error code has to be a number or a constant of the same package",
					fset.Position(call.Args[0].Pos())))
			default:
				res[scope] = append(res[scope], cosy.Error{Code: code, Message: constant.StringVal(message)})
			}
			return true
		})
	}
	return errors.Join(errs...)
}

// newErrorScope returns the name of the scope if expr is
// cosy.NewErrorScope("name").
func newErrorScope(info *types.Info, expr ast.Expr) (string, bool) {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", false
	}
	function, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || function.Sel.Name != "NewErrorScope" {
		return "", false
	}
	ident, ok := function.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	if pkg, ok := info.Uses[ident].(*types.PkgName); ident.Name != "cosy" && (!ok || pkg.Imported().Path() != cosyPath) {
		return "", false
	}
	name := info.Types[call.Args[0]].Value
	if name == nil || name.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(name), true
}

// usesVariable reports whether expr is computed from variables or functions.
func usesVariable(info *types.Info, expr ast.Expr) (found bool) {
	ast.Inspect(expr, func(n ast.Node) bool {
		if ident, ok := n.(*ast.Ident); ok {
			switch info.ObjectOf(ident).(type) {
			case *types.Var, *types.Func:
				found = true
			}
		}
		return !found
	})
	return found
}

func int32Value(v constant.Value) (int32, bool) {
	if v == nil {
		return 0, false
	}
	n, exact := constant.Int64Val(constant.ToInt(v))
	return int32(n), exact && n >= math.MinInt32 && n <= math.MaxInt32
}
