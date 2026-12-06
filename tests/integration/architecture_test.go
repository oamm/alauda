package integration_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Guard the current network construction sites and dependency direction. This checks
// repository source. Runtime socket and TLS behavior also require functional tests.
func TestOutboundConstructionBoundaries(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	allowed := map[string]bool{"health/executor.go": true, "health/credential_runtime.go": true, "alerts/deployment_sender.go": true}
	err := filepath.WalkDir(root, func(file string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		name, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			return err
		}
		imports := map[string]string{}
		for _, spec := range f.Imports {
			pkg, _ := strconv.Unquote(spec.Path.Value)
			alias := path.Base(pkg)
			if spec.Name != nil {
				alias = spec.Name.Name
			}
			imports[alias] = pkg
			if strings.HasPrefix(name, "secrets/") && (strings.HasSuffix(pkg, "/internal/api") || strings.HasSuffix(pkg, "/internal/health") || strings.HasSuffix(pkg, "/internal/storage")) {
				t.Errorf("%s imports %s", name, pkg)
			}
			if strings.HasPrefix(name, "api/") && pkg == "os/exec" {
				t.Errorf("process execution in %s", name)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			pkg := imports[id.Name]
			switch pkg {
			case "net":
				if (sel.Sel.Name == "Dialer" || sel.Sel.Name == "Dial" || sel.Sel.Name == "DialTimeout") && !allowed[name] {
					t.Errorf("socket construction in %s", name)
				}
			case "net/http":
				if sel.Sel.Name == "DefaultClient" || sel.Sel.Name == "DefaultTransport" || sel.Sel.Name == "Get" || sel.Sel.Name == "Post" || sel.Sel.Name == "PostForm" {
					t.Errorf("implicit HTTP transport in %s", name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
