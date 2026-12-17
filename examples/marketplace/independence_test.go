package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The marketplace is a product of its own that happens to use Manivard. Its program code may
// import Manivard's public Go SDK and nothing else from Manivard: no internal packages, and in
// particular not Manivard's database. Its tests may use Manivard's internals only to sign a
// webhook the way Manivard does.
func TestOnlyTheSDKIsImported(t *testing.T) {
	const root = "github.com/Fury03/manivard"
	const own = root + "/examples/marketplace"
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, im := range f.Imports {
			path, _ := strconv.Unquote(im.Path.Value)
			if strings.HasPrefix(path, root) && path != root+"/sdk/go" && !strings.HasPrefix(path, own) {
				t.Errorf("%s imports %s; only %s/sdk/go may be imported from Manivard", p, path, root)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
