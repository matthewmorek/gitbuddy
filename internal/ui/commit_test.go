package ui

import (
	"errors"
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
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
	repo.commitErr = errors.New("Hook rejected the commit\nReview the hook output")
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
	assertPaddedMessage(t, m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight()), horizontalPadding,
		"Hook rejected the commit", "Review the hook output")
	repo.status.Entries = append(repo.status.Entries, gitrepo.WorkingCopyEntry{Path: "new", IndexStatus: "A"})
	repo.status.Branch = "retry-branch"
	repo.commitErr = &gitrepo.CommitStateChanged{State: repo.status.CommitState()}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	settle(gitWriteResult(t, key(tea.KeyEnter)))
	dialog := m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight())
	view := ansi.Strip(dialog)
	if !strings.Contains(view, "2 staged files · retry-branch") ||
		!strings.Contains(view, "The checkout or staged files changed.") || len(repo.commits) != 2 {
		t.Fatalf("preflight did not show the updated summary and rejection or wait for another submission:\n%s", view)
	}
	assertDialogButton(t, dialog, "Cancel", false)
	assertDialogButtonFill(t, dialog, "Commit", m.colors().Accent, true)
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

func assertDialogButton(t *testing.T, view, label string, focused bool) color.Color {
	t.Helper()
	label = " " + label + " "
	rows := uv.NewStyledString(view).Lines(ansi.GraphemeWidth)
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		plain := ansi.Strip(row.String())
		start := strings.LastIndex(plain, label)
		if start < 0 {
			continue
		}
		at := ansi.StringWidth(plain[:start])
		bg := row[at].Style.Bg
		for i, cell := range row[at : at+len(label)] {
			if bg == nil || cell.Style.Bg != bg {
				t.Fatalf("%q has inconsistent fill at cell %d", label, i)
			}
			if cell.Content != " " && (cell.Style.Attrs&uv.AttrBold != 0) != focused {
				t.Fatalf("%q focus must be indicated by bold text (focused: %t)", label, focused)
			}
		}
		return bg
	}
	t.Fatalf("missing button %q:\n%s", label, ansi.Strip(view))
	return nil
}

func assertDialogButtonFill(t *testing.T, view, label, fill string, focused bool) {
	t.Helper()
	got := assertDialogButton(t, view, label, focused)
	if color.RGBAModel.Convert(got) != color.RGBAModel.Convert(lipgloss.Color(fill)) {
		t.Fatalf("%q has fill %v, want %s", label, got, fill)
	}
}

func TestCommitAndCommandsFooterAtTerminalSizes(t *testing.T) {
	m, _ := commitSetup(t)
	for _, mode := range []string{"light", "dark"} {
		m.settings.Value.ColorMode = mode
		for _, size := range []tea.WindowSizeMsg{{Width: 60, Height: 12}, {Width: 80, Height: 24}, {Width: 120, Height: 32}} {
			m.Update(size)
			searchCommand(m, "commit…")
			panel := func() string { return m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight()) }
			if view := ansi.Strip(panel()); !strings.Contains(view, "▎  Commit…") || !strings.Contains(view, "Enter Select") {
				t.Fatalf("%s %dx%d: palette selection or footer missing:\n%s", mode, size.Width, size.Height, view)
			}
			press(m, tea.KeyEnter, "")
			buttonRow := func(view string) string {
				t.Helper()
				for _, row := range strings.Split(view, "\n") {
					if strings.Contains(ansi.Strip(row), " Cancel ") {
						return row
					}
				}
				t.Fatalf("%s %dx%d: missing action row:\n%s", mode, size.Width, size.Height, ansi.Strip(view))
				return ""
			}
			resting := ansi.Strip(buttonRow(panel()))
			_, footerBG := dialogSurfaces(m.colors())
			if strings.ContainsAny(resting, "[▎]") {
				t.Fatalf("footer still has an outline or focus gutter: %q", resting)
			}
			cancelResting := assertDialogButton(t, buttonRow(panel()), "Cancel", false)
			disabled := assertDialogButton(t, buttonRow(panel()), "Commit", false)
			if cancelResting == disabled || color.RGBAModel.Convert(cancelResting) == color.RGBAModel.Convert(lipgloss.Color(footerBG)) {
				t.Fatal("enabled secondary and disabled action need distinct surfaces")
			}
			for focus := commitTitle; focus <= commitSubmit; focus++ {
				rendered := panel()
				view := ansi.Strip(rendered)
				for _, want := range []string{" Cancel ", " Commit ", "Enter a commit title."} {
					if !strings.Contains(view, want) {
						t.Fatalf("%s %dx%d: missing %q:\n%s", mode, size.Width, size.Height, want, view)
					}
				}
				row := buttonRow(rendered)
				if ansi.Strip(row) != resting {
					t.Fatalf("moving focus changed footer geometry: %q, want %q", ansi.Strip(row), resting)
				}
				if fill := assertDialogButton(t, row, "Cancel", focus == commitCancel); (fill != cancelResting) != (focus == commitCancel) {
					t.Fatal("Cancel did not change surface with focus")
				}
				assertDialogButton(t, row, "Commit", focus == commitSubmit)
				fields := 0
				cells := uv.NewStyledString(rendered).Lines(ansi.GraphemeWidth)
				for _, fieldRow := range cells {
					if len(fieldRow) <= horizontalPadding+1 || fieldRow[horizontalPadding].Content != "│" {
						continue
					}
					rail := fieldRow[horizontalPadding]
					wantFG := m.colors().Muted
					selected := focus == commitTitle && fields == 0 || focus == commitDescription && fields > 0
					if selected {
						wantFG = m.colors().Accent
					}
					if fieldRow[horizontalPadding+1].Content != " " || rail.Style.Fg == nil ||
						color.RGBAModel.Convert(rail.Style.Fg) != color.RGBAModel.Convert(lipgloss.Color(wantFG)) ||
						strings.Contains(fieldRow.String(), "▏") != (selected && fields <= 1) {
						t.Fatalf("rail or caret changed incorrectly:\n%s", view)
					}
					fields++
				}
				if fields < 2 {
					t.Fatalf("missing fields with a stable rail:\n%s", view)
				}
				for _, row := range strings.Split(view, "\n") {
					if ansi.StringWidth(row) != m.dialogWidth() {
						t.Fatalf("dialog body and footer are not full width: %q", row)
					}
				}
				press(m, tea.KeyTab, "")
			}
			modalType(m, "Update staged file")
			enabled := assertDialogButton(t, buttonRow(panel()), "Commit", false)
			if enabled == disabled {
				t.Fatal("enabling Commit did not change its surface")
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
			row := buttonRow(panel())
			assertDialogButtonFill(t, row, "Commit", m.colors().Accent, true)
			if ansi.Strip(row) != resting {
				t.Fatalf("enabled Commit lost its focus cue or shifted the footer: %q", ansi.Strip(row))
			}
			press(m, tea.KeyEscape, "")
		}
	}
}

