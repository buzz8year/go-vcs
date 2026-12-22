// Package repo models an on-disk go-vcs repository: the state directory, its
// well-known files, and the paths that other packages operate on. It carries
// no global state, so a *Repo can be constructed against any directory, which
// makes the whole application testable.
package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go-vcs/storage/file"
)

// Names of the repository state directory and the files it contains.
// Names of the repository state directory and the files it contains.
const (
	StateDirName = "vcs"
	CommitsDir   = "commits"
	ConfigFile   = "config.txt"
	IndexFile    = "index.txt"
	LogFile      = "log.txt"
	HEADFile     = "HEAD"
	// BlobsDir holds content-addressed staged copies (…/vcs/blobs), so an
	// "add" is preserved even if the working file changes or disappears.
	// Deprecated: replaced by ObjectsDir in the git-compatible object model.
	BlobsDir = "blobs"
	// ObjectsDir holds loose git-style objects (…/vcs/objects/ab/cdef...).
	// Each file is zlib-compressed "<type> <size>\0<content>".
	ObjectsDir = "objects"
	// PackDir holds packed-object files (…/vcs/pack) — the packfile store.
	PackDir = "pack"
	// BranchFile records the current branch name, or the sentinel DetachedBranch
	// when HEAD points at a commit checked out directly.
	BranchFile = "branch"
	// BranchesDir holds one small file per branch naming its tip commit.
	BranchesDir = "branches"
	// LogsDir holds the reflogs (logs/HEAD, logs/branches/<name>): the append-only
	// history of every ref change, which lets a commit dropped by a reset or a
	// branch deletion survive until gc's grace period passes. See
	// storage/repo/reflog.go and core/gc.
	LogsDir = "logs"
	// LockFile is created exclusively for the duration of one command.
	LockFile = "lock"

	// DefaultBranch is the branch a repository starts on, matching git.
	DefaultBranch = "master"
	// DetachedBranch is the BranchFile value when HEAD is not on a branch.
	DetachedBranch = "detached"
)

// Repo is an opened repository: its root directory plus a few well-known paths.
type Repo struct {
	Dir       string
	CommitDir string
	lockFd    *os.File // open fd to the lock file while held; nil when unlocked
	locked    bool     // true between Lock and Unlock
}

