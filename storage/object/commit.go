// Commit object implementation. A git commit is a structured text object:
//
//	tree <hex>\n
//	parent <hex>\n   (zero or more, in newest-first order)
//	author <name> <email> <unix-ts> <tz>\n
//	committer <name> <email> <unix-ts> <tz>\n
//	\n
//	<message>\n
//
// The commit ID is the SHA-1 of the full serialized object. Because the tree
// hash covers the entire file DAG, a commit's ID cryptographically binds its
// complete content — no separate "files" directory per commit is needed.
package object

import (
	"fmt"
	"go-vcs/storage/repo"
	"strings"
	"time"
)

// Commit is a parsed commit object.
type Commit struct {
	Tree      Hash
	Parents   []Hash
	Author    Person
	Committer Person
	Message   string
}

// Person is an author/committer identity + timestamp.
type Person struct {
	Name  string
	Email string
	Time  time.Time
}

// format renders "Name <email> 1234567890 +0000"
func (p Person) format() string {
	zone := p.Time.Format("-0700")
	return fmt.Sprintf("%s <%s> %d %s", p.Name, p.Email, p.Time.Unix(), zone)
}

// parsePerson parses "Name <email> 1234567890 +0000"
func parsePerson(s string) (Person, error) {
	lt := strings.IndexByte(s, '<')
	gt := strings.IndexByte(s, '>')
	if lt < 0 || gt < 0 || gt < lt {
		return Person{}, fmt.Errorf("malformed person: %q", s)
	}
	name := strings.TrimSpace(s[:lt])
	email := s[lt+1 : gt]
	rest := strings.TrimSpace(s[gt+1:])
	parts := strings.Fields(rest)
	if len(parts) < 2 {
		return Person{}, fmt.Errorf("malformed person timestamp: %q", s)
	}
	var ts int64
	fmt.Sscanf(parts[0], "%d", &ts)
	tz := parts[1]
	loc := parseTimezone(tz)
	t := time.Unix(ts, 0).In(loc)
	return Person{Name: name, Email: email, Time: t}, nil
}

func parseTimezone(tz string) *time.Location {
	// "+0000" → offset in seconds
	sign := 1
	if strings.HasPrefix(tz, "-") {
		sign = -1
		tz = tz[1:]
	}
	var hours, minutes int
	fmt.Sscanf(tz, "%02d%02d", &hours, &minutes)
	offset := sign * (hours*3600 + minutes*60)
	return time.FixedZone(tz, offset)
}

// Serialize produces the commit content (between header NUL and end).
func (c Commit) Serialize() []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "tree %s\n", c.Tree)
	for _, p := range c.Parents {
		fmt.Fprintf(&b, "parent %s\n", p)
	}
	fmt.Fprintf(&b, "author %s\n", c.Author.format())
	fmt.Fprintf(&b, "committer %s\n", c.Committer.format())
	b.WriteString("\n")
	b.WriteString(c.Message)
	if !strings.HasSuffix(c.Message, "\n") {
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// ParseCommit parses raw commit content into a Commit struct.
func ParseCommit(content []byte) (Commit, error) {
	s := string(content)
	var c Commit
	lines := strings.Split(s, "\n")
	i := 0
	for i < len(lines) {
		line := lines[i]
		if line == "" {
			i++
			break
		}
		if strings.HasPrefix(line, "tree ") {
			h, err := ParseHash(line[5:])
			if err != nil {
				return c, fmt.Errorf("commit tree: %w", err)
			}
			c.Tree = h
		} else if strings.HasPrefix(line, "parent ") {
			h, err := ParseHash(line[7:])
			if err != nil {
				return c, fmt.Errorf("commit parent: %w", err)
			}
			c.Parents = append(c.Parents, h)
		} else if strings.HasPrefix(line, "author ") {
			p, err := parsePerson(line[7:])
			if err != nil {
				return c, err
			}
			c.Author = p
		} else if strings.HasPrefix(line, "committer ") {
			p, err := parsePerson(line[10:])
			if err != nil {
				return c, err
			}
			c.Committer = p
		}
		i++
	}
	c.Message = strings.Join(lines[i:], "\n")
	// Normalize: git stores the message body with a trailing newline; drop it
	// so the Message round-trips unchanged through Serialize/ParseCommit.
	c.Message = strings.TrimSuffix(c.Message, "\n")
	return c, nil
}

// StoreCommit writes a commit object and returns its hash.
func StoreCommit(r *repo.Repo, c Commit) (Hash, error) {
	content := c.Serialize()
	h, err := Write(r, TypeCommit, content)
	if err != nil {
		return Hash{}, err
	}
	return h, nil
}

// ReadCommit loads and parses a commit object by hash.
func ReadCommit(r *repo.Repo, h Hash) (Commit, error) {
	objType, content, err := Read(r, h)
	if err != nil {
		return Commit{}, err
	}
	if objType != TypeCommit {
		return Commit{}, fmt.Errorf("expected commit object, got %s", objType)
	}
	return ParseCommit(content)
}
