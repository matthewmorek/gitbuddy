package gitrepo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

type StageDirection string

const (
	StageWholeFile   StageDirection = "Stage file"
	StageRemaining   StageDirection = "Stage remaining changes"
	UnstageWholeFile StageDirection = "Unstage file"
)

// StageTarget freezes the selected raw entry, intended action and checkout.
type StageTarget struct {
	Entry     WorkingCopyEntry
	Direction StageDirection
	head, ref string
}

func (s Status) StageTarget(e WorkingCopyEntry) (StageTarget, string) {
	dir := StageWholeFile
	if changed(e.IndexStatus) {
		dir = UnstageWholeFile
		if changed(e.WorktreeStatus) || e.Untracked {
			dir = StageRemaining
		}
	}
	t := StageTarget{Entry: e, Direction: dir, head: s.Head, ref: s.headRef}
	switch {
	case s.Operation != "":
		return t, "Finish the current Git operation externally."
	case s.unknownEntry:
		return t, "Git reported an unsupported working-copy state."
	case e.Conflict:
		return t, "Resolve the conflict outside Gitbuddy."
	case !validWorkingCopyPath(e.Path):
		return t, "Select a changed file."
	case strings.HasSuffix(e.Path, "/") || e.HeadMode == "160000" || e.IndexMode == "160000" ||
		e.WorktreeMode == "160000" || strings.HasPrefix(e.Submodule, "S"):
		return t, "Manage submodules and nested repositories outside Gitbuddy."
	}
	return t, ""
}

func (r *Repository) writeStatus(ctx context.Context) (Status, error) {
	s, err := r.workingCopyStatus(ctx)
	if err != nil {
		return s, err
	}
	ref, code, err := execute(ctx, r.root, nil, "", "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return s, err
	}
	if code != 0 && code != 1 {
		return s, errors.New("Cannot inspect the current Git ref.")
	}
	s.headRef = strings.TrimSuffix(ref, "\n")
	if code == 0 && s.headRef != "refs/heads/"+s.Branch || code == 1 && s.Branch != "" {
		// Porcelain uses the same sentinel for detached and a literal branch
		// named (detached). The symbolic ref disambiguates those two cases.
		if s.Branch == "" && s.headRef == "refs/heads/(detached)" {
			s.Branch = "(detached)"
		} else {
			return s, errors.New("The current Git ref changed. Refresh and try again.")
		}
	}
	s.Operation, err = r.operation(ctx)
	return s, err
}

// StageFile revalidates the frozen intent. It never writes worktree files.
func (r *Repository) StageFile(ctx context.Context, target StageTarget) error {
	s, err := r.writeStatus(ctx)
	if err != nil {
		return err
	}
	e, found := selectedEntry(s, target.Entry.Path)
	current, blocked := s.StageTarget(e)
	if blocked != "" {
		return errors.New(blocked)
	}
	target.Entry.Stats = LineStats{} // Counts aren't part of selection identity.
	if !found || current != target {
		return errors.New("The selected file or checkout changed. Review it and try again.")
	}
	paths := []string{e.Path}
	unstage := target.Direction == UnstageWholeFile
	// A staged rename has already removed the old index entry. Staging
	// remaining changes must not pick up a newly recreated source file.
	if unstage && e.IndexStatus == "R" || !unstage && e.WorktreeStatus == "R" {
		paths = append(paths, e.OldPath)
	}
	for i, path := range paths {
		missing, err := r.checkStagePath(path)
		if err != nil {
			return err
		}
		if i == 1 && !unstage && !missing {
			return errors.New("The rename source still exists. Review the rename with Git.")
		}
	}

	// Exact pathspecs are not enough: Git can remove an index ancestor
	// implicitly to make room for a new file.
	index, err := r.git(ctx, "", "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	if err := checkStageInventory(index, paths, false); err != nil {
		return err
	}
	if unstage && s.Head != "" {
		tree, err := r.git(ctx, "", "ls-tree", "-r", "-z", s.Head)
		if err != nil {
			return err
		}
		if err := checkStageInventory(tree, paths, true); err != nil {
			return err
		}
	}
	if unstage && s.Head == "" {
		_, err := r.git(ctx, strings.Join(paths, "\x00")+"\x00", "update-index", "--force-remove", "-z", "--stdin")
		return err
	}
	args := []string{"add", "-A", "--"}
	if unstage {
		args = []string{"restore", "--staged", "--source=" + s.Head, "--"}
	}
	for _, path := range paths {
		args = append(args, exactWorkingCopyPathspec(path))
	}
	_, err = r.git(ctx, "", args...)
	return err
}

