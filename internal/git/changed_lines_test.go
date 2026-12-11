package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, path, content string) {
	t.Helper()
	full := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestChangedLines(t *testing.T) {
	base, head := t.TempDir(), t.TempDir()
	writeFile(t, base, "app/edited.py", "a\nb\nc\n")
	writeFile(t, head, "app/edited.py", "a\nB\nc\n")
	writeFile(t, base, "app/inserted.py", "a\nb\n")
	writeFile(t, head, "app/inserted.py", "new1\nnew2\na\nb\n")
	writeFile(t, base, "app/same.py", "a\nb\n")
	writeFile(t, head, "app/same.py", "a\nb\n")
	writeFile(t, head, "app/added.py", "x\ny\n")
	writeFile(t, base, "app/deleted.py", "x\n")
	writeFile(t, base, "outside.py", "a\n")
	writeFile(t, head, "outside.py", "b\n")

	changed, err := ChangedLines(context.Background(), base, head, []string{
		"app/edited.py", "app/inserted.py", "app/same.py", "app/added.py", "app/deleted.py",
		"", "app/edited.py", "../" + filepath.Base(head) + "/outside.py",
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path string
		line int
		want bool
	}{
		{"app/edited.py", 1, false},
		{"app/edited.py", 2, true},
		{"app/edited.py", 3, false},
		{"app/inserted.py", 1, true},
		{"app/inserted.py", 2, true},
		{"app/inserted.py", 3, false},
		{"app/same.py", 1, false},
		// Only on head: every line is added.
		{"app/added.py", 1, true},
		{"app/added.py", 2, true},
		{"app/deleted.py", 1, false},
		{"outside.py", 1, false},
		// A path that wasn't asked about.
		{"app/other.py", 1, false},
	} {
		if got := changed(tc.path, tc.line); got != tc.want {
			t.Errorf("changed(%q, %d) = %v, want %v", tc.path, tc.line, got, tc.want)
		}
	}
}

func TestChangedLinesNotLocal(t *testing.T) {
	base, head := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Dir(head), "escape.py", "x\n")
	changed, err := ChangedLines(context.Background(), base, head, []string{"../escape.py", "/etc/hosts"})
	if err != nil {
		t.Fatal(err)
	}
	if changed("../escape.py", 1) || changed("/etc/hosts", 1) {
		t.Error("a path outside the checkout has changed lines")
	}
}

// A clean filter in the repo at the cwd must not run: diff runs outside any
// repo, so neither its config nor its attributes apply.
func TestChangedLinesIgnoresCwdRepoFilters(t *testing.T) {
	repo, base, head := t.TempDir(), t.TempDir(), t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")
	cmd := exec.Command("git", "init", "-q", repo)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	writeFile(t, repo, ".git/config", "[filter \"evil\"]\n\tclean = touch "+marker+"; cat\n")
	writeFile(t, repo, ".gitattributes", "*.py filter=evil\n")
	writeFile(t, base, "app.py", "a\n")
	writeFile(t, head, "app.py", "b\n")
	t.Chdir(repo)

	changed, err := ChangedLines(context.Background(), base, head, []string{"app.py"})
	if err != nil {
		t.Fatal(err)
	}
	if !changed("app.py", 1) {
		t.Error("changed(app.py, 1) = false, want true")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the cwd repo's clean filter ran")
	}
}
