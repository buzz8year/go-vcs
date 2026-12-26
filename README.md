# go-vcs

A compact version-control system written in Go. It is a mini-git implementation: 
it stages file contents into an *index*, snapshots the index into *commits*, 
and keeps a branching, linkable history you can inspect, check out,
merge, and diff.

It is intentionally readable — content lives in plain files, ids are SHA-256
hex, and the log is one line per commit — but it has real branches, merges,
staged-content tracking, and per-process locking. The on-disk format stays
compatible with existing repositories (legacy index rows and log lines are
still read), and the code is hardened against malformed and hostile input
(see *Robustness* below).

## Install

```sh
go build -o go-vcs .
```

## Usage

```sh
go-vcs <command> [arguments]
```

Run `go-vcs` (or `go-vcs help`) to list commands. Exit codes: `0` success,
`1` runtime error, `2` usage error. Run commands anywhere inside a repository;
tracked paths are relative to the repository root.

### Quick start

```sh
go-vcs init                     # create a repository in the current directory
go-vcs config "Jane Doe"        # set the committing user
go-vcs add src/main.go          # stage a file's current content
go-vcs commit -m "initial"      # snapshot the staged index
go-vcs log                      # show history, newest first
go-vcs branch feature           # create a branch at the current commit
go-vcs checkout feature         # switch to it (restores its tree)
go-vcs checkout -b topic        # create and switch in one step
go-vcs merge feature            # bring another branch into this one
go-vcs diff                     # staged changes vs the current commit
go-vcs checkout 1c8a53…         # switch straight to a commit (detached HEAD)
go-vcs revert [-m <parent-number>] <commit>   # undo a commit (or a merge's mainline)
go-vcs reset --hard <commit>    # move the branch back, discarding later changes
```

### Commands

| Command    | Description                                              |
|------------|----------------------------------------------------------|
| `init`     | Create a repository in the current directory.            |
| `config`   | Get and set the username.                                |
| `add`      | Stage file content into the index; a missing working file stages a deletion. |
| `untrack`  | Stop tracking a file (the file stays on disk).           |
| `commit`   | Snapshot the staged index; refuses when nothing changed. |
| `status`   | Show branch, HEAD, staged changes, and unstaged changes. |
| `diff`     | Print line diffs: staged vs base, or working vs staged (`--worktree`). |
| `log`      | Show commit history by following parent links.           |
| `checkout` | Switch to a branch or commit (`-b` creates a branch); refuses to discard local work. |
| `branch`   | List, create, and delete branches.                       |
| `merge`    | Three-way merge of a branch or commit, with conflict markers; fast-forward when possible. |
| `reset`    | Undo commits by moving the branch back (`--soft`/`--mixed`/`--hard`). |
| `revert`    | Undo a commit by replaying its inverse as a new commit; `-m <n>` picks the mainline parent when reverting a merge. |
| `reflog`   | Show the history of ref changes (newest-first, `ref@{n}`), to recover a dropped commit. |
| `gc`        | Reclaim commits and objects no branch, HEAD, index, or recent reflog entry can reach (`--grace <days>`, default 90; `--dry-run` to preview). |

## How it works

Repository state lives in a `vcs/` directory. Like git, `go-vcs` discovers an
enclosing repository by walking up from the current directory; if none is found
it creates one in the current directory.

```
vcs/
├── config.txt      # username=<name>
├── log.txt                 # append-only history, one line per commit (gc trims it)
├── log.txt         # one commit per line
├── HEAD            # the commit the repository currently points at
├── branch          # the current branch name, or "detached"
├── lock                    # advisory operation lock (gc'd, never read)
├── objects/
│   └── <2-hex>/<38-hex>    # content-addressed loose commit/tree/blob objects
├── pack/
│   ├── pack-<hex>.pack     # packed, zlib-compressed objects (gc rewrites them)
│   └── pack-<hex>.idx      # pack index (offsets + sorted ids)
├── blobs/
│   └── <commit-id>/        # the full file contents a commit showed
├── branches/
│   ├── main                # tip commit id per branch
│   └── ...
└── commits/
    ├── <commit-id>/        # meta.txt + parents.txt + files.txt
    └── ...
```

