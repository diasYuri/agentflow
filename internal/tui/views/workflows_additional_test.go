package views

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/diasYuri/agentflow/internal/tui/client"
	"github.com/diasYuri/agentflow/internal/tui/theme"
	zone "github.com/lrstanley/bubblezone"
)

func waitForZone(t *testing.T, zm *zone.Manager, id string) *zone.ZoneInfo {
	t.Helper()
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if zi := zm.Get(id); zi != nil {
			return zi
		}
		time.Sleep(1 * time.Millisecond)
	}
	t.Fatalf("expected zone %s to be registered", id)
	return nil
}

func TestShouldExposeWorkflowTabMetadata(t *testing.T) {
	tests := []struct {
		name     string
		tab      workflowTab
		wantText string
		wantZone string
	}{
		{name: "should_render_overview_metadata", tab: tabOverview, wantText: "Overview", wantZone: "wf_tab_overview"},
		{name: "should_render_graph_metadata", tab: tabGraph, wantText: "Graph", wantZone: "wf_tab_graph"},
		{name: "should_render_dry_run_metadata", tab: tabDryRun, wantText: "Dry-run", wantZone: "wf_tab_dryrun"},
		{name: "should_return_empty_metadata_for_unknown_tab", tab: workflowTab(99), wantText: "", wantZone: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.tab.String(); got != tt.wantText {
				t.Fatalf("String() = %q, want %q", got, tt.wantText)
			}
			if got := tt.tab.zoneID(); got != tt.wantZone {
				t.Fatalf("zoneID() = %q, want %q", got, tt.wantZone)
			}
		})
	}
}

func TestShouldExposeWorkflowStateAccessors(t *testing.T) {
	w := NewWorkflows(nil)

	if got := w.ActiveTab(); got != "Overview" {
		t.Fatalf("expected default active tab Overview, got %q", got)
	}
	if w.IsLoading() {
		t.Fatal("expected loading to default to false")
	}
	if w.ListError() != nil {
		t.Fatal("expected no list error by default")
	}
	if w.HasValidationResult("missing") {
		t.Fatal("expected no validation result by default")
	}
	if got := w.GraphResult("missing"); got != "" {
		t.Fatalf("expected empty graph result, got %q", got)
	}
	if got := w.DryRunResult("missing"); got != "" {
		t.Fatalf("expected empty dry-run result, got %q", got)
	}
	if _, ok := w.SelectedWorkflow(); ok {
		t.Fatal("expected no selected workflow by default")
	}

	w.SetLoading(true)
	w.SetListError(errors.New("disk error"))
	if !w.IsLoading() {
		t.Fatal("expected loading state to be set")
	}
	if got := w.ListError(); got == nil || got.Error() != "disk error" {
		t.Fatalf("expected stored list error, got %v", got)
	}
	w.SetWorkflows([]client.LocalWorkflow{
		{Name: "alpha", Path: "/alpha.yaml"},
		{Name: "beta", Path: "/beta.yaml"},
	})
	w.SelectByIndex(1)
	w.SetValidationResult("/beta.yaml", nil)

	if w.IsLoading() {
		t.Fatal("expected SetWorkflows to clear loading state")
	}
	if w.ListError() != nil {
		t.Fatalf("expected SetWorkflows to clear list error, got %v", w.ListError())
	}
	if sel, ok := w.SelectedWorkflow(); !ok || sel.Path != "/beta.yaml" {
		t.Fatalf("expected selected workflow /beta.yaml, got %#v ok=%v", sel, ok)
	}
	if !w.HasValidationResult("/beta.yaml") {
		t.Fatal("expected validation result to be stored")
	}
	if got := w.ActiveTab(); got != "Overview" {
		t.Fatalf("expected active tab to remain Overview, got %q", got)
	}
}

