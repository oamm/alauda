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

// These are delegation contracts, not a ban on legitimate transport infrastructure.
// Runtime conformance tests separately prove that the delegated decisions agree.
func TestSecurityDelegationContracts(t *testing.T) {
	contracts := []struct {
		file, function string
		calls          []string
	}{
		{"internal/health/executor.go", "execute", []string{"HealthConnectionScope", "evaluateAddresses", "transportDenial"}},
		{"internal/health/credential_runtime.go", "ProviderClient", []string{"evaluateAddresses", "DialPinned"}},
		{"internal/health/credential_runtime.go", "authenticated", []string{"evaluateAddresses"}},
		{"internal/health/local_execution.go", "Run", []string{"execute"}},
		{"internal/api/public_health_results.go", "healthResults", []string{"visiblePolicy"}},
		{"internal/api/health_policy_visibility.go", "visiblePolicy", []string{"visibleDiagnostic"}},
		{"internal/api/health_handler.go", "RunHealthCheck", []string{"ClaimHealthCheck", "Execute"}},
		{"internal/api/public_health.go", "healthResource", []string{"ClaimHealthCheck", "Execute", "visiblePolicy"}},
		{"internal/api/administration.go", "evaluate", []string{"HealthConnectionScope", "ExplainPolicy", "ExplainHealthPolicy"}},
		{"internal/storage/agents.go", "AgentCheck", []string{"installedAgentCheck"}},
		{"internal/storage/agent_drafts.go", "installedAgentCheck", []string{"agentDestinationGrant"}},
		{"internal/storage/execution_requests.go", "QueueAgentExecution", []string{"lockCheckSource", "lockAgentExecution", "validateAgentGrant"}},
		{"internal/storage/agent_drafts.go", "agentDestinationGrant", []string{"EvaluatePolicy", "EvaluateAgentDNS"}},
		{"internal/storage/agents.go", "definitionForAgent", []string{"AgentDefinition"}},
		{"internal/health/local_execution.go", "AgentDefinition", []string{"HealthConnectionScope"}},
		{"cmd/registryctl/security_command.go", "newSecurityCommand", []string{"doJSON"}},
	}
	for _, c := range contracts {
		t.Run(c.file+"/"+c.function, func(t *testing.T) {
			f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", filepath.FromSlash(c.file)), nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			calls := map[string]bool{}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name.Name != c.function {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					switch fun := call.Fun.(type) {
					case *ast.Ident:
						calls[fun.Name] = true
					case *ast.SelectorExpr:
						calls[fun.Sel.Name] = true
					}
					return true
				})
			}
			for _, name := range c.calls {
				if !calls[name] {
					t.Errorf("%s must delegate to %s", c.function, name)
				}
			}
			if strings.HasPrefix(c.file, "cmd/registryctl/") {
				for _, spec := range f.Imports {
					pkg, _ := strconv.Unquote(spec.Path.Value)
					if strings.HasSuffix(pkg, "/internal/health") {
						t.Error("CLI must consume authenticated server decisions, not a local policy engine")
					}
				}
			}
		})
	}
}

func TestApplicationHTTPTransportOwnership(t *testing.T) {
	// These exceptions represent distinct trust boundaries documented in SECURITY_ARCHITECTURE.
	owners := map[string]string{
		"health/executor.go":           "guarded health execution",
		"health/credential_runtime.go": "guarded secret-provider HTTPS",
		"alerts/deployment_sender.go":  "operator-owned exact notification pins",
		"servertls/activation.go":      "own listener certificate activation probe",
		"server/probe.go":              "own listener TLS ingress probe",
	}
	root := filepath.Join("..", "..", "internal")
	err := filepath.WalkDir(root, func(file string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, file)
		name := filepath.ToSlash(rel)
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
		}
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			sel, ok := lit.Type.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if ok && imports[id.Name] == "net/http" && (sel.Sel.Name == "Client" || sel.Sel.Name == "Transport") && owners[name] == "" {
				t.Errorf("%s constructs outbound HTTP without a reviewed transport boundary", name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
