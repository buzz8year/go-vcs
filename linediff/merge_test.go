package linediff

import (
	"strings"
	"testing"
)

// flatten renders regions into a single string, marking conflict regions so a
// test can assert both the merged content and whether anything conflicted.
// flatten renders regions into a single comma-separated list of output lines,
// marking conflict regions so a test can assert both the merged content and
// whether anything conflicted.
func flatten(regions []Region) string {
	var parts []string
	for _, r := range regions {
		if r.Conflict {
			parts = append(parts, "CONFLICT[ours="+strings.Join(r.Ours, ",")+";theirs="+strings.Join(r.Theirs, ",")+"]")
			continue
		}
		parts = append(parts, r.Lines...)
	}
	return strings.Join(parts, ",")
}
func hasConflict(regions []Region) bool {
	for _, r := range regions {
		if r.Conflict {
			return true
		}
	}
	return false
}

func TestMergeLines(t *testing.T) {
	cases := []struct {
		name        string
		base        []string
		ours        []string
		theirs      []string
		want        string // flattened result
		wantConflic bool
	}{
		{
			name:        "no change on either side",
			base:        []string{"a", "b", "c"},
			ours:        []string{"a", "b", "c"},
			theirs:      []string{"a", "b", "c"},
			want:        "a,b,c",
			wantConflic: false,
		},
		{
			name:        "one side changes one line",
			base:        []string{"a", "b", "c"},
			ours:        []string{"x", "b", "c"},
			theirs:      []string{"a", "b", "c"},
			want:        "x,b,c",
			wantConflic: false,
		},
		{
			name:        "both change different lines merge cleanly",
			base:        []string{"a", "b", "c"},
			ours:        []string{"x", "b", "c"},
			theirs:      []string{"a", "b", "z"},
			want:        "x,b,z",
			wantConflic: false,
		},
		{
			name:        "both change different distant lines",
			base:        []string{"1", "2", "3", "4", "5", "6"},
			ours:        []string{"1", "Q", "3", "4", "5", "6"},
			theirs:      []string{"1", "2", "3", "4", "R", "6"},
			want:        "1,Q,3,4,R,6",
			wantConflic: false,
		},
		{
			name:        "both make the same change resolve once",
			base:        []string{"a", "b"},
			ours:        []string{"x", "b"},
			theirs:      []string{"x", "b"},
			want:        "x,b",
			wantConflic: false,
		},
		{
			name:        "both delete the same line",
			base:        []string{"a", "b", "c"},
			ours:        []string{"b", "c"},
			theirs:      []string{"b", "c"},
			want:        "b,c",
			wantConflic: false,
		},
		{
			name:        "adjacent line edits merge cleanly",
			base:        []string{"a", "b", "c"},
			ours:        []string{"x", "b", "c"}, // changes a (base index 0)
			theirs:      []string{"a", "y", "c"}, // changes b (base index 1)
			want:        "x,y,c",
			wantConflic: false,
		},
		{
			name:        "same line changed differently conflicts",
			base:        []string{"a", "b", "c"},
			ours:        []string{"x", "b", "c"},
			theirs:      []string{"y", "b", "c"},
			want:        "CONFLICT[ours=x;theirs=y],b,c",
			wantConflic: true,
		},
		{
			name:        "one side deletes, other edits same line conflicts",
			base:        []string{"a", "b"},
			ours:        []string{"b"},      // deletes a
			theirs:      []string{"x", "b"}, // edits a->x
			want:        "CONFLICT[ours=;theirs=x],b",
			wantConflic: true,
		},
		{
			name:        "both append different lines at the end conflicts",
			base:        []string{"a"},
			ours:        []string{"a", "x"},
			theirs:      []string{"a", "y"},
			want:        "a,CONFLICT[ours=x;theirs=y]",
			wantConflic: true,
		},
		{
			name:        "both append the same line at the end",
			base:        []string{"a"},
			ours:        []string{"a", "x"},
			theirs:      []string{"a", "x"},
			want:        "a,x",
			wantConflic: false,
		},
		{
			name:        "empty base add/add identical",
			base:        nil,
			ours:        []string{"a", "b"},
			theirs:      []string{"a", "b"},
			want:        "a,b",
			wantConflic: false,
		},
		{
			name:        "empty base add/add differs conflicts whole file",
			base:        nil,
			ours:        []string{"a"},
			theirs:      []string{"b"},
			want:        "CONFLICT[ours=a;theirs=b]",
			wantConflic: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := MergeLines(c.base, c.ours, c.theirs)
			if s := flatten(got); s != c.want {
				t.Errorf("flatten = %q, want %q", s, c.want)
			}
			if hasConflict(got) != c.wantConflic {
				t.Errorf("hasConflict = %v, want %v", hasConflict(got), c.wantConflic)
			}
		})
	}
}
