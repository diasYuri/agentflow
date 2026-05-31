package schedules

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/workflowctl/paths"
)

// Dispatcher executes a scheduled workflow run.
type Dispatcher interface {
	Dispatch(context.Context, app.Schedule) error
}

// ExecDispatcher runs schedules by spawning the agentflow binary.
type ExecDispatcher struct{}

func (d *ExecDispatcher) Dispatch(ctx context.Context, schedule app.Schedule) error {
	agentflowPath, err := paths.FindBinary("agentflow", "AGENTFLOW_PATH")
	if err != nil {
		return err
	}
	args, err := RunArgs(schedule)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, agentflowPath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Fire-and-forget: errors are only visible in stdout/stderr.
	return cmd.Start()
}

// Registry provides read/write access to persisted schedules.
type Registry interface {
	List() ([]app.Schedule, error)
	Update(app.Schedule) error
}

// DispatchDue iterates all schedules, dispatches those that are due, and
// returns the list of dispatched schedules. It acquires a process-wide lock
// so that only one tick runs concurrently.
func DispatchDue(ctx context.Context, registry Registry, dispatcher Dispatcher) ([]app.Schedule, error) {
	lock, err := AcquireLock()
	if err != nil {
		return nil, err
	}
	defer lock.Close()

	schedules, err := registry.List()
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	currentMinute := now.Truncate(time.Minute)
	var dispatched []app.Schedule
	var dispatchErrs []error

	for _, schedule := range schedules {
		if !schedule.Enabled {
			continue
		}
		due, normalized, err := IsDue(schedule, now)
		if err != nil {
			dispatchErrs = append(dispatchErrs, fmt.Errorf("%s: %w", schedule.ID, err))
			continue
		}
		if !due {
			continue
		}
		if err := dispatcher.Dispatch(ctx, schedule); err != nil {
			dispatchErrs = append(dispatchErrs, fmt.Errorf("%s: dispatch: %w", schedule.ID, err))
			continue
		}
		schedule.LastTriggeredAt = currentMinute
		schedule.NextRunAt = normalized.NextRunAt
		schedule.UpdatedAt = now
		if err := registry.Update(schedule); err != nil {
			dispatchErrs = append(dispatchErrs, fmt.Errorf("%s: persist dispatch state: %w", schedule.ID, err))
			continue
		}
		dispatched = append(dispatched, schedule)
	}

	if len(dispatchErrs) > 0 {
		return dispatched, fmt.Errorf("dispatch schedules: %w", JoinErrors(dispatchErrs))
	}
	return dispatched, nil
}

// IsDue reports whether a schedule should run at the given time. It also
// returns a normalized copy of the schedule with an updated NextRunAt.
func IsDue(schedule app.Schedule, now time.Time) (bool, app.Schedule, error) {
	if !schedule.Enabled {
		return false, schedule, nil
	}
	normalized := schedule
	switch schedule.ScheduleType {
	case "cron":
		matched, err := Matches(now, schedule.Cron)
		if err != nil {
			return false, normalized, err
		}
		if !matched {
			return false, normalized, nil
		}
		lastMinute := schedule.LastTriggeredAt.UTC().Truncate(time.Minute)
		currentMinute := now.UTC().Truncate(time.Minute)
		if !lastMinute.IsZero() && !lastMinute.Before(currentMinute) {
			return false, normalized, nil
		}
		return true, normalized, nil
	case "every":
		duration, err := time.ParseDuration(schedule.Every)
		if err != nil {
			return false, normalized, fmt.Errorf("parse every duration: %w", err)
		}
		if duration < time.Minute {
			return false, normalized, fmt.Errorf("every duration must be at least 1m")
		}
		next := schedule.NextRunAt
		if next.IsZero() {
			next = CeilMinute(schedule.CreatedAt.Add(duration))
		}
		if now.Before(next) {
			normalized.NextRunAt = next
			return false, normalized, nil
		}
		for !next.After(now) {
			next = CeilMinute(next.Add(duration))
		}
		normalized.NextRunAt = next
		return true, normalized, nil
	default:
		return false, normalized, fmt.Errorf("unsupported schedule type %q", schedule.ScheduleType)
	}
}
