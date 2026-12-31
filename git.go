package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"
)

// All children run against a directory from worktree list. Don't let an
// exported index, hook or Git directory silently redirect another checkout.
func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	flags := []string{"--no-pager", "--no-optional-locks", "--literal-pathspecs", "-c", "core.fsmonitor=false", "-c", "submodule.recurse=false", "-c", "log.showSignature=false"}
	c := exec.CommandContext(ctx, "git", append(flags, args...)...)
	c.Dir = dir
	for _, v := range c.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(key) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_PREFIX", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_NO_LAZY_FETCH", "GIT_TERMINAL_PROMPT", "GIT_PAGER", "GIT_EXTERNAL_DIFF", "GIT_ALLOW_PROTOCOL", "LC_ALL":
			continue
		}
		c.Env = append(c.Env, v)
	}
	c.Env = append(c.Env, "LC_ALL=C", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=")
	return c
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := command(ctx, dir, args...)
	var diag bytes.Buffer
	cmd.Stderr = &diag
	out, err := cmd.Output()
	if err != nil || diag.Len() > 0 {
		return "", failure(args[0], &diag, err)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func failure(op string, diag *bytes.Buffer, err error) error {
	if diag.Len() > 0 {
		return fmt.Errorf("git %s: %s", op, strings.TrimSpace(diag.String()))
	}
	return fmt.Errorf("git %s: %w", op, err)
}

func sameDirectory(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && x.IsDir() && os.SameFile(x, y)
}

// Parse filename NUL line-number NUL content LF. Never retain the matching
// source line. Discard it in bounded chunks even for generated one-line files.
func parseHits(src io.Reader, prefix string, add func(string, int) error) error {
	r := bufio.NewReader(src)
	for {
		name, err := r.ReadString(0)
		if err == io.EOF && name == "" {
			return nil
		}
		if err != nil || !strings.HasPrefix(name, prefix) || len(name) <= len(prefix)+1 || !utf8.ValidString(name) {
			return errors.New("invalid git grep path or non-UTF-8 filename")
		}
		line, err := r.ReadString(0)
		if err != nil {
			return errors.New("missing git grep line number")
		}
		n, err := strconv.Atoi(line[:len(line)-1])
		if err != nil || n < 1 {
			return errors.New("invalid git grep line number")
		}
		for {
			_, err = r.ReadSlice('\n')
			if err == bufio.ErrBufferFull {
				continue
			}
			if err != nil {
				return errors.New("incomplete git grep output")
			}
			break
		}
		if err = add(name[len(prefix):len(name)-1], n); err != nil {
			return err
		}
	}
}

func grep(ctx context.Context, dir, rev string, opt options, add func(string, int) error) error {
	args := []string{"grep", "-I", "-n", "-H", "-z", "-F", "-m", "1", "--threads=2", "--no-column", "--no-heading", "--no-break", "--no-color", "--no-textconv", "--no-recurse-submodules", "--full-name"}
	if opt.fold {
		args = append(args, "-i")
	}
	prefix := ""
	switch rev {
	case "index":
		args = append(args, "--cached")
	case "disk":
		if !opt.tracked {
			args = append(args, "--untracked")
		}
	default:
		prefix = rev + ":"
	}
	args = append(args, "-f", "-")
	if prefix != "" {
		args = append(args, rev)
	}
	args = append(args, "--")
	if opt.path != "" {
		args = append(args, opt.path)
	}
	c := command(ctx, dir, args...)
	c.Stdin = strings.NewReader(opt.query + "\n")
	var diag bytes.Buffer
	c.Stderr = &diag
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err = c.Start(); err != nil {
		return err
	}
	parseErr := parseHits(out, prefix, add)
	if parseErr != nil {
		out.Close()
	}
	err = c.Wait()
	if parseErr != nil {
		return parseErr
	}
	// Exit 1 is a normal empty result. A warning can mean unreadable files.
	var ex *exec.ExitError
	if diag.Len() != 0 || (err != nil && !(errors.As(err, &ex) && ex.ExitCode() == 1)) {
		return failure("grep", &diag, err)
	}
	return nil
}
