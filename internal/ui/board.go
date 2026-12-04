package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"

	"github.com/raulvc/jira-kanban/internal/jira"
)

const minColWidth = 28

var spinnerFrames = []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}

// boardState holds the mutable navigation state of the board.
type boardState struct {
	data              jira.Board
	colIdx            int
	cardIdx           []int
	scrollOffset      []int
	statusMsg         string
	syncing           bool
	syncPhase         string
	syncFetched       int
	syncTotal         int
	spinnerFrame      int
	modal             *modalState
	filter            *filterState
	epicFilter        *epicFilterState
	detail            *detailState
	assigneePicker    *assigneePickerState
	createIssue       *createIssueState
	editIssue         *editIssueState
	history           *historyState
	search            *searchState
	memberFilter      string
	epicFilterVal     string
	sprintOn          bool
	sprintLoading     bool
	sprintKeys        map[string]bool
	sprintName        string
	sprintUnsupported bool
	groupEpic         bool
	qfPicker          *epicFilterState
	qfList            []jira.QuickFilter
	qfName            string
	qfLoading         bool
	qfKeys            map[string]bool
	currentUser      string
	accountID         string
	projectKey        string
	pendingSelect     string // key to select after next board reload
	hideEmpty         bool
	highlightKey      string // card key to highlight (e.g. from search)
}

func newBoardState(data jira.Board) *boardState {
	return &boardState{
		data:         data,
		cardIdx:      make([]int, len(data.Columns)),
		scrollOffset: make([]int, len(data.Columns)),
		projectKey:   deriveProjectKey(data),
	}
}

func deriveProjectKey(data jira.Board) string {
	for _, col := range data.Columns {
		for _, card := range col.Issues {
			if idx := strings.LastIndex(card.Key, "-"); idx > 0 {
				return card.Key[:idx]
			}
		}
	}
	return ""
}

func (s *boardState) selectedCard() *jira.Card {
	fd := s.filteredData()
	if s.colIdx >= len(fd.Columns) {
		return nil
	}
	col := fd.Columns[s.colIdx]
	if len(col.Issues) == 0 {
		return nil
	}
	origCol := fd.origIdx[s.colIdx]
	ci := s.cardIdx[origCol]
	if ci < 0 || ci >= len(col.Issues) {
		return nil
	}
	return &col.Issues[ci]
}

func (s *boardState) moveColumn(delta int) {
	fd := s.filteredData()
	next := s.colIdx + delta
	if next < 0 || next >= len(fd.Columns) {
		return
	}
	s.colIdx = next
	origCol := fd.origIdx[next]
	if s.cardIdx[origCol] >= len(fd.Columns[next].Issues) && len(fd.Columns[next].Issues) > 0 {
		s.cardIdx[origCol] = len(fd.Columns[next].Issues) - 1
	}
	s.statusMsg = ""
}

func (s *boardState) moveCard(delta int) {
	fd := s.filteredData()
	if s.colIdx >= len(fd.Columns) {
		return
	}
	issues := fd.Columns[s.colIdx].Issues
	if len(issues) == 0 {
		return
	}
	origCol := fd.origIdx[s.colIdx]
	next := s.cardIdx[origCol] + delta
	next = max(0, min(next, len(issues)-1))
	s.cardIdx[origCol] = next
	s.statusMsg = ""
}

func (s *boardState) jumpCard(end bool) {
	fd := s.filteredData()
	if s.colIdx >= len(fd.Columns) {
		return
	}
	issues := fd.Columns[s.colIdx].Issues
	if len(issues) == 0 {
		return
	}
	origCol := fd.origIdx[s.colIdx]
	if end {
		s.cardIdx[origCol] = len(issues) - 1
	} else {
		s.cardIdx[origCol] = 0
	}
	s.statusMsg = ""
}

