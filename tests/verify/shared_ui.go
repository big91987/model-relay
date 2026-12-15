package main

import (
	"encoding/json"
	"path"
	"slices"
	"sort"
	"strings"
)

// Only narrow a shared UI data change when the actual list of updated
// journeys matches the affected pages exactly. A missing proof keeps every
// original check, including any custom project command.
func (selection *changeSelection) refineSharedUI(files []changedFile, affected func(string) []byte) {
	if selection.Status != "ok" {
		return
	}
	var module string
	for _, file := range files {
		switch {
		case strings.HasPrefix(file.Path, "docs/workflow/runs/"):
		case strings.HasPrefix(file.Path, "web/tests/") &&
			(strings.HasSuffix(file.Path, ".test.ts") || strings.HasSuffix(file.Path, ".test.tsx")) && file.Status != "D":
		case path.Dir(file.Path) == "web/src/shared" && path.Ext(file.Path) == ".tsx" && file.Status == "M" && module == "":
			module = file.Path
		case path.Dir(file.Path) == "tests/browser/focus" && path.Ext(file.Path) == ".mjs" &&
			(file.Status == "M" || file.Status == "A" || file.Status == "untracked"):
		default:
			return
		}
	}
	if module == "" {
		return
	}
	var focus *selectedGroup
	console := -1
	for i := range selection.Groups {
		group := &selection.Groups[i]
		switch group.ID {
		case "browser-console-quick":
			if len(group.Commands) == 1 && slices.Equal(group.Commands[0], []string{"go", "run", "./tests/browser", "-quick"}) {
				console = i
			}
		case "browser-focus-matched":
			focus = group
		}
	}
	if console < 0 || focus == nil || len(focus.Commands) != 1 {
		return
	}
	var pages []string
	if json.Unmarshal(affected(module), &pages) != nil || len(pages) == 0 {
		return
	}
	sort.Strings(pages)
	expected := []string{"go", "run", "./tests/browser", "-focus"}
	for _, page := range pages {
		expected = append(expected, "tests/browser/focus/"+page+".mjs")
	}
	if !slices.Equal(focus.Commands[0], expected) {
		return
	}
	focus.Commands[0] = slices.Insert(expected, 4, "-all-widths")
	focus.Reason = "shared UI option data only; unchanged shell; changed page builds covered at all widths: " + strings.Join(pages, ", ")
	selection.Groups = slices.Delete(selection.Groups, console, console+1)
	selection.TestGroupCount--
}
