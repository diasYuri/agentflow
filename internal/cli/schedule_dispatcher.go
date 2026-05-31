package cli

import (
	"context"

	"github.com/diasYuri/agentflow/internal/app"
	"github.com/diasYuri/agentflow/internal/workflowctl/schedules"
)

type scheduleDispatcher interface {
	Dispatch(context.Context, app.Schedule) error
}

var newScheduleDispatcher = func() scheduleDispatcher {
	return &execScheduleDispatcher{}
}

type execScheduleDispatcher struct{}

func (d *execScheduleDispatcher) Dispatch(ctx context.Context, schedule app.Schedule) error {
	return (&schedules.ExecDispatcher{}).Dispatch(ctx, schedule)
}

func dispatchDueSchedules(ctx context.Context, registry *app.ScheduleRegistry, dispatcher scheduleDispatcher) error {
	_, err := schedules.DispatchDue(ctx, registry, dispatcher)
	return err
}
