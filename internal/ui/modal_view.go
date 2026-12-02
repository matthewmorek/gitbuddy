package ui

import (
	"fmt"
	"math"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"github.com/charmbracelet/x/ansi"
	"github.com/matthewmorek/gitbuddy/internal/palette"
)

const (
	modalBack     = "Backspace Back · Esc Close"
	modalTextBack = "Backspace (empty) Back · Esc Close"
)

// Rendering and keyboard scrolling share the same cell width and row budget.
func (m *Model) diagnosticRows(width, room int) []string {
	messages := m.warningMessages()
	if len(messages) == 0 {
		messages = []string{"No errors or warnings"}
	}
	var rows []string
	for _, text := range messages {
		wrapped := wrapModalText(text, width)
		if room >= 3 {
			wrapped = boundedMessage(wrapped, width, len(wrapped)+2)
		}
		rows = append(rows, wrapped...)
	}
	return rows
}

func diagnosticLastTop(lines []string, room int) int {
	return max(0, len(lines)-max(1, room))
}

func wrapModalText(text string, width int) []string {
	if text == "" {
		return nil
	}
	return strings.Split(ansi.Wrap(safeText(text), max(1, width), ""), "\n")
}

func dialogInsets(width int) (padding, inner int) {
	padding = min(horizontalPadding, max(0, (width-1)/2))
	return padding, width - 2*padding
}

// The surrounding dialog or footer supplies the horizontal inset. Prefer
// padding the whole message, not each wrapped line. Drop the pair of blank
// rows only when the slot cannot hold both padding and a line of content.
func boundedMessage(wrapped []string, width, room int) []string {
	if len(wrapped) == 0 || room <= 0 {
		return nil
	}
	padded := room >= 3
	if padded {
		room -= 2
	}
	rows := fitWrappedText(wrapped, width, room)
	if padded {
		rows = append(append([]string{""}, rows...), "")
	}
	return rows
}

func renderMessage(rows []string, width int, fg, bg string) []string {
	out := make([]string, len(rows))
	fg = dialogForeground(fg, bg)
	for i, row := range rows {
		out[i] = line(row, width, fg, bg, false)
	}
	return out
}

type dialogFrame struct {
	padding, inner, body int
	header, footer       []string
}

func (m *Model) layoutDialog(page *modalPage, options []action, c palette.Colors, footerBG string, width, height int) dialogFrame {
	padding, inner := dialogInsets(width)
	hints, buttons := m.dialogControls(page, options, inner)
	// Protect the active body controls even when hints wrap at narrow widths.
	minBody, comfortableBody := 1, 3
	switch page.kind {
	case modalCommit:
		minBody, comfortableBody = 2, 10 // Two fields; normally also labels, summary and five editor rows.
		if len(m.commitMessages(page.commit)) > 0 {
			minBody, comfortableBody = 5, 13
		}
	case modalCommands, modalSettings, modalThemes:
		minBody, comfortableBody = 2, 6 // Search and selected row, with room for contextual help.
		if modalListWarning(page, options, m.settings.Warning) != "" {
			minBody, comfortableBody = 5, 9
		}
	case modalNumber:
		if page.validation != "" {
			minBody, comfortableBody = 4, 6
		}
	case modalStashNote:
		if m.stashDisabled(true) != "" {
			minBody, comfortableBody = 4, 6
		}
	case modalErrors:
		minBody = 3
		comfortableBody = len(m.diagnosticRows(inner, minBody))
	}
	minBody = min(minBody, max(1, height-2)) // Keep at least one action row when possible.
	footer := renderDialogFooter(c, footerBG, width, padding, max(0, height-1-minBody), hints, buttons)
	body := max(0, height-1-len(footer))
	spare := max(0, body-comfortableBody)
	header := []string{insetModalRow(line(modalTitle(page), inner, c.Text, c.Panel, true), padding, c.Text, c.Panel)}
	if spare >= 1 {
		header = append(header, line("", width, c.Text, c.Panel, false))
	}
	if spare >= 2 && len(footer) != 0 {
		footer = append([]string{line("", width, c.Text, footerBG, false)}, footer...)
	}
	if spare >= 3 {
		header = append([]string{line("", width, c.Text, c.Panel, false)}, header...)
	}
	if spare >= 4 && len(footer) != 0 {
		footer = append(footer, line("", width, c.Text, footerBG, false))
	}
	return dialogFrame{
		padding: padding, inner: inner, body: max(0, height-len(header)-len(footer)),
		header: header, footer: footer,
	}
}

