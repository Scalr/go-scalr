package generator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const header = generatedHeader + "\npackage p\n"

// testSpec is the smallest spec the generator accepts. paramSchema and example are
// spliced into it to make it invalid in different ways.
func testSpec(t *testing.T, paramSchema, example string) string {
	t.Helper()
	spec := `openapi: 3.0.3
info: {title: test, version: "1"}
servers:
  - url: "https://{domain}/api/v1"
    variables: {domain: {default: example.com}}
paths:
  /things:
    get:
      operationId: get_things
      x-resource: Thing
      parameters:
        - {name: q, in: query, schema: ` + paramSchema + `}
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {type: object, properties: {name: {type: string}}}
              example: ` + example + `
`
	path := filepath.Join(t.TempDir(), "spec.yml")
	writeFile(t, path, spec)
	return path
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// listFiles returns the files under dir with their contents, by relative path.
func listFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		files[rel] = string(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestGenerate(t *testing.T) {
	out := t.TempDir()
	g := New(out, "example.com/api/scalr", NamingConfig{})
	if err := g.Generate(testSpec(t, `{type: string}`, `{name: x}`)); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	files := listFiles(t, out)
	for _, want := range []string{"client.gen.go", "ops/thing/thing.gen.go", "client/http.gen.go"} {
		if _, ok := files[want]; !ok {
			t.Errorf("missing %s; got %d files", want, len(files))
		}
	}
}

func TestGenerateFailureLeavesOutputUntouched(t *testing.T) {
	out := t.TempDir()
	writeFile(t, filepath.Join(out, "client.gen.go"), header+"// old\n")
	writeFile(t, filepath.Join(out, "ops", "old", "old.gen.go"), header)
	before := listFiles(t, out)

	// The override names an operation the spec doesn't have: generation fails after
	// the schemas have been generated.
	naming := NamingConfig{Operations: map[string]OperationNaming{"get_gone": {Name: "Gone"}}}
	g := New(out, "example.com/api/scalr", naming)
	err := g.Generate(testSpec(t, `{type: string}`, `{name: x}`))
	if err == nil || !strings.Contains(err.Error(), "get_gone") {
		t.Fatalf("Generate error = %v, want one about get_gone", err)
	}

	after := listFiles(t, out)
	if len(after) != len(before) {
		t.Fatalf("output changed: had %d files, has %d", len(before), len(after))
	}
	for path, content := range before {
		if after[path] != content {
			t.Errorf("%s changed", path)
		}
	}
}

func TestGenerateValidatesSpec(t *testing.T) {
	t.Run("invalid default", func(t *testing.T) {
		g := New(t.TempDir(), "example.com/api/scalr", NamingConfig{})
		err := g.Generate(testSpec(t, `{type: string, enum: [a, b], default: c}`, `{name: x}`))
		if err == nil || !strings.Contains(err.Error(), "invalid spec") {
			t.Fatalf("Generate error = %v, want an invalid spec error", err)
		}
	})
	t.Run("examples are not validated", func(t *testing.T) {
		g := New(t.TempDir(), "example.com/api/scalr", NamingConfig{})
		if err := g.Generate(testSpec(t, `{type: string}`, `{name: 42}`)); err != nil {
			t.Fatalf("Generate: %v", err)
		}
	})
}

func TestWriteOutput(t *testing.T) {
	out := t.TempDir()
	handWritten := "package p\n\n// Hand-written, not ours.\n"
	writeFile(t, filepath.Join(out, "custom.gen.go"), handWritten)
	writeFile(t, filepath.Join(out, "notes.txt"), "notes")
	writeFile(t, filepath.Join(out, "same.gen.go"), header)
	writeFile(t, filepath.Join(out, "changed.gen.go"), header+"// old\n")
	writeFile(t, filepath.Join(out, "ops", "gone", "gone.gen.go"), header)
	writeFile(t, filepath.Join(out, "kept", "keep.txt"), "keep")

	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(out, "same.gen.go"), past, past); err != nil {
		t.Fatal(err)
	}

	g := New(out, "example.com/api/scalr", NamingConfig{})
	for path, content := range map[string]string{
		"same.gen.go":        header,
		"changed.gen.go":     header + "// new\n",
		"ops/new/new.gen.go": header,
		"kept/kept.gen.go":   header,
	} {
		if err := g.emit(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.writeOutput(); err != nil {
		t.Fatalf("writeOutput: %v", err)
	}

	want := map[string]string{
		"custom.gen.go":      handWritten,
		"notes.txt":          "notes",
		"same.gen.go":        header,
		"changed.gen.go":     header + "// new\n",
		"ops/new/new.gen.go": header,
		"kept/keep.txt":      "keep",
		"kept/kept.gen.go":   header,
	}
	got := listFiles(t, out)
	for path, content := range want {
		if got[path] != content {
			t.Errorf("%s = %q, want %q", path, got[path], content)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("unexpected file %s", path)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "ops", "gone")); !os.IsNotExist(err) {
		t.Errorf("empty directory ops/gone was not removed (stat error: %v)", err)
	}
	if info, err := os.Stat(filepath.Join(out, "same.gen.go")); err != nil || !info.ModTime().Equal(past) {
		t.Errorf("unchanged same.gen.go was rewritten")
	}
}

func TestEmitRejectsBadFiles(t *testing.T) {
	g := New(t.TempDir(), "example.com/api/scalr", NamingConfig{})
	if err := g.emit("a.gen.go", []byte(header)); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct{ path, content string }{
		"twice":     {"./a.gen.go", header},
		"no header": {"b.gen.go", "package p\n"},
		"no suffix": {"c.go", header},
	} {
		if err := g.emit(tt.path, []byte(tt.content)); err == nil {
			t.Errorf("%s: emit accepted %s", name, tt.path)
		}
	}
}
