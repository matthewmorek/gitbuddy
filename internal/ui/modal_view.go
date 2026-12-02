package ui

import (
	"fmt"
	"math"
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/matthewmorek/gitbuddy/internal/palette"
)

const (
	modalBack     = "Backspace Back · Esc Close"
	modalTextBack = "Backspace (empty) Back · Esc Close"
)

// Rendering and keyboard scrolling share the same wrapped diagnostic lines.
func (m *Model) errorLines() []string {
	text := m.warnings()
	if text == "" {
		text = "No errors or warnings"
	}
	return wrapModalText(text, messageWidth(m.dialogWidth()-2*horizontalPadding))
}

func wrapModalText(text string, width int) []string {
	if text == "" {
		return nil
	}
	return strings.Split(ansi.Wrap(safeText(text), max(1, width), ""), "\n")
}

func (m *Model) dialogView(c palette.Colors, width, height int) string {
	page := m.modals.current()
	padding := min(horizontalPadding, max(0, (width-1)/2))
	inner := max(1, width-2*padding)
	c, footer := dialogSurfaces(c)
	options := m.options()
	hints, buttons := m.dialogControls(page, options, inner)
	footerRows := renderDialogFooter(c, footer, width, padding, hints, buttons)
	// Buttons come last; spare vertical padding and then hints give way first.
	topPadding := 0
	if height >= 12 {
		topPadding = 1
	}
	footerRows = footerRows[max(0, len(footerRows)-max(0, height-2)):]
	room := max(1, height-topPadding-len(footerRows))
	rows := []string{line(modalTitle(page), inner, c.Text, c.Panel, true)}
	add := func(text string) { rows = append(rows, line(text, inner, c.Text, c.Panel, false)) }
	addWrapped := func(text string) {
		for _, row := range wrapModalText(text, inner) {
			add(row)
		}
	}
	spacious := room >= 9 && page.commit == nil
	if spacious {
		add("")
	}
	if page.input != nil {
		add(renderModalInput(*page.input, c, inner))
	}
	switch page.kind {
	case modalCommit:
		rows = append(rows, m.commitBody(page.commit, c, inner, room-len(rows), commitDescriptionHeight(height))...)
	case modalStashApply, modalStashDelete:
		add(stashSubject(page.stash))
		add(stashMetadata(page.stash))
		effect := "Restore the saved changes and keep the stash."
		if page.kind == modalStashDelete {
			effect = "Remove the selected stash without applying it."
		}
		addWrapped(effect)
	case modalErrors:
		lines := m.errorLines()
		start := min(page.top, len(lines)-1)
		end := min(len(lines), start+max(1, room-len(rows)-2))
		rows = append(rows, messageRows(lines[start:end], inner, c, c.Panel, errorColor(c))...)
	case modalNumber, modalStashNote:
		if spacious {
			add("")
		}
		if page.kind == modalNumber {
			rows = append(rows, modalNotices(wrapModalText(page.validation, inner-2), c, inner)...)
			bounds := "Use a positive whole number (up to 9,007,199,254,740,991)."
			if page.setting == settingInterval {
				bounds = "Use a whole number from 1 to 1,440 minutes."
			}
			addWrapped(bounds)
		} else {
			disabled := m.stashDisabled(true)
			rows = append(rows, modalNotices(fitModalText(disabled, inner-2, 3), c, inner)...)
			addWrapped(stashNoteDescription)
		}
	default:
		list := m.modalList(page, options, inner, room)
		if spacious {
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
		if spacious {
			add("")
		}
		rows = append(rows, modalNotices(list.notices, c, inner)...)
		for _, text := range list.help {
			add(text)
		}
	}
	if page.commit != nil {
		for len(rows) < room {
			add("")
		}
	}
	out := make([]string, 0, height)
	if topPadding != 0 {
		out = append(out, line("", width, c.Text, c.Panel, false))
	}
	for _, row := range rows[:min(room, len(rows))] {
		out = append(out, insetModalRow(row, padding, c.Text, c.Panel))
	}
	return strings.Join(append(out, footerRows...), "\n")
}

func renderModalInput(input textinput.Model, c palette.Colors, width int) string {
	input.SetWidth(max(1, width-1))
	styles := textinput.DefaultStyles(darkSurface(palette.Colors{Background: c.Panel}))
	styles.Focused.Text = lipgloss.NewStyle().Foreground(lipgloss.Color(c.Text)).Background(lipgloss.Color(c.Panel))
	styles.Focused.Placeholder = lipgloss.NewStyle().Foreground(lipgloss.Color(c.Muted)).Background(lipgloss.Color(c.Panel))
	styles.Cursor.Color = lipgloss.Color(c.Text)
	styles.Cursor.Blink = false
	input.SetStyles(styles)
	return input.View()
}

func dialogSurfaces(c palette.Colors) (palette.Colors, string) {
	var r, g, b int
	_, _ = fmt.Sscanf(c.Panel, "#%02x%02x%02x", &r, &g, &b)
	if darkSurface(palette.Colors{Background: c.Panel}) {
		return c, fmt.Sprintf("#%02x%02x%02x", min(255, r+12), min(255, g+12), min(255, b+12))
	}
	footer := c.Panel
	c.Panel = fmt.Sprintf("#%02x%02x%02x", max(0, r-9), max(0, g-9), max(0, b-9))
	return c, footer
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

type dialogButton struct {
	label    string
	focused  bool
	disabled bool
}

func renderDialogFooter(c palette.Colors, bg string, width, padding int, hints []string, buttons []dialogButton) []string {
	inner := max(1, width-2*padding)
	textFG, mutedFG := dialogForeground(c.Text, bg), dialogForeground(c.Muted, bg)
	var controls []string
	for _, button := range buttons {
		marker, fg := " ", textFG
		if button.focused {
			marker = "▎"
		}
		if button.disabled {
			fg = mutedFG
		}
		controls = append(controls, line(marker+" "+button.label+" ", len(button.label)+3, fg, bg, button.focused))
	}
	var rows []string
	add := func(text string) {
		rows = append(rows, insetModalRow(line(text, inner, textFG, bg, false), padding, textFG, bg))
	}
	buttonsRow := strings.Join(controls, "  ")
	if len(hints) == 1 && buttonsRow != "" && ansi.StringWidth(hints[0])+2+ansi.StringWidth(buttonsRow) <= inner {
		add(line(hints[0], inner-ansi.StringWidth(buttonsRow), textFG, bg, false) + buttonsRow)
		return rows
	}
	for _, hint := range hints {
		add(hint)
	}
	if buttonsRow != "" {
		if ansi.StringWidth(buttonsRow) <= inner {
			add(strings.Repeat(" ", inner-ansi.StringWidth(buttonsRow)) + buttonsRow)
		} else {
			for _, button := range controls {
				add(button)
			}
		}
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
			{"Cancel", d.focus == commitCancel, false},
			{"Commit", d.focus == commitSubmit, m.commitDisabled(d) != ""},
		}
	case modalStashApply, modalStashDelete:
		label := "Apply"
		if page.kind == modalStashDelete {
			label = "Delete"
		}
		return modalHints("←→ Choose · Enter Select", "Backspace/Esc Cancel", width),
			[]dialogButton{{"Cancel", !page.confirm, false}, {label, page.confirm, false}}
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

func modalNotices(text []string, c palette.Colors, width int) []string {
	rows := make([]string, 0, len(text))
	for _, row := range text {
		rows = append(rows, line("▎", 1, errorColor(c), c.Panel, false)+line(" "+row, width-1, c.Text, c.Panel, false))
	}
	return rows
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
}

func (m *Model) keepModalSelectionVisible(page *modalPage, options []action) {
	width := max(1, m.dialogWidth()-2*horizontalPadding)
	hints := modalListHints(page, options, width)
	padding := 0
	if m.dialogHeight() >= 12 {
		padding = 1
	}
	page.top = m.modalList(page, options, width, max(1, m.dialogHeight()-padding-len(hints))).top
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

// Reserve the selected row before allocating room for contextual help.
func (m *Model) modalList(page *modalPage, options []action, width, room int) modalListLayout {
	layout := modalListLayout{}
	description, warning := "No matching "+page.kind+".", ""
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
		description, warning = options[choice].description, options[choice].disabled
	}
	available := room - 2 // title and input
	if room >= 9 {
		available -= 3 // gaps around title, list and footer
	}
	minList := 1
	if len(options) == 0 {
		minList = 0
	}
	helpRoom := max(0, min(4, available-minList))
	noticeRoom := helpRoom
	if page.kind == modalSettings {
		warning, noticeRoom = m.settings.Warning, min(2, helpRoom)
	}
	layout.notices = fitModalText(warning, width-2, noticeRoom)
	layout.help = fitModalText(description, width, helpRoom-len(layout.notices))
	if page.kind == modalSettings && len(options) > 0 && len(layout.help) > 0 &&
		available-len(layout.help)-len(layout.notices) > minList {
		layout.help = append(layout.help, "") // Separate the description from the key legend.
	}
	layout.visible = max(minList, available-len(layout.help)-len(layout.notices))
	if page.kind != modalSettings {
		layout.visible = min(12, layout.visible)
	}
	layout.top = max(0, min(page.top, layout.selected, len(layout.rows)-layout.visible))
	layout.top = max(layout.top, layout.selected-layout.visible+1)
	return layout
}

func fitModalText(text string, width, limit int) []string {
	if limit <= 0 {
		return nil
	}
	rows := wrapModalText(text, width)
	if len(rows) > limit {
		rows = rows[:limit]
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