func (m *Model) dialogView(c palette.Colors, width, height int) string {
	page := m.modals.current()
	c, footerBG := dialogSurfaces(c)
	options := m.options()
	frame := m.layoutDialog(page, options, c, footerBG, width, height)
	inner, room := frame.inner, frame.body
	var rows []string
	add := func(text string) { rows = append(rows, line(text, inner, c.Text, c.Panel, false)) }
	addWrapped := func(text string) {
		for _, row := range wrapModalText(text, inner) {
			add(row)
		}
	}
	if page.input != nil {
		rows = append(rows, renderModalInput(*page.input, c, inner))
	}
	switch page.kind {
	case modalCommit:
		rows = m.commitBody(page.commit, c, inner, room)
	case modalStashApply, modalStashDelete:
		add(stashSubject(page.stash))
		add(stashMetadata(page.stash))
		effect := "Restore the saved changes and keep the stash."
		if page.kind == modalStashDelete {
			effect = "Remove the selected stash without applying it."
		}
		addWrapped(effect)
	case modalErrors:
		lines := m.diagnosticRows(inner, room)
		start := min(page.top, diagnosticLastTop(lines, room))
		rows = renderMessage(lines[start:min(len(lines), start+room)], inner, errorColor(c), c.Panel)
	case modalNumber, modalStashNote:
		warning, description := page.validation, stashNoteDescription
		if page.kind == modalNumber {
			description = "Use a positive whole number (up to 9,007,199,254,740,991)."
			if page.setting == settingInterval {
				description = "Use a whole number from 1 to 1,440 minutes."
			}
		} else {
			warning = m.stashDisabled(true)
		}
		if warning == "" && room >= 4 {
			add("")
		}
		notice := boundedMessage(wrapModalText(warning, inner), inner, room-len(rows))
		rows = append(rows, renderMessage(notice, inner, errorColor(c), c.Panel)...)
		addWrapped(description)
	default:
		list := m.modalList(page, options, inner, room)
		if list.gap {
			add("")
		}
		end := min(len(list.rows), list.top+list.visible)
		for i := list.top; i < end; i++ {
			row := list.rows[i]
			if row.option.id != "" {
				rows = append(rows, modalOptionRow(page.kind, row.option, i == list.selected, inner, c))
			} else if row.heading != "" && i+1 < end {
				rows = append(rows, line(row.heading, inner, c.Accent, c.Panel, true))
			} else if i > list.top && i+1 < end {
				add("")
			}
		}
		if list.gap && len(list.rows) > 0 && len(list.notices) == 0 && len(list.help) > 0 {
			add("")
		}
		rows = append(rows, renderMessage(list.notices, inner, errorColor(c), c.Panel)...)
		for _, text := range list.help {
			add(text)
		}
	}
	out := frame.header
	for _, row := range rows[:min(room, len(rows))] {
		out = append(out, insetModalRow(row, frame.padding, c.Text, c.Panel))
	}
	return strings.Join(append(out, frame.footer...), "\n")
}

func renderModalInput(input textinput.Model, c palette.Colors, width int) string {
	focused := input.Focused()
	text, fg := input.Value(), c.Text
	if text == "" && input.Placeholder != "" {
		text, fg = input.Placeholder, c.Muted
	}
	if focused {
		text = dialogCaret([]rune(text), input.Position(), dialogFieldWidth(width))
	} else {
		text = safeLine(text)
	}
	return dialogFieldRow(text, fg, c, width, focused)
}

func dialogFieldInset(width int) int { return min(2, max(0, width-1)) }

func dialogFieldWidth(width int) int { return width - dialogFieldInset(width) }

// Pan the visible line around the insertion point, including after a resize
// without a keystroke. The model still owns editing and the underlying value.
func dialogCaret(text []rune, at, width int) string {
	left := safeLine(string(text[:at]))
	if cells := ansi.StringWidth(left); cells >= width {
		left = ansi.TruncateLeft(left, cells-width+1, "")
		// TruncateLeft can retain a wide grapheme crossing the boundary.
		left = ansi.Truncate(left, max(0, width-1), "")
	}
	right := safeLine(string(text[at:]))
	return left + "▏" + ansi.Truncate(right, max(0, width-ansi.StringWidth(left)-1), "…")
}