// moveIssueToStatus moves a card from its current column to the column
// matching toStatus. It performs a local, optimistic update so the UI
// reflects the change immediately without waiting for a network round-trip.
func (s *boardState) moveIssueToStatus(issueKey, toStatus string) {
	// Find and remove from the source column.
	var card jira.Card
	srcCol := -1
	srcIdx := -1
	for ci, col := range s.data.Columns {
		for ii, c := range col.Issues {
			if c.Key == issueKey {
				card = c
				srcCol = ci
				srcIdx = ii
				break
			}
		}
		if srcCol >= 0 {
			break
		}
	}
	if srcCol < 0 {
		return
	}

	// Find the destination column by status name (case-insensitive).
	dstCol := -1
	lower := strings.ToLower(toStatus)
	for ci, col := range s.data.Columns {
		if strings.ToLower(col.Name) == lower {
			dstCol = ci
			break
		}
	}
	if dstCol < 0 || dstCol == srcCol {
		return
	}

	// Remove from source.
	s.data.Columns[srcCol].Issues = append(
		s.data.Columns[srcCol].Issues[:srcIdx],
		s.data.Columns[srcCol].Issues[srcIdx+1:]...,
	)
	if s.cardIdx[srcCol] >= len(s.data.Columns[srcCol].Issues) && s.cardIdx[srcCol] > 0 {
		s.cardIdx[srcCol]--
	}

	// Update the card's status and append to the destination column.
	card.Status = toStatus
	s.data.Columns[dstCol].Issues = append(s.data.Columns[dstCol].Issues, card)
}

// updateAssignee optimistically sets the assignee on the given issue
// in the board data and the detail modal (if open).
func (s *boardState) updateAssignee(issueKey, displayName string) {
	for ci := range s.data.Columns {
		for ii := range s.data.Columns[ci].Issues {
			if s.data.Columns[ci].Issues[ii].Key == issueKey {
				s.data.Columns[ci].Issues[ii].Assignee = displayName
			}
		}
	}
	if s.detail != nil && s.detail.card.Key == issueKey {
		s.detail.card.Assignee = displayName
	}
}

// updateIssue optimistically patches edited fields on the given issue
// in the board data and the detail modal (if open).
func (s *boardState) updateIssue(issueKey string, summary, description *string, labels *[]string, epic *string) {
	for ci := range s.data.Columns {
		for ii := range s.data.Columns[ci].Issues {
			if s.data.Columns[ci].Issues[ii].Key == issueKey {
				c := &s.data.Columns[ci].Issues[ii]
				if summary != nil {
					c.Summary = *summary
				}
				if description != nil {
					c.Description = *description
					c.RichDesc = nil
				}
				if labels != nil {
					c.Labels = *labels
				}
				if epic != nil {
					c.Epic = *epic
					if *epic == "" && c.ParentIsEpic {
						c.ParentKey = ""
						c.ParentSummary = ""
						c.ParentIsEpic = false
					}
				}
			}
		}
	}
	if s.detail != nil && s.detail.card.Key == issueKey {
		if summary != nil {
			s.detail.card.Summary = *summary
		}
		if description != nil {
			s.detail.card.Description = *description
			s.detail.card.RichDesc = nil
		}
		if labels != nil {
			s.detail.card.Labels = *labels
		}
		if epic != nil {
			s.detail.card.Epic = *epic
			if *epic == "" && s.detail.card.ParentIsEpic {
				s.detail.card.ParentKey = ""
				s.detail.card.ParentSummary = ""
				s.detail.card.ParentIsEpic = false
			}
		}
	}
}

// refreshCard updates a card on the board with fresh data from the server,
// moving it between columns if its status changed. If the card is not on
// the board, it is inserted into the column matching its status.
func (s *boardState) refreshCard(card jira.Card) {
	for ci := range s.data.Columns {
		col := &s.data.Columns[ci]
		for ii := range col.Issues {
			if col.Issues[ii].Key != card.Key {
				continue
			}
			if strings.EqualFold(col.Name, card.Status) {
				col.Issues[ii] = card
			} else {
				col.Issues = append(col.Issues[:ii], col.Issues[ii+1:]...)
				s.appendCardByStatus(card)
			}
			s.clampSelection()
			if s.detail != nil && s.detail.card.Key == card.Key {
				s.detail.card = card
			}
			return
		}
	}
	s.appendCardByStatus(card)
}

