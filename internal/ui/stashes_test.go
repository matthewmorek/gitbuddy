package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/matthewmorek/gitbuddy/internal/gitrepo"
	"github.com/matthewmorek/gitbuddy/internal/preferences"
)

func gitActionResult[T tea.Msg](t *testing.T, cmd tea.Cmd) T {
	t.Helper()
	var find func(tea.Cmd) (T, bool)
	find = func(cmd tea.Cmd) (T, bool) {
		var zero T
		if cmd == nil {
			return zero, false
		}
		msg := cmd()
		if result, ok := msg.(T); ok {
			return result, true
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, child := range batch {
				if result, ok := find(child); ok {
					return result, true
				}
			}
		}
		return zero, false
	}
	if result, ok := find(cmd); ok {
		return result
	}
	var zero T
	t.Fatalf("missing %T", zero)
	return zero
}

func TestSafePullPalettePreferenceAndMutationLifecycle(t *testing.T) {
	m, repo := setup(t, 3)
	m.status.Dirty, repo.status.Dirty = true, true
	m.openDialog("commands", "pull")
	for _, a := range m.options() {
		switch a.id {
		case "safe-pull":
			if a.disabled != "" {
				t.Fatal(a.disabled)
			}
		case "ff-only":
			if a.disabled == "" {
				t.Fatal("legacy pull enabled on a dirty checkout")
			}
		}
	}
	m.modals.dismiss()
	m.openDialog("settings", "automatic stash")
	press(m, tea.KeyRight, "")
	if preferences.Load(m.settings.Directory).Value.AutoStashOnSafePull {
		t.Fatal("Safe pull preference did not persist")
	}
	m.openDialog("commands", "safe pull")
	if cmd := press(m, tea.KeyEnter, ""); m.operation != "" || len(repo.safePulls) != 0 {
		t.Fatalf("dirty clean-only Safe pull started: %v", cmd != nil)
	}
	m.modals.dismiss()
	m.status.Dirty, repo.status.Dirty = false, false
	m.openDialog("commands", "safe pull")
	result := gitActionResult[mutationMsg](t, press(m, tea.KeyEnter, ""))
	if !slices.Equal(repo.safePulls, []bool{false}) || m.mutate("fetch") != nil || m.mutate("ff-only") != nil {
		t.Fatal("Safe pull did not use preference and shared serialization")
	}
	if _, cmd := m.Update(QuitMsg{}); cmd != nil {
		t.Fatal("quit interrupted the in-flight mutation")
	}
	if _, cmd := m.Update(result); cmd == nil {
		t.Fatal("finished mutation did not release pending quit")
	} else if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatal("quit requested something other than orderly shutdown")
	}
}

func TestGitCommandsAndPushLifecycle(t *testing.T) {
	m, repo := setup(t, 3)
	var titles []string
	for _, a := range m.commandActions() {
		if a.category == "Git" {
			titles = append(titles, a.title)
		}
	}
	if !slices.Equal(titles, []string{
		"Fetch now", "Pull (safe)", "Push", "Stash all",
		"Pull — fast-forward only", "Pull — merge", "Pull — rebase", "Commit…",
	}) {
		t.Fatalf("Git commands out of order: %v", titles)
	}
	m.status.PushBlocked = "Push requires one configured upstream branch"
	m.openDialog("commands", "push")
	press(m, tea.KeyEnter, "")
	if m.operation != "" || !strings.Contains(plain(m), "configured upstream branch") {
		t.Fatal("blocked push was not explained")
	}
	m.status.PushBlocked = ""
	target := gitrepo.PushTarget{Remote: "origin", Ref: "refs/heads/release/main"}
	m.status.PushTarget, repo.status.PushTarget = target, target
	m.status.Dirty = true
	if !strings.Contains(plain(m), "origin/release/main") {
		t.Fatal("the selected action did not display its destination")
	}
	cmd := press(m, tea.KeyEnter, "")
	if !strings.Contains(plain(m), "Pushing to origin/release/main") || m.mutate("fetch") != nil {
		t.Fatal("push did not identify the active destination and serialize mutations")
	}
	result := gitActionResult[mutationMsg](t, cmd)
	generation := m.generation
	_, refresh := m.Update(result)
	if !slices.Equal(repo.pushed, []gitrepo.PushTarget{target}) ||
		m.generation == generation || !strings.Contains(plain(m), "Push complete · origin/release/main") {
		t.Fatal("push did not use its selected target, refresh, and report success")
	}
	m.Update(gitActionResult[statusMsg](t, refresh))
	repo.pushErr = errors.New("Push to origin/release/main refused: the remote is ahead or has diverged")
	m.openDialog("commands", "push")
	result = gitActionResult[mutationMsg](t, press(m, tea.KeyEnter, ""))
	m.Update(result)
	if !strings.Contains(plain(m), "remote is ahead or has diverged") {
		t.Fatal("push rejection was not visible")
	}
}

