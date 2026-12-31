// GroveGrep locates a literal in the three layers of each Git worktree.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const version = "0.1.0"

//go:embed docs/index.html
var page []byte

type options struct {
	repo, query, path string
	tracked, fold     bool
	stashes           int
}

func safe(s string) string {
	quoted := strconv.Quote(s)
	if strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return quoted
	}
	return s
}

func reportJSON(r result) ([]byte, error) { return json.MarshalIndent(r, "", "  ") }
func writeReport(name string, r result) error {
	if !strings.EqualFold(filepath.Ext(name), ".html") {
		return errors.New("report must end in .html")
	}
	data, err := reportJSON(r)
	if err != nil {
		return err
	}
	// encoding/json escapes HTML-sensitive characters in script data.
	marker := []byte("/*RESULT*/null")
	if bytes.Count(page, marker) != 1 {
		return errors.New("missing report template")
	}
	output := bytes.Replace(page, marker, data, 1)
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(output)
	return errors.Join(err, f.Close())
}

func display(w io.Writer, r result) error {
	var b strings.Builder
	for _, s := range r.Scopes {
		name := safe(s.Name)
		if s.Locked {
			name += " (locked)"
		}
		if s.Problem != "" {
			fmt.Fprintf(&b, "\n%s  [unavailable]\n", name)
			continue
		}
		if len(s.Hits) == 0 {
			continue
		}
		labels := []string{"HEAD", "INDEX", "DISK"}
		where := safe(s.Root)
		if s.Stash {
			labels = []string{"BASE", "INDEX", "SAVED"}
			where = s.OID
		}
		fmt.Fprintf(&b, "\n%s  %s\n%7s %7s %7s   PATH\n", name, where, labels[0], labels[1], labels[2])
		for _, h := range s.Hits {
			for _, num := range h.Lines {
				cell := "-"
				if num != 0 {
					cell = strconv.Itoa(num)
				}
				fmt.Fprintf(&b, "%7s ", cell)
			}
			fmt.Fprintf(&b, "  %s\n", safe(h.Path))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func run(ctx context.Context, args []string, out, diag io.Writer) int {
	var opt options
	var machine, showVersion bool
	var html string
	flags := flag.NewFlagSet("grovegrep", flag.ContinueOnError)
	flags.SetOutput(diag)
	flags.StringVar(&opt.repo, "repo", ".", "start from this checkout or a subdirectory")
	flags.StringVar(&opt.path, "path", "", "limit to a literal repo-relative file or directory")
	flags.BoolVar(&opt.fold, "i", false, "ignore case (Git fixed-string search)")
	flags.BoolVar(&opt.tracked, "tracked", false, "omit untracked files and separate stash attachments")
	flags.IntVar(&opt.stashes, "stashes", 0, "also check this many recent stashes (0 to 100)")
	flags.BoolVar(&machine, "json", false, "write structured results to stdout")
	flags.StringVar(&html, "html", "", "create a new private, standalone .html report")
	flags.BoolVar(&showVersion, "version", false, "print version")
	flags.Usage = func() {
		fmt.Fprint(diag, "GroveGrep "+version+"  |  Find a line across Git worktrees\n\n  grovegrep [flags] -- \"literal text\"\n\nNumbers show the first matching line in HEAD, the index and the working file.\nA dash means no match. Use flags before the query.\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if showVersion {
		fmt.Fprintln(out, version)
		return 0
	}
	opt.query = flags.Arg(0)
	fail := func(err error) int { fmt.Fprintln(diag, "grovegrep:", safe(err.Error())); return 2 }
	if flags.NArg() != 1 || opt.query == "" || len(opt.query) > 8192 || strings.ContainsAny(opt.query, "\x00\r\n") || !utf8.ValidString(opt.query) {
		return fail(errors.New("supply one UTF-8 search string, 1 to 8192 bytes on a single line. Try -help"))
	}
	if opt.stashes < 0 || opt.stashes > 100 {
		return fail(errors.New("-stashes must be between 0 and 100"))
	}
	if opt.path != "" {
		if !filepath.IsLocal(opt.path) || !utf8.ValidString(opt.path) {
			return fail(errors.New("-path must be local to the repository"))
		}
		opt.path = filepath.ToSlash(filepath.Clean(opt.path))
	}
	r, err := scan(ctx, opt)
	if err != nil {
		return fail(err)
	}
	n, skipped := 0, 0
	for _, s := range r.Scopes {
		n += len(s.Hits)
		if s.Problem != "" {
			skipped++
			fmt.Fprintf(diag, "Skipped %s %s: %s\n", safe(s.Name), safe(s.Root), safe(s.Problem))
		}
	}
	if html != "" {
		if err := writeReport(html, r); err != nil {
			return fail(err)
		}
		fmt.Fprintf(diag, "Private report (includes query and paths): %s\n", safe(html))
	}
	if machine {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		err = enc.Encode(r)
	} else {
		err = display(out, r)
		fmt.Fprintf(diag, "Matching paths: %d   Checked: %d/%d   Skipped: %d\n", n, len(r.Scopes)-skipped, len(r.Scopes), skipped)
	}
	if err != nil {
		return fail(err)
	}
	if skipped > 0 {
		return 2
	}
	if n == 0 {
		return 1
	}
	return 0
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