// appendCardByStatus inserts a card into the column matching its status.
// No-op if no column matches.
func (s *boardState) appendCardByStatus(card jira.Card) {
	for ci := range s.data.Columns {
		if strings.EqualFold(s.data.Columns[ci].Name, card.Status) {
			s.data.Columns[ci].Issues = append(s.data.Columns[ci].Issues, card)
			return
		}
	}
}

func (s *boardState) reload(data jira.Board) {
	s.data = data
	if s.colIdx >= len(data.Columns) {
		s.colIdx = 0
	}
	s.cardIdx = make([]int, len(data.Columns))
	s.scrollOffset = make([]int, len(data.Columns))
	s.statusMsg = ""
	s.syncing = false
	s.syncPhase = ""
	s.syncFetched = 0
	s.syncTotal = 0
	s.selectCardByKey(s.pendingSelect)
	s.pendingSelect = ""
	s.clampSelection()
}

// filteredBoard holds the filtered view of the board data alongside
// a mapping from each filtered column index back to the original
// (unfiltered) column index.  Navigation (colIdx) uses filtered
// indices; cardIdx and scrollOffset use original indices.
type filteredBoard struct {
	jira.Board
	origIdx []int // filtered col i → original col index
}

// filteredData returns a filtered view of the board data with only cards
// matching the current filters.  Empty columns are removed when hideEmpty
// is set.  The returned filteredBoard carries a mapping from each visible
// column index back to the original data column index.
func (s *boardState) filteredData() filteredBoard {
	result := filteredBoard{
		origIdx: make([]int, 0, len(s.data.Columns)),
		Name:    s.data.Name,
	}
	for ci, col := range s.data.Columns {
		if s.hideEmpty && len(col.Issues) == 0 {
			continue
		}
		fc := jira.Column{Name: col.Name}
		for _, card := range col.Issues {
			if s.memberFilter != "" && card.Assignee != s.memberFilter {
				continue
			}
			if s.epicFilterVal != "" && card.Epic != s.epicFilterVal {
				continue
			}
			if s.sprintOn && !s.sprintKeys[card.Key] {
				continue
			}
			if s.qfName != "" && !s.qfKeys[card.Key] {
				continue
			}
			fc.Issues = append(fc.Issues, card)
		}
		if s.groupEpic {
			sort.SliceStable(fc.Issues, func(i, j int) bool {
				a, b := fc.Issues[i].Epic, fc.Issues[j].Epic
				if a == "" || b == "" {
					return a != "" && b == ""
				}
				return a < b
			})
		}
		result.Columns = append(result.Columns, fc)
		result.origIdx = append(result.origIdx, ci)
	}
	return result
}

// clampSelection ensures cardIdx values stay within the bounds of the
// currently visible (filtered) issues. Call after the filter changes.
func (s *boardState) clampSelection() {
	fd := s.filteredData()
	if s.colIdx >= len(fd.Columns) {
		s.colIdx = 0
	}
	for fci := range fd.Columns {
		oci := fd.origIdx[fci]
		n := len(fd.Columns[fci].Issues)
		if n == 0 {
			s.cardIdx[oci] = 0
			continue
		}
		if s.cardIdx[oci] >= n {
			s.cardIdx[oci] = n - 1
		}
		if s.cardIdx[oci] < 0 {
			s.cardIdx[oci] = 0
		}
	}
}

// selectCardByKey finds the card with the given key in the filtered board
// and sets the column/card selection to point at it. No-op if not found.
func (s *boardState) selectCardByKey(key string) {
	if key == "" {
		return
	}
	fd := s.filteredData()
	for fci, col := range fd.Columns {
		for i, card := range col.Issues {
			if card.Key == key {
				s.colIdx = fci
				s.cardIdx[fd.origIdx[fci]] = i
				return
			}
		}
	}
}

// ── viewport helpers ────────────────────────────────────────────────────────

