package gitrepo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func targetOf(t *testing.T, r *Repository, path string, direction StageDirection) StageTarget {
	t.Helper()
	s := statusOf(t, r)
	e, found := selectedEntry(s, path)
	if !found {
		t.Fatalf("no working-copy row for %q: %#v", path, s.Entries)
	}
	target, blocked := s.StageTarget(e)
	equal(t, blocked, "")
	equal(t, target.Direction, direction)
	return target
}

func TestStageExactWholeFileAndFirstCommit(t *testing.T) {
	f := newFixture(t)
	path := f.repo("first", false)
	r := openRepo(t, path)
	name := ":(glob)*?[\\]\n"
	f.write(path, name, "first version")
	f.write(path, "neighbor", "staged separately")
	f.git(path, "add", "neighbor")
	mustOK(t, r.StageFile(testContext, targetOf(t, r, name, StageWholeFile)))
	equal(t, f.git(path, "show", ":"+name), "first version")
	f.write(path, name, "second version")
	f.write(path, "neighbor", "not staged")
	mixed := targetOf(t, r, name, StageRemaining)
	mustOK(t, r.StageFile(testContext, mixed))
	equal(t, f.git(path, "show", ":"+name), "second version")
	wantError(t, r.StageFile(testContext, mixed), "changed")
	mustOK(t, r.StageFile(testContext, targetOf(t, r, name, UnstageWholeFile)))
	equal(t, f.git(path, "ls-files", "-z"), "neighbor\x00")
	data, err := os.ReadFile(filepath.Join(path, name))
	mustOK(t, err)
	equal(t, string(data), "second version")
	state := statusOf(t, r).CommitState()
	equal(t, state.Count, 1)
	equal(t, state.Head, "")
	mustOK(t, r.CommitStaged(testContext, state, "First commit", ""))
	equal(t, f.git(path, "log", "-1", "--format=%B"), "First commit\n")
	equal(t, f.git(path, "show", "HEAD:neighbor"), "staged separately")
	equal(t, f.git(path, "ls-tree", "--name-only", "HEAD"), "neighbor")
}

func TestStageExactPathWithInheritedPathspecModes(t *testing.T) {
	for _, mode := range []string{"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			path := f.repo("exact-path", false)
			f.git(path, "config", "core.ignoreCase", "false")
			const name = "Exact[1].txt"
			f.commit(path, "base", "base", "base")
			f.write(path, name, "selected")
			f.write(path, "Exact1.txt", "glob neighbor")
			if _, err := os.Stat(filepath.Join(path, "exact[1].txt")); errors.Is(err, os.ErrNotExist) {
				f.write(path, "exact[1].txt", "case-distinct neighbor")
			} else {
				mustOK(t, err)
			}
			t.Setenv(mode, "1")
			r := openRepo(t, path)
			mustOK(t, r.StageFile(testContext, targetOf(t, r, name, StageWholeFile)))
			equal(t, f.git(path, "diff", "--cached", "--name-only", "-z"), name+"\x00")
			mustOK(t, r.StageFile(testContext, targetOf(t, r, name, UnstageWholeFile)))
			equal(t, f.git(path, "ls-files", "-z"), "base\x00")
		})
	}
}

func TestStageRenameDeletionReplacementAndCollision(t *testing.T) {
	f := newFixture(t)
	path := f.repo("changes", false)
	f.commit(path, "old", "original", "base")
	r := openRepo(t, path)
	f.git(path, "mv", "old", "new")
	mustOK(t, r.StageFile(testContext, targetOf(t, r, "new", UnstageWholeFile)))
	equal(t, f.git(path, "ls-files"), "old")
	data, err := os.ReadFile(filepath.Join(path, "new"))
	mustOK(t, err)
	equal(t, string(data), "original")
	mustOK(t, r.StageFile(testContext, targetOf(t, r, "old", StageWholeFile)))
	equal(t, f.git(path, "ls-files"), "")
	f.write(path, "old", "replacement")
	mustOK(t, r.StageFile(testContext, targetOf(t, r, "old", StageRemaining)))
	equal(t, f.git(path, "show", ":old"), "replacement")
	mustOK(t, r.StageFile(testContext, targetOf(t, r, "old", UnstageWholeFile)))
	equal(t, f.git(path, "show", ":old"), "original")
	mustOK(t, os.Remove(filepath.Join(path, "old")))
	mustOK(t, os.Mkdir(filepath.Join(path, "old"), 0700))
	f.write(path, "old/child", "cannot replace ancestor")
	tree := f.git(path, "write-tree")
	wantError(t, r.StageFile(testContext, targetOf(t, r, "old/child", StageWholeFile)), "collides")
	wantError(t, r.StageFile(testContext, targetOf(t, r, "old", StageWholeFile)), "safely")
	equal(t, f.git(path, "write-tree"), tree)
}

func TestCommitStagedPreflightTreeMessageAndHookFailure(t *testing.T) {
	f := newFixture(t)
	path := f.repo("commit", false)
	head := f.commit(path, "file", "base", "base")
	r := openRepo(t, path)
	f.write(path, "file", "stale index")
	f.git(path, "add", "file")
	stale := statusOf(t, r).CommitState()
	f.write(path, "file", "fresh index")
	f.git(path, "add", "file")
	f.write(path, "file", "unstaged")
	tree := f.git(path, "write-tree")
	var changed *CommitStateChanged
	if err := r.CommitStaged(testContext, stale, "Title", ""); !errors.As(err, &changed) {
		t.Fatalf("same-path staged update did not require resubmission: %v", err)
	}
	equal(t, f.git(path, "rev-parse", "HEAD"), head)
	equal(t, f.git(path, "write-tree"), tree)
	f.git(path, "switch", "--detach")
	if err := r.CommitStaged(testContext, changed.State, "Title", ""); !errors.As(err, &changed) {
		t.Fatalf("attached-to-detached transition did not require resubmission: %v", err)
	}
	equal(t, changed.State.Branch, "")
	body := "# paragraph\n\n  indented line\n\nLast paragraph.\n\n"
	hooks := filepath.Join(path, ".git", "hooks")
	f.git(path, "config", "core.hooksPath", hooks)
	hook := filepath.Join(hooks, "pre-commit")
	mustOK(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0700))
	wantError(t, r.CommitStaged(testContext, changed.State, "Title", body), "Git rejected")
	equal(t, f.git(path, "rev-parse", "HEAD"), head)
	equal(t, f.git(path, "write-tree"), tree)
	mustOK(t, os.Remove(hook))
	title := strings.Repeat("界", CommitTitleLimit)
	wantError(t, r.CommitStaged(testContext, changed.State, title+"界", body), "at most 160")
	mustOK(t, r.CommitStaged(testContext, changed.State, title, body))
	equal(t, f.git(path, "rev-parse", "HEAD^{tree}"), tree)
	equal(t, f.git(path, "log", "-1", "--format=%B"), title+"\n\n"+body)
	data, err := os.ReadFile(filepath.Join(path, "file"))
	mustOK(t, err)
	equal(t, string(data), "unstaged")
}
