package schedules

import (
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/app"
)

func TestBuildSpecReturnsCronSchedule(t *testing.T) {
	params := SpecParams{
		WorkflowRef: "/tmp/workflow.yaml",
		Cron:        "0 9 * * 1",
		Tag:         "daily",
	}
	schedule, err := BuildSpec(params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if schedule.ScheduleType != "cron" {
		t.Errorf("ScheduleType = %q, want cron", schedule.ScheduleType)
	}
	if schedule.Cron != "0 9 * * 1" {
		t.Errorf("Cron = %q, want 0 9 * * 1", schedule.Cron)
	}
	if schedule.Tag != "daily" {
		t.Errorf("Tag = %q, want daily", schedule.Tag)
	}
	if !strings.HasPrefix(schedule.ID, "schedule-") {
		t.Errorf("ID = %q, expected schedule- prefix", schedule.ID)
	}
	if !schedule.Enabled {
		t.Error("expected Enabled to be true")
	}
}

func TestBuildSpecReturnsEverySchedule(t *testing.T) {
	params := SpecParams{
		WorkflowRef: "/tmp/workflow.yaml",
		Every:       "15m",
	}
	before := time.Now().UTC()
	schedule, err := BuildSpec(params)
	after := time.Now().UTC()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if schedule.ScheduleType != "every" {
		t.Errorf("ScheduleType = %q, want every", schedule.ScheduleType)
	}
	if schedule.Every != "15m0s" {
		t.Errorf("Every = %q, want 15m0s", schedule.Every)
	}
	if schedule.NextRunAt.IsZero() {
		t.Error("expected NextRunAt to be set")
	}
	if schedule.NextRunAt.Before(before.Add(14 * time.Minute)) || schedule.NextRunAt.After(after.Add(16 * time.Minute)) {
		t.Errorf("NextRunAt = %v, expected around 15m from now", schedule.NextRunAt)
	}
}

func TestBuildSpecTrimsWhitespace(t *testing.T) {
	params := SpecParams{
		WorkflowRef: "/tmp/wf.yaml",
		Cron:        "  0 9 * * *  ",
		Tag:         "  tagged  ",
		WorkingDir:  "  /tmp  ",
	}
	schedule, err := BuildSpec(params)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if schedule.Cron != "0 9 * * *" {
		t.Errorf("Cron = %q, want normalized", schedule.Cron)
	}
	if schedule.Tag != "tagged" {
		t.Errorf("Tag = %q, want trimmed", schedule.Tag)
	}
	if schedule.WorkingDir != "/tmp" {
		t.Errorf("WorkingDir = %q, want trimmed", schedule.WorkingDir)
	}
}

func TestBuildSpecReturnsErrorForInvalidCron(t *testing.T) {
	params := SpecParams{WorkflowRef: "/tmp/wf.yaml", Cron: "invalid"}
	_, err := BuildSpec(params)
	if err == nil {
		t.Error("expected error for invalid cron")
	}
}

func TestBuildSpecReturnsErrorForInvalidEvery(t *testing.T) {
	params := SpecParams{WorkflowRef: "/tmp/wf.yaml", Every: "not-a-duration"}
	_, err := BuildSpec(params)
	if err == nil {
		t.Error("expected error for invalid every")
	}
}

func TestBuildSpecReturnsErrorForEveryUnderOneMinute(t *testing.T) {
	params := SpecParams{WorkflowRef: "/tmp/wf.yaml", Every: "30s"}
	_, err := BuildSpec(params)
	if err == nil {
		t.Error("expected error for every under 1m")
	}
}

func TestBuildSpecReturnsErrorWhenNeitherCronNorEvery(t *testing.T) {
	params := SpecParams{WorkflowRef: "/tmp/wf.yaml"}
	_, err := BuildSpec(params)
	if err == nil {
		t.Error("expected error when neither cron nor every provided")
	}
}

func TestRunArgsBuildsBaseCommand(t *testing.T) {
	s := app.Schedule{WorkflowRef: "/tmp/wf.yaml", ScheduleType: "cron"}
	args, err := RunArgs(s)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"workflow", "run", "-it", "/tmp/wf.yaml"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Errorf("args[%d] = %q, want %q", i, args[i], want[i])
		}
	}
}

func TestRunArgsIncludesOptionalFlags(t *testing.T) {
	s := app.Schedule{
		WorkflowRef:    "/tmp/wf.yaml",
		ScheduleType:   "every",
		Tag:            "nightly",
		WorkingDir:     "/tmp",
		MaxConcurrency: 4,
		CodexPath:      "/usr/bin/codex",
		ClaudePath:     "/usr/bin/claude",
		PiPath:         "/usr/bin/pi",
		LogFormat:      "json",
		EventsJSONL:    "/tmp/events.jsonl",
	}
	args, err := RunArgs(s)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--tag nightly", "--working-dir /tmp", "--max-concurrency 4",
		"--codex-path /usr/bin/codex", "--claude-path /usr/bin/claude", "--pi-path /usr/bin/pi",
		"--log-format json", "--events-jsonl /tmp/events.jsonl"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected args to contain %q, got %v", want, args)
		}
	}
}

func TestRunArgsReturnsErrorForUnsupportedType(t *testing.T) {
	s := app.Schedule{WorkflowRef: "/tmp/wf.yaml", ScheduleType: "unknown"}
	_, err := RunArgs(s)
	if err == nil {
		t.Error("expected error for unsupported schedule type")
	}
}

func TestFlattenMapReturnsSortedPairs(t *testing.T) {
	m := map[string]any{"c": 3, "a": 1, "b": 2}
	pairs := FlattenMap("--flag", m)
	if len(pairs) != 3 {
		t.Fatalf("len(pairs) = %d, want 3", len(pairs))
	}
	if pairs[0][1] != "a=1" || pairs[1][1] != "b=2" || pairs[2][1] != "c=3" {
		t.Errorf("pairs = %v, expected sorted", pairs)
	}
}

func TestFlattenMapReturnsNilForEmptyMap(t *testing.T) {
	pairs := FlattenMap("--flag", map[string]any{})
	if pairs != nil {
		t.Errorf("expected nil, got %v", pairs)
	}
}

func TestFormatValueHandlesString(t *testing.T) {
	if got := FormatValue("hello"); got != "hello" {
		t.Errorf("FormatValue(string) = %q, want hello", got)
	}
}

func TestFormatValueHandlesInt(t *testing.T) {
	if got := FormatValue(42); got != "42" {
		t.Errorf("FormatValue(int) = %q, want 42", got)
	}
}

func TestFormatValueHandlesBool(t *testing.T) {
	if got := FormatValue(true); got != "true" {
		t.Errorf("FormatValue(bool) = %q, want true", got)
	}
}

func TestFormatValueHandlesMapAsJSON(t *testing.T) {
	got := FormatValue(map[string]int{"a": 1})
	if got != `{"a":1}` {
		t.Errorf("FormatValue(map) = %q", got)
	}
}

func TestMustJSONMarshalsMap(t *testing.T) {
	got := MustJSON(map[string]int{"a": 1})
	if got != `{"a":1}` {
		t.Errorf("MustJSON = %q", got)
	}
}

func TestMustJSONFallsBackForUnmarshalable(t *testing.T) {
	// channels cannot be JSON marshaled
	ch := make(chan int)
	got := MustJSON(ch)
	if got == "" {
		t.Error("expected fallback value")
	}
}

func TestCeilMinuteRoundsUp(t *testing.T) {
	input := time.Date(2024, 1, 15, 9, 0, 30, 0, time.UTC)
	got := CeilMinute(input)
	want := time.Date(2024, 1, 15, 9, 1, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("CeilMinute = %v, want %v", got, want)
	}
}

func TestCeilMinuteKeepsExactMinute(t *testing.T) {
	input := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)
	got := CeilMinute(input)
	if !got.Equal(input) {
		t.Errorf("CeilMinute = %v, want %v", got, input)
	}
}
