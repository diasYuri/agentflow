package goal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/diasYuri/agentflow/internal/core/run"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
	runworkflow "github.com/diasYuri/agentflow/internal/core/runtime"
	coreworkflow "github.com/diasYuri/agentflow/internal/core/workflow"
)

// Launcher hands a generated workflow.Spec to the regular
// RunWorkflow use case, persisting the spec under the dynamic-
// runs directory first. The launcher is the bridge between the
// in-memory orchestrator and the on-disk runtime.
//
// The launcher is responsible for:
//
//   - Picking the run ID (or honoring a pre-set one).
//   - Resolving the per-run directory under `<runRoot>/dynamic/`.
//   - Writing workflow.yaml.
//   - Calling the use case with the right Source / GoalText /
//     RefinedGoal / GeneratedWorkflowPath fields populated.
//   - On dry-run, skipping the use case and returning the spec
//     path only.
//
// Launcher is not safe for concurrent use.
type Launcher struct {
	// UseCase is the regular workflow runtime. Required.
	UseCase *runworkflow.RunWorkflowUseCase

	// RunRoot is the parent of the per-source subdirectories.
	// For SourceGoal runs the spec is written under
	// `<RunRoot>/dynamic/<runID>/workflow.yaml`. Defaults to the
	// use case's Runs base dir when empty.
	RunRoot string

	// Now, when non-nil, returns the current time. Used for test
	// determinism. Defaults to time.Now.
	Now func() time.Time
}

// Launch writes spec to the per-run dir and hands it off to the
// use case. On a non-dry-run, the returned Result has Spec,
// SpecYAML, SpecPath, RunID, and RunDir populated. On dry-run the
// use case is not invoked and RunID/RunDir are left empty (the
// spec is still written to the per-run dir for inspection, but no
// run record is created).
func (l *Launcher) Launch(
	ctx context.Context,
	req Request,
	spec *coreworkflow.WorkflowSpec,
	refined *corerun.RefinedSummary,
) (Result, error) {
	if spec == nil {
		return Result{}, fmt.Errorf("launcher: spec is required")
	}
	if l.UseCase == nil && !req.DryRun {
		return Result{}, fmt.Errorf("launcher: use case is required")
	}

	now := l.Now
	if now == nil {
		now = time.Now
	}

	// Marshal the spec to YAML. This is what the runtime will
	// load via the workflow repo, so the on-disk shape must
	// match what the YAML loader expects.
	specYAML, err := coreworkflow.MarshalYAML(spec)
	if err != nil {
		return Result{}, fmt.Errorf("launcher: marshal spec: %w", err)
	}

	// Pick the run ID. We always set one explicitly so the
	// per-run directory is deterministic for the CLI's status
	// display.
	runID := req.RunID
	if runID == "" {
		runID = runworkflow.NewRunID(spec.Name, now())
	}

	runRoot := l.RunRoot
	if runRoot == "" {
		// Best-effort fallback. The use case's repository holds
		// the canonical root, but we cannot ask it for the path
		// without leaking ports. Callers should set RunRoot.
		runRoot = filepath.Join(".agentflow", "runs")
	}
	runDir := filepath.Join(runRoot, run.SourceGoal.Subdir(), runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("launcher: create run dir: %w", err)
	}

	specPath := filepath.Join(runDir, "workflow.yaml")
	if err := os.WriteFile(specPath, []byte(specYAML), 0o644); err != nil {
		return Result{}, fmt.Errorf("launcher: write spec: %w", err)
	}

	// Optional explicit copy for the user.
	if req.SavePath != "" {
		if err := os.WriteFile(req.SavePath, []byte(specYAML), 0o644); err != nil {
			return Result{}, fmt.Errorf("launcher: write save path: %w", err)
		}
	}

	res := Result{
		Refined:  refined,
		Spec:     spec,
		SpecYAML: specYAML,
		SpecPath: specPath,
	}

	if req.DryRun {
		// No run was created on dry-run, so the documented
		// contract on Result.RunID / Result.RunDir ("Empty on
		// DryRun") holds. The CLI's success printer uses
		// `if res.RunID != ""` as the source of truth.
		return res, nil
	}

	res.RunID = runID
	res.RunDir = runDir

	tag := req.Tag
	if tag == "" && refined != nil && refined.Slug != "" {
		tag = "goal:" + refined.Slug
	}

	opts := runworkflow.RunOptions{
		WorkflowRef:           specPath,
		RunID:                 runID,
		Inputs:                req.Inputs,
		Vars:                  req.Vars,
		WorkingDir:            req.WorkingDir,
		Workspace:             req.Workspace,
		Tag:                   tag,
		Source:                corerun.SourceGoal,
		GoalText:              req.Goal,
		RefinedGoal:           refined,
		GeneratedWorkflowPath: specPath,
	}

	runResult, err := l.UseCase.Run(ctx, opts)
	// Surface the underlying RunResult on the public
	// Result even on error. The runtime can return
	// (RunResult, err) where err wraps a node failure
	// but the RunResult has a meaningful Status
	// (RunFailed / RunPaused / RunCancelled) the
	// orchestrator needs to inspect to decide whether
	// to heal. Discarding the RunResult on error was
	// a bug: it made the engine unable to recover
	// from launch errors. The orchestrator's heal
	// phase can only fire when res.RunResult is
	// non-nil.
	if runResult.RunID != "" {
		res.RunResult = &runResult
	}
	if err != nil {
		return res, fmt.Errorf("launcher: use case run: %w", err)
	}
	if runResult.RunDir != "" {
		res.RunDir = runResult.RunDir
	}
	return res, nil
}