func visibleCols(width, totalCols int) int {
	if totalCols == 0 {
		return 0
	}
	v := width / minColWidth
	return max(1, min(v, totalCols))
}

func viewportStart(width, totalCols, activeCol int) int {
	vc := visibleCols(width, totalCols)
	if vc == 0 {
		return 0
	}
	start := activeCol - vc + 1
	start = max(start, 0)
	end := start + vc
	if end > totalCols {
		start = max(totalCols-vc, 0)
	}
	return start
}

// ── drawing ─────────────────────────────────────────────────────────────────

// drawBoard renders the complete board into the given screen region.
func drawBoard(screen tcell.Screen, s *boardState, boardID, x, y, width, height int) {
	fd := s.filteredData()
	if len(fd.Columns) == 0 || width < 5 || height < 3 {
		return
	}
	bgFill := tcell.StyleDefault.Background(T().Bg)
	for row := y; row < y+height; row++ {
		fillRow(screen, x, row, width, bgFill)
	}
	drawStatusBar(screen, s, boardID, x, y, width)
	drawHelpBar(screen, s, x, y+height-1, width)
	drawColumns(screen, s, fd, x, y+2, width, height-3)

	if s.filter != nil {
		drawFilterModal(screen, s.filter, width, height, s.currentUser)
	}
	if s.epicFilter != nil {
		drawEpicFilterModal(screen, s.epicFilter, width, height)
	}
	if s.qfPicker != nil {
		drawEpicFilterModal(screen, s.qfPicker, width, height)
	}
	if s.detail != nil {
		drawDetailModal(screen, s.detail, width, height)
	}
	if s.modal != nil {
		drawModal(screen, s.modal, width, height)
	}
	if s.assigneePicker != nil {
		drawAssigneePicker(screen, s.assigneePicker, width, height, s.currentUser)
	}
	if s.createIssue != nil {
		drawCreateIssue(screen, s.createIssue, width, height, s.currentUser)
	}
	if s.editIssue != nil {
		drawEditIssue(screen, s.editIssue, width, height)
	}
	if s.history != nil {
		drawHistoryModal(screen, s.history, width, height)
	}
	if s.search != nil {
		drawSearchModal(screen, s.search, width, height)
	}
}

func drawStatusBar(screen tcell.Screen, s *boardState, boardID, x, y, width int) {
	style := tcell.StyleDefault.Foreground(T().Fg).Background(T().Panel).Bold(true)
	fillRow(screen, x, y, width, style)

	if s.syncing {
		syncStyle := tcell.StyleDefault.Foreground(T().Cyan).Background(T().Panel).Bold(true)
		barStyle := tcell.StyleDefault.Foreground(T().Cyan).Background(T().Panel)
		trackStyle := tcell.StyleDefault.Foreground(T().Muted).Background(T().Panel)

		frame := spinnerFrames[s.spinnerFrame%len(spinnerFrames)]

		cx := x + 1
		if s.syncTotal > 0 {
			const barW = 20
			pct := s.syncFetched * 100 / s.syncTotal
			filled := min(s.syncFetched*barW/s.syncTotal, barW)

			info := fmt.Sprintf("%s %d/%d ", s.syncPhase, s.syncFetched, s.syncTotal)
			cx += drawText(screen, cx, y, info, trackStyle, width)

			cx += drawText(screen, cx, y, "[", trackStyle, width)
			for i := range barW {
				ch := '░'
				st := trackStyle
				if i < filled {
					ch = '█'
					st = barStyle
				}
				screen.SetContent(cx+i, y, ch, nil, st)
			}
			cx += barW
			cx += drawText(screen, cx, y, "]", trackStyle, width)

			pctText := fmt.Sprintf(" %d%% ", pct)
			cx += drawText(screen, cx, y, pctText, syncStyle, width)
		}

		drawText(screen, cx, y, fmt.Sprintf(" %c Syncing…", frame), syncStyle, width)
		return
	}

	var text string
	if s.statusMsg != "" {
		text = s.statusMsg
	} else {
		fd := s.filteredData()
		n := 0
		ci := 0
		if s.colIdx < len(fd.Columns) {
			n = len(fd.Columns[s.colIdx].Issues)
			if n > 0 {
				ci = s.cardIdx[fd.origIdx[s.colIdx]] + 1
			}
		}
		text = fmt.Sprintf(" %s  board=%d  col %d/%d  card %d/%d  theme: %s",
			fd.Name, boardID, s.colIdx+1, len(fd.Columns), ci, n, T().Name)
		if s.memberFilter != "" {
			text += fmt.Sprintf("  filter: %s", s.memberFilter)
		}
		if s.epicFilterVal != "" {
			text += fmt.Sprintf("  epic: %s", s.epicFilterVal)
		}
		if s.sprintOn {
			text += fmt.Sprintf("  sprint: %s", s.sprintName)
		} else if s.sprintLoading {
			text += "  sprint: …"
		}
		if s.qfName != "" {
			text += fmt.Sprintf("  qf: %s", s.qfName)
		} else if s.qfLoading {
			text += "  qf: …"
		}
		if s.groupEpic {
			text += "  group: epic"
		}
		if s.hideEmpty {
			text += "  hide-empty"
		}
	}
	drawText(screen, x, y, text, style, width)
}