func dialogFieldRow(text, fg string, c palette.Colors, width int, focused bool) string {
	// Use a tonal field surface distinct from the panel and footer.
	bg := shadeDialogSurface(c.Panel, 22)
	if !darkSurface(palette.Colors{Background: c.Panel}) {
		bg = shadeDialogSurface(c.Panel, -12)
	}
	railFG := c.Muted
	if focused {
		railFG = c.Accent
	}
	inset := dialogFieldInset(width)
	return line("│ ", inset, railFG, bg, false) +
		line(text, width-inset, dialogForeground(fg, bg), bg, false)
}

func dialogSurfaces(c palette.Colors) (palette.Colors, string) {
	if darkSurface(palette.Colors{Background: c.Panel}) {
		return c, shadeDialogSurface(c.Panel, 12)
	}
	footer := c.Panel
	c.Panel = shadeDialogSurface(c.Panel, -9)
	return c, footer
}

func shadeDialogSurface(bg string, delta int) string {
	var r, g, b int
	_, _ = fmt.Sscanf(bg, "#%02x%02x%02x", &r, &g, &b)
	return fmt.Sprintf("#%02x%02x%02x", min(255, max(0, r+delta)), min(255, max(0, g+delta)), min(255, max(0, b+delta)))
}

func tintDialogSurface(bg, tint string) string {
	var r, g, b, tr, tg, tb int
	_, _ = fmt.Sscanf(bg, "#%02x%02x%02x", &r, &g, &b)
	_, _ = fmt.Sscanf(tint, "#%02x%02x%02x", &tr, &tg, &tb)
	return fmt.Sprintf("#%02x%02x%02x", (3*r+2*tr)/5, (3*g+2*tg)/5, (3*b+2*tb)/5)
}

func insetModalRow(row string, padding int, fg, bg string) string {
	edge := line("", padding, fg, bg, false)
	return edge + row + edge
}

// Derived surfaces and custom theme colors need not meet text contrast.
// Keep the theme foreground when it does; otherwise choose a readable neutral.
func dialogForeground(fg, bg string) string {
	luminance := func(hex string) float64 {
		var r, g, b int
		_, _ = fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b)
		linear := func(v int) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
	}
	background, foreground := luminance(bg)+0.05, luminance(fg)+0.05
	if max(background, foreground)/min(background, foreground) >= 4.5 {
		return fg
	}
	if background/0.05 >= 1.05/background {
		return "#000000"
	}
	return "#ffffff"
}

type dialogButtonRole int

const (
	dialogSecondary dialogButtonRole = iota
	dialogPrimary
	dialogDestructive
)

type dialogButton struct {
	label    string
	role     dialogButtonRole
	focused  bool
	disabled bool
}

func (b dialogButton) render(c palette.Colors, footerBG string) string {
	direction := 1
	if !darkSurface(palette.Colors{Background: footerBG}) {
		direction = -1
	}
	fg, active := c.Text, shadeDialogSurface(footerBG, direction*52)
	switch b.role {
	case dialogPrimary:
		active = c.Accent
	case dialogDestructive:
		active = errorColor(c)
	}
	bg := tintDialogSurface(footerBG, active)
	if b.focused {
		bg = active
	}
	// A disabled action can still receive keyboard focus, but never uses
	// the enabled fill. Bold marks focus independently of the theme colors.
	if b.disabled {
		fg, bg = c.Muted, shadeDialogSurface(footerBG, direction*8)
		if b.focused {
			bg = shadeDialogSurface(footerBG, direction*14)
		}
	}
	label := " " + b.label + " "
	return line(label, ansi.StringWidth(label), dialogForeground(fg, bg), bg, b.focused)
}

