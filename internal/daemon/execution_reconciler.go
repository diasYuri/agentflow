package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/thejerf/suture/v4"

	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
)

const executionReconcileInterval = time.Minute

type executionReconciler struct {
	executions *executionapp.Service
	logger     *slog.Logger
}

func newExecutionReconciler(executions *executionapp.Service, logger *slog.Logger) *executionReconciler {
	return &executionReconciler{executions: executions, logger: logger}
}

func (r *executionReconciler) Serve(ctx context.Context) error {
	r.reconcile(ctx)
	ticker := time.NewTicker(executionReconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return suture.ErrDoNotRestart
		case <-ticker.C:
			r.reconcile(ctx)
		}
	}
}

func (r *executionReconciler) reconcile(ctx context.Context) {
	values, err := r.executions.Reconcile(ctx)
	if err != nil {
		r.logger.Error("reconcile execution leases", "error", err)
		return
	}
	for _, value := range values {
		r.logger.Warn("execution paused after lease expiry", "execution_id", value.ID)
	}
}