func drawHelpBar(screen tcell.Screen, s *boardState, x, y, width int) {
	style := tcell.StyleDefault.Foreground(T().Muted).Background(T().Panel)
	fillRow(screen, x, y, width, style)
	drawText(screen, x, y, buildHelpText(s), style, width)
}

// buildHelpText assembles the help bar legend.  The sprint entry is omitted
// on boards that don't support sprints.
func buildHelpText(s *boardState) string {
	parts := []string{
		"←/→ cols",
		"↑/↓ cards",
		"e edit",
		"f filter",
		"m mine",
		"g group",
		"F quick filter",
		"^E epic",
	}
	if !s.sprintUnsupported {
		parts = append(parts, "s sprint filter")
	}
	parts = append(
		parts,
		"h hide-empty",
		"a assign",
		"c create",
		"C clone",
		"H history",
		"/ search board",
		"t transition",
		"o browser",
		"y copy key",
		"^Y copy url",
		"r refresh",
		"+ theme",
		"q quit",
	)
	return " " + strings.Join(parts, " • ")
}

func drawColumns(screen tcell.Screen, s *boardState, fd filteredBoard, x, y, width, height int) {
	if height < 1 {
		return
	}
	vc := visibleCols(width, len(fd.Columns))
	start := viewportStart(width, len(fd.Columns), s.colIdx)
	colW := width / vc
	remainder := width - colW*vc
	cx := x

	for vi := range vc {
		ci := start + vi
		if ci >= len(fd.Columns) {
			break
		}
		thisW := colW
		if vi < remainder {
			thisW++
		}
		active := ci == s.colIdx
		drawColumnHeader(screen, fd.Columns[ci], active, cx, y-1, thisW)
		drawColumnCards(screen, fd, s, ci, active, cx, y, thisW, height)

		if vi < vc-1 {
			sepStyle := tcell.StyleDefault.Foreground(T().Panel).Background(T().Bg)
			for row := y; row < y+height; row++ {
				screen.SetContent(cx+thisW-1, row, '│', nil, sepStyle)
			}
		}
		cx += thisW
	}
}

func drawColumnHeader(screen tcell.Screen, col jira.Column, active bool, x, y, w int) {
	var style tcell.Style
	if active {
		style = tcell.StyleDefault.Foreground(T().Blue).Background(T().CardSel).Bold(true)
	} else {
		style = tcell.StyleDefault.Foreground(T().Muted).Background(T().Panel)
	}
	fillRow(screen, x, y, w, style)
	name := truncStr(strings.ToUpper(col.Name), w-6)
	drawText(screen, x, y, fmt.Sprintf(" %s  %d", name, len(col.Issues)), style, w)
}

