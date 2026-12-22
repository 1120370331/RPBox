package trp3

import (
	"errors"
	"strings"

	"github.com/yuin/gopher-lua/ast"
	"github.com/yuin/gopher-lua/parse"
)

// ParseSource accepts an Extended short export or the game's full export
// SavedVariables file. The Lua parser builds syntax nodes only.
func ParseSource(text string) (Identity, error) {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\uFEFF"))
	if len(text) > maxDecoded {
		return Identity{}, errors.New("完整代码不能超过 10 MB")
	}
	if strings.HasPrefix(text, "!") || strings.HasPrefix(text, "^1") {
		e, err := ParseExport(text)
		if err != nil {
			return Identity{}, err
		}
		return e.Identity, nil
	}
	stmts, err := parse.Parse(strings.NewReader(text), "TRP3_Extended_ImpExport.lua")
	if err != nil || len(stmts) != 1 {
		return Identity{}, errFormat
	}
	assignment, ok := stmts[0].(*ast.AssignStmt)
	if !ok || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return Identity{}, errFormat
	}
	name, ok := assignment.Lhs[0].(*ast.IdentExpr)
	if !ok || name.Value != "TRP3_Extended_ImpExport" || !literal(assignment.Rhs[0], 0) {
		return Identity{}, errFormat
	}
	object := field(assignment.Rhs[0], "object")
	md := field(object, "MD")
	root := textField(assignment.Rhs[0], "id")
	creator := textField(md, "CB")
	_, hasBase := field(object, "BA").(*ast.TableExpr)
	if root == "" || creator == "" || !hasBase || textField(object, "TY") != "IT" {
		return Identity{}, errFormat
	}
	rev := 0
	if expr := field(md, "V"); expr != nil {
		version, ok := expr.(*ast.NumberExpr)
		if !ok {
			return Identity{}, errFormat
		}
		rev, err = integer("^N" + version.Value)
	}
	return Identity{root, creator, rev}, err
}

func literal(expr ast.Expr, depth int) bool {
	if depth > 128 {
		return false
	}
	switch v := expr.(type) {
	case *ast.StringExpr, *ast.NumberExpr, *ast.TrueExpr, *ast.FalseExpr, *ast.NilExpr:
		return true
	case *ast.UnaryMinusOpExpr:
		_, ok := v.Expr.(*ast.NumberExpr)
		return ok
	case *ast.TableExpr:
		for _, f := range v.Fields {
			if (f.Key != nil && !literal(f.Key, depth+1)) || !literal(f.Value, depth+1) {
				return false
			}
		}
		return true
	}
	return false
}

func field(expr ast.Expr, name string) ast.Expr {
	if t, ok := expr.(*ast.TableExpr); ok {
		for _, f := range t.Fields {
			if key, ok := f.Key.(*ast.StringExpr); ok && key.Value == name {
				return f.Value
			}
		}
	}
	return nil
}
func textField(expr ast.Expr, name string) string {
	if v, ok := field(expr, name).(*ast.StringExpr); ok {
		return v.Value
	}
	return ""
}
