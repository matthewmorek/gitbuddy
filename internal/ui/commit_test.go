package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/matthewmorek/gitbuddy/internal/gitrepo"
)

func commitSetup(t *testing.T) (*Model, *fakeRepository) {
	t.Helper()
	m, repo := setup(t, 3)
	repo.status.Entries = []gitrepo.WorkingCopyEntry{{Path: "a\n[*].txt", IndexStatus: "M", WorktreeStatus: "M"}}
	deliverRefresh(t, m, m.refresh(m.scope))
	return m, repo
}

func gitWriteResult(t *testing.T, cmd tea.Cmd) mutationMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a Git mutation")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("expected the serialized mutation and spinner")
	}
	result, ok := batch[1]().(mutationMsg)
	if !ok {
		t.Fatal("missing mutation result")
	}
	return result
}

func TestCommitFocusAndWorkingCopyShortcutIsolation(t *testing.T) {
	m, repo := commitSetup(t)
	key := func(code rune, text string) tea.Cmd { return press(m, code, text) }
	space := func() tea.Cmd { return key(tea.KeySpace, " ") }
	reverse := func() { m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}) }
	key('c', "c")
	if m.modalKind() != "" || space() != nil {
		t.Fatal("history handled a Working copy shortcut")
	}
	deliverRefresh(t, m, key('2', "2")().(tea.BatchMsg)[0])
	if !strings.Contains(plain(m), "Space Stage remaining changes") {
		t.Fatal("missing mixed-file hint")
	}
	key(tea.KeyTab, "")
	if m.focus != "details" || space() != nil {
		t.Fatal("Space staged from the details pane")
	}
	key('c', "c")
	d := m.modals.current().commit
	key(tea.KeyBackspace, "")
	if m.modalKind() != modalCommit || d.focus != commitTitle {
		t.Fatal("empty Title Backspace left the input")
	}
	for _, want := range []commitFocus{commitSubmit, commitCancel, commitDescription, commitTitle} {
		reverse()
		if d.focus != want {
			t.Fatalf("reverse focus: got %d, want %d", d.focus, want)
		}
	}
	for _, letter := range "fcq" {
		key(letter, string(letter))
	}
	space()
	key(tea.KeyEnter, "")
	if d.focus != commitDescription || d.title.Value() != "fcq " {
		t.Fatal("title keys escaped the form or Enter did not move to Description")
	}
	key(tea.KeyBackspace, "")
	key('q', "q")
	key(tea.KeyEnter, "")
	if d.focus != commitDescription || string(d.description.text) != "q\n" || m.closing {
		t.Fatal("Description did not retain focus and text")
	}
	key(tea.KeyTab, "")
	if d.focus != commitCancel || space() != nil || m.modalKind() != "" ||
		len(repo.commits) != 0 || len(repo.stageTargets) != 0 || repo.fetched != 0 {
		t.Fatal("Cancel or form input triggered a repository write")
	}
	key(tea.KeyTab, "")
	result := gitWriteResult(t, space())
	if len(repo.stageTargets) != 1 || repo.stageTargets[0].Entry.Path != repo.status.Entries[0].Path ||
		repo.stageTargets[0].Direction != gitrepo.StageRemaining {
		t.Fatalf("expected raw mixed-file target: %#v", repo.stageTargets)
	}
	m.Update(result)
	m.status.Remotes = nil
	key('f', "f")
	if m.operation != "" || !strings.Contains(m.notice, "No remotes") {
		t.Fatal("fetch alias lost no-remote eligibility")
	}
	m.status.Remotes = []string{"origin"}
	result = gitWriteResult(t, key('f', "f"))
	key('f', "f")
	if !result.fetch || repo.fetched != 1 || !strings.Contains(m.notice, "already running") {
		t.Fatal("fetch alias did not share mutation handling")
	}
}