func TestStashesViewAndConfirmationFreezeEntry(t *testing.T) {
	m, repo := setup(t, 3)
	open := func() tea.Cmd {
		m.openDialog("commands", "stashes")
		return press(m, tea.KeyEnter, "")
	}
	cmd := open()
	if !strings.Contains(plain(m), "Loading stashes") {
		t.Fatal("stash loading is not visible")
	}
	old := gitActionResult[stashesMsg](t, cmd)
	press(m, '1', "1")
	repo.stashErr = errors.New("Cannot read fixture stash log")
	msg := gitActionResult[stashesMsg](t, press(m, '3', "3"))
	m.Update(old)
	m.Update(msg)
	if !strings.Contains(plain(m), "Cannot read fixture stash log") || press(m, 'a', "a") != nil || m.modalKind() != "" {
		t.Fatal("stash read error is missing or actionable")
	}
	repo.stashErr = nil
	m.Update(gitActionResult[stashesMsg](t, m.refreshStashes()))
	if !strings.Contains(plain(m), "No stashes") || press(m, 'd', "d") != nil || m.modalKind() != "" {
		t.Fatal("empty stash list must not apply anything")
	}
	date := time.Date(2026, 11, 13, 12, 0, 0, 0, time.Local)
	prev := gitrepo.Stash{ID: strings.Repeat("b", 40), Subject: "prior backup", Date: date.AddDate(0, 0, -1)}
	latest := gitrepo.Stash{ID: strings.Repeat("a", 40), Subject: "latest backup", Date: date}
	repo.stashRows = []gitrepo.Stash{latest, prev}
	repo.stashPreviews = map[string]gitrepo.StashPreview{
		latest.ID: {Tracked: []gitrepo.ChangedFile{{Path: "stale.txt", Status: "A", Added: 1}}},
		prev.ID: {
			Tracked:   []gitrepo.ChangedFile{{Path: "new.txt", OldPath: "old.txt", Status: "R100"}},
			Untracked: []gitrepo.ChangedFile{{Path: "loose.bin", Status: "A", Binary: true}},
			Index:     []gitrepo.ChangedFile{{Path: "saved.txt", Status: "M", Added: 3, Deleted: 1}},
		},
	}
	_, cmd = m.Update(gitActionResult[stashesMsg](t, press(m, 'r', "r")))
	oldPreview := gitActionResult[stashPreviewMsg](t, cmd)
	frame := plain(m)
	if !strings.Contains(frame, "2026-11-13") || !strings.Contains(frame, "Stash contents") ||
		strings.Index(frame, "latest backup") < 0 || strings.Index(frame, "prior backup") < strings.Index(frame, "latest backup") {
		t.Fatalf("missing dates, ordering or wide preview: %s", frame)
	}
	preview := gitActionResult[stashPreviewMsg](t, press(m, tea.KeyDown, ""))
	m.Update(preview)
	m.Update(oldPreview)
	frame = plain(m)
	for _, want := range []string{"old.txt → new.txt", "R100", "loose.bin", "binary", "Saved index differences", "+3", "-1"} {
		if !strings.Contains(frame, want) || strings.Contains(frame, "stale.txt") {
			t.Fatalf("missing %s or stale preview rendered:\n%s", want, frame)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 75, Height: 24})
	if strings.Contains(plain(m), "Stash contents") {
		t.Fatal("narrow list unexpectedly displayed preview")
	}
	press(m, tea.KeyEnter, "")
	press(m, 'a', "a")
	if !strings.Contains(plain(m), "loose.bin") || m.modalKind() != "" {
		t.Fatal("narrow Enter did not open the preview, or Apply was available there")
	}
	press(m, tea.KeyEscape, "")
	press(m, 'a', "a")
	frame = plain(m)
	if !strings.Contains(frame, "Apply stash?") || !strings.Contains(frame, "prior backup") ||
		!strings.Contains(frame, "2026-11-12") {
		t.Fatalf("confirmation does not identify selection or default to Cancel: %s", frame)
	}
	panel := func() string { return m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight()) }
	assertDialogButton(t, panel(), "Cancel", true)
	assertDialogButton(t, panel(), "Apply", false)
	press(m, tea.KeyEnter, "")
	press(m, 'd', "d")
	if !strings.Contains(plain(m), "Delete stash?") {
		t.Fatal("delete confirmation not visible")
	}
	restingDelete := assertDialogButton(t, panel(), "Delete", false)
	press(m, tea.KeyRight, "")
	assertDialogButtonFill(t, panel(), "Delete", errorColor(m.colors()), true)
	if assertDialogButton(t, panel(), "Delete", true) == restingDelete {
		t.Fatal("Delete did not change surface with focus")
	}
	press(m, tea.KeyBackspace, "")
	if len(repo.applied)+len(repo.deleted) != 0 || m.operation != "" || m.modalKind() != "" || m.focus != "history" {
		t.Fatal("Backspace did not safely close the direct confirmation")
	}
	press(m, 'a', "a")
	repo.stashRows = []gitrepo.Stash{latest}
	m.Update(gitActionResult[stashesMsg](t, m.refreshStashes()))
	press(m, tea.KeyRight, "")
	result := gitActionResult[mutationMsg](t, press(m, tea.KeyEnter, ""))
	if len(repo.applied) != 1 || !repo.applied[0].SameEntry(prev) || m.modalKind() != "" {
		t.Fatalf("wrong stash applied: %v", repo.applied)
	}
	generation := m.generation
	_, cmd = m.Update(result)
	if m.generation <= generation || !strings.Contains(plain(m), "Stash applied and kept") {
		t.Fatal("apply did not refresh the repository and show the outcome")
	}
	m.Update(gitActionResult[stashesMsg](t, cmd))
	press(m, 'd', "d")
	press(m, tea.KeyTab, "")
	gitActionResult[mutationMsg](t, press(m, tea.KeyEnter, ""))
	if len(repo.deleted) != 1 || !repo.deleted[0].SameEntry(latest) {
		t.Fatalf("wrong stash deleted: %v", repo.deleted)
	}
}