func TestShouldStoreResultsAndParseDryRunOutputs(t *testing.T) {
	w := &Workflows{}

	w.SetValidationResult("/a.yaml", nil)
	w.SetValidationResult("/b.yaml", errors.New("invalid yaml"))
	if !w.HasValidationResult("/a.yaml") || !w.HasValidationResult("/b.yaml") {
		t.Fatal("expected validation results to be stored in an initialized map")
	}
	if got := w.validation["/b.yaml"]; got == nil || got.Error() != "invalid yaml" {
		t.Fatalf("expected stored validation error, got %v", got)
	}

	w.SetGraphResult("/a.yaml", "graph TD\nA-->B")
	if got := w.GraphResult("/a.yaml"); got != "graph TD\nA-->B" {
		t.Fatalf("expected graph result to be stored, got %q", got)
	}

	validDryRun := `{"workflow":"wf","inputs":{"env":"prod"},"order":["step1","step2"],"nodes":{"step1":{"spec":{"kind":"bash"},"dependencies":["prep",1]},"step2":{"spec":{"kind":"python"},"dependencies":[]}}}`
	w.SetDryRunResult("/a.yaml", validDryRun)
	if got := w.DryRunResult("/a.yaml"); got != validDryRun {
		t.Fatalf("expected dry-run result to be stored, got %q", got)
	}
	formatted := w.dryRunContentFor("/a.yaml")
	if !strings.Contains(formatted, "Workflow: wf") {
		t.Fatalf("expected parsed workflow name, got:\n%s", formatted)
	}
	if !strings.Contains(formatted, "Resolved Inputs:") || !strings.Contains(formatted, "env: prod") {
		t.Fatalf("expected resolved inputs in formatted dry-run, got:\n%s", formatted)
	}
	if !strings.Contains(formatted, "step1 [bash] (deps: prep)") {
		t.Fatalf("expected dependency list in formatted dry-run, got:\n%s", formatted)
	}
	if !strings.Contains(formatted, "step2 [python]") {
		t.Fatalf("expected second node in formatted dry-run, got:\n%s", formatted)
	}

	invalidDryRun := "not-json"
	w.SetDryRunResult("/broken.yaml", invalidDryRun)
	if got := w.DryRunResult("/broken.yaml"); got != invalidDryRun {
		t.Fatalf("expected raw dry-run result to be stored, got %q", got)
	}
	if got := w.dryRunContentFor("/broken.yaml"); got != invalidDryRun {
		t.Fatalf("expected raw dry-run fallback, got %q", got)
	}
}

