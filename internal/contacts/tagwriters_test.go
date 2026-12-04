package contacts

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// tagWriter is a function that writes contact_tags: a path from the
// repository's root and a function name (Type.Method for a method).
type tagWriter struct{ file, fn string }

// tagHelper is the one function that writes contact_tags and records the
// automation events each change fires (MG-137).
var tagHelper = tagWriter{"internal/contacts/events.go", "writeTags"}

// tagWritersAllowed are the other writers of contact_tags, each with why it
// records no events. Deleting a contact, an account's contacts or a tag's
// rows through ON DELETE CASCADE isn't Go source and needs no entry.
var tagWritersAllowed = map[tagWriter]string{
	{"internal/contacts/tags.go", "Service.DeleteTag"}: "a tag deleted from the account fires nothing (docs/automations.md, Triggers)",
}

// contactTagsWrite matches SQL that changes contact_tags.
var contactTagsWrite = regexp.MustCompile(`(?is)\b(insert\s+into|delete\s+from|update|truncate(\s+table)?|merge\s+into|copy)\s+(only\s+)?"?contact_tags"?\b`)

// TestEveryTagWriteRecordsEvents lists every SQL write to contact_tags in
// the Go source and fails when one isn't in the helper that records
// automation events, or on the allowlist with a reason, so a new writer
// can't skip the events (docs/automations.md, "Who changes a tag").
func TestEveryTagWriteRecordsEvents(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found: %v", err)
	}
	found := map[tagWriter]int{}
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == "node_modules" || name == "vendor" || (strings.HasPrefix(name, ".") && path != root) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		for _, decl := range f.Decls {
			name := "(package level)"
			if fd, ok := decl.(*ast.FuncDecl); ok {
				name = fd.Name.Name
				if fd.Recv != nil && len(fd.Recv.List) == 1 {
					name = receiverName(fd.Recv.List[0].Type) + "." + name
				}
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				// A bare table name could feed SQL built at run time.
				if contactTagsWrite.MatchString(s) || strings.TrimSpace(s) == "contact_tags" {
					w := tagWriter{rel, name}
					found[w]++
					if _, ok := tagWritersAllowed[w]; !ok && w != tagHelper {
						t.Errorf("%s: %s writes contact_tags without the helper that records automation events; "+
							"use writeTags (or SetTag), or add it to tagWritersAllowed with a reason", fset.Position(lit.Pos()), name)
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found[tagHelper] == 0 {
		t.Errorf("%s no longer writes contact_tags; this test needs updating", tagHelper.fn)
	}
	for w := range tagWritersAllowed {
		if found[w] == 0 {
			t.Errorf("%s in %s no longer writes contact_tags; take it off the allowlist", w.fn, w.file)
		}
	}
}

func receiverName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.StarExpr:
		return receiverName(x.X)
	case *ast.IndexExpr:
		return receiverName(x.X)
	case *ast.IndexListExpr:
		return receiverName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return "?"
}

// The pattern finds the writes this test is for, and not reads.
func TestContactTagsWritePattern(t *testing.T) {
	for s, want := range map[string]bool{
		"INSERT INTO contact_tags (contact_id, tag_id)":          true,
		"\n\t\tdelete from\n contact_tags WHERE tag_id = $1":     true,
		"UPDATE contact_tags SET created_at = now()":             true,
		"TRUNCATE contact_tags":                                  true,
		"SELECT count(*) FROM contact_tags ct WHERE ct.tag_id":   false,
		"EXISTS (SELECT 1 FROM contact_tags ct JOIN tags t ...)": false,
		"INSERT INTO contact_tags_archive":                       false,
	} {
		if got := contactTagsWrite.MatchString(s); got != want {
			t.Errorf("%q: matched %v, want %v", s, got, want)
		}
	}
}
