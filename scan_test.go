package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func g(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, root, path, data string) {
	t.Helper()
	file := filepath.Join(root, path)
	must(t, os.MkdirAll(filepath.Dir(file), 0755))
	must(t, os.WriteFile(file, []byte(data), 0644))
}

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "empty"))
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-01T10:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-01T10:00:00Z")
	root := filepath.Join(dir, "market")
	must(t, os.Mkdir(root, 0755))
	g(t, root, "init", "-b", "main")
	g(t, root, "config", "user.name", "Example")
	g(t, root, "config", "user.email", "demo@example.invalid")
	g(t, root, "config", "core.autocrlf", "false")
	return root
}
func commit(t *testing.T, dir string) {
	t.Helper()
	g(t, dir, "add", "-A")
	g(t, dir, "commit", "-m", "fixture")
}
func fixture(t *testing.T) string {
	t.Helper()
	root := repo(t)
	put(t, root, "src/cart.ts", "// Price rules\nexport const threshold = 50\n")
	put(t, root, "src/net.ts", "// Transport\nexport const retryAfterMs = 500\n")
	put(t, root, ".gitignore", "private/\n")
	commit(t, root)
	dir := filepath.Dir(root)
	checkout := filepath.Join(dir, "checkout")
	mobile := filepath.Join(dir, "mobile app")
	lab := filepath.Join(dir, "experiment")
	g(t, root, "worktree", "add", "-b", "fix/checkout", checkout)
	g(t, root, "worktree", "add", "-b", "feat/mobile", mobile)
	g(t, root, "worktree", "add", "--detach", lab)
	g(t, root, "worktree", "lock", mobile)
	put(t, checkout, "src/cart.ts", "// Price rules\nexport const threshold = 50\nexport const freeShipping = total >= threshold\n")
	g(t, checkout, "add", "src/cart.ts")
	put(t, checkout, "src/cart.ts", "// Price rules\nexport const threshold = 55\n")
	put(t, checkout, "src/net.ts", "// Transport\nexport const timeout = 400\n")
	put(t, mobile, "tests/cart.test.ts", "// Mobile cart\n// Shipping boundary\nexpect(freeShipping).toBe(true)\n")
	put(t, mobile, "src/net.ts", "// Mobile transport\n// Tune later\nexport const retryAfterMs = 1200\n")
	put(t, lab, "src/cart.ts", "// Experiment\nexport const freeShipping = total > 50\n")
	commit(t, lab)
	put(t, lab, "src/cart.ts", "// Experiment paused\n")
	g(t, lab, "add", "src/cart.ts")
	put(t, root, "src/cart.ts", "// Loyalty\nexport const loyaltyRate = 0.07\n")
	g(t, root, "add", "src/cart.ts")
	put(t, root, "notes/loyalty.md", "# Loyalty\n\nCompare loyaltyRate with last quarter.\n")
	g(t, root, "stash", "push", "-u", "-m", "Loyalty experiment")
	put(t, root, "private/note.txt", "freeShipping\n")
	put(t, root, "binary.bin", "abc\x00freeShipping\n")
	return root
}

func execute(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, err bytes.Buffer
	code := run(context.Background(), args, &out, &err)
	return code, out.String(), err.String()
}

