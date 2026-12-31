package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

// Lines are one-based. Zero means the literal was absent from that layer.
type hit struct {
	Path       string `json:"path"`
	Lines      [3]int `json:"lines"`
	Attachment bool   `json:"attachment,omitempty"`
}
type scope struct {
	Name      string `json:"name"`
	Root      string `json:"root"`
	OID       string `json:"oid"`
	Locked    bool   `json:"locked,omitempty"`
	Stash     bool   `json:"stash,omitempty"`
	Problem   string `json:"problem,omitempty"`
	Hits      []hit  `json:"hits"`
	revisions [3]string
	extra     string
}
type result struct {
	Query   string  `json:"query"`
	Fold    bool    `json:"ignoreCase"`
	Tracked bool    `json:"trackedOnly"`
	Path    string  `json:"path,omitempty"`
	Scopes  []scope `json:"scopes"`
}

func worktrees(raw string) ([]scope, error) {
	var all []scope
	for _, rec := range strings.Split(strings.TrimSuffix(raw, "\x00\x00"), "\x00\x00") {
		var s scope
		bare := false
		for _, line := range strings.Split(rec, "\x00") {
			k, v, _ := strings.Cut(line, " ")
			switch k {
			case "worktree":
				s.Root = filepath.FromSlash(v)
			case "branch":
				s.Name = strings.TrimPrefix(v, "refs/heads/")
			case "HEAD":
				s.OID = v
			case "detached":
				s.Name = "(detached)"
			case "bare":
				bare = true
			case "locked":
				s.Locked = true
			case "prunable":
				s.Problem = "stale worktree registration"
			}
		}
		if bare {
			continue
		}
		if !utf8.ValidString(rec) || s.Root == "" || s.Name == "" || s.OID == "" {
			return nil, errors.New("cannot parse worktree list (expected UTF-8 Git porcelain -z)")
		}
		if strings.Trim(s.OID, "0") == "" {
			s.OID = ""
		}
		s.revisions = [3]string{s.OID, "index", "disk"}
		s.Hits = []hit{}
		all = append(all, s)
	}
	return all, nil
}

func stashes(raw string) ([]scope, error) {
	var all []scope
	if raw == "" {
		return all, nil
	}
	for i, line := range strings.Split(raw, "\n") {
		refs := strings.Fields(line)
		if len(refs) != 3 && len(refs) != 4 {
			return nil, errors.New("unsupported stash parent structure")
		}
		s := scope{Name: fmt.Sprintf("stash@{%d}", i), OID: refs[0], Stash: true, Hits: []hit{}}
		s.revisions = [3]string{refs[1], refs[2], refs[0]}
		if len(refs) == 4 {
			s.extra = refs[3]
		}
		all = append(all, s)
	}
	return all, nil
}

func (s *scope) search(ctx context.Context, common string, opt options) error {
	dir := s.Root
	if s.Stash {
		// Searching from a subdirectory implicitly limits Git to that subtree.
		dir = common
	} else {
		info, err := git(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-toplevel")
		if err != nil {
			return err
		}
		repo, root, ok := strings.Cut(info, "\n")
		if !ok || !sameDirectory(root, dir) || !sameDirectory(repo, common) {
			return errors.New("worktree no longer points to this repository")
		}
		unresolved, err := git(ctx, dir, "ls-files", "--unmerged", "-z")
		if err != nil {
			return err
		}
		if unresolved != "" {
			return errors.New("unresolved merge has multiple index stages")
		}
	}
	rows := map[string][3]int{}
	attachments := map[string]bool{}
	for i, ref := range s.revisions {
		if ref == "" {
			continue
		}
		add := func(path string, n int) error {
			lines := rows[path]
			if lines[i] == 0 || n < lines[i] {
				lines[i] = n
			}
			rows[path] = lines
			if len(rows) > 50000 {
				return errors.New("over 50000 matching paths in one checkout, narrow the query")
			}
			return nil
		}
		if err := grep(ctx, dir, ref, opt, add); err != nil {
			return err
		}
		// --untracked also hides tracked paths covered by a later ignore rule.
		// Union its results with a tracked-only pass and deduplicate by path.
		if ref == "disk" && !opt.tracked {
			tracked := opt
			tracked.tracked = true
			if err := grep(ctx, dir, ref, tracked, add); err != nil {
				return err
			}
		}
		if i == 2 && s.extra != "" && !opt.tracked {
			if err := grep(ctx, dir, s.extra, opt, func(path string, n int) error {
				if rows[path][2] == 0 {
					attachments[path] = true
				}
				return add(path, n)
			}); err != nil {
				return err
			}
		}
	}
	for path, lines := range rows {
		s.Hits = append(s.Hits, hit{Path: path, Lines: lines, Attachment: attachments[path]})
	}
	sort.Slice(s.Hits, func(i, j int) bool { return s.Hits[i].Path < s.Hits[j].Path })
	return nil
}

func scan(ctx context.Context, opt options) (result, error) {
	r := result{Query: opt.query, Fold: opt.fold, Tracked: opt.tracked, Path: opt.path}
	common, err := git(ctx, opt.repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return r, err
	}
	raw, err := git(ctx, opt.repo, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return r, err
	}
	r.Scopes, err = worktrees(raw)
	if err != nil {
		return r, err
	}
	if opt.stashes > 0 {
		listing, err := git(ctx, opt.repo, "stash", "list", "--format=%H %P", fmt.Sprintf("--max-count=%d", opt.stashes))
		if err != nil {
			return r, err
		}
		others, err := stashes(listing)
		if err != nil {
			return r, err
		}
		r.Scopes = append(r.Scopes, others...)
	}
	if len(r.Scopes) == 0 {
		return r, errors.New("no worktrees or selected stashes")
	}
	// Each worker owns its scope. Keep output in Git registration order.
	var group sync.WaitGroup
	jobs := make(chan *scope)
	for range min(3, len(r.Scopes)) {
		group.Go(func() {
			for s := range jobs {
				if err := s.search(ctx, common, opt); err != nil {
					s.Problem = err.Error()
				}
			}
		})
	}
	for i := range r.Scopes {
		if r.Scopes[i].Problem == "" && ctx.Err() == nil {
			jobs <- &r.Scopes[i]
		}
	}
	close(jobs)
	group.Wait()
	return r, ctx.Err()
}