func renderDialogFooter(c palette.Colors, bg string, width, padding, room int, hints []string, buttons []dialogButton) []string {
	if room == 0 {
		return nil
	}
	inner := width - 2*padding
	textFG := dialogForeground(c.Text, bg)
	var controls []string
	focused := 0
	for i, button := range buttons {
		if button.focused {
			focused = i
		}
		controls = append(controls, button.render(c, bg))
	}
	var rows []string
	add := func(text string) {
		rows = append(rows, insetModalRow(line(text, inner, textFG, bg, false), padding, textFG, bg))
	}
	buttonsRow := strings.Join(controls, "  ")
	buttonsWidth := ansi.StringWidth(buttonsRow)
	if len(hints) == 1 && buttonsWidth > 0 && ansi.StringWidth(hints[0])+2+buttonsWidth <= inner {
		add(line(hints[0], inner-buttonsWidth, textFG, bg, false) + buttonsRow)
		return rows
	}
	switch {
	case buttonsWidth > 0 && buttonsWidth <= inner:
		controls = []string{strings.Repeat(" ", inner-buttonsWidth) + buttonsRow}
	case len(controls) > room:
		// When two stacked buttons cannot fit, keep the focused one.
		controls = controls[focused : focused+1]
	}
	for _, hint := range hints[:min(len(hints), room-len(controls))] {
		add(hint)
	}
	for _, button := range controls {
		add(button)
	}
	return rows
}

func (m *Model) dialogControls(page *modalPage, options []action, width int) ([]string, []dialogButton) {
	switch page.kind {
	case modalCommit:
		d := page.commit
		if d.pending {
			return wrapModalText("Committing…", width), nil
		}
		return wrapModalText("Tab / Shift+Tab Focus · Ctrl+R Refresh", width), []dialogButton{
			{label: "Cancel", focused: d.focus == commitCancel},
			{label: "Commit", role: dialogPrimary, focused: d.focus == commitSubmit, disabled: m.commitDisabled(d) != ""},
		}
	case modalStashApply, modalStashDelete:
		button := dialogButton{label: "Apply", role: dialogPrimary, focused: page.confirm}
		if page.kind == modalStashDelete {
			button.label, button.role = "Delete", dialogDestructive
		}
		return modalHints("←→ Choose · Enter Select", "Backspace/Esc Cancel", width),
			[]dialogButton{{label: "Cancel", focused: !page.confirm}, button}
	case modalErrors:
		return modalHints("↑↓ Scroll", modalBack, width), nil
	case modalNumber:
		return modalHints("Enter Save", modalTextBack, width), nil
	case modalStashNote:
		keys := ""
		if m.stashDisabled(true) == "" {
			keys = "Enter Stash"
		}
		return modalHints(keys, modalTextBack, width), nil
	default:
		return modalListHints(page, options, width), nil
	}
}

func modalTitle(page *modalPage) string {
	switch page.kind {
	case modalCommit:
		return "Commit"
	case modalSettings:
		return "Settings"
	case modalThemes:
		return "Theme"
	case modalNumber:
		if page.setting == settingInterval {
			return "Fetch interval (minutes)"
		}
		return "Maximum commits"
	case modalErrors:
		return "Errors and warnings"
	case modalStashNote:
		return "Stash all"
	case modalStashApply:
		return "Apply stash?"
	case modalStashDelete:
		return "Delete stash?"
	default:
		return "Commands"
	}
}

func modalHints(keys, back string, width int) []string {
	if keys == "" {
		return wrapModalText(back, width)
	}
	hint := keys + " · " + back
	if ansi.StringWidth(hint) > width {
		hint = keys + "\n" + back
	}
	return wrapModalText(hint, width)
}

type modalListRow struct {
	heading string
	option  action
}

type modalListLayout struct {
	rows                   []modalListRow
	top, visible, selected int
	help, notices          []string
	gap                    bool
}

func (m *Model) keepModalSelectionVisible(page *modalPage, options []action) {
	c, footer := dialogSurfaces(m.colors())
	frame := m.layoutDialog(page, options, c, footer, m.dialogWidth(), m.dialogHeight())
	page.top = m.modalList(page, options, frame.inner, frame.body).top
}

func modalListHints(page *modalPage, options []action, width int) []string {
	back, keys := modalTextBack, ""
	if page.kind == modalCommands {
		back = "Esc Close" // Empty Commands is the root, not a back action.
	}
	if len(options) > 0 {
		option := options[page.selection(options)]
		keys = "↑↓ Select"
		switch page.kind {
		case modalSettings:
			switch option.id {
			case settingTheme:
				keys += " · ←→ Cycle · Enter Pick"
			case settingColorMode:
				keys += " · ←→ Cycle"
			case settingMax, settingInterval:
				keys += " · ←→ Adjust · Enter Edit"
			default:
				keys += " · ←→ Toggle"
			}
		default:
			if option.disabled == "" {
				keys += " · Enter Select"
			}
		}
	}
	return modalHints(keys, back, width)
}

