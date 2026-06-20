package observer

import "testing"

func TestNoopDropsEvents(t *testing.T) {
	var n Noop
	// Should not panic.
	n.Observe(Event{Stage: StageRefine, Status: StatusRunning})
}

func TestObserverFuncNilIsNoop(t *testing.T) {
	var f ObserverFunc
	// Should not panic.
	f.Observe(Event{Stage: StageRefine, Status: StatusOK})
}

func TestObserverFuncCaptures(t *testing.T) {
	var got []Event
	f := ObserverFunc(func(e Event) { got = append(got, e) })
	f.Observe(Event{Stage: StageRefine, Status: StatusRunning, Label: "start"})
	f.Observe(Event{Stage: StageRefine, Status: StatusOK, Label: "1 turn"})

	if len(got) != 2 {
		t.Fatalf("got %d events, want 2", len(got))
	}
	if got[0].Stage != StageRefine || got[0].Status != StatusRunning {
		t.Errorf("got[0] = %+v, want refine/running", got[0])
	}
	if got[1].Label != "1 turn" {
		t.Errorf("got[1].Label = %q, want %q", got[1].Label, "1 turn")
	}
}

func TestRecorderAppendsAndExposes(t *testing.T) {
	r := &Recorder{}
	r.Observe(Event{Stage: StageRefine, Status: StatusRunning})
	r.Observe(Event{Stage: StageGenerate, Status: StatusRunning, Attempt: 1})
	r.Observe(Event{Stage: StageGenerate, Status: StatusOK, Attempt: 2})
	r.Observe(Event{Stage: StageDone, Status: StatusOK})

	if got := r.Stages(); len(got) != 4 ||
		got[0] != StageRefine ||
		got[1] != StageGenerate ||
		got[2] != StageGenerate ||
		got[3] != StageDone {
		t.Errorf("Stages() = %v, want [refine generate generate done]", got)
	}

	if !r.HasStage(StageDone) {
		t.Errorf("HasStage(done) = false, want true")
	}
	if r.HasStage(StageError) {
		t.Errorf("HasStage(error) = true, want false")
	}

	last, ok := r.Last()
	if !ok {
		t.Fatalf("Last() = (_, false), want (_, true)")
	}
	if last.Stage != StageDone || last.Status != StatusOK {
		t.Errorf("Last() = %+v, want done/ok", last)
	}
}

func TestRecorderLastOnEmpty(t *testing.T) {
	r := &Recorder{}
	_, ok := r.Last()
	if ok {
		t.Errorf("Last() on empty recorder = (_, true), want (_, false)")
	}
}

func TestStageAndStatusConstants(t *testing.T) {
	// Regression: the TUI and the orchestrator both depend on
	// these exact string values. Touching them is a breaking
	// change.
	cases := map[Stage]string{
		StageRefine:   "refine",
		StageGenerate: "generate",
		StageValidate: "validate",
		StageLaunch:   "launch",
		StageRun:      "run",
		StageDone:     "done",
		StageError:    "error",
	}
	for s, want := range cases {
		if string(s) != want {
			t.Errorf("Stage %q != %q", string(s), want)
		}
	}
	statusCases := map[Status]string{
		StatusPending: "pending",
		StatusRunning: "running",
		StatusOK:      "ok",
		StatusError:   "error",
		StatusSkipped: "skipped",
	}
	for s, want := range statusCases {
		if string(s) != want {
			t.Errorf("Status %q != %q", string(s), want)
		}
	}
}