func drawColumnCards(screen tcell.Screen, fd filteredBoard, s *boardState, ci int, active bool, x, y, w, h int) {
	col := fd.Columns[ci]
	if len(col.Issues) == 0 {
		drawText(screen, x+1, y, "No issues",
			tcell.StyleDefault.Foreground(T().Muted).Background(T().Bg), w-2)
		return
	}
	oci := fd.origIdx[ci]
	curCard := min(s.cardIdx[oci], len(col.Issues)-1)
	scroll := s.scrollOffset[oci]

	if active {
		scroll = ensureVisibleGrouped(col.Issues, curCard, scroll, w, h, s.groupEpic)
		s.scrollOffset[oci] = scroll
	}

	drawY := y - scroll
	for j, card := range col.Issues {
		if epicHeaderBefore(col.Issues, j, s.groupEpic) {
			if drawY >= y && drawY < y+h {
				drawEpicHeader(screen, card.Epic, x, drawY, w)
			}
			drawY++
		}
		ch := cardHeight(card, w)
		if drawY+ch <= y {
			drawY += ch
			continue
		}
		if drawY >= y+h {
			break
		}
		hl := s.highlightKey != "" && card.Key == s.highlightKey
		drawCard(screen, card, active && j == curCard, x, drawY, w, y, y+h, hl)
		drawY += ch
	}
}

// ── card rendering ──────────────────────────────────────────────────────────

func cardHeight(card jira.Card, colWidth int) int {
	h := wrappedLineCount(card.Summary, colWidth-3)
	if card.Epic != "" {
		h++
	}
	if len(card.Labels) > 0 {
		h++
	}
	h += 2 // footer + padding
	return h
}

// epicHeaderBefore reports whether an epic header row is drawn before card j.
func epicHeaderBefore(issues []jira.Card, j int, group bool) bool {
	return group && (j == 0 || issues[j].Epic != issues[j-1].Epic)
}

func drawEpicHeader(screen tcell.Screen, epic string, x, y, w int) {
	label := epic
	bg := T().Muted
	if epic == "" {
		label = "No epic"
	} else {
		bg = epicColor(epic)
	}
	st := tcell.StyleDefault.Foreground(T().BadgeFg).Background(bg).Bold(true)
	fillRow(screen, x, y, w-1, st)
	drawText(screen, x+1, y, truncStr(label, w-4), st, w-2)
}

func ensureVisible(issues []jira.Card, idx, scroll, colW, viewH int) int {
	return ensureVisibleGrouped(issues, idx, scroll, colW, viewH, false)
}

// ensureVisibleGrouped is ensureVisible for a column that may draw epic
// header rows, which take screen lines but are not selectable.
func ensureVisibleGrouped(issues []jira.Card, idx, scroll, colW, viewH int, group bool) int {
	top := 0
	for j := range idx {
		if epicHeaderBefore(issues, j, group) {
			top++
		}
		top += cardHeight(issues[j], colW)
	}
	bot := top + cardHeight(issues[idx], colW)
	if epicHeaderBefore(issues, idx, group) {
		bot++
	}
	if top < scroll {
		scroll = top
	}
	if bot > scroll+viewH {
		scroll = bot - viewH
	}
	return max(scroll, 0)
}

func drawCard(screen tcell.Screen, card jira.Card, selected bool, x, drawY, w, clipTop, clipBot int, highlight bool) {
	bgColor := T().CardBg
	if selected {
		bgColor = T().CardSel
	}
	style := tcell.StyleDefault.Foreground(T().Fg).Background(bgColor)

	ch := cardHeight(card, w)
	for row := drawY; row < drawY+ch; row++ {
		if row >= clipTop && row < clipBot {
			fillRow(screen, x, row, w-1, style)
		}
	}

	lineY := drawY
	lineY = drawCardSummary(screen, card, style, x, lineY, w, clipTop, clipBot)
	lineY = drawCardEpic(screen, card, x, lineY, w, clipTop, clipBot)
	lineY = drawCardLabels(screen, card, x, lineY, w, clipTop, clipBot)
	drawCardFooter(screen, card, style, x, lineY, w, clipTop, clipBot)

	if highlight {
		hlStyle := tcell.StyleDefault.Foreground(T().Orange).Background(bgColor).Bold(true)
		for row := drawY; row < drawY+ch; row++ {
			if row >= clipTop && row < clipBot {
				screen.SetContent(x, row, '▌', nil, hlStyle)
			}
		}
	}
}