// Open returns a Repo rooted at dir and ensures its state files exist. It is
// idempotent: existing state is left untouched.
func Open(dir string) (*Repo, error) {
	root := filepath.Join(dir, StateDirName)
	commitDir := filepath.Join(root, CommitsDir)

	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	if err := os.MkdirAll(commitDir, 0o755); err != nil {
		return nil, fmt.Errorf("create commits directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(root, ObjectsDir), 0o755); err != nil {
		return nil, fmt.Errorf("create objects directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(root, PackDir), 0o755); err != nil {
		return nil, fmt.Errorf("create pack directory: %w", err)
	}
	// The reflog tree (logs/HEAD, logs/branches/<name>) is created eagerly so a
	// first tip change can append to it; AppendReflog also creates a branch's log
	// directory on demand, so this is convenience rather than correctness.
	if err := os.MkdirAll(filepath.Join(root, LogsDir, "branches"), 0o755); err != nil {
		return nil, fmt.Errorf("create reflog directory: %w", err)
	}
	for _, name := range []string{ConfigFile, IndexFile, LogFile, HEADFile} {
		if err := file.EnsureFile(filepath.Join(root, name)); err != nil {
			return nil, err
		}
	}
	return &Repo{Dir: root, CommitDir: commitDir}, nil
}

// Discover walks up from startDir looking for a directory that already contains
// a state directory, mimicking how git finds an enclosing repository. It
// returns "" when none is found.
func Discover(startDir string) string {
	dir := startDir
	for {
		if file.Exists(filepath.Join(dir, StateDirName)) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// Path returns the absolute path of a state file by name.
func (r *Repo) Path(name string) string {
	return filepath.Join(r.Dir, name)
}

// CommitPath returns the path of a file as stored inside the given commit.
func (r *Repo) CommitPath(commitID, relPath string) string {
	return filepath.Join(r.CommitDir, commitID, filepath.Clean(relPath))
}

// Root returns the repository working tree: the directory that contains the
// state directory. Tracked file paths are relative to this directory.
func (r *Repo) Root() string {
	return filepath.Dir(r.Dir)
}

// ValidateTrackedPath reports whether relPath is safe to track or restore.
// Tracked paths are stored verbatim in the index and are later used to write
// files into the working tree, so an absolute path or one that climbs above the
// repository root (for example "../.." or "/etc/passwd") would let a checkout
// write outside the repository. Such paths are rejected.
func (r *Repo) ValidateTrackedPath(relPath string) error {
	if relPath == "" {
		return fmt.Errorf("empty path")
	}
	if filepath.IsAbs(relPath) {
		return fmt.Errorf("path %q is absolute; track paths relative to the repository root", relPath)
	}
	// Control characters (including tab and newline) would corrupt the
	// line-based index, whose rows are "path<TAB>blob-address".
	for _, c := range relPath {
		if c < 0x20 || c == 0x7f {
			return fmt.Errorf("path %q contains control characters; not supported", relPath)
		}
	}
	root := r.Root()
	abs := filepath.Join(root, filepath.Clean(relPath))
	if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		return fmt.Errorf("path %q escapes the repository root", relPath)
	}
	return nil
}

// configKeys are the recognised config-file keys, in the order they are
// written to disk.
var configKeys = []string{"username", "email"}

// readConfig loads the config file as a key/value map. A missing or empty file
// yields an empty map.
func (r *Repo) readConfig() (map[string]string, error) {
	lines, err := file.ReadLines(r.Path(ConfigFile))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg := make(map[string]string, len(lines))
	for _, line := range lines {
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		cfg[key] = value
	}
	return cfg, nil
}

// setConfig stores one key in the config file, preserving the others.
func (r *Repo) setConfig(key, value string) error {
	cfg, err := r.readConfig()
	if err != nil {
		return err
	}
	cfg[key] = value
	var buf strings.Builder
	for _, k := range configKeys {
		if v, ok := cfg[k]; ok {
			buf.WriteString(k)
			buf.WriteString("=")
			buf.WriteString(v)
			buf.WriteString("\n")
		}
	}
	return file.WriteAtomic(r.Path(ConfigFile), []byte(buf.String()))
}

// GetUsername returns the configured author name, or "" when none is set.
func (r *Repo) GetUsername() (string, error) {
	cfg, err := r.readConfig()
	if err != nil {
		return "", err
	}
	return cfg["username"], nil
}

// SetUsername stores the author name, leaving any configured email intact.
func (r *Repo) SetUsername(username string) error {
	return r.setConfig("username", username)
}

// GetEmail returns the configured author email, or "" when none is set.
func (r *Repo) GetEmail() (string, error) {
	cfg, err := r.readConfig()
	if err != nil {
		return "", err
	}
	return cfg["email"], nil
}

// SetEmail stores the author email, leaving any configured name intact.
func (r *Repo) SetEmail(email string) error {
	return r.setConfig("email", email)
}

// HEAD returns the commit the repository currently points at, or "" when none
// has been recorded yet.
func (r *Repo) HEAD() (string, error) {
	lines, err := file.ReadLines(r.Path(HEADFile))
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", nil
	}
	return lines[0], nil
}

// SetHEAD records commitID as the commit the repository points at. The write is
// atomic so an interrupted commit cannot leave a half-written HEAD that breaks
// every later command.
func (r *Repo) SetHEAD(commitID string) error {
	return r.setHEAD(commitID, "update-ref")
}

// SetHEADReason is SetHEAD with an explicit reflog reason.
func (r *Repo) SetHEADReason(commitID, reason string) error {
	return r.setHEAD(commitID, reason)
}

// setHEAD is the single place HEAD is written, so every move is captured in the
// HEAD reflog exactly once.
func (r *Repo) setHEAD(commitID, reason string) error {
	old, err := r.HEAD()
	if err != nil {
		return err
	}
	if err := file.WriteAtomic(r.Path(HEADFile), []byte(commitID+"\n")); err != nil {
		return err
	}
	if old != commitID {
		if err := r.AppendReflog("HEAD", prevReflogID(old), commitID, reason); err != nil {
			return err
		}
	}
	return nil
}

// prevReflogID maps a ref's current value to the reflog old-id field, using
// ZeroID when the ref did not exist yet (an empty read).
func prevReflogID(old string) string {
	if old == "" {
		return ZeroID
	}
	return old
}

// Path returns the location of relPath inside the working tree (the directory
// containing the state directory).
func (r *Repo) workTreePath(relPath string) string {
	return filepath.Join(r.Root(), filepath.Clean(relPath))
}

// Branch returns the current branch name, or DetachedBranch when HEAD points
// at a commit checked out directly. Repositories created before branches
// existed report DefaultBranch.
func (r *Repo) Branch() (string, error) {
	lines, err := file.ReadLines(r.Path(BranchFile))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultBranch, nil
	}
	if err != nil {
		return "", err
	}
	if len(lines) == 0 || lines[0] == "" {
		return DefaultBranch, nil
	}
	return lines[0], nil
}

// SetBranch records name as the current branch (or DetachedBranch). The write
// is atomic like every other state update.
func (r *Repo) SetBranch(name string) error {
	if name != DetachedBranch {
		if err := ValidateBranchName(name); err != nil {
			return err
		}
	}
	return file.WriteAtomic(r.Path(BranchFile), []byte(name+"\n"))
}

// BranchTip returns the commit ID branch names, or "" when the branch has no
// tip yet (it does not exist, or predates branch bookkeeping).
func (r *Repo) BranchTip(branch string) (string, error) {
	if err := ValidateBranchName(branch); err != nil {
		return "", err
	}
	lines, err := file.ReadLines(filepath.Join(r.Path(BranchesDir), branch))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", nil
	}
	return lines[0], nil
}

