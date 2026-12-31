package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrackedIgnoreAndLiteral(t *testing.T) {
	root := repo(t)
	put(t, root, "a.txt", "-a[b].*")
	commit(t, root)
	put(t, root, ".gitignore", "*.txt\n")
	put(t, root, "b.txt", "-a[b].*")
	put(t, root, "c.md", "-a[b].*")
	put(t, root, "d.md", "-ab...\n")
	g(t, root, "config", "grep.column", "true")
	g(t, root, "config", "color.grep", "always")
	t.Setenv("GIT_INDEX_FILE", filepath.Join(root, "bogus-index"))
	for _, tracked := range []bool{true, false} {
		args := []string{"-json", "-repo", root}
		if tracked {
			args = append(args, "-tracked")
		}
		code, out, diag := execute(t, append(args, "--", "-a[b].*")...)
		var r result
		must(t, json.Unmarshal([]byte(out), &r))
		if code != 0 || len(r.Scopes) != 1 {
			t.Fatal(out, diag)
		}
		hits := r.Scopes[0].Hits
		want := 1
		if !tracked {
			want = 2
		}
		if len(hits) != want || hits[0].Lines != [3]int{1, 1, 1} || (!tracked && hits[1].Path != "c.md") {
			t.Fatal(hits)
		}
	}
}
func TestConflict(t *testing.T) {
	root := repo(t)
	put(t, root, "a", "original\n")
	commit(t, root)
	g(t, root, "switch", "-c", "topic")
	put(t, root, "a", "ours\n")
	commit(t, root)
	g(t, root, "switch", "main")
	put(t, root, "a", "theirs\n")
	commit(t, root)
	cmd := exec.Command("git", "merge", "topic")
	cmd.Dir = root
	if cmd.Run() == nil {
		t.Fatal("expected conflict")
	}
	code, _, diag := execute(t, "-repo", root, "ours")
	if code != 2 || !strings.Contains(diag, "unresolved merge") {
		t.Fatal(code, diag)
	}
}

func TestStashLimit(t *testing.T) {
	root := repo(t)
	put(t, root, "a", "start\n")
	commit(t, root)
	for _, phrase := range []string{"first", "second"} {
		put(t, root, "a", phrase+"\n")
		g(t, root, "stash", "push", "-m", phrase)
	}
	if code, _, diag := execute(t, "-repo", root, "-stashes", "1", "first"); code != 1 {
		t.Fatal(code, diag)
	}
	code, out, diag := execute(t, "-repo", root, "-stashes", "2", "first")
	if code != 0 || !strings.Contains(out, "stash@{1}") {
		t.Fatal(out, diag)
	}
	if b, err := os.ReadFile(filepath.Join(root, "a")); err != nil || string(b) != "start\n" {
		t.Fatal("working file changed")
	}
}