func drawCardSummary(screen tcell.Screen, card jira.Card, style tcell.Style, x, lineY, w, clipTop, clipBot int) int {
	runes := []rune(card.Summary)
	textW := max(w-3, 1)
	if len(runes) == 0 {
		return lineY + 1
	}
	for i := 0; i < len(runes); i += textW {
		if lineY >= clipTop && lineY < clipBot {
			end := min(i+textW, len(runes))
			drawText(screen, x+1, lineY, string(runes[i:end]), style, w-2)
		}
		lineY++
	}
	return lineY
}

func drawCardEpic(screen tcell.Screen, card jira.Card, x, lineY, w, clipTop, clipBot int) int {
	if card.Epic == "" || lineY < clipTop || lineY >= clipBot {
		if card.Epic != "" {
			return lineY + 1
		}
		return lineY
	}
	ec := epicColor(card.Epic)
	epStyle := tcell.StyleDefault.Foreground(T().BadgeFg).Background(ec).Bold(true)
	short := truncStr(card.Epic, w-4)
	drawText(screen, x+1, lineY, " "+short+" ", epStyle, w-2)
	return lineY + 1
}

func drawCardLabels(screen tcell.Screen, card jira.Card, x, lineY, w, clipTop, clipBot int) int {
	if len(card.Labels) == 0 || lineY < clipTop || lineY >= clipBot {
		if len(card.Labels) > 0 {
			return lineY + 1
		}
		return lineY
	}
	lx := x + 1
	for li, lbl := range card.Labels {
		if li > 2 {
			break
		}
		lc := labelColor(lbl)
		ls := tcell.StyleDefault.Foreground(T().BadgeFg).Background(lc).Bold(true)
		short := truncStr(strings.ToUpper(lbl), 18)
		txt := " " + short + " "
		drawn := drawText(screen, lx, lineY, txt, ls, w-2-(lx-x))
		lx += drawn + 1
	}
	return lineY + 1
}

func drawCardFooter(screen tcell.Screen, card jira.Card, style tcell.Style, x, lineY, w, clipTop, clipBot int) {
	if lineY < clipTop || lineY >= clipBot {
		return
	}
	drawText(screen, x+1, lineY, "☐ ", style.Foreground(T().Cyan), 3)
	kw := drawText(screen, x+3, lineY, card.Key, style.Foreground(T().Muted), w-4)

	assignee := card.Assignee
	if assignee == "Unassigned" {
		assignee = "—"
	} else {
		assignee = truncStr(assignee, 14)
	}
	if remaining := w - 4 - kw - 2; remaining > 0 {
		drawText(screen, x+3+kw+2, lineY, assignee, style.Foreground(assigneeColor(card.Assignee)), remaining)
	}
}

// ── board input ─────────────────────────────────────────────────────────────

func handleBoardInput(ctx *appContext, event *tcell.EventKey) *tcell.EventKey {
	switch event.Key() {
	case tcell.KeyCtrlC:
		ctx.app.Stop()
		return nil
	case tcell.KeyCtrlY:
		copyIssueURLToClipboard(ctx)
		return nil
	case tcell.KeyEscape:
		if ctx.state.memberFilter != "" {
			ctx.state.memberFilter = ""
			ctx.state.clampSelection()
		}
		if ctx.state.epicFilterVal != "" {
			ctx.state.epicFilterVal = ""
			ctx.state.clampSelection()
		}
		if ctx.state.sprintOn {
			ctx.state.sprintOn = false
			ctx.state.clampSelection()
		}
		return nil
	case tcell.KeyLeft:
		ctx.state.moveColumn(-1)
		return nil
	case tcell.KeyRight:
		ctx.state.moveColumn(1)
		return nil
	case tcell.KeyUp:
		ctx.state.moveCard(-1)
		return nil
	case tcell.KeyDown:
		ctx.state.moveCard(1)
		return nil
	case tcell.KeyHome:
		ctx.state.jumpCard(false)
		return nil
	case tcell.KeyEnd:
		ctx.state.jumpCard(true)
		return nil
	case tcell.KeyEnter:
		openIssueDetail(ctx)
		return nil
	case tcell.KeyCtrlE:
		if ctx.state.epicFilter == nil {
			ctx.state.epicFilter = newEpicFilterState(ctx.state.data)
		}
		return nil
	case tcell.KeyRune:
		return handleBoardRune(ctx, event)
	}
	return event
}