func (r *Repository) checkStagePath(path string) (missing bool, err error) {
	unsafe := errors.New("Cannot safely change the index for this path. Check for path collisions or nested repositories with Git.")
	if !validWorkingCopyPath(path) || strings.HasSuffix(path, "/") {
		return false, unsafe
	}
	parts := strings.Split(path, "/")
	at := r.root
	for i, part := range parts {
		if strings.EqualFold(part, ".git") {
			return false, unsafe
		}
		at = filepath.Join(at, part)
		info, err := os.Lstat(at)
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		if err != nil {
			return false, unsafe
		}
		if i == len(parts)-1 {
			if info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
				return false, nil
			}
			return false, unsafe
		}
		if !info.IsDir() {
			return false, unsafe
		}
		if _, err := os.Lstat(filepath.Join(at, ".git")); !errors.Is(err, os.ErrNotExist) {
			return false, unsafe
		}
	}
	return false, unsafe
}

func checkStageInventory(raw string, paths []string, tree bool) error {
	records, err := fields(raw)
	if err != nil {
		return err
	}
	for _, record := range records {
		meta, path, ok := strings.Cut(record, "\t")
		values := strings.Fields(meta)
		if !ok || len(values) != 3 {
			return errors.New("Git returned an unsupported index or tree entry.")
		}
		for _, selected := range paths {
			// Conservative even on case-sensitive checkouts: Git may fold
			// names before adding, depending on filesystem and core.ignoreCase.
			a, b := strings.ToLower(path), strings.ToLower(selected)
			if a == b && path != selected || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
				return errors.New("This path collides with another Git entry. Manage it outside Gitbuddy.")
			}
			if path == selected && (values[0] == "160000" || !tree && values[2] != "0") {
				return errors.New("Manage submodules and conflicts outside Gitbuddy.")
			}
		}
	}
	return nil
}

const CommitTitleLimit = 160

// CommitState describes the staged changes and checkout shown to the user.
// The private entries record object IDs and modes, not just filenames/counts.
type CommitState struct {
	Branch, Head string
	Count        int
	Blocked      string
	ref          string
	staged       []stagedEntry
}

type stagedEntry struct {
	path, old, code, mode, object string
}

func (s Status) CommitState() CommitState {
	state := CommitState{Branch: s.Branch, Head: s.Head, ref: s.headRef}
	if s.Operation != "" {
		state.Blocked = "Finish the current Git operation externally."
	} else if s.unknownEntry {
		state.Blocked = "Git reported an unsupported working-copy state."
	}
	for _, e := range s.Entries {
		if e.Conflict {
			if state.Blocked == "" {
				state.Blocked = "Resolve conflicts outside Gitbuddy before committing."
			}
		} else if changed(e.IndexStatus) {
			old := ""
			if e.IndexStatus == "R" || e.IndexStatus == "C" {
				old = e.OldPath
			}
			state.staged = append(state.staged, stagedEntry{e.Path, old, e.IndexStatus, e.IndexMode, e.IndexObject})
		}
	}
	slices.SortFunc(state.staged, func(a, b stagedEntry) int { return strings.Compare(a.path, b.path) })
	state.Count = len(state.staged)
	return state
}

// CommitStateChanged reports a fresh preflight summary. A caller must show it
// and get a new submission instead of silently retrying with these entries.
type CommitStateChanged struct{ State CommitState }

func (*CommitStateChanged) Error() string {
	return "The checkout or staged files changed. Review the summary and submit again."
}

func CommitTitleError(title string) string {
	switch {
	case strings.TrimSpace(title) == "":
		return "Enter a commit title."
	case strings.ContainsAny(title, "\r\n\x00") || !utf8.ValidString(title):
		return "Use a single line of text for the commit title."
	case utf8.RuneCountInString(title) > CommitTitleLimit:
		return "Use at most 160 characters for the commit title."
	}
	return ""
}

// CommitStaged commits the index without paths or implicit add. Git still
// controls its normal locking, hooks and signing after this preflight.
func (r *Repository) CommitStaged(ctx context.Context, expected CommitState, title, description string) error {
	if issue := CommitTitleError(title); issue != "" {
		return errors.New(issue)
	}
	if strings.ContainsRune(description, 0) || !utf8.ValidString(description) {
		return errors.New("The description contains invalid commit message text.")
	}
	s, err := r.writeStatus(ctx)
	if err != nil {
		return err
	}
	fresh := s.CommitState()
	if fresh.Head != expected.Head || fresh.ref != expected.ref || fresh.Branch != expected.Branch ||
		fresh.Blocked != expected.Blocked || !slices.Equal(fresh.staged, expected.staged) {
		return &CommitStateChanged{State: fresh}
	}
	if fresh.Blocked != "" {
		return errors.New(fresh.Blocked)
	}
	if fresh.Count == 0 {
		return errors.New("Stage changes before committing.")
	}
	message := title
	if description != "" {
		message += "\n\n" + description
	}
	if !strings.HasSuffix(message, "\n") {
		message += "\n"
	}
	env := setEnvironment(environment(), map[string]string{"GIT_ASKPASS": "false"})
	_, code, err := execute(ctx, r.root, env, message, "-c", "commit.status=false", "commit", "--cleanup=verbatim", "--file=-")
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New("Git rejected the commit. Check hooks, signing and repository state with Git before retrying.")
	}
	return nil
}
