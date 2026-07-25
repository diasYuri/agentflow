package architecture

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestDependencyDirection(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	rules := []struct {
		dir       string
		forbidden []string
	}{
		{
			dir: "internal/core",
			forbidden: []string{
				"github.com/diasYuri/agentflow/internal/adapters",
				"github.com/diasYuri/agentflow/internal/bootstrap",
				"github.com/diasYuri/agentflow/internal/cli",
				"github.com/diasYuri/agentflow/internal/daemon",
				"github.com/diasYuri/agentflow/internal/slack",
				"github.com/diasYuri/agentflow/internal/web",
			},
		},
		{
			dir: "internal/app",
			forbidden: []string{
				"github.com/diasYuri/agentflow/internal/adapters",
				"github.com/diasYuri/agentflow/internal/bootstrap",
				"github.com/diasYuri/agentflow/internal/cli",
				"github.com/diasYuri/agentflow/internal/daemon",
				"github.com/diasYuri/agentflow/internal/slack",
				"github.com/diasYuri/agentflow/internal/web",
			},
		},
		{
			dir: "internal/cli",
			forbidden: []string{
				"github.com/diasYuri/agentflow/internal/core/runtime/handlers",
			},
		},
		{
			dir: "internal/slack",
			forbidden: []string{
				"github.com/diasYuri/agentflow/internal/core/runtime/handlers",
			},
		},
		{
			dir: "internal/web",
			forbidden: []string{
				"github.com/diasYuri/agentflow/internal/core/runtime/handlers",
			},
		},
	}
	for _, rule := range rules {
		rule := rule
		t.Run(strings.ReplaceAll(rule.dir, "/", "_"), func(t *testing.T) {
			checkImports(t, root, rule.dir, rule.forbidden)
		})
	}
}

func checkImports(t *testing.T, root, relative string, forbidden []string) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(root, relative), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imported := range parsed.Imports {
			value, err := strconv.Unquote(imported.Path.Value)
			if err != nil {
				return err
			}
			for _, prefix := range forbidden {
				if value == prefix || strings.HasPrefix(value, prefix+"/") {
					position := fset.Position(imported.Pos())
					t.Errorf("%s imports forbidden package %s at %s", relative, value, position)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