func handleBoardRune(ctx *appContext, event *tcell.EventKey) *tcell.EventKey {
	switch event.Rune() {
	case 'q':
		ctx.app.Stop()
		return nil
	case 'o':
		openIssueBrowser(ctx)
		return nil
	case 'r':
		if !ctx.state.syncing {
			refreshBoard(ctx)
		}
		return nil
	case 't':
		if !ctx.state.syncing {
			openTransitionModal(ctx)
		}
		return nil
	case 'f':
		openMemberFilter(ctx)
		return nil
	case 's':
		toggleSprintFilter(ctx)
		return nil
	case 'm':
		toggleMine(ctx.state)
		return nil
	case 'g':
		toggleGroupEpic(ctx.state)
		return nil
	case 'F':
		openQuickFilterPicker(ctx)
		return nil
	case 'e':
		if card := ctx.state.selectedCard(); card != nil {
			openEditIssue(ctx, *card)
		}
		return nil
	case 'a':
		openAssigneePicker(ctx)
		return nil
	case 'c', 'C':
		startCreateOrClone(ctx, event.Rune() == 'C')
		return nil
	case 'h':
		toggleHideEmpty(ctx)
		return nil
	case 'H':
		if ctx.state.history == nil {
			openHistory(ctx)
		}
		return nil
	case 'y':
		copyKeyToClipboard(ctx)
		return nil
	case '+':
		cycleThemeAction(ctx)
		return nil
	case '/':
		openLocalSearch(ctx)
		return nil
	}
	return event
}

func openMemberFilter(ctx *appContext) {
	if ctx.state.filter == nil {
		ctx.state.filter = newFilterState(ctx.state.data)
	}
}

func openLocalSearch(ctx *appContext) {
	if ctx.state.search == nil {
		ctx.state.search = newSearchState(searchLocal)
	}
}

// ── modal input ─────────────────────────────────────────────────────────────

func toggleHideEmpty(ctx *appContext) {
	ctx.state.hideEmpty = !ctx.state.hideEmpty
	ctx.state.clampSelection()
	saveUIPrefs(ctx.state.hideEmpty)
	if ctx.state.hideEmpty {
		ctx.state.statusMsg = " Hiding empty columns"
	} else {
		ctx.state.statusMsg = " Showing empty columns"
	}
}

func cycleThemeAction(ctx *appContext) {
	name := cycleTheme()
	ctx.state.statusMsg = fmt.Sprintf(" Theme: %s", name)
	saveThemePrefs()
}

func handleModalInput(ctx *appContext, event *tcell.EventKey) *tcell.EventKey {
	m := ctx.state.modal
	switch event.Key() {
	case tcell.KeyEscape:
		ctx.state.modal = nil
		return nil
	case tcell.KeyUp:
		m.moveSelection(-1)
		return nil
	case tcell.KeyDown:
		m.moveSelection(1)
		return nil
	case tcell.KeyEnter:
		executeTransition(ctx)
		return nil
	case tcell.KeyCtrlC:
		ctx.app.Stop()
		return nil
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		m.backspace()
		return nil
	case tcell.KeyRune:
		m.typeRune(event.Rune())
		return nil
	}
	return nil
}

func refreshBoard(ctx *appContext) {
	startSync(ctx)
}