func modalListWarning(page *modalPage, options []action, settingsWarning string) string {
	if page.kind == modalSettings {
		return settingsWarning
	}
	if len(options) > 0 {
		return options[page.selection(options)].disabled
	}
	return ""
}

// Reserve the selected row before allocating room for contextual help.
func (m *Model) modalList(page *modalPage, options []action, width, room int) modalListLayout {
	layout := modalListLayout{}
	description := "No matching " + page.kind + "."
	warning := modalListWarning(page, options, m.settings.Warning)
	if len(options) > 0 {
		choice := page.selection(options)
		group := ""
		for i, option := range options {
			if page.kind == modalSettings && group != option.category {
				if group != "" {
					layout.rows = append(layout.rows, modalListRow{})
				}
				group = option.category
				layout.rows = append(layout.rows, modalListRow{heading: group})
			}
			if i == choice {
				layout.selected = len(layout.rows)
			}
			layout.rows = append(layout.rows, modalListRow{option: option})
		}
		description = options[choice].description
	}
	available := max(0, room-1) // search input
	layout.gap = room >= 7 && len(options) > 0 && warning == ""
	if layout.gap {
		available -= 2 // gaps before the list and before its contextual help
	}
	minList := 0
	if available > 0 && len(options) > 0 {
		minList = 1
	}
	helpRoom := max(0, available-minList)
	layout.notices = boundedMessage(wrapModalText(warning, width), width, min(5, helpRoom))
	layout.help = fitModalText(description, width, min(4, helpRoom-len(layout.notices)))
	layout.visible = max(minList, available-len(layout.help)-len(layout.notices))
	if page.kind != modalSettings {
		layout.visible = min(12, layout.visible)
	}
	layout.top = max(0, min(page.top, layout.selected, len(layout.rows)-layout.visible))
	if layout.visible > 0 {
		layout.top = max(layout.top, layout.selected-layout.visible+1)
	}
	return layout
}

func fitModalText(text string, width, limit int) []string {
	return fitWrappedText(wrapModalText(text, width), width, limit)
}

func fitWrappedText(rows []string, width, limit int) []string {
	if limit <= 0 {
		return nil
	}
	if len(rows) > limit {
		rows = append([]string(nil), rows[:limit]...)
		rows[limit-1] = ansi.Truncate(rows[limit-1]+"…", width, "…")
	}
	return rows
}

func modalOptionRow(kind string, a action, selected bool, width int, c palette.Colors) string {
	bg, marker := c.Panel, " "
	if selected {
		bg, marker = c.Selection, "▎"
	}
	fg, markerFG := c.Text, c.Accent
	if a.disabled != "" {
		fg, markerFG = c.Muted, c.Muted
	}
	prefix := line(marker, 1, markerFG, bg, false) + line("", horizontalPadding, fg, bg, false)
	width = max(0, width-1-horizontalPadding)
	title := safeLine(a.title)
	if kind == modalSettings {
		left, right := "  ", "  "
		if selected {
			left, right = "‹ ", " ›"
		}
		// Short values always fit. Give long theme names the remaining space
		// after the label and controls, rather than letting them hide the row.
		value := ansi.Truncate(safeLine(a.value), max(0, width-min(ansi.StringWidth(title), width/2)-6), "…")
		fgValue := c.Muted
		if selected {
			fgValue = c.Text
		}
		return prefix + line(title, max(0, width-4-ansi.StringWidth(value)), fg, bg, false) +
			line(left, 2, c.Accent, bg, false) + line(value, ansi.StringWidth(value), fgValue, bg, false) +
			line(right, 2, c.Accent, bg, false)
	}
	suffix := a.category
	if a.value != "" {
		suffix = a.value
		if a.category != "" {
			suffix += " · " + a.category
		}
	}
	if a.shortcut != "" {
		suffix = a.shortcut + " · " + suffix
	}
	return prefix + columns(title, safeLine(suffix), width, max(1, width*45/100), fg, c.Muted, bg)
}
