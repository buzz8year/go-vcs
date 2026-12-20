// Package log records and displays the commit history. Each commit is one
// line in vcs/log.txt of the form
//
//	commit <id> Parent: <parent-id> [Parent: <second-parent-id>] Author: <name> Message: <text>
//
// The file is append-only, so lines stay in chronological order; display
// reverses it so the newest commit comes first. The parent ids are what make
// the history a chain rather than a flat list: log follows them from the
// current commit, and merge commits record two of them.
package log

import (
	"fmt"
	"slices"
	"strings"

	"go-vcs/file"
	"go-vcs/repo"
)

// ValidID reports whether id is a well-formed commit id: exactly 40
// lowercase hex characters, the length commit ids are truncated to.
func ValidID(id string) bool {
	if len(id) != 40 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Run handles the "log" command by printing the history that starts at the
// commit HEAD points at, newest first. When HEAD is empty it prints the
// whole log file, matching the flat-history behaviour of pre-branch builds.
func Run(r *repo.Repo, args []string) error {
	head, err := r.HEAD()
	if err != nil {
		return err
	}
	if head == "" {
		return PrintAll(r)
	}
	history, err := History(r, head)
	if err != nil {
		return err
	}
	for _, e := range history {
		fmt.Printf("commit %s\n", e.CommitID)
		for _, p := range e.Parents {
			fmt.Printf("    Parent: %s\n", p)
		}
		if e.Author != "" {
			fmt.Printf("    Author: %s\n", e.Author)
		}
		fmt.Printf("    Message: %s\n\n", e.Message)
	}
	return nil
}

// Append records a commit entry with a single parent. parentID may be empty
// for the initial commit, in which case no parent field is written.
func Append(r *repo.Repo, commitID, parentID, message string) error {
	parents := []string{}
	if parentID != "" {
		parents = append(parents, parentID)
	}
	return AppendWithParents(r, commitID, parents, message)
}

// AppendWithParents records a commit entry listing every parent in order;
// merge commits pass two so the history can show where the merge came from.
func AppendWithParents(r *repo.Repo, commitID string, parents []string, message string) error {
	author, err := r.GetUsername()
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("commit ")
	b.WriteString(commitID)
	for _, p := range parents {
		if p != "" {
			b.WriteString(" Parent: ")
			b.WriteString(p)
		}
	}
	b.WriteString(" Author: ")
	b.WriteString(author)
	b.WriteString(" Message: ")
	b.WriteString(message)
	return file.AppendLine(r.Path(repo.LogFile), b.String())
}

// GetLast returns the newest log line (the last line written), or "" when
// the history is empty.
func GetLast(r *repo.Repo) (string, error) {
	lines, err := file.ReadLines(r.Path(repo.LogFile))
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", nil
	}
	return lines[len(lines)-1], nil
}

// GetAll returns every log line, newest first.
func GetAll(r *repo.Repo) ([]string, error) {
	lines, err := file.ReadLines(r.Path(repo.LogFile))
	if err != nil {
		return nil, err
	}
	slices.Reverse(lines)
	return lines, nil
}

// Entry is one parsed log line. Parents lists the recorded parent ids in
// order; a merge entry has two.
type Entry struct {
	CommitID string
	Parents  []string
	Author   string
	Message  string
}

// ParentID returns the first recorded parent, or "" for a root commit.
func (e Entry) ParentID() string {
	if len(e.Parents) == 0 {
		return ""
	}
	return e.Parents[0]
}

// Parse turns one log line into an entry.
func Parse(line string) Entry {
	var e Entry
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "commit" {
		return e
	}
	e.CommitID = fields[1]

	authorIdx, msgIdx := -1, -1
	for i, tok := range fields {
		if tok == "Author:" && authorIdx < 0 {
			authorIdx = i
		}
		if tok == "Message:" && msgIdx < 0 {
			msgIdx = i
		}
	}
	boundary := len(fields)
	if authorIdx >= 0 {
		boundary = authorIdx
	}
	if msgIdx >= 0 && msgIdx < boundary {
		boundary = msgIdx
	}
	for i := 2; i < boundary; i++ {
		if fields[i] == "Parent:" && i+1 < boundary {
			e.Parents = append(e.Parents, fields[i+1])
		}
	}
	if msgIdx >= 0 {
		if msgIdx+1 < len(fields) {
			e.Message = strings.Join(fields[msgIdx+1:], " ")
		}
	}
	if authorIdx >= 0 {
		end := len(fields)
		if msgIdx >= 0 {
			end = msgIdx
		}
		if authorIdx+1 < end {
			if msgIdx >= 0 {
				e.Author = strings.Join(fields[authorIdx+1:end], " ")
			} else {
				// Legacy line without a "Message:" token: the author is
				// one field and everything after it is the message.
				e.Author = fields[authorIdx+1]
				e.Message = strings.Join(fields[authorIdx+2:end], " ")
			}
		}
	}
	return e
}

// All returns every entry recorded in the log file, in stored order,
// regardless of whether they are reachable from HEAD.
func All(r *repo.Repo) ([]Entry, error) {
	lines, err := file.ReadLines(r.Path(repo.LogFile))
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, line := range lines {
		if line != "" {
			out = append(out, Parse(line))
		}
	}
	return out, nil
}

// Find returns the log entry recorded for commitID, if any.
func Find(r *repo.Repo, commitID string) (Entry, bool, error) {
	lines, err := file.ReadLines(r.Path(repo.LogFile))
	if err != nil {
		return Entry{}, false, err
	}
	for _, line := range lines {
		e := Parse(line)
		if e.CommitID == commitID {
			return e, true, nil
		}
	}
	return Entry{}, false, nil
}

// History walks the parent chain starting at startID, newest first,
// following the first parent of merge commits. It stops at a root commit or
// at a parent id missing from the log, and errors when startID itself is
// unknown.
func History(r *repo.Repo, startID string) ([]Entry, error) {
	var history []Entry
	seen := map[string]bool{}
	id := startID
	for id != "" && !seen[id] {
		seen[id] = true
		e, ok, err := Find(r, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			if id == startID {
				return nil, fmt.Errorf("commit %q not found in the history", id)
			}
			break
		}
		history = append(history, e)
		id = e.ParentID()
	}
	return history, nil
}

// Ancestors returns the ids on the parent chain of startID, including
// startID itself, newest first.
func Ancestors(r *repo.Repo, startID string) ([]string, error) {
	history, err := History(r, startID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(history))
	for _, e := range history {
		ids = append(ids, e.CommitID)
	}
	return ids, nil
}

// PrintAll prints every recorded commit, newest first, with the message
// indented under the commit line.
func PrintAll(r *repo.Repo) error {
	lines, err := GetAll(r)
	if err != nil {
		return err
	}
	if len(lines) == 0 {
		fmt.Println("No commits yet.")
		return nil
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}