### Staged content

`add` copies the file's bytes into `vcs/blobs/<sha256>` and records the hash
in `vcs/index.txt` (`path<TAB>hash` per line). This is what fixes the classic
mini-git pitfalls: editing a tracked file after staging no longer changes what
the next commit captures, and deleting it stages a deletion that the next
commit records by dropping it. `commit` builds its snapshot from the staged
blobs, never from the working files. Legacy index rows without a hash are
still readable; for them the working file is the staged content, as before.

### Commits and history

A commit line looks like:

```
commit <id> Parent: <id> [Parent: <id>] Author: <name> Message: <text>
```

`Parent:` is omitted for a root commit and appears twice on merge commits.
The reader also accepts older legacy log lines (no `Parent:`/`Message:`
tokens), so existing repositories keep working. Commit ids are
content-addressed: a SHA-256 over the staged blob hashes, the parents, the
author, the message, and the commit time. `log` walks the parent chain from
HEAD, so history follows branches instead of listing the raw log file.

### Branches, checkout, merge

A branch is a one-line file naming its tip commit; `HEAD` plus the `branch`
file say where you are. `checkout` refuses to switch while staged or working
changes would be lost, then restores the target commit's tree exactly —
writing its files, staging their blobs, and removing files the target does
not have. Checking out a branch moves that branch's tip forward with new
commits; checking out a raw commit id detaches HEAD.

`merge` finds the two branches' common ancestor and merges line by line:
changes made on only one side are taken, identical changes collapse, and
edits made on different lines combine cleanly. Only the lines both sides
changed differently are wrapped in `<<<<<<<` / `=======` / `>>>>>>>`
conflict markers naming the branch on each side. A clean merge is committed
automatically with two parents; a conflicted merge leaves the marked files in
the working tree so you can resolve and `commit`. A file falls back to a
whole-file conflict when the branches share no ancestor for it (an add/add)
or one side deleted it, since there is no base to align the lines against.
Moving straight ahead to a descendant branch is a fast-forward, not a commit.

### Undo: reset and revert

`reset` undoes commits by moving the current branch (or detached HEAD) back to
an earlier commit. Like git, three modes control what happens to the staged
index and the working files: `--soft` moves the pointer only (the undone
changes stay staged), `--mixed` (the default) also rebuilds the index to the
target commit (the undone changes reappear as unstaged edits), and `--hard`
also resets the working files to the target (discarding local changes). The
undone commits are not deleted — they stay in `log.txt` and are reachable by
id — so a reset is itself reversible by pointing the branch back.