func TestShouldHandleKeyboardAndMouseInteractionsForWorkflows(t *testing.T) {
	zm := zone.New()
	w := NewWorkflows(zm)
	w.SetSize(100, 20)
	w.SetWorkflows([]client.LocalWorkflow{
		{Name: "alpha", Path: "/alpha.yaml", Description: "first"},
		{Name: "beta", Path: "/beta.yaml", Description: "second"},
		{Name: "gamma", Path: "/gamma.yaml", Description: "third"},
	})

	// Window sizing is handled inside Update as well as SetSize.
	w.Update(tea.WindowSizeMsg{Width: 90, Height: 18})
	if w.width != 90 || w.height != 18 {
		t.Fatalf("expected window size to update, got %dx%d", w.width, w.height)
	}

	// Exercise the non-scrollable down/up paths before selecting a workflow.
	if w.cursor != 0 {
		t.Fatalf("expected initial cursor 0, got %d", w.cursor)
	}
	w.Update(tea.KeyMsg{Type: tea.KeyDown})
	if w.cursor != 1 {
		t.Fatalf("expected cursor to move down, got %d", w.cursor)
	}
	w.Update(tea.KeyMsg{Type: tea.KeyUp})
	if w.cursor != 0 {
		t.Fatalf("expected cursor to move back up, got %d", w.cursor)
	}

	// Filtering mode should accept runes, backspace, enter, and escape.
	w.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/")})
	if !w.filtering {
		t.Fatal("expected filtering mode to start")
	}
	w.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b")})
	if w.filter != "b" {
		t.Fatalf("expected filter to contain typed rune, got %q", w.filter)
	}
	w.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if w.filter != "" {
		t.Fatalf("expected filter to clear after backspace, got %q", w.filter)
	}
	w.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
	if w.filter != "g" {
		t.Fatalf("expected filter to contain g, got %q", w.filter)
	}
	w.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if w.filtering {
		t.Fatal("expected filtering mode to end on enter")
	}

	// Select a workflow and exercise tab switching paths.
	w.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if sel, ok := w.SelectedWorkflow(); !ok || sel.Path != "/gamma.yaml" {
		t.Fatalf("expected filtered workflow /gamma.yaml to be selected, got %#v ok=%v", sel, ok)
	}
	w.Update(tea.KeyMsg{Type: tea.KeyRight})
	if w.activeTab != tabGraph {
		t.Fatalf("expected graph tab after right, got %s", w.activeTab.String())
	}
	w.Update(tea.KeyMsg{Type: tea.KeyTab})
	if w.activeTab != tabDryRun {
		t.Fatalf("expected dry-run tab after tab, got %s", w.activeTab.String())
	}
	w.Update(tea.KeyMsg{Type: tea.KeyLeft})
	if w.activeTab != tabGraph {
		t.Fatalf("expected graph tab after left, got %s", w.activeTab.String())
	}
	w.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if w.activeTab != tabOverview {
		t.Fatalf("expected overview tab after shift-tab, got %s", w.activeTab.String())
	}

	// Scrollable tabs should delegate to viewport scrolling instead of moving the cursor.
	w.activeTab = tabGraph
	w.graphVP.SetContent(strings.Repeat("graph line\n", 40))
	startOffset := w.graphVP.YOffset
	w.Update(tea.KeyMsg{Type: tea.KeyDown})
	if w.graphVP.YOffset <= startOffset {
		t.Fatalf("expected graph viewport to scroll down, got offset %d", w.graphVP.YOffset)
	}
	scrollOffset := w.graphVP.YOffset
	w.Update(tea.KeyMsg{Type: tea.KeyUp})
	if w.graphVP.YOffset >= scrollOffset {
		t.Fatalf("expected graph viewport to scroll up, got offset %d", w.graphVP.YOffset)
	}

	w.activeTab = tabDryRun
	w.dryRunVP.SetContent(strings.Repeat("dry run line\n", 40))
	startOffset = w.dryRunVP.YOffset
	w.Update(tea.KeyMsg{Type: tea.KeyDown})
	if w.dryRunVP.YOffset <= startOffset {
		t.Fatalf("expected dry-run viewport to scroll down, got offset %d", w.dryRunVP.YOffset)
	}

	// A left mouse release over a workflow row should select that workflow.
	w.filter = ""
	w.applyFilter()
	w.selected = client.LocalWorkflow{}
	rendered := w.View(theme.Default(theme.ModeDark))
	_ = zm.Scan(rendered)
	rowZone := waitForZone(t, zm, "wf_row_1")
	w.Update(tea.MouseMsg{X: rowZone.StartX, Y: rowZone.StartY, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if sel, ok := w.SelectedWorkflow(); !ok || sel.Path != "/beta.yaml" {
		t.Fatalf("expected row click to select beta workflow, got %#v ok=%v", sel, ok)
	}
	if w.activeTab != tabOverview {
		t.Fatalf("expected row click to reset tab to overview, got %s", w.activeTab.String())
	}

	// Rendering the detail panel should expose tab zones and allow mouse tab switching.
	rendered = w.View(theme.Default(theme.ModeDark))
	_ = zm.Scan(rendered)
	graphZone := waitForZone(t, zm, tabGraph.zoneID())
	w.Update(tea.MouseMsg{X: graphZone.StartX, Y: graphZone.StartY, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if w.activeTab != tabGraph {
		t.Fatalf("expected mouse click to switch to graph tab, got %s", w.activeTab.String())
	}
	dryRunZone := waitForZone(t, zm, tabDryRun.zoneID())
	w.Update(tea.MouseMsg{X: dryRunZone.StartX, Y: dryRunZone.StartY, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	if w.activeTab != tabDryRun {
		t.Fatalf("expected mouse click to switch to dry-run tab, got %s", w.activeTab.String())
	}

	// Non-left or non-release mouse messages should be ignored.
	prevSelection := w.selected
	w.Update(tea.MouseMsg{X: dryRunZone.StartX, Y: dryRunZone.StartY, Button: tea.MouseButtonRight, Action: tea.MouseActionRelease})
	if w.selected.Path != prevSelection.Path {
		t.Fatal("expected right-click to be ignored")
	}
}

func TestShouldRenderWorkflowStates(t *testing.T) {
	theme := theme.Default(theme.ModeDark)
	workflows := []client.LocalWorkflow{{Name: "alpha", Path: "/alpha.yaml"}, {Name: "beta", Path: "/beta.yaml"}}

	t.Run("should_return_loading_placeholder_before_layout", func(t *testing.T) {
		w := NewWorkflows(nil)
		if got := w.View(theme); got != "Loading..." {
			t.Fatalf("expected loading placeholder, got %q", got)
		}
	})

	t.Run("should_render_empty_list_state_when_no_workflows_match", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.SetSize(40, 10)
		w.SetWorkflows(nil)
		if got := w.renderList(theme); !strings.Contains(got, "No workflows found") {
			t.Fatalf("expected empty state, got:\n%s", got)
		}
	})

	t.Run("should_render_filtering_prompt_when_filtering_is_active", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.SetSize(40, 10)
		w.SetWorkflows(workflows)
		w.filtering = true
		w.filter = "al"
		if got := w.renderList(theme); !strings.Contains(got, "filter: al_") {
			t.Fatalf("expected active filter prompt, got:\n%s", got)
		}
	})

	t.Run("should_render_filter_hint_when_filter_text_is_present", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.SetSize(40, 10)
		w.SetWorkflows(workflows)
		w.filter = "beta"
		if got := w.renderList(theme); !strings.Contains(got, "[esc]") {
			t.Fatalf("expected filter hint, got:\n%s", got)
		}
	})

	t.Run("should_render_only_visible_rows_when_cursor_exceeds_visible_window", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.SetSize(40, 6)
		w.SetWorkflows([]client.LocalWorkflow{
			{Name: "one", Path: "/one.yaml"},
			{Name: "two", Path: "/two.yaml"},
			{Name: "three", Path: "/three.yaml"},
			{Name: "four", Path: "/four.yaml"},
		})
		w.cursor = 3
		w.zoneManager = zone.New()
		got := w.renderList(theme)
		if got == "" {
			t.Fatal("expected rendered list content")
		}
	})

	t.Run("should_render_detail_and_tabs_for_selected_workflow", func(t *testing.T) {
		w := NewWorkflows(zone.New())
		w.SetSize(100, 20)
		w.SetWorkflows([]client.LocalWorkflow{{Name: "alpha", Path: "/alpha.yaml", Description: "desc", NodeCount: 2}})
		w.SelectByIndex(0)
		w.validation["/alpha.yaml"] = nil
		w.graphs["/alpha.yaml"] = "graph TD\nA-->B"
		w.dryRuns["/alpha.yaml"] = `{"workflow":"alpha"}`

		w.activeTab = tabOverview
		got := w.renderDetail(theme)
		if !strings.Contains(got, "Overview") || !strings.Contains(got, "✓ Valid") {
			t.Fatalf("expected overview detail content, got:\n%s", got)
		}

		w.activeTab = tabGraph
		got = w.renderDetail(theme)
		if !strings.Contains(got, "graph TD") {
			t.Fatalf("expected graph detail content, got:\n%s", got)
		}

		w.activeTab = tabDryRun
		w.SetDryRunResult("/alpha.yaml", `{"workflow":"alpha","order":["step1"],"nodes":{"step1":{"spec":{"kind":"bash"},"dependencies":["prep"]}}}`)
		got = w.renderDetail(theme)
		if !strings.Contains(got, "Workflow: alpha") || !strings.Contains(got, "deps: prep") {
			t.Fatalf("expected dry-run detail content, got:\n%s", got)
		}
	})

	t.Run("should_return_empty_detail_when_no_detail_width_is_available", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.width = 60
		w.selected = client.LocalWorkflow{Path: "/alpha.yaml"}
		if got := w.renderDetail(theme); got != "" {
			t.Fatalf("expected empty detail panel, got %q", got)
		}
	})

	t.Run("should_render_graph_and_dry_run_placeholders_when_outputs_are_missing", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.SetSize(100, 20)
		w.SetWorkflows([]client.LocalWorkflow{{Name: "alpha", Path: "/alpha.yaml"}})
		w.SelectByIndex(0)

		if got := w.renderGraph(theme, 40); !strings.Contains(got, "Press g to generate graph") {
			t.Fatalf("expected graph placeholder, got %q", got)
		}
		if got := w.renderDryRun(theme, 40); !strings.Contains(got, "Press d to run dry-run") {
			t.Fatalf("expected dry-run placeholder, got %q", got)
		}
	})

	t.Run("should_render_graph_and_dry_run_content_when_results_exist", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.SetSize(100, 20)
		w.SetWorkflows([]client.LocalWorkflow{{Name: "alpha", Path: "/alpha.yaml"}})
		w.SelectByIndex(0)

		w.SetGraphResult("/alpha.yaml", "graph TD\nA-->B")
		if got := w.renderGraph(theme, 40); !strings.Contains(got, "graph TD") {
			t.Fatalf("expected graph content, got %q", got)
		}

		w.SetDryRunResult("/alpha.yaml", `{"workflow":"alpha","order":["step1"],"nodes":{"step1":{"spec":{"kind":"bash"},"dependencies":["prep"]}}}`)
		if got := w.renderDryRun(theme, 40); !strings.Contains(got, "Workflow: alpha") || !strings.Contains(got, "deps: prep") {
			t.Fatalf("expected formatted dry-run content, got:\n%s", got)
		}
	})

	t.Run("should_fall_back_to_raw_dry_run_output_when_json_cannot_be_parsed", func(t *testing.T) {
		w := NewWorkflows(nil)
		w.SetSize(100, 20)
		w.SetWorkflows([]client.LocalWorkflow{{Name: "alpha", Path: "/alpha.yaml"}})
		w.SelectByIndex(0)
		w.SetDryRunResult("/alpha.yaml", "not-json")
		if got := w.renderDryRun(theme, 40); !strings.Contains(got, "not-json") {
			t.Fatalf("expected raw dry-run content, got %q", got)
		}
	})
}

