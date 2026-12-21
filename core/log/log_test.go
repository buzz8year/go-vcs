package log

import (
	"strings"
	"testing"

	"go-vcs/storage/repo"
)

func setup(t *testing.T) *repo.Repo {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	r, err := repo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SetUsername("tester"); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestParseFormats(t *testing.T) {
	e := Parse("commit abc123 Parent: deadbeef Author: Jane Doe Message: hi there")
	if e.CommitID != "abc123" || e.ParentID() != "deadbeef" || e.Author != "Jane Doe" || e.Message != "hi there" {
		t.Fatalf("new+parent: %+v", e)
	}

	e = Parse("commit abc123 Author: John Message: msg")
	if e.ParentID() != "" || e.Author != "John" || e.Message != "msg" {
		t.Fatalf("new: %+v", e)
	}

	e = Parse("commit abc123 Author: John 2nd commit")
	if e.Author != "John" || e.Message != "2nd commit" {
		t.Fatalf("legacy: %+v", e)
	}
}

func TestAppendAndOrdering(t *testing.T) {
	r := setup(t)
	if err := Append(r, "c1", "", "first"); err != nil {
		t.Fatal(err)
	}
	if err := Append(r, "c2", "c1", "second"); err != nil {
		t.Fatal(err)
	}
	lines, err := GetAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || !strings.Contains(lines[0], "c2") {
		t.Fatalf("newest-first expected, got %v", lines)
	}
	last, _ := GetLast(r)
	if !strings.Contains(last, "c2") || !strings.Contains(last, "Parent: c1") {
		t.Fatalf("last=%q", last)
	}
}

func TestValidID(t *testing.T) {
	valid := "0123456789abcdef0123456789abcdef01234567"
	if !ValidID(valid) {
		t.Errorf("ValidID(%q) = false, want true", valid)
	}
	for _, bad := range []string{"", "abc", valid[:39], valid[:39] + "g", strings.ToUpper(valid), valid + "x"} {
		if ValidID(bad) {
			t.Errorf("ValidID(%q) = true, want false", bad)
		}
	}
}

func TestAppendWithParentsWritesBothParents(t *testing.T) {
	r := setup(t)
	if err := AppendWithParents(r, "aaaa1111", []string{"bbbb2222", "cccc3333"}, "merge fix"); err != nil {
		t.Fatal(err)
	}
	line, err := GetLast(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line, "Parent: bbbb2222 Parent: cccc3333") {
		t.Fatalf("line=%q, want both parents", line)
	}
	e := Parse(line)
	if len(e.Parents) != 2 || e.Parents[1] != "cccc3333" {
		t.Fatalf("parents=%v", e.Parents)
	}
}

func TestHistoryFollowsParents(t *testing.T) {
	r := setup(t)
	if err := Append(r, "root0001", "", "root"); err != nil {
		t.Fatal(err)
	}
	if err := Append(r, "mid00002", "root0001", "mid"); err != nil {
		t.Fatal(err)
	}
	if err := AppendWithParents(r, "tip00003", []string{"mid00002", "root0001"}, "merge"); err != nil {
		t.Fatal(err)
	}
	history, err := History(r, "tip00003")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 || history[0].CommitID != "tip00003" || history[2].CommitID != "root0001" {
		t.Fatalf("history=%v", history)
	}
	if _, err := History(r, "missing001"); err == nil {
		t.Fatal("History of unknown commit should error")
	}
}

func TestFindAndAncestors(t *testing.T) {
	r := setup(t)
	if err := Append(r, "root0001", "", "root"); err != nil {
		t.Fatal(err)
	}
	if err := Append(r, "root0002", "root0001", "second"); err != nil {
		t.Fatal(err)
	}
	e, ok, err := Find(r, "root0001")
	if err != nil || !ok || e.Message != "root" {
		t.Fatalf("Find=%v,%v,%v", e, ok, err)
	}
	if _, ok, _ := Find(r, "nope"); ok {
		t.Fatal("Find of unknown id should not report ok")
	}
	ids, err := Ancestors(r, "root0002")
	if err != nil || len(ids) != 2 || ids[0] != "root0002" || ids[1] != "root0001" {
		t.Fatalf("Ancestors=%v,%v", ids, err)
	}
}
