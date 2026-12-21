// Package linediff computes line-level differences between two byte slices and
// renders them in unified format, and performs three-way line-level merges
// (MergeLines) so the merge command can combine changes made on different
// lines instead of flagging the whole file. It backs both the "diff" command
// and merge. The algorithm is a plain longest-common-subsequence
// dynamic program: deliberately simple and readable, quadratic in the number
// of lines, which is acceptable for an educational tool working with small
// files.
package linediff

import (
	"fmt"
	"strings"
)

// contextLines is the number of unchanged lines shown around each change,
// matching git's default.
const contextLines = 3

// op is one line of the edit script: keep, delete, or insert.
type opKind byte

const (
	keep opKind = '='
	del  opKind = '-'
	add  opKind = '+'
)

type op struct {
	kind opKind
	text string
	ai   int // index in a, for keep/del
	bi   int // index in b, for keep/add
}

// Compute reduces a and b (line slices) to an edit script.
func compute(a, b []string) []op {
	n, m := len(a), len(b)
	// lcs[i][j] = length of the longest common subsequence of a[i:], b[j:].
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var ops []op
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			ops = append(ops, op{keep, a[i], i, j})
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			ops = append(ops, op{del, a[i], i, 0})
			i++
		default:
			ops = append(ops, op{add, b[j], 0, j})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, op{del, a[i], i, 0})
	}
	for ; j < m; j++ {
		ops = append(ops, op{add, b[j], 0, j})
	}
	return ops
}

// Unified renders a unified diff of contents a and b for path name. It
// returns "" when the contents are identical.
func Unified(name string, a, b []byte) string {
	if string(a) == string(b) {
		return ""
	}
	ops := compute(SplitLines(a), SplitLines(b))

	// Group changed lines (plus surrounding context) into hunks.
	type hunk struct{ start, end int } // range over ops, [start, end)
	var hunks []hunk
	for i := 0; i < len(ops); i++ {
		if ops[i].kind == keep {
			continue
		}
		start := i - contextLines
		if start < 0 {
			start = 0
		}
		end := i + 1
		for end < len(ops) && ops[end].kind != keep {
			end++
		}
		lim := end + contextLines
		if lim > len(ops) {
			lim = len(ops)
		}
		if len(hunks) > 0 && start <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = lim
		} else {
			hunks = append(hunks, hunk{start, lim})
		}
		i = end - 1
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "--- a/%s\n+++ b/%s\n", name, name)
	for _, h := range hunks {
		aCount, bCount := 0, 0
		firstA, firstB := -1, -1
		for _, o := range ops[h.start:h.end] {
			switch o.kind {
			case keep:
				aCount++
				bCount++
			case del:
				aCount++
			case add:
				bCount++
			}
			if o.kind != add && firstA < 0 {
				firstA = o.ai
			}
			if o.kind != del && firstB < 0 {
				firstB = o.bi
			}
		}
		if firstA < 0 {
			firstA = 0
		}
		if firstB < 0 {
			firstB = 0
		}
		fmt.Fprintf(&sb, "@@ -%d,%d +%d,%d @@\n", firstA+1, aCount, firstB+1, bCount)
		for _, o := range ops[h.start:h.end] {
			sb.WriteByte(byte(o.kind))
			sb.WriteString(o.text)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// SplitLines splits content into diff lines: a trailing newline does not
// create an extra empty line, and an empty input yields no lines. It is
// exported so callers (the merge command) can line-merge file contents the
// same way Unified diffs them.
func SplitLines(content []byte) []string {
	s := string(content)
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// JoinLines renders lines back into bytes, giving each line a trailing
// newline (the inverse of SplitLines for newline-terminated content).
func JoinLines(lines []string) []byte {
	var sb strings.Builder
	for _, l := range lines {
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	return []byte(sb.String())
}