func TestShouldHandleCursorAndTabWraparoundHelpers(t *testing.T) {
	w := NewWorkflows(nil)

	if got := w.isScrollableTab(); got {
		t.Fatal("expected overview tab not to be scrollable")
	}
	w.activeTab = tabGraph
	if got := w.isScrollableTab(); !got {
		t.Fatal("expected graph tab to be scrollable")
	}
	w.activeTab = tabDryRun
	if got := w.isScrollableTab(); !got {
		t.Fatal("expected dry-run tab to be scrollable")
	}

	// moveCursor should be a no-op when there are no filtered workflows.
	w.moveCursor(1)
	if w.cursor != 0 {
		t.Fatalf("expected cursor to stay at 0, got %d", w.cursor)
	}

	w.SetWorkflows([]client.LocalWorkflow{{Name: "a", Path: "/a.yaml"}, {Name: "b", Path: "/b.yaml"}})
	w.cursor = 0
	w.moveCursor(-1)
	if w.cursor != 0 {
		t.Fatalf("expected negative cursor movement to clamp at 0, got %d", w.cursor)
	}
	w.cursor = 0
	w.activeTab = tabOverview
	w.prevTab()
	if w.activeTab != tabDryRun {
		t.Fatalf("expected prevTab to wrap to dry-run, got %s", w.activeTab.String())
	}
	w.nextTab()
	if w.activeTab != tabOverview {
		t.Fatalf("expected nextTab to wrap to overview, got %s", w.activeTab.String())
	}
	if w.cursor != 0 {
		t.Fatalf("expected cursor to stay unchanged when tabs wrap, got %d", w.cursor)
	}
}