func TestWorktrees(t *testing.T) {
	root := fixture(t)
	before := g(t, root, "worktree", "list", "--porcelain")
	files := map[string][]byte{}
	// Every worktree has its own index. Check that all stay byte-identical.
	for _, name := range []string{"market", "mobile app", "checkout", "experiment"} {
		dir := filepath.Join(filepath.Dir(root), name)
		file := g(t, dir, "rev-parse", "--path-format=absolute", "--git-path", "index")
		b, err := os.ReadFile(file)
		must(t, err)
		files[file] = b
	}
	cases := []struct {
		q    string
		want map[string][3]int
	}{
		{"freeShipping", map[string][3]int{"fix/checkout:src/cart.ts": {0, 3, 0}, "feat/mobile:tests/cart.test.ts": {0, 0, 3}, "(detached):src/cart.ts": {2, 0, 0}}},
		{"retryAfterMs", map[string][3]int{"main:src/net.ts": {2, 2, 2}, "fix/checkout:src/net.ts": {2, 2, 0}, "feat/mobile:src/net.ts": {2, 2, 3}, "(detached):src/net.ts": {2, 2, 2}, "stash@{0}:src/net.ts": {2, 2, 2}}},
		{"loyaltyRate", map[string][3]int{"stash@{0}:src/cart.ts": {0, 2, 2}, "stash@{0}:notes/loyalty.md": {0, 0, 3}}},
	}
	var examples []result
	for _, tc := range cases {
		opt := options{repo: filepath.Join(root, "src"), query: tc.q, stashes: 1}
		r, err := scan(context.Background(), opt)
		must(t, err)
		got := map[string][3]int{}
		for i := range r.Scopes {
			s := &r.Scopes[i]
			if s.Problem != "" {
				t.Fatalf("%s: %s", s.Name, s.Problem)
			}
			if s.Name == "feat/mobile" && !s.Locked {
				t.Fatal("missed locked worktree")
			}
			for _, h := range s.Hits {
				if h.Attachment != (h.Path == "notes/loyalty.md") {
					t.Fatalf("attachment classification: %v", h)
				}
				got[s.Name+":"+h.Path] = h.Lines
			}
			if !s.Stash {
				s.Root = "/demo/" + filepath.Base(s.Root)
			}
		}
		if !reflect.DeepEqual(tc.want, got) {
			t.Fatalf("%s: got %v want %v", tc.q, got, tc.want)
		}
		examples = append(examples, r)
	}
	if os.Getenv("GROVEGREP_REFRESH_DEMO") == "1" {
		js, err := json.Marshal(examples)
		must(t, err)
		must(t, os.WriteFile("docs/examples.json", append(js, '\n'), 0644))
	}
	code, out, errout := execute(t, "-repo", root, "-i", "-tracked", "-path", "src/cart.ts", "-json", "FREESHIPPING")
	if code != 0 || errout != "" || strings.Contains(out, "export const freeShipping") {
		t.Fatal(code, out, errout)
	}
	// Inspect repository-relative paths. On macOS the root itself can start
	// with /private/var, independent of the ignored private/ directory.
	var filtered result
	must(t, json.Unmarshal([]byte(out), &filtered))
	got := map[string][3]int{}
	for _, s := range filtered.Scopes {
		for _, h := range s.Hits {
			got[s.Name+":"+h.Path] = h.Lines
		}
	}
	want := map[string][3]int{
		"fix/checkout:src/cart.ts": {0, 3, 0},
		"(detached):src/cart.ts":   {2, 0, 0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filtered matches: got %v want %v", got, want)
	}
	if before != g(t, root, "worktree", "list", "--porcelain") {
		t.Fatal("changed worktree registration")
	}
	for f, b := range files {
		after, err := os.ReadFile(f)
		must(t, err)
		if !bytes.Equal(b, after) {
			t.Fatal("index changed", f)
		}
	}
}

func TestUnbornAndReport(t *testing.T) {
	root := repo(t)
	term := "</script><b>&"
	put(t, root, "café [draft].txt", "FIRST\n"+term+"\n"+term+"\nno source in output")
	g(t, root, "add", ".")
	report := filepath.Join(filepath.Dir(root), "private.html")
	code, out, diag := execute(t, "-repo", root, "-html", report, "-path", "café [draft].txt", term)
	if code != 0 || !strings.Contains(out, "café [draft].txt") || strings.Contains(out, "FIRST") {
		t.Fatal(code, out, diag)
	}
	data, err := os.ReadFile(report)
	must(t, err)
	if bytes.Contains(data, []byte(term)) || bytes.Contains(data, []byte("no source in output")) || !bytes.Contains(data, []byte(`\u003c/script\u003e`)) {
		t.Fatal("unsafe report")
	}
	if c, _, _ := execute(t, "-repo", root, "-html", report, "FIRST"); c != 2 {
		t.Fatal("overwrote existing report")
	}
	if c, _, _ := execute(t, "-repo", root, "--", "-missing"); c != 1 {
		t.Fatal(c)
	}
	for _, a := range [][]string{{""}, {"-path", "../outside", "X"}, {"\n"}, {"-stashes", "101", "Q"}} {
		if c, _, _ := execute(t, a...); c != 2 {
			t.Fatal(a)
		}
	}
}
func TestUnavailable(t *testing.T) {
	root := repo(t)
	put(t, root, "file", "hello")
	commit(t, root)
	other := filepath.Join(filepath.Dir(root), "away")
	g(t, root, "worktree", "add", "--detach", other)
	must(t, os.Rename(other, other+"-moved"))
	code, out, diag := execute(t, "-repo", root, "hello")
	if code != 2 || !strings.Contains(out, "file") || !strings.Contains(diag, "Skipped") {
		t.Fatal(code, out, diag)
	}
}

func TestStream(t *testing.T) {
	name := "line\nwith:colon\tand spaces"
	record := fmt.Sprintf("HEAD:%s\x0032\x00%s\n", name, strings.Repeat("A", 3<<20))
	n := 0
	must(t, parseHits(strings.NewReader(record), "HEAD:", func(path string, line int) error {
		n++
		if path != name || line != 32 || strings.Contains(safe(path), "\n") {
			t.Fatal(path, line)
		}
		return nil
	}))
	if n != 1 {
		t.Fatal(n)
	}
	for _, bad := range []string{"no terminator", "f\x00x\x00bad\n", "f\x001\x00unfinished"} {
		if parseHits(strings.NewReader(bad), "", nil) == nil {
			t.Fatal("expected parse failure")
		}
	}
}
