package disk

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/amterp/agentic-arma/internal/playthrough/format"
)

// The extension's promise about the disk rests on this package using nothing
// of os but what makes a directory, lists it and creates a new file to append
// to. os also deletes, renames, reads and starts processes, so every use of
// it here is checked by name.
func TestOnlyTheAllowedDiskCallsAreUsed(t *testing.T) {
	allowedImports := []string{"io", "os",
		"github.com/amterp/agentic-arma/internal/playthrough/format",
		"github.com/amterp/agentic-arma/internal/playthrough/recorder"}
	allowedOS := []string{"UserCacheDir", "MkdirAll", "ReadDir", "OpenFile", "PathSeparator",
		"O_WRONLY", "O_CREATE", "O_EXCL", "O_APPEND"}
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		checked++
		file, err := parser.ParseFile(token.NewFileSet(), source, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if !slices.Contains(allowedImports, path) {
				t.Errorf("%s imports %s", source, path)
			}
			if spec.Name != nil {
				t.Errorf("%s imports %s under another name, which would hide its calls from this test", source, path)
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "os" && !slices.Contains(allowedOS, selector.Sel.Name) {
				t.Errorf("%s uses os.%s", source, selector.Sel.Name)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no source file was checked")
	}
}

func TestADirectoryIsMadeListedAndAppendedTo(t *testing.T) {
	dir := Dir{path: filepath.Join(t.TempDir(), "aarma", "playthroughs")}
	if err := dir.MakeDir(); err != nil {
		t.Fatal(err)
	}
	file, err := dir.CreateNew("a" + format.FileSuffix)
	if err != nil {
		t.Fatal(err)
	}
	file.Write([]byte("one\n"))
	file.Write([]byte("two\n"))
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.CreateNew("a" + format.FileSuffix); !os.IsExist(err) {
		t.Fatalf("a name already taken was opened: %v", err)
	}
	files, err := dir.List()
	if err != nil || len(files) != 1 || files[0].Name != "a.jsonl" || files[0].SizeBytes != 8 {
		t.Fatalf("list: %v %v", files, err)
	}
	if text, _ := os.ReadFile(filepath.Join(dir.path, "a.jsonl")); string(text) != "one\ntwo\n" {
		t.Fatalf("file: %q", text)
	}
}

// The recorder gets a file it can append to and close. Were it handed the
// *os.File itself, code that never imports os could still truncate, seek or
// read it through an interface assertion, and the check above would not see.
func TestARecordingFileCanOnlyBeWrittenAndClosed(t *testing.T) {
	dir := Dir{path: t.TempDir()}
	file, err := dir.CreateNew("a" + format.FileSuffix)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if methods := reflect.TypeOf(file).NumMethod(); methods != 2 {
		t.Errorf("the recording file has %d methods, want only Write and Close", methods)
	}
	for name, has := range map[string]bool{
		"Truncate": implements[interface{ Truncate(int64) error }](file),
		"Seek":     implements[io.Seeker](file),
		"Read":     implements[io.Reader](file),
		"WriteAt":  implements[io.WriterAt](file),
		"Fd":       implements[interface{ Fd() uintptr }](file),
	} {
		if has {
			t.Errorf("the recording file can %s", name)
		}
	}
}

func implements[T any](value any) bool {
	_, ok := value.(T)
	return ok
}
