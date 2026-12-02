package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/matthewmorek/gitbuddy/internal/gitrepo"
	"github.com/matthewmorek/gitbuddy/internal/palette"
)

type commitFocus int

const (
	commitTitle commitFocus = iota
	commitDescription
	commitCancel
	commitSubmit
)

type commitDraft struct {
	title       textinput.Model
	description commitDescriptionBuffer
	focus       commitFocus
	state       gitrepo.CommitState
	pending     bool
	refreshing  bool
	awaiting    bool // Opened while the first status read was pending.
	rejection   string
}

func (m *Model) openCommit() tea.Cmd {
	title := textinput.New()
	title.Prompt = ""
	title.CharLimit = gitrepo.CommitTitleLimit
	cmd := title.Focus()
	m.modals.push(modalPage{kind: modalCommit, commit: &commitDraft{
		title: title, state: m.status.CommitState(), awaiting: m.statusLoading,
	}}, "")
	return cmd
}

func (m *Model) commitDisabled(d *commitDraft) string {
	switch {
	case d.pending:
		return "Committing…"
	case d.refreshing:
		return "Refreshing staged files…"
	case m.mutationBusy() != "":
		return m.mutationBusy()
	case m.statusLoading:
		return "Wait for repository status to load."
	case m.statusFailure != "":
		return "Repository status is unavailable. Press Ctrl+R to retry."
	case d.state.Blocked != "":
		return d.state.Blocked
	case d.state.Count == 0:
		return "Stage changes before committing."
	default:
		return gitrepo.CommitTitleError(d.title.Value())
	}
}

func (m *Model) commitKey(d *commitDraft, msg tea.KeyPressMsg) tea.Cmd {
	if d.pending {
		return nil
	}
	switch msg.String() {
	case "esc":
		m.modals.dismiss()
		return nil
	case "ctrl+r":
		return m.refreshCommitStatus(d)
	case "tab", "shift+tab":
		delta := commitFocus(1)
		if msg.String() == "shift+tab" {
			delta = 3
		}
		return d.setFocus((d.focus + delta) % 4)
	case "enter", "space":
		switch d.focus {
		case commitCancel:
			m.modals.dismiss()
			return nil
		case commitSubmit:
			if m.commitDisabled(d) != "" {
				return nil
			}
			title, body, state, repo := d.title.Value(), string(d.description.text), d.state, m.repo
			d.pending, d.rejection = true, ""
			return m.runMutation("Committing", func(ctx context.Context) mutationMsg {
				return mutationMsg{draft: d, err: repo.CommitStaged(ctx, state, title, body), success: "Commit created"}
			})
		case commitTitle:
			if msg.String() == "enter" {
				return d.setFocus(commitDescription)
			}
		}
	}
	return d.updateInput(msg, commitDescriptionHeight(m.dialogHeight()))
}

func (d *commitDraft) setFocus(focus commitFocus) tea.Cmd {
	d.focus = focus
	if focus == commitTitle {
		return d.title.Focus()
	}
	d.title.Blur()
	return nil
}

func (d *commitDraft) updateInput(msg tea.Msg, height int) tea.Cmd {
	if d.pending {
		return nil
	}
	switch d.focus {
	case commitTitle:
		var cmd tea.Cmd
		d.title, cmd = d.title.Update(msg)
		return cmd
	case commitDescription:
		d.description.update(msg, height)
	}
	return nil
}

func (m *Model) finishCommit(msg mutationMsg) {
	page := m.modals.current()
	if page == nil || page.commit != msg.draft {
		return
	}
	if msg.err == nil {
		m.modals.dismiss()
		return
	}
	d := page.commit
	d.pending, d.rejection = false, msg.err.Error()
	var changed *gitrepo.CommitStateChanged
	if errors.As(msg.err, &changed) {
		d.state = changed.State
	}
}

// Commit has an uncapped rune buffer. The viewport only reads the logical
// lines around the caret; long lines pan horizontally without altering text.
type commitDescriptionBuffer struct {
	text  []rune
	caret int
}

func (b *commitDescriptionBuffer) start(at int) int {
	for at > 0 && b.text[at-1] != '\n' {
		at--
	}
	return at
}

func (b *commitDescriptionBuffer) end(at int) int {
	for at < len(b.text) && b.text[at] != '\n' {
		at++
	}
	return at
}

func (b *commitDescriptionBuffer) insert(text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	input := []rune(text)
	b.text = slices.Insert(b.text, b.caret, input...)
	b.caret += len(input)
}

