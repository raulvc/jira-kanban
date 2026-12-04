package ui

import (
	"fmt"

	"github.com/gdamore/tcell/v2"

	"github.com/raulvc/jira-kanban/internal/config"
	"github.com/raulvc/jira-kanban/internal/jira"
)

const qfNone = "(none)"

// Options are the startup settings from command-line flags and config.
type Options struct {
	Mine        bool
	GroupEpic   bool
	QuickFilter string // quick filter name to apply at startup
}

// toggleMine toggles filtering by the current user, like picking yourself in the `f` modal.
func toggleMine(s *boardState) {
	switch {
	case s.currentUser == "":
		s.statusMsg = " Current user not loaded yet"
	case s.memberFilter == s.currentUser:
		s.memberFilter = ""
		s.statusMsg = " Showing all assignees"
	default:
		s.memberFilter = s.currentUser
		s.statusMsg = " Showing only my issues"
	}
	s.clampSelection()
}

// toggleGroupEpic toggles grouping by epic, keeping the selected card selected.
func toggleGroupEpic(s *boardState) {
	key := ""
	if c := s.selectedCard(); c != nil {
		key = c.Key
	}
	s.groupEpic = !s.groupEpic
	s.selectCardByKey(key)
	s.clampSelection()
}

func openQuickFilterPicker(ctx *appContext) {
	s := ctx.state
	if s.qfPicker != nil || s.qfLoading {
		return
	}
	s.qfLoading = true
	s.statusMsg = " Fetching quick filters…"
	go func() {
		list, err := ctx.client.FetchQuickFilters(ctx.boardID)
		ctx.app.QueueUpdateDraw(func() {
			s.qfLoading = false
			if err != nil {
				s.statusMsg = fmt.Sprintf(" Quick filters: %s", err.Error())
				return
			}
			s.qfList = list
			names := []string{qfNone}
			for _, f := range list {
				names = append(names, f.Name)
			}
			s.qfPicker = &epicFilterState{title: "Quick filter", epics: names}
			s.statusMsg = ""
		})
	}()
}

func handleQuickFilterInput(ctx *appContext, event *tcell.EventKey) *tcell.EventKey {
	s := ctx.state
	f := s.qfPicker
	switch event.Key() {
	case tcell.KeyEscape:
		s.qfPicker = nil
	case tcell.KeyUp:
		f.moveSelection(-1)
	case tcell.KeyDown:
		f.moveSelection(1)
	case tcell.KeyEnter:
		items := f.filtered()
		s.qfPicker = nil
		if f.selected < 0 || f.selected >= len(items) {
			return nil
		}
		if items[f.selected] == qfNone {
			setQuickFilter(ctx, nil)
			return nil
		}
		for i := range s.qfList {
			if s.qfList[i].Name == items[f.selected] {
				setQuickFilter(ctx, &s.qfList[i])
				break
			}
		}
	case tcell.KeyCtrlC:
		ctx.app.Stop()
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		f.backspace()
	case tcell.KeyRune:
		f.typeRune(event.Rune())
	}
	return nil
}

// setQuickFilter applies qf (nil clears) and persists its name.
func setQuickFilter(ctx *appContext, qf *jira.QuickFilter) {
	s := ctx.state
	if qf == nil {
		s.qfName = ""
		s.qfKeys = nil
		s.clampSelection()
		saveQuickFilter("")
		s.statusMsg = " Quick filter off"
		return
	}
	s.qfLoading = true
	s.statusMsg = fmt.Sprintf(" Fetching quick filter %s…", qf.Name)
	go func() {
		keys, err := ctx.client.FetchKeysByJQL(ctx.boardID, qf.JQL)
		ctx.app.QueueUpdateDraw(func() {
			s.qfLoading = false
			if err != nil {
				s.statusMsg = fmt.Sprintf(" Quick filter: %s", err.Error())
				return
			}
			s.qfKeys = make(map[string]bool, len(keys))
			for _, k := range keys {
				s.qfKeys[k] = true
			}
			s.qfName = qf.Name
			s.clampSelection()
			saveQuickFilter(qf.Name)
			s.statusMsg = fmt.Sprintf(" Quick filter: %s", qf.Name)
		})
	}()
}

// startQuickFilter applies the named quick filter at startup when it still
// exists on the board. It does not persist anything.
func startQuickFilter(ctx *appContext, name string) {
	if name == "" {
		return
	}
	s := ctx.state
	s.qfLoading = true
	go func() {
		list, err := ctx.client.FetchQuickFilters(ctx.boardID)
		var keys []string
		var found *jira.QuickFilter
		if err == nil {
			for i := range list {
				if list[i].Name == name {
					found = &list[i]
				}
			}
		}
		if found != nil {
			keys, err = ctx.client.FetchKeysByJQL(ctx.boardID, found.JQL)
		}
		ctx.app.QueueUpdateDraw(func() {
			s.qfLoading = false
			if err != nil {
				s.statusMsg = fmt.Sprintf(" Quick filter: %s", err.Error())
				return
			}
			if found == nil {
				return
			}
			s.qfList = list
			s.qfKeys = make(map[string]bool, len(keys))
			for _, k := range keys {
				s.qfKeys[k] = true
			}
			s.qfName = name
			s.clampSelection()
		})
	}()
}

func saveQuickFilter(name string) {
	path, err := config.Path()
	if err != nil {
		return
	}
	cfg, err := config.Load(path)
	if err != nil {
		return
	}
	cfg.QuickFilter = name
	_ = config.Save(path, cfg)
}