// SetBranchTip records branch as naming commitID as its tip.
func (r *Repo) SetBranchTip(branch, commitID string) error {
	return r.setBranchTip(branch, commitID, "update-ref")
}

// SetBranchTipReason is SetBranchTip with an explicit reflog reason, so a caller
// that knows what it is doing (commit, reset, checkout -b, merge, branch create)
// records a meaningful line instead of the default.
func (r *Repo) SetBranchTipReason(branch, commitID, reason string) error {
	return r.setBranchTip(branch, commitID, reason)
}

// setBranchTip is the single place a branch tip is written, so every move is
// captured in the branch's reflog exactly once. A move to the value already held
// logs nothing, so an idempotent re-write does not fill the log.
func (r *Repo) setBranchTip(branch, commitID, reason string) error {
	if err := ValidateBranchName(branch); err != nil {
		return err
	}
	dir := r.Path(BranchesDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create branches directory: %w", err)
	}
	old, err := r.BranchTip(branch)
	if err != nil {
		return err
	}
	if err := file.WriteAtomic(filepath.Join(dir, branch), []byte(commitID+"\n")); err != nil {
		return err
	}
	if old != commitID {
		if err := r.AppendReflog("branches/"+branch, prevReflogID(old), commitID, reason); err != nil {
			return err
		}
	}
	return nil
}

// BranchNames lists the recorded branches (excluding the default branch when
// it has no tip file yet).
func (r *Repo) BranchNames() ([]string, error) {
	dirEntries, err := os.ReadDir(r.Path(BranchesDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range dirEntries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// ValidateBranchName reports a non-nil error when name cannot be used as a
// branch: it must be short, made of safe characters, and must not collide with
// the detached-HEAD sentinel.
func ValidateBranchName(name string) error {
	if name == "" || len(name) > 80 {
		return fmt.Errorf("branch name %q: must be between 1 and 80 characters", name)
	}
	if name == DetachedBranch {
		return fmt.Errorf("branch name %q is reserved", name)
	}
	for _, c := range name {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !ok {
			return fmt.Errorf("branch name %q contains unsupported character %q", name, c)
		}
	}
	if name == "." || name == ".." {
		return fmt.Errorf("branch name %q is reserved", name)
	}
	return nil
}

// lockDirs sets every directory under (and including) r.Dir to mode 0o555 so
// no process other than the lock holder can create or remove entries in the
// state tree.
func (r *Repo) lockDirs() error {
	return filepath.WalkDir(r.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0o555)
		}
		return nil
	})
}

// unlockDirs restores every directory under (and including) r.Dir to mode
// 0o755, returning write permission.
func (r *Repo) unlockDirs() {
	filepath.WalkDir(r.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // best-effort
		}
		if d.IsDir() {
			os.Chmod(path, 0o755)
		}
		return nil
	})
}

// Lock acquires the repository's mandatory lock, waiting up to timeout for it
// to become free. It uses flock(LOCK_EX) on the lock file, which the kernel
// enforces: no other process can hold the same lock simultaneously. While the
// lock is held, every directory in the state tree is set to mode 0o555
// (read-only), so external processes cannot create or remove entries inside
// them. Unlock must follow a successful Lock.
func (r *Repo) Lock(timeout time.Duration) error {
	if r.locked {
		return errors.New("repository lock already held by this handle")
	}
	path := r.Path(LockFile)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("open lock file: %w", err)
	}
	deadline := time.Now().Add(timeout)
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		}
		if time.Now().After(deadline) {
			f.Close()
			return fmt.Errorf("another go-vcs operation is in progress (cannot acquire %s)", path)
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.lockFd = f
	r.locked = true
	if err := r.lockDirs(); err != nil {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		r.lockFd = nil
		r.locked = false
		return fmt.Errorf("lock: %w", err)
	}
	return nil
}

// Unlock releases the mandatory lock taken by Lock: restores directory write
// permission, releases the flock, and removes the lock file. Safe to call when
// no lock is held.
func (r *Repo) Unlock() {
	if !r.locked {
		return
	}
	r.unlockDirs()
	syscall.Flock(int(r.lockFd.Fd()), syscall.LOCK_UN)
	r.lockFd.Close()
	r.lockFd = nil
	r.locked = false
	os.Remove(r.Path(LockFile))
}

// WithWritable temporarily opens write permission on the state directory tree
// so that fn can create or remove files inside it, then restores the read-only
// mode. It is only meaningful while the lock is held; if no lock is held fn
// runs directly with normal permissions.
func (r *Repo) WithWritable(fn func() error) error {
	if !r.locked {
		return fn()
	}
	r.unlockDirs()
	err := fn()
	if chmodErr := r.lockDirs(); chmodErr != nil && err == nil {
		return fmt.Errorf("WithWritable: restore read-only: %w", chmodErr)
	}
	return err
}