func TestDeleteFromFocusedPreviewIgnoresCheckoutAndFreezesRecoverySelection(t *testing.T) {
	m, repo := setup(t, 1)
	backup := gitrepo.Stash{ID: strings.Repeat("a", 40), Subject: "recovery backup", Recovery: true}
	other := gitrepo.Stash{ID: strings.Repeat("b", 40), Subject: "other stash"}
	repo.stashRows = []gitrepo.Stash{backup, other}
	m.Update(gitActionResult[stashesMsg](t, press(m, '3', "3")))
	m.status.Operation, m.status.Head = "merge", ""
	press(m, 'a', "a")
	if m.modalKind() != "" || !strings.Contains(plain(m), "Finish the current Git operation externally") {
		t.Fatal("Apply should be blocked by the checkout")
	}
	press(m, tea.KeyTab, "")
	if !strings.Contains(plain(m), "d Delete") {
		t.Fatal("preview did not advertise Delete")
	}
	press(m, 'd', "d")
	if frame := plain(m); !strings.Contains(frame, "Delete stash?") ||
		!strings.Contains(frame, "recovery backup") {
		t.Fatalf("preview did not offer a cancel-default confirmation for the selected backup:\n%s", frame)
	}
	assertDialogButton(t, m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight()), "Cancel", true)
	press(m, tea.KeyEnter, "")
	if len(repo.deleted) != 0 || m.operation != "" || m.focus != "details" {
		t.Fatal("default Cancel mutated the repository or lost preview focus")
	}
	press(m, 'd', "d")
	repo.stashRows = []gitrepo.Stash{other}
	m.Update(gitActionResult[stashesMsg](t, m.refreshStashes()))
	press(m, tea.KeyRight, "")
	gitActionResult[mutationMsg](t, press(m, tea.KeyEnter, ""))
	if len(repo.deleted) != 1 || !repo.deleted[0].SameEntry(backup) {
		t.Fatalf("deletion retargeted the changed selection: %v", repo.deleted)
	}
}

func TestStashAllCancelAndOptionalNote(t *testing.T) {
	for _, note := range []string{"", "Work in progress"} {
		m, repo := setup(t, 1)
		m.status.Dirty = true
		open := func() {
			m.openDialog("commands", "stash all")
			press(m, tea.KeyEnter, "")
		}
		open()
		if !strings.Contains(plain(m), "Optional note") {
			t.Fatal("stash note prompt not visible")
		}
		press(m, 'x', "x")
		press(m, tea.KeyEscape, "")
		if len(repo.stashed) != 0 || m.operation != "" {
			t.Fatal("cancel mutated the repo")
		}
		open()
		for _, c := range note {
			press(m, c, string(c))
		}
		result := gitActionResult[mutationMsg](t, press(m, tea.KeyEnter, ""))
		m.Update(result)
		if !slices.Equal(repo.stashed, []string{note}) || !strings.Contains(plain(m), "Changes saved in Stashes") {
			t.Fatal("stash did not submit the optional note and report success")
		}
	}
}