func TestCommitUncappedPasteResizeAndRetry(t *testing.T) {
	m, repo := commitSetup(t)
	searchCommand(m, "commit…")
	press(m, tea.KeyEnter, "")
	d := m.modals.current().commit
	key := func(code rune) tea.Cmd { return press(m, code, "") }
	paste := func(content string) { m.Update(tea.PasteMsg{Content: content}) }
	title := strings.Repeat("界", 160)
	paste(title[:len(title)-len("界")])
	press(m, '界', "界")
	press(m, '界', "界")
	paste("界")
	if d.title.Value() != title || !strings.Contains(plain(m), "160/160") || !strings.Contains(plain(m), "▏") {
		t.Fatalf("title code-point limit or focus caret failed (%d runes):\n%s", len([]rune(d.title.Value())), plain(m))
	}
	key(tea.KeyEnter)
	prefix, suffix := strings.Repeat("before\r\n", 5050), strings.Repeat("after\r\n", 5050)
	paste(prefix + "# middle\r\n" + suffix + "TAIL")
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	for range 5050 {
		key(tea.KeyDown)
	}
	key(tea.KeyEnd)
	key(tea.KeyBackspace)
	paste("E")
	wantBody := strings.ReplaceAll(prefix+"# middlE\r\n"+suffix+"TAIL", "\r\n", "\n")
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	if !strings.Contains(plain(m), "# middlE▏") {
		t.Fatal("active edited line not visible after resize")
	}
	key(tea.KeyTab) // Cancel
	key(tea.KeyTab) // Commit
	repo.commitErr = errors.New("Hook rejected the commit")
	cmd := key(tea.KeyEnter)
	if _, read := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}); read != nil {
		t.Fatal("pending commit allowed the reviewed index to be refreshed")
	}
	key(tea.KeyEscape)
	if key(tea.KeyEnter) != nil || m.modalKind() != modalCommit ||
		strings.Contains(ansi.Strip(m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight())), "Cancel") {
		t.Fatal("pending commit accepted duplicate submission or suggested cancellation")
	}
	settle := func(result mutationMsg) {
		t.Helper()
		_, followup := m.Update(result)
		withTimer := followup().(tea.BatchMsg)
		withSpinner := withTimer[0]().(tea.BatchMsg)
		deliverRefresh(t, m, withSpinner[0])
	}
	settle(gitWriteResult(t, cmd))
	if !strings.Contains(plain(m), "Hook rejected") || d.title.Value() != title || d.focus != commitSubmit {
		t.Fatal("failure lost the draft, focus or reason")
	}
	repo.status.Entries = append(repo.status.Entries, gitrepo.WorkingCopyEntry{Path: "new", IndexStatus: "A"})
	repo.commitErr = &gitrepo.CommitStateChanged{State: repo.status.CommitState()}
	settle(gitWriteResult(t, key(tea.KeyEnter)))
	if !strings.Contains(plain(m), "2 staged files") || len(repo.commits) != 2 {
		t.Fatal("preflight did not update summary and wait for another submission")
	}
	repo.commitErr = nil
	result := gitWriteResult(t, press(m, tea.KeySpace, " "))
	last := repo.commits[2]
	if last.title != title || last.body != wantBody || last.state.Count != 2 {
		t.Fatal("submitted title, multiline body (including tail) or reviewed state changed")
	}
	settle(result)
	if m.modalKind() != "" || !strings.Contains(m.notice, "Commit created") {
		t.Fatal("success did not close the draft and notify")
	}
	m.openDialog(modalCommands, "")
	m.Update(result)
	if m.modalKind() != modalCommands {
		t.Fatal("old completion closed a different dialog")
	}
}

func TestCommitRefreshAfterExternalStagingRequiresExplicitSubmit(t *testing.T) {
	m, repo := commitSetup(t)
	repo.status.Entries = nil
	deliverRefresh(t, m, m.refresh(m.scope))
	m.openCommit()
	key := func(code rune) tea.Cmd { return press(m, code, "") }
	m.Update(tea.PasteMsg{Content: "Retained title"})
	key(tea.KeyEnter)
	m.Update(tea.PasteMsg{Content: "Retained description"})
	key(tea.KeyLeft)
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	if !strings.Contains(plain(m), "Ctrl+R Refresh") || !strings.Contains(plain(m), "0 staged files") {
		t.Fatal("the empty draft does not advertise refresh")
	}
	for range 2 {
		key(tea.KeyTab)
	}
	repo.status.Entries = []gitrepo.WorkingCopyEntry{{Path: "external", IndexStatus: "A"}}
	if key(tea.KeyEnter) != nil {
		t.Fatal("the stale empty summary allowed submission")
	}
	// Refresh from the description so the rendering also verifies that the
	// focused editor and its caret survive the read.
	for range 2 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	}
	_, read := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	if read == nil {
		t.Fatal("Ctrl+R did not request fresh status")
	}
	for range 2 {
		key(tea.KeyTab)
	}
	if key(tea.KeyEnter) != nil {
		t.Fatal("submit during refresh should neither run nor queue a commit")
	}
	for range 2 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	}
	_, followup := m.Update(read())
	view := plain(m)
	if followup != nil || len(repo.commits) != 0 || !strings.Contains(view, "1 staged file") ||
		!strings.Contains(view, "Retained descriptio▏n") {
		t.Fatalf("refresh submitted or lost the summary, text or focus:\n%s", view)
	}
	for range 2 {
		key(tea.KeyTab)
	}
	gitWriteResult(t, key(tea.KeyEnter))
	if len(repo.commits) != 1 || repo.commits[0].state.Count != 1 ||
		repo.commits[0].title != "Retained title" || repo.commits[0].body != "Retained description" {
		t.Fatalf("explicit submit did not use the refreshed summary and retained draft: %#v", repo.commits)
	}
}

func TestCommitAndCommandsFooterAtTerminalSizes(t *testing.T) {
	m, _ := commitSetup(t)
	for _, mode := range []string{"light", "dark"} {
		m.settings.Value.ColorMode = mode
		for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 18}, {Width: 80, Height: 24}, {Width: 120, Height: 32}} {
			m.Update(size)
			searchCommand(m, "commit…")
			panel := func() string { return ansi.Strip(m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight())) }
			if view := panel(); !strings.Contains(view, "▎  Commit…") || !strings.Contains(view, "Enter Select") {
				t.Fatalf("%s %dx%d: palette selection or footer missing:\n%s", mode, size.Width, size.Height, view)
			}
			press(m, tea.KeyEnter, "")
			for _, cue := range []string{"▎ ▏", "▎ Description", "▎ Cancel", "▎ Commit"} {
				view := panel()
				for _, want := range []string{cue, "Cancel", "Commit", "Enter a commit title."} {
					if !strings.Contains(view, want) {
						t.Fatalf("%s %dx%d: missing %q:\n%s", mode, size.Width, size.Height, want, view)
					}
				}
				for _, row := range strings.Split(view, "\n") {
					if ansi.StringWidth(row) != m.dialogWidth() {
						t.Fatalf("dialog body and footer are not full width: %q", row)
					}
				}
				press(m, tea.KeyTab, "")
			}
			press(m, tea.KeyEscape, "")
		}
	}
}
