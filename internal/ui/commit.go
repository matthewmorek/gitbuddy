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
	height := 0
	if d.focus == commitDescription && (msg.String() == "pgup" || msg.String() == "pgdown") {
		c, footer := dialogSurfaces(m.colors())
		frame := m.layoutDialog(m.modals.current(), nil, c, footer, m.dialogWidth(), m.dialogHeight())
		height = m.layoutCommit(d, frame.inner, frame.body).editorRows
	}
	return d.updateInput(msg, max(1, height))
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
	text     []rune
	caret    int
	newlines int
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
	b.newlines += strings.Count(text, "\n")
}

func (b *commitDescriptionBuffer) deleteAtCaret() {
	if b.caret == len(b.text) {
		return
	}
	if b.text[b.caret] == '\n' {
		b.newlines--
	}
	b.text = slices.Delete(b.text, b.caret, b.caret+1)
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
				b.deleteAtCaret()
			}
		case "delete":
			b.deleteAtCaret()
		default:
			b.insert(msg.Text)
		}
	}
}

func (b *commitDescriptionBuffer) rows(width, height int, focused bool) []string {
	if height == 0 {
		return nil
	}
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
			rows[i] = dialogCaret(b.text[at:end], b.caret-at, width)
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

// The editor pans long lines horizontally. Only actual newlines add rows,
// counted during edits so layout doesn't need to read offscreen text.
func (b *commitDescriptionBuffer) desiredRows(limit int) int {
	return min(limit, max(5, b.newlines+1))
}

type commitLayout struct {
	editorRows                int
	title, titleLabel         bool
	descriptionLabel, summary bool
	gaps                      int
	notices                   []string
}

func (m *Model) commitMessages(d *commitDraft) []string {
	var messages []string
	if d.rejection != "" {
		messages = append(messages, d.rejection)
	}
	if blocked := m.commitDisabled(d); !d.pending && blocked != "" {
		messages = append(messages, blocked)
	}
	return messages
}

func (m *Model) layoutCommit(d *commitDraft, width, room int) commitLayout {
	layout := commitLayout{}
	if room <= 0 {
		return layout
	}
	if room == 1 && d.focus != commitDescription {
		layout.title = true
		return layout
	}
	if room == 1 {
		layout.editorRows = 1
		return layout
	}
	layout.title = true
	messages := m.commitMessages(d)
	// Reserve both fields and the staged summary before padding notices or
	// adding labels. With only three rows, keep the reason if there is one.
	reserved := 2
	if room >= 3+min(1, len(messages)) {
		layout.summary = true
		reserved++
	}
	for _, message := range messages {
		available := room - reserved - len(layout.notices)
		if available <= 0 {
			break
		}
		budget := min(available, max(3, min(5, available-6)))
		layout.notices = append(layout.notices, boundedMessage(wrapModalText(message, width), width, budget)...)
	}
	spare := room - reserved - len(layout.notices)
	layout.titleLabel = spare >= 2 || spare == 1 && d.focus != commitDescription
	layout.descriptionLabel = spare >= 2 || spare == 1 && d.focus == commitDescription
	editorRoom := 1 + max(0, spare-2)
	layout.gaps = min(2, max(0, editorRoom-5))
	layout.editorRows = d.description.desiredRows(editorRoom - layout.gaps)
	return layout
}

func (m *Model) commitBody(d *commitDraft, c palette.Colors, width, room int) []string {
	layout := m.layoutCommit(d, width, room)
	var rows []string
	add := func(text string) {
		rows = append(rows, line(text, width, c.Text, c.Panel, false))
	}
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
	if layout.summary {
		add(fmt.Sprintf("%d staged %s · %s", d.state.Count, noun, branch))
	}
	if layout.gaps >= 2 {
		add("")
	}
	if layout.titleLabel {
		legend := fmt.Sprintf("%d/%d", utf8.RuneCountInString(d.title.Value()), gitrepo.CommitTitleLimit)
		rows = append(rows, columns("Title", legend, width, 8, c.Text, c.Text, c.Panel))
	}
	if layout.title {
		rows = append(rows, renderModalInput(d.title, c, width))
	}
	if layout.gaps >= 1 {
		add("")
	}
	if layout.descriptionLabel {
		add("Description (optional)")
	}
	focused := d.focus == commitDescription
	for _, row := range d.description.rows(dialogFieldWidth(width), layout.editorRows, focused) {
		rows = append(rows, dialogFieldRow(row, c.Text, c, width, focused))
	}
	return append(rows, renderMessage(layout.notices, width, errorColor(c), c.Panel)...)
}
