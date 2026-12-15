package main

import (
	"reflect"
	"testing"
)

func TestSharedUIOnlyReplacesConsoleWhenAllPagesAreCovered(t *testing.T) {
	rules := loadProjectChangeRules(t)
	const module = "web/src/shared/widgets.tsx"
	const first = "tests/browser/focus/first.mjs"
	const second = "tests/browser/focus/second.mjs"
	for _, test := range []struct {
		name     string
		files    []changedFile
		pages    string
		targeted bool
	}{
		{"two covered pages", nil, `["first","second"]`, true},
		{"same-page test", []changedFile{{Path: "web/tests/options.test.tsx", Status: "M"}}, `["first","second"]`, true},
		{"shared test setup", []changedFile{{Path: "web/tests/setup.ts", Status: "M"}}, `["first","second"]`, false},
		{"removed component test", []changedFile{{Path: "web/tests/control.test.ts", Status: "D"}}, `["first","second"]`, false},
		{"missing journey", nil, `["first","second","third"]`, false},
		{"unreliable analysis", nil, "not json", false},
		{"no page changed", nil, "[]", false},
		{"shell also changed", nil, "null", false},
		{"extra journey", nil, `["first"]`, false},
		{"shared style", []changedFile{{Path: "web/src/styles/app.css", Status: "M"}}, `["first","second"]`, false},
		{"extra module", []changedFile{{Path: "web/src/shared/panels.tsx", Status: "M"}}, `["first","second"]`, false},
		{"deleted journey", []changedFile{{Path: "tests/browser/focus/third.mjs", Status: "D"}}, `["first","second"]`, false},
		{"unknown input", []changedFile{{Path: "unmapped.dat", Status: "A"}}, `["first","second"]`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := append([]changedFile{
				{Path: module, Status: "M"},
				{Path: first, Status: "M"},
				{Path: second, Status: "untracked"},
				{Path: "docs/workflow/runs/one/implementation.md", Status: "untracked"},
			}, test.files...)
			selection := selectChangeGroups(rules, files)
			before := selectionGroupIDs(selection)
			selection.refineSharedUI(files, func(file string) []byte {
				if file != module {
					t.Fatal(file)
				}
				return []byte(test.pages)
			})
			if !test.targeted {
				if !reflect.DeepEqual(selectionGroupIDs(selection), before) {
					t.Fatal(selection)
				}
				return
			}
			if selection.TestGroupCount != 2 || len(selection.Groups) != 3 {
				t.Fatal(selection)
			}
			for _, g := range selection.Groups {
				switch g.ID {
				case "core", "node-react-components":
				case "browser-focus-matched":
					if !reflect.DeepEqual(g.Commands, [][]string{{"go", "run", "./tests/browser", "-focus", "-all-widths", first, second}}) {
						t.Fatal(g)
					}
				default:
					t.Fatal(g)
				}
			}
		})
	}
}
