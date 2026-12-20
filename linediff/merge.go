package linediff

// This file implements a three-way, line-level merge on top of the same LCS
// edit script that powers Unified. Given a common ancestor (base) and the two
// diverged sides (ours, theirs), it combines changes made on different lines
// cleanly and only reports a conflict where both sides genuinely changed the
// same span differently — the behaviour git and diff3 use. It backs the merge
// command's automatic resolution.

// Region is one output block of a three-way line merge (see MergeLines).
// A non-conflicting region carries resolved Lines; a conflicting one carries
// the Ours and Theirs line runs for that span, ready for the caller to wrap in
// conflict markers.
type Region struct {
	Conflict bool
	Lines    []string // resolved content when Conflict is false
	Ours     []string // ours-side content when Conflict is true
	Theirs   []string // theirs-side content when Conflict is true
}

// sideEdit records that a side replaced base[start:end] with lines. A pure
// insertion has end == start; a deletion has nil lines.
type sideEdit struct {
	start, end int
	lines      []string
}

// MergeLines performs a three-way line merge of ours and theirs against base.
// base may be empty (an added file with no ancestor); in that case any
// difference between the two sides is reported as a single conflict region,
// since there is nothing to align the changes against.
func MergeLines(base, ours, theirs []string) []Region {
	if len(base) == 0 {
		if equal(ours, theirs) {
			return []Region{{Lines: ours}}
		}
		return []Region{{Conflict: true, Ours: ours, Theirs: theirs}}
	}

	oe := editsFrom(base, ours)
	te := editsFrom(base, theirs)

	var regions []Region
	pos := 0 // base lines already emitted
	op, tp := 0, 0

	// emitCommon copies base[pos:upto] — lines neither side changed — as a
	// resolved region.
	emitCommon := func(upto int) {
		if upto > pos {
			regions = append(regions, Region{Lines: base[pos:upto]})
			pos = upto
		}
	}

	for op < len(oe) || tp < len(te) {
		// The next span touched by either side.
		rs := len(base)
		if op < len(oe) && oe[op].start < rs {
			rs = oe[op].start
		}
		if tp < len(te) && te[tp].start < rs {
			rs = te[tp].start
		}
		emitCommon(rs)

		// Gather every edit from both sides that overlaps the growing span
		// [rs, re). An edit belongs if it starts at rs (the seed) or strictly
		// inside the span; an edit starting exactly at re is adjacent — it
		// touches different base lines and is merged as its own region.
		oldOp, oldTp := op, tp
		re := rs
		for {
			grew := false
			for op < len(oe) && (oe[op].start == rs || oe[op].start < re) {
				if oe[op].end > re {
					re = oe[op].end
					grew = true
				}
				op++
			}
			for tp < len(te) && (te[tp].start == rs || te[tp].start < re) {
				if te[tp].end > re {
					re = te[tp].end
					grew = true
				}
				tp++
			}
			if !grew {
				break
			}
		}

		oEdits := oe[oldOp:op]
		tEdits := te[oldTp:tp]
		oursContent := contentFor(base, oEdits, rs, re)
		theirsContent := contentFor(base, tEdits, rs, re)

		switch {
		case len(oEdits) == 0:
			// Only theirs changed this span.
			regions = append(regions, Region{Lines: theirsContent})
		case len(tEdits) == 0:
			// Only ours changed this span.
			regions = append(regions, Region{Lines: oursContent})
		case equal(oursContent, theirsContent):
			// Both changed it identically — take the change once.
			regions = append(regions, Region{Lines: oursContent})
		default:
			regions = append(regions, Region{Conflict: true, Ours: oursContent, Theirs: theirsContent})
		}
		pos = re
	}
	emitCommon(len(base))
	return regions
}

// editsFrom turns the diff between base and side into a list of base-anchored
// edits, in increasing, non-overlapping order. Consecutive deletions and any
// interleaved insertions between two common lines collapse into one edit that
// replaces a contiguous base range with the side's new lines.
func editsFrom(base, side []string) []sideEdit {
	ops := compute(base, side)
	var edits []sideEdit
	basePos := 0 // base lines consumed so far
	inRun := false
	var start, end int
	var newLines []string

	flush := func() {
		if !inRun {
			return
		}
		edits = append(edits, sideEdit{start: start, end: end, lines: newLines})
		inRun = false
		newLines = nil
	}

	for _, o := range ops {
		switch o.kind {
		case keep:
			flush()
			basePos = o.ai + 1
		case del:
			if !inRun {
				inRun = true
				start = o.ai
				end = o.ai
			}
			end = o.ai + 1
			basePos = o.ai + 1
		case add:
			if !inRun {
				inRun = true
				start = basePos
				end = basePos
			}
			newLines = append(newLines, o.text)
		}
	}
	flush()
	return edits
}

// contentFor renders what a side's edits produce over the base span [rs, re),
// copying unchanged base lines in the gaps between edits. `edits` must be the
// edits belonging to this region (increasing, non-overlapping); a pure
// insertion has start == end, so it is included even when the span is empty.
func contentFor(base []string, edits []sideEdit, rs, re int) []string {
	var out []string
	p := rs
	for _, e := range edits {
		if e.start > p {
			out = append(out, base[p:e.start]...)
		}
		out = append(out, e.lines...)
		if e.end > p {
			p = e.end
		}
	}
	if p < re {
		out = append(out, base[p:re]...)
	}
	return out
}

// equal reports whether two line slices are identical.
func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
