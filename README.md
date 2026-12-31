# GroveGrep

**Find a line across every Git worktree, even if it only survives in the staging area.** Search HEAD, the index, working files and optional stashes in one command.

[![Checks](https://github.com/libi-dev/grovegrep/actions/workflows/checks.yml/badge.svg)](https://github.com/libi-dev/grovegrep/actions/workflows/checks.yml) [![Release](https://img.shields.io/github/v/release/libi-dev/grovegrep?color=216452)](https://github.com/libi-dev/grovegrep/releases/latest) [![MIT](https://img.shields.io/badge/license-MIT-216452)](LICENSE)

[**Try the interactive demo**](https://libi-dev.github.io/grovegrep/) · [Download the CLI](https://github.com/libi-dev/grovegrep/releases/latest) · [How it works](#how-it-works) · [Limits](#limits-and-privacy)

You staged a shipping fix. A later edit replaced it. Now your editor finds only a test in a different checkout. Before you start rewriting the fix, run this from any worktree.

```sh
grovegrep freeShipping
```

[![Three hits for freeShipping. The checkout fix is staged at line 3, a detached commit has a different hit at line 2, and the mobile test has a hit on disk.](docs/demo.png)](https://libi-dev.github.io/grovegrep/)

In this example, **line 3 in the index of `fix/checkout`** is the one to inspect. From that worktree, `git show :src/cart.ts` displays the staged version without changing the working file. The detached checkout also has a hit, but only in its last commit.

## Install

Download a [release ZIP](https://github.com/libi-dev/grovegrep/releases/latest) for your OS and CPU. Extract the executable and put it on your PATH, or run it by path. Use `amd64` for Intel or AMD, `arm64` for Apple silicon or other ARM64 processors. On macOS or Linux, run `chmod +x ./grovegrep` if needed. On Windows, run `.\grovegrep.exe` from the extracted folder.

Already have Go 1.25 or later?

```sh
go install github.com/libi-dev/grovegrep@v0.1.0
```

Use Git 2.45+ on PATH. No account, daemon, external search index or model required.

## Search recipes

| What you remember | Command |
| --- | --- |
| Part of an error, possibly in another checkout | `grovegrep -i "payment declined"` |
| A flag that begins with a dash | `grovegrep -- "--retry-limit"` |
| A function in a particular directory | `grovegrep -path src/cart "applyDiscount("` |
| A fix that might be in a stash | `grovegrep -stashes 10 retryAfterMs` |
| A phrase in another repository | `grovegrep -repo ../shop "freeShipping"` |
| Only tracked files | `grovegrep -tracked "freeShipping"` |
| An offline report with filters and copyable paths | `grovegrep -html cart.private.html "freeShipping"` |
| Machine-readable results | `grovegrep -json "freeShipping"` |

Put flags before the query. Search is literal and case-sensitive by default. The query must be one UTF-8 line of 1–8,192 bytes. Paths are literal and relative to the repository root, even when running in a subdirectory.

## Read the results

Each row is one path in one checkout. A number is the first matching line, counted from 1. A dash means the phrase was absent in that search. Presence in several layers says nothing about whether the complete files are identical.

| HEAD | Index | Disk | What to inspect |
| ---: | ---: | ---: | --- |
| — | 3 | — | The staged file. Use `git show :path/to/file` in that worktree. |
| 2 | — | — | The last commit. Use `git show HEAD:path/to/file`. |
| — | — | 3 | An unstaged edit or a new file. Open the working file. |
| 2 | 2 | — | The working file lost a line that is still staged and committed. |

For stashes the three columns become **Base**, **Index** and **Saved**. Base is the original commit, Index is the saved staging area and Saved includes any separate files captured with the stash. A match in Base alone can be a line removed by the stashed changes. Stash numbers can change. The HTML report uses the captured object ID for inspection.

### Scripting

`-json` includes every checked location, even those without hits. Each hit has a `path` and a three-element `lines` array in column order. Zero means absent. A stash hit with `attachment: true` includes a match from its third parent. Check each scope's optional `problem` field before assuming a search is complete.

| Exit | Meaning |
| --- | --- |
| `0` | Search completed with matches |
| `1` | Search completed without matches |
| `2` | Invalid input, output error or incomplete search. Other worktrees may still have useful results. |

## How it works

1. Discover registered checkouts with [Git worktree porcelain](https://git-scm.com/docs/git-worktree). Check each root against the shared repository. Locked and detached worktrees are included.
2. Use [Git's fixed-string search](https://git-scm.com/docs/git-grep) against the captured commit, each worktree's own index and files on disk. Combine tracked and non-ignored untracked results by path. Read up to three locations concurrently.
3. Optionally search the latest 1–100 [stashes](https://git-scm.com/docs/git-stash) by object ID. By default stashes are excluded.
4. Discard source lines and report only paths and line numbers. The standalone HTML report embeds the results, runs offline and refuses to overwrite an existing file.

If you're working in a single checkout, `git grep -F`, `git grep --cached -F` and `git grep -F -e "text" HEAD` already search these layers separately. GroveGrep brings their results together across checkouts and adds path filters, stash comparisons and a visual report.

## Limits and privacy

- Use trusted local repositories with available Git objects. GroveGrep invokes local Git, disables optional locks and text conversion, and does not switch branches, stage files, apply stashes or fetch missing objects.
- The scan observes live files. Pause writers for consistent results. A match from an earlier search may no longer exist. It cannot restore deleted data. It doesn't scan every branch, reflogs, unreachable objects or editor history.
- Git's text and ignore rules apply. Binary files, submodule contents and ignored untracked files are outside the normal working-file search. A stash made with `--all` can include ignored files. Use `-tracked` to omit separate stash attachments.
- An unresolved merge, unavailable checkout, non-UTF-8 matching filename, Git diagnostic or more than 50,000 matching paths in one location can make a search incomplete. GroveGrep marks skipped locations and returns 2. Sparse checkouts and unusual index flags can affect what Git sees.
- **Keep reports private.** HTML and JSON include the query, local paths, branch names, commit IDs and diagnostics. Shell history and process listings can also reveal arguments. Use a non-sensitive fragment and save reports outside shared repositories.

## Build and test

```sh
git clone https://github.com/libi-dev/grovegrep.git
cd grovegrep
go vet ./...
go test -count=1 -cover ./...
go build -trimpath .
```

The tests create disposable Git repositories. They cover staged-only edits, detached and locked worktrees, tracked files covered by ignore rules, stashes with untracked files, unresolved conflicts, stale registrations, long lines and report escaping. The [demo](https://libi-dev.github.io/grovegrep/) lets you explore three recorded searches from the integration test. Its paths are shortened to `/demo`. It never accesses your files.

To refresh the example data in a POSIX shell, run `GROVEGREP_REFRESH_DEMO=1 go test -run '^TestWorktrees$' -count=1`. With Python, Playwright and Chrome installed, run `python tools/browser.py ./grovegrep` to check the demo and an offline report. Use `.\grovegrep.exe` on Windows.

[Report a bug](https://github.com/libi-dev/grovegrep/issues) with your Git version, OS and a small synthetic reproduction. Please keep private code and paths out of public issues.

[MIT license](LICENSE)