func TestCommitDescriptionFitsDraftAndKeepsCaretOnResize(t *testing.T) {
	m, _ := commitSetup(t)
	m.openCommit()
	m.Update(tea.PasteMsg{Content: "Draft title"})
	press(m, tea.KeyEnter, "")
	rows := func() []string {
		return strings.Split(ansi.Strip(m.dialogView(m.colors(), m.dialogWidth(), m.dialogHeight())), "\n")
	}
	editor := func(view []string) []string {
		for i, row := range view {
			if strings.Contains(row, "Description (optional)") {
				start, end := i+1, i+1
				for end < len(view) && strings.HasPrefix(view[end], "  │ ") {
					end++
				}
				return view[start:end]
			}
		}
		t.Fatal("description label not rendered")
		return nil
	}
	initial := rows()
	if got := len(editor(initial)); got != 5 || len(initial) >= m.dialogHeight() {
		t.Fatalf("empty description uses %d rows in a %d-line dialog", got, len(initial))
	}
	longLine := strings.Repeat("界", 96)
	m.Update(tea.PasteMsg{Content: longLine})
	if got := len(editor(rows())); got != 5 {
		t.Fatalf("panning a long line should not grow the editor, got %d rows", got)
	}
	suffix := strings.Repeat("\nrow", 7) + "\nend"
	m.Update(tea.PasteMsg{Content: suffix})
	if got := len(editor(rows())); got != 9 {
		t.Fatalf("nine logical lines should grow the editor to nine rows, got %d", got)
	}

	m.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	compact := rows()
	if view := strings.Join(compact, "\n"); len(compact) > m.dialogHeight() ||
		!strings.Contains(view, "end▏") || !strings.Contains(view, "Cancel") {
		t.Fatalf("compact dialog lost its caret or actions:\n%s", view)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	press(m, tea.KeyEnd, "")
	press(m, tea.KeyDelete, "") // Join the first two lines.
	if got := len(editor(rows())); got != 8 {
		t.Fatalf("forward-deleting a newline should shrink the editor to eight rows, got %d", got)
	}
	press(m, tea.KeyEnter, "") // Restore the newline before removing the suffix.
	if got := len(editor(rows())); got != 9 {
		t.Fatalf("inserting a newline should grow the editor back to nine rows, got %d", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	for range len(suffix) {
		press(m, tea.KeyBackspace, "")
	}
	if got := len(editor(rows())); got != 5 || string(m.modals.current().commit.description.text) != longLine {
		t.Fatalf("deleting extra lines did not restore the five-row viewport and preserve the draft")
	}
}