func (b *commitDescriptionBuffer) moveLines(delta int) {
	start := b.start(b.caret)
	column := b.caret - start
	for ; delta < 0 && start > 0; delta++ {
		start = b.start(start - 1)
	}
	for ; delta > 0; delta-- {
		end := b.end(start)
		if end == len(b.text) {
			break
		}
		start = end + 1
	}
	b.caret = min(start+column, b.end(start))
}

func (b *commitDescriptionBuffer) update(msg tea.Msg, height int) {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		b.insert(msg.Content)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "enter":
			b.insert("\n")
		case "left":
			b.caret = max(0, b.caret-1)
		case "right":
			b.caret = min(len(b.text), b.caret+1)
		case "home", "ctrl+a":
			b.caret = b.start(b.caret)
		case "end", "ctrl+e":
			b.caret = b.end(b.caret)
		case "ctrl+home":
			b.caret = 0
		case "ctrl+end":
			b.caret = len(b.text)
		case "up":
			b.moveLines(-1)
		case "down":
			b.moveLines(1)
		case "pgup":
			b.moveLines(-height)
		case "pgdown":
			b.moveLines(height)
		case "backspace":
			if b.caret > 0 {
				b.caret--
				b.text = slices.Delete(b.text, b.caret, b.caret+1)
			}
		case "delete":
			if b.caret < len(b.text) {
				b.text = slices.Delete(b.text, b.caret, b.caret+1)
			}
		default:
			b.insert(msg.Text)
		}
	}
}

func commitDescriptionHeight(dialogHeight int) int { return max(1, dialogHeight-11) }

func (b *commitDescriptionBuffer) rows(width, height int, focused bool) []string {
	active := b.start(b.caret)
	at := active
	for range height - 1 {
		if at == 0 {
			break
		}
		at = b.start(at - 1)
	}
	rows := make([]string, height)
	for i := range rows {
		end := b.end(at)
		if focused && at == active {
			rows[i] = commitCaret(b.text[at:end], b.caret-at, width)
		} else {
			rows[i] = safeLine(string(b.text[at:end]))
		}
		if end == len(b.text) {
			break
		}
		at = end + 1
	}
	return rows
}

func commitCaret(text []rune, at, width int) string {
	left := safeLine(string(text[:at]))
	if cells := ansi.StringWidth(left); cells >= width {
		left = ansi.TruncateLeft(left, cells-width+1, "")
		// TruncateLeft can retain a wide grapheme crossing the boundary.
		left = ansi.Truncate(left, max(0, width-1), "")
	}
	right := safeLine(string(text[at:]))
	return left + "▏" + ansi.Truncate(right, max(0, width-ansi.StringWidth(left)-1), "…")
}

func (m *Model) commitBody(d *commitDraft, c palette.Colors, width, room int, descriptionHeight int) []string {
	branch := safeLine(d.state.Branch)
	if branch == "" {
		branch = "detached HEAD"
		if d.state.Head == "" {
			branch = "checkout"
		}
	} else if d.state.Head == "" {
		branch += " (first commit)"
	}
	noun := "files"
	if d.state.Count == 1 {
		noun = "file"
	}
	bg := c.Panel
	legend := fmt.Sprintf("%d/%d", utf8.RuneCountInString(d.title.Value()), gitrepo.CommitTitleLimit)
	title := "  " + safeLine(d.title.Value())
	if d.focus == commitTitle {
		title = "▎ " + commitCaret([]rune(d.title.Value()), d.title.Position(), width-2)
	}
	focused := d.focus == commitDescription
	descLabel := "Description (optional)"
	if focused {
		descLabel = "▎ " + descLabel
	}
	rows := []string{
		line(fmt.Sprintf("%d staged %s · %s", d.state.Count, noun, branch), width, c.Text, bg, false),
		columns("Title", legend, width, 8, c.Text, c.Text, bg),
		line(title, width, c.Text, bg, false),
		line(descLabel, width, c.Text, bg, false),
	}
	// Reserve an input row even on short terminals; keep the focused
	// description ahead of non-interactive summary and labels if necessary.
	if room < len(rows)+1 {
		if focused {
			rows = rows[max(0, len(rows)-room+1):]
		} else {
			rows = rows[min(1, len(rows)):min(3, len(rows))]
		}
	}
	for _, row := range d.description.rows(width, max(1, min(descriptionHeight, room-len(rows))), focused) {
		rows = append(rows, line(row, width, c.Text, bg, false))
	}
	reason := d.rejection
	if blocked := m.commitDisabled(d); blocked != "" {
		if reason != "" {
			reason += "\n"
		}
		reason += blocked
	}
	return append(rows, modalNotices(fitModalText(reason, width-2, room-len(rows)), c, width)...)
}
