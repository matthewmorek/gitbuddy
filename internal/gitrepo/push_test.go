package gitrepo

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPushUpdatesOnlyTheConfiguredUpstreamBranch(t *testing.T) {
	f := newFixture(t)
	local, writer, fetchRemote := f.paired()
	pushRemote := f.repo("push.git", true)
	base := f.git(writer, "rev-parse", "HEAD")
	f.git(writer, "push", pushRemote, "HEAD:refs/heads/publish", "HEAD:refs/heads/keep")
	f.git(local, "remote", "set-url", "--push", "origin", pushRemote)
	f.git(local, "config", "branch.main.merge", "refs/heads/publish")
	f.git(local, "remote", "add", "other", filepath.Join(f.root, "secret-bad-destination"))
	for key, value := range map[string]string{
		"remote.origin.mirror": "true", "remote.origin.push": "+refs/heads/*:refs/heads/*",
		"remote.pushDefault": "other", "branch.main.pushRemote": "other",
		"push.default": "matching", "push.followTags": "true", "push.recurseSubmodules": "on-demand",
		"push.pushOption": "unexpected", "push.autoSetupRemote": "true",
	} {
		f.git(local, "config", key, value)
	}
	next := f.commit(local, "committed", "ready", "local commit")
	f.git(local, "branch", "not-current", next)
	f.git(local, "tag", "-a", "not-published", "-m", "tag", next)
	f.write(local, "committed", "staged")
	f.git(local, "add", "committed")
	f.write(local, "committed", "unstaged")
	f.write(local, "untracked", "untracked")
	before := f.git(local, "status", "--porcelain")

	r := openRepo(t, local)
	status := statusOf(t, r)
	equal(t, status.PushBlocked, "")
	equal(t, status.PushTarget.Label(), "origin/publish")
	mustOK(t, r.Push(testContext, status.PushTarget))
	equal(t, f.git(pushRemote, "for-each-ref", "--format=%(refname) %(objectname)"), "refs/heads/keep "+base+"\nrefs/heads/publish "+next)
	equal(t, f.git(fetchRemote, "for-each-ref", "--format=%(refname) %(objectname)"), "refs/heads/main "+base)
	equal(t, f.git(local, "rev-parse", "refs/remotes/origin/publish"), next)
	equal(t, f.git(local, "status", "--porcelain"), before)
	equal(t, f.git(local, "show", ":committed"), "staged")
	assertWorktreeFile(t, local, "committed", "unstaged")
	assertWorktreeFile(t, local, "untracked", "untracked")
	equal(t, f.git(local, "config", "remote.origin.mirror"), "true")

	// The local tracking ref is stale. A plain push must still refuse to
	// overwrite the remote, even with a configured force refspec for this branch.
	upstream := f.commit(writer, "remote", "remote", "remote advance")
	f.git(writer, "push", "--force", pushRemote, "HEAD:refs/heads/publish")
	f.git(local, "config", "remote.origin.push", "+refs/heads/main:refs/heads/publish")
	err := r.Push(testContext, statusOf(t, r).PushTarget)
	wantError(t, err, "origin/publish refused")
	wantError(t, err, "Fetch and integrate")
	equal(t, f.git(pushRemote, "rev-parse", "refs/heads/publish"), upstream)
	equal(t, f.git(local, "rev-parse", "HEAD"), next)
	equal(t, f.git(local, "status", "--porcelain"), before)
}

func TestPushPreflightAndRemoteRejection(t *testing.T) {
	f := newFixture(t)
	local, writer, remote := f.paired()
	r := openRepo(t, local)
	base := f.git(remote, "rev-parse", "main")
	original := statusOf(t, r).PushTarget
	f.commit(local, "next", "next", "next")
	wantError(t, r.Push(testContext, original), "commit or upstream changed")
	target := statusOf(t, r).PushTarget

	f.git(local, "switch", "--detach")
	wantError(t, r.Push(testContext, target), "attached")
	f.git(local, "switch", "-c", "no-upstream")
	wantError(t, r.Push(testContext, target), "configured upstream branch")
	f.git(local, "switch", "main")
	f.git(local, "switch", "--orphan", "unborn")
	wantError(t, r.Push(testContext, target), "configured upstream branch")
	f.git(local, "switch", "main")
	f.write(local, ".git/MERGE_HEAD", base+"\n")
	wantError(t, r.Push(testContext, target), "during merge")
	f.git(local, "merge", "--quit")

	extra := f.repo("extra.git", true)
	f.git(local, "config", "--add", "remote.origin.pushurl", remote)
	f.git(local, "config", "--add", "remote.origin.pushurl", extra)
	wantError(t, r.Push(testContext, target), "exactly one push URL")
	equal(t, f.git(extra, "for-each-ref"), "")
	f.git(local, "config", "--unset-all", "remote.origin.pushurl")

	f.git(local, "symbolic-ref", "refs/remotes/origin/main", "refs/heads/main")
	wantError(t, r.Push(testContext, target), "local tracking ref")
	f.git(local, "symbolic-ref", "--delete", "refs/remotes/origin/main")
	f.git(local, "config", "remote.origin.fetch", "+refs/heads/main:refs/heads/do-not-update")
	wantError(t, r.Push(testContext, target), "local tracking ref")
	f.git(local, "config", "remote.origin.fetch", "+refs/heads/main:refs/remotes/origin/main")
	equal(t, f.git(remote, "rev-parse", "main"), base)

	// A non-bare remote refuses pushes to its checked-out branch by default.
	f.git(local, "remote", "set-url", "--push", "origin", writer)
	wantError(t, r.Push(testContext, target), "upstream changed")
	err := r.Push(testContext, statusOf(t, r).PushTarget)
	wantError(t, err, "Push to origin/main failed")
	wantError(t, err, "Check remote access")
	if strings.Contains(err.Error(), writer) {
		t.Fatalf("error exposed the push URL: %v", err)
	}
	equal(t, f.git(writer, "rev-parse", "HEAD"), base)
}