`revert` undoes a specific commit by writing a **new** commit that applies its
inverse, leaving history append-only. This is the safe way to undo a commit
that is already in the log: nothing moves backwards. Revert requires a clean
working tree and a checked-out branch; if a file the target commit changed has
since been edited further on HEAD, revert reports a conflict and makes no
change rather than clobbering the later work. Reverting a merge commit is
supported: `-m <parent-number>` selects which parent's history the inverse diff
is computed against (git's "mainline" semantics), undoing the changes the merge
introduced relative to that parent.

Undo is supported locally: `reset` moves a branch back and `revert`
writes an inverse commit. Reverting a merge commit is supported via
`-m <parent-number>`, which selects the parent whose history the inverse diff
is computed against.

### Garbage collection: reclaiming what nothing can reach

Because history is written append-only, removing a reference does not remove the
data it pointed at: deleting a branch, or resetting one back, leaves the commits
that only that branch could reach sitting in `log.txt` and in the object store
forever. `gc` is the one command that deletes. It computes the set of commits
reachable from the transitive parent links of **every branch tip and `HEAD`**, plus
any commit a *recent* reflog entry names (see the grace period below), expands each
reachable commit to the trees and blobs its tree lists (walking subtrees
recursively), and then drops everything no reference can reach — the dead lines from
`log.txt`, the unreachable loose objects under `objects/`, and any packfile that
holds nothing live. A commit that a `reset` or a branch deletion just dropped from
every ref is still named by the reflog, so within the grace period it is kept (and
reported as `kept by reflog`) rather than swept; past the window it becomes fair
game. The default window is 90 days, tunable with `--grace <days>` (`-G`), and
`--grace 0` ignores the reflog entirely for an immediate, unrecoverable sweep.

The index is a reachability root in its own right: content staged for a commit
that has not been made yet is reachable through `index.txt`, never through a
commit, so `gc` keeps those blobs. A `gc` that collected pending work would be a
data-loss bug, not a cleanup. Likewise `gc` never deletes a commit a branch or
`HEAD` still names, even if that commit's object cannot be read — a dangling
reference is reported and kept, never treated as garbage or fatal.

A packfile is immutable and objects inside it may be stored as deltas against
other objects in the same pack, so `gc` cannot simply delete one entry. When a
pack holds dead objects it **rebuilds** it: it reads the surviving objects out as
full, undeltified content and writes them into a fresh packfile, then removes the
old one; a pack whose every object is dead is deleted outright. `log.txt` is
rewritten atomically (`storage/file.WriteAtomic`) to keep only the reachable
commit lines, so the log and the object store stay consistent even if the process
is interrupted mid-sweep. `--dry-run` (`-n`) computes and prints the whole plan
without touching a single file, so you can preview the reclamation first;
`--verbose` (`-v`) lists the specific ids it removed.

go-vcs keeps a **reflog** (the `git reflog` model): every change to `HEAD` or a
branch tip is appended to a log under `vcs/logs/` recording the old and new ids,
the time, and a reason (`commit`, `checkout`, `branch creation`, `merge`, `reset`,
`revert`, `deleted branch`). Inspect it with `go-vcs reflog` (the `HEAD` log) or
`go-vcs reflog <branch>`; entries are shown newest-first and labelled `ref@{n}`,
so a commit you dropped is easy to spot and copy back with `go-vcs checkout <id>`
or `go-vcs branch <name> <id>`.

That reflog is what gives `gc` a **grace period**, closing the gap plain `gc` had.
Before sweeping, `gc` treats commits named by a *recent* reflog entry as roots, so
a commit dropped by a `reset` or a deleted branch is kept — and reported as
`kept by reflog` — instead of being collected the moment it becomes unreachable.
"Recent" means within the grace window, which defaults to **90 days** (matching
git's `gc.reflogExpire`); once an entry ages past it, the next `gc` reclaims the
objects it only held up. Tune or bypass the window with `--grace <days>` (`-G`):
`gc --grace 0` reclaims immediately, ignoring the reflog — the old, unrecoverable
behaviour — so keep the default unless you mean it. While the grace window protects
a commit, `gc` leaves the reflog untouched — protection is pure reachability, not
cleanup. But once `gc` collects a commit, any reflog entry naming it is dangling:
its id no longer resolves. So a hard or expired sweep **prunes** those entries,
dropping every reflog line that references a collected commit, leaving `go-vcs
reflog` a recovery surface that lists only commits that still exist. Run
`gc --dry-run` first to preview the sweep — including the entries it would prune —
without deleting or rewriting anything.


## Design

The code is split into focused, global-free packages:

- `storage/file`   — low-level filesystem primitives (existence, line files, atomic writes, hashing).
- `storage/object` — content-addressed blob store for staged file content.
- `storage/store`  — repository object storage: writing and reading loose objects.
- `storage/pack`   — packfile read/write for the compressed object store.
- `storage/repo`   — the repository model: paths, state files, branches, HEAD, the reflog, locking.
- `core/linediff`  — line-level unified diff computation and three-way line merge (`MergeLines`), pure algorithm, no repo dependencies.
- `core/*`         — the core logic, one package per verb (`add`, `commit`, `log`, `reflog`, `checkout`, `branch`, `merge`, `diff`, `status`, `config`, `init`, `reset`, `revert`, `gc`).
- `cli/cli*`       — the CLI layer, one package per command: argument parsing and user-facing output, delegating the work to the matching `core/*` package.
- `command`        — the command registry and dispatcher definitions.
- `main`           — repository discovery, per-process locking, dispatch, and exit codes.

Every command takes an explicit `*repo.Repo` and returns an `error`; nothing
mutates process-wide state, which makes the packages easy to test.

## Concurrency

`main` takes a mandatory lock (`vcs/lock`) for the duration of every command
and releases it afterwards, so two `go-vcs` processes — or a person and a
script — cannot interleave commits, branch updates, or index writes. The lock
uses `flock(LOCK_EX)`, which the kernel enforces: a second `go-vcs` command
whose repository is locked by a live process reports it and exits after a
short timeout. While the lock is held, every directory in the `vcs/` tree is
set to mode `0o555` (read-only), so even a program that does not use `go-vcs`
cannot create or remove files inside the state directory. The lock holder
writes by temporarily opening write permission via `WithWritable`. Because
`flock` is tied to the file descriptor, a crashed process's lock is released
automatically by the kernel — no stale-lock detection is needed.

## Tests

```sh
go test ./...
```

Unit tests cover the filesystem helpers (including atomic writes), the
repository model, tracked-path and branch-name validation, the blob store,
log parsing (current, merge, and legacy formats) with parent-chain history,
commit message parsing, staged-content staging and deletion, change
detection, nested-path snapshots, parent linkage, checkout validation and
dirty-tree refusal, branch create/list/delete, clean/conflict/fast-forward
merges, staged vs working diffs, and locking. An end-to-end test drives the
real command handlers through init → add → commit → log → checkout → untrack
and through a full branch/merge/conflict-resolve lifecycle. Reset/undo
coverage drives `reset` in its soft, mixed, and hard modes and `revert` on
last, older, conflicting, and dirty-tree cases. Garbage-collection coverage
drives `gc` over a deleted branch tip (its commits reclaimed from `log.txt` and
the object store once past the grace period, via `--grace 0`), keeps that same tip
when the default grace period protects it as a reflog-named commit, keeps
staged-but-uncommitted blobs via the index root, honours `--dry-run`, and repacks a
packfile that holds dead objects. The reflog is covered at the storage layer (every
`gc --grace 0` bypasses the grace and collects the dropped commit, and gc then
prunes the reflog entries that named it so no dangling id is left behind — covered
in `core/gc` — and through `go-vcs reflog` / `core/reflog` (newest-first display,
`ref@{n}` numbering, and resolving an entry to the id to recover).

## Limitations

- `gc` is destructive and permanent once its grace window passes. The reflog grace
  only defers collection: past the default 90-day window, or with `gc --grace 0`, a
  sweep reclaims unreachable commits, objects, log lines, and packfiles with no
  recovery path. A collected commit is gone for good. Preview with `gc --dry-run`
  before sweeping.

- Merging is line-level, not hunk-aware: two branches editing different lines
  of the same file merge cleanly, and only the lines both sides changed
  differently conflict. But a side's change that overlaps the other's changed
  lines (e.g. both edit the same line, or one deletes a line the other edits)
  still conflicts, and moves/reorders of lines are not detected. Files with no
  common ancestor (an add/add) or that one side deleted fall back to a
  whole-file conflict.

- Ancestry follows first parents, so the common-ancestor search is exact for
  simple histories but can pick the newest shared commit on deeply
  criss-cross merges instead of the true merge base.

- There is no remote interaction (no push/pull/fetch), no rebase, and no
  stash. 

- Untracked files are invisible: `status` reports only tracked paths, so new
  files must be `add`ed by name.


## Robustness

The code is hardened against malformed and hostile input:

- **Path confinement.** `add` rejects absolute paths, paths that climb above
  the repository root (e.g. `../x`), and control characters, and normalises
  tracked paths so `./a.txt` and `a.txt` are the same entry. `commit`,
  `checkout`, and `merge` re-validate every path before touching the working
  tree, so a hand-edited index or snapshot cannot make a command write outside
  the repository.
- **Mandatory locking.** `Lock` uses `flock(LOCK_EX)`, which the kernel
  enforces, and sets every directory in the `vcs/` tree to mode `0o555` so
  even a non-`go-vcs` process cannot create or remove files inside the state
  directory while the lock is held. A crashed holder's lock is released
  automatically by the kernel (the fd is closed on exit).
- **IDs and n
  40- or 64-character lowercase hex before they are interpolated into
  filesystem paths; branch names are restricted to safe characters and may
  not use the reserved name `detached`.
- **Input sanitisation.** Commit messages and usernames may not contain
  newlines (each is stored on a single line), and blank commit messages are
  rejected.
  rather than silently guessing a parent commit. Likewise, `checkout` refuses a
  dirty working tree instead of silently overwriting your edits.
- `gc` is conservative by construction: it only ever deletes what no branch, HEAD,
  or staged index entry can reach, it keeps a dangling reference's commit even when
  that object can't be read, and it rewrites `log.txt` atomically — so an
  interrupted sweep leaves a consistent repository rather than half a history.
  written files are updated atomically (temp file + rename), so an interrupted
  command cannot leave a half-written state file that breaks every later
  command.
- **Destructive-operation guards.** `checkout` and `merge` refuse to run while
  staged or working changes would be lost; `commit` refuses when the index
  matches the base commit; conflicted merges never commit automatically.

These guards are covered by tests across the `storage/*`, `core/*`, and
`cli/cli*` packages and the `command` end-to-end suite.


## Features

Object store (object/) — already present and now fully wired in:
• Commits are now tree <sha> + parent <sha>… + author/committer + message objects, stored as loose objects with zlib compression (object.Write → type size\0content, deflated).
• Files live in a tree/blob Merkle DAG: vcs/objects/<2-hex>/<38-hex> git-style fanout, not vcs/commits/<id>/<path> full copies.
• object.BuildTreeFromPaths builds nested trees (directories are trees, leaves are blobs); LookupFile/ListFiles walk the DAG.
• Commit ids are the full 40-hex SHA-1 content hash (object.Hash, Commit.ID()), not a truncated SHA-256. Parent ids are recorded, so the commit graph is real.
Commands rewritten to read through the DAG instead of the full-copy layout:
• commit/ — builds tree from the index, stores commit object, updates refs/HEAD; cumulative trees so unchanged files carry forward; no-op commit returns the existing id instead of erroring.
• merge/, reset/, revert/, checkout/, log/ — all read commit/tree/blob content via object.ReadCommit/object.Read (+ commit.SnapshotFiles/FileContent), and resolve abbreviated ids by walking the log, not by scanning vcs/commits/. log gained All().
Verified
• go build ./..., go vet ./..., gofmt — clean.
• go test ./... and go test -race — all 15 packages pass, including the e2e lifecycle tests.
• Live smoke test with the built binary: init → config → add → commit (2 files) → modify → commit → branch → checkout → merge (fast-forward) → revert → reset --hard → diff. Storage confirmed: 10 loose objects, vcs/commits/ empty (no full copies).
• `branch -d` removes the branch ref; `gc` is what prunes the commits and objects it orphaned (see Garbage collection).

Garbage collection (gc/) — the append-only writer's counterpart:
• `gc` walks every commit reachable from any branch tip, `HEAD`, and the staged blobs in `index.txt`, then deletes the unreachable ones: dead lines from `log.txt`, unreachable loose objects under `objects/`, and dead objects inside packfiles (by rebuilding the pack from only the live objects, or dropping a wholly-dead pack).
• The index is a reachability root, so staged-but-uncommitted content is never collected; a commit named by a ref is kept even if its object can't be read (dangling refs reported, not fatal).
• `--dry-run`/`-n` previews the plan (including the reflog entries a sweep would prune) without touching files; `--verbose`/`-v` lists the ids removed. `log.txt` is rewritten atomically.
• A commit named by a reflog entry younger than the grace period (default `DefaultGrace`; `--grace 0` bypasses it) is treated as reachable, so a `reset`/branch-deletion drop stays recoverable while the window holds — and gc never prunes during it. Once gc collects a commit it prunes every reflog entry naming it, so `go-vcs reflog` lists only ids that still resolve.
• `core/gc` holds the reachability walk and sweeps; `cli/cligc` parses flags and prints the report; wired into `command/`. Tests cover deleted-branch reclaim, index-rooted staged blobs, `--dry-run`, pack repacking, and reflog pruning of collected commits (and that the grace window leaves the reflog intact).