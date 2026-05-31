package schedules

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/app"
)

type fakeRegistry struct {
	schedules []app.Schedule
	updateErr error
}

func (f *fakeRegistry) List() ([]app.Schedule, error) {
	return append([]app.Schedule(nil), f.schedules...), nil
}

func (f *fakeRegistry) Update(schedule app.Schedule) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	for i := range f.schedules {
		if f.schedules[i].ID == schedule.ID {
			f.schedules[i] = schedule
			return nil
		}
	}
	return errors.New("not found")
}

type fakeDispatcher struct {
	dispatched []app.Schedule
	err        error
}

func (f *fakeDispatcher) Dispatch(_ context.Context, schedule app.Schedule) error {
	if f.err != nil {
		return f.err
	}
	f.dispatched = append(f.dispatched, schedule)
	return nil
}

func TestIsDueReturnsFalseForDisabledSchedule(t *testing.T) {
	s := app.Schedule{ID: "s1", ScheduleType: "cron", Cron: "0 * * * *", Enabled: false}
	due, _, err := IsDue(s, time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if due {
		t.Error("expected disabled schedule to not be due")
	}
}

func TestIsDueReturnsTrueForMatchingCronNotYetTriggered(t *testing.T) {
	s := app.Schedule{
		ID: "s1", ScheduleType: "cron", Cron: "0 9 * * *",
		Enabled: true, LastTriggeredAt: time.Time{},
	}
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)
	due, _, err := IsDue(s, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !due {
		t.Error("expected cron schedule to be due")
	}
}

func TestIsDueReturnsFalseForAlreadyTriggeredThisMinute(t *testing.T) {
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)
	s := app.Schedule{
		ID: "s1", ScheduleType: "cron", Cron: "0 9 * * *",
		Enabled: true, LastTriggeredAt: now,
	}
	due, _, err := IsDue(s, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if due {
		t.Error("expected already-triggered schedule to not be due")
	}
}

func TestIsDueReturnsTrueForEverySchedulePastNextRun(t *testing.T) {
	now := time.Now().UTC()
	s := app.Schedule{
		ID: "s1", ScheduleType: "every", Every: "15m0s",
		Enabled: true, CreatedAt: now.Add(-30 * time.Minute),
		NextRunAt: now.Add(-1 * time.Minute),
	}
	due, normalized, err := IsDue(s, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !due {
		t.Error("expected every schedule to be due")
	}
	if normalized.NextRunAt.IsZero() {
		t.Error("expected NextRunAt to be updated")
	}
}

func TestIsDueReturnsFalseForEveryScheduleBeforeNextRun(t *testing.T) {
	now := time.Now().UTC()
	s := app.Schedule{
		ID: "s1", ScheduleType: "every", Every: "15m0s",
		Enabled: true, CreatedAt: now.Add(-30 * time.Minute),
		NextRunAt: now.Add(5 * time.Minute),
	}
	due, _, err := IsDue(s, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if due {
		t.Error("expected schedule before NextRunAt to not be due")
	}
}

func TestIsDueReturnsErrorForUnsupportedType(t *testing.T) {
	s := app.Schedule{ID: "s1", ScheduleType: "unknown", Enabled: true}
	_, _, err := IsDue(s, time.Now())
	if err == nil {
		t.Error("expected error for unsupported schedule type")
	}
}

func TestIsDueReturnsErrorForInvalidEveryDuration(t *testing.T) {
	s := app.Schedule{ID: "s1", ScheduleType: "every", Every: "invalid", Enabled: true}
	_, _, err := IsDue(s, time.Now())
	if err == nil {
		t.Error("expected error for invalid every duration")
	}
}

func TestIsDueRejectsEveryDurationUnderOneMinute(t *testing.T) {
	s := app.Schedule{ID: "s1", ScheduleType: "every", Every: "30s", Enabled: true}
	_, _, err := IsDue(s, time.Now())
	if err == nil {
		t.Error("expected error for every duration under 1m")
	}
}

func TestIsDueCalculatesNextRunFromCreatedAtWhenZero(t *testing.T) {
	now := time.Now().UTC()
	s := app.Schedule{
		ID: "s1", ScheduleType: "every", Every: "15m0s",
		Enabled: true, CreatedAt: now.Add(-30 * time.Minute),
		NextRunAt: time.Time{},
	}
	due, normalized, err := IsDue(s, now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !due {
		t.Error("expected schedule to be due")
	}
	if normalized.NextRunAt.IsZero() {
		t.Error("expected NextRunAt to be set")
	}
}

func TestDispatchDueDispatchesMatchingSchedules(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now().UTC()
	registry := &fakeRegistry{
		schedules: []app.Schedule{
			{ID: "s1", ScheduleType: "every", Every: "1m0s", Enabled: true, CreatedAt: now.Add(-5 * time.Minute), NextRunAt: now.Add(-1 * time.Minute)},
			{ID: "s2", ScheduleType: "every", Every: "1h0s", Enabled: true, CreatedAt: now, NextRunAt: now.Add(30 * time.Minute)},
		},
	}
	dispatcher := &fakeDispatcher{}
	ctx := context.Background()

	dispatched, err := DispatchDue(ctx, registry, dispatcher)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(dispatched) != 1 || dispatched[0].ID != "s1" {
		t.Errorf("expected 1 dispatched schedule (s1), got %v", dispatched)
	}
	if len(dispatcher.dispatched) != 1 || dispatcher.dispatched[0].ID != "s1" {
		t.Errorf("expected dispatcher called once for s1, got %v", dispatcher.dispatched)
	}
}

func TestDispatchDueSkipsDisabledSchedules(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now().UTC()
	registry := &fakeRegistry{
		schedules: []app.Schedule{
			{ID: "s1", ScheduleType: "every", Every: "1m0s", Enabled: false, CreatedAt: now.Add(-5 * time.Minute), NextRunAt: now.Add(-1 * time.Minute)},
		},
	}
	dispatcher := &fakeDispatcher{}
	ctx := context.Background()

	dispatched, err := DispatchDue(ctx, registry, dispatcher)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(dispatched) != 0 {
		t.Errorf("expected 0 dispatched, got %d", len(dispatched))
	}
}

func TestDispatchDueReturnsErrorWhenDispatchFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := time.Now().UTC()
	registry := &fakeRegistry{
		schedules: []app.Schedule{
			{ID: "s1", ScheduleType: "every", Every: "1m0s", Enabled: true, CreatedAt: now.Add(-5 * time.Minute), NextRunAt: now.Add(-1 * time.Minute)},
		},
	}
	dispatcher := &fakeDispatcher{err: errors.New("boom")}
	ctx := context.Background()

	_, err := DispatchDue(ctx, registry, dispatcher)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, fmt.Errorf("dispatch schedules: %w", fmt.Errorf("s1: dispatch: %w", errors.New("boom")))) && err.Error() != "dispatch schedules: s1: dispatch: boom" {
		t.Errorf("unexpected error: %v", err)
	}
}
