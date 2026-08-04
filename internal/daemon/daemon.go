package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/thejerf/suture/v4"

	channelsqlite "github.com/diasYuri/agentflow/internal/adapters/channel/sqlite"
	executionsqlite "github.com/diasYuri/agentflow/internal/adapters/execution/sqlite"
	knowledgeruntime "github.com/diasYuri/agentflow/internal/adapters/knowledge/runtime"
	maestrogoal "github.com/diasYuri/agentflow/internal/adapters/maestro/goal"
	maestrosqlite "github.com/diasYuri/agentflow/internal/adapters/maestro/sqlite"
	channelapp "github.com/diasYuri/agentflow/internal/app/channel"
	executionapp "github.com/diasYuri/agentflow/internal/app/execution"
	maestroapp "github.com/diasYuri/agentflow/internal/app/maestro"
	resourceapp "github.com/diasYuri/agentflow/internal/app/resource"
	"github.com/diasYuri/agentflow/internal/bootstrap"
	coreports "github.com/diasYuri/agentflow/internal/core/ports"
)

func Run(ctx context.Context, cfg Config, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.MaxConcurrentRuns <= 0 {
		cfg.MaxConcurrentRuns = defaultMaxConcurrentRuns
	}
	if cfg.SocketPath == "" || cfg.PIDPath == "" || cfg.LogPath == "" || cfg.RunRoot == "" || cfg.DBPath == "" {
		defaults := DefaultConfig()
		if cfg.SocketPath == "" {
			cfg.SocketPath = defaults.SocketPath
		}
		if cfg.PIDPath == "" {
			cfg.PIDPath = defaults.PIDPath
		}
		if cfg.LogPath == "" {
			cfg.LogPath = defaults.LogPath
		}
		if cfg.RunRoot == "" {
			cfg.RunRoot = defaults.RunRoot
		}
		if cfg.DBPath == "" {
			cfg.DBPath = defaults.DBPath
		}
	}
	if err := os.MkdirAll(filepath.Dir(cfg.PIDPath), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.RunRoot, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(cfg.PIDPath, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644); err != nil {
		return err
	}
	defer func() {
		_ = os.Remove(cfg.PIDPath)
	}()

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	startedAt := time.Now()
	runSupervisor := suture.NewSimple("agentflowd-workflows")
	store, err := OpenSQLiteRunStore(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()
	knowledgeStore, knowledgeService, knowledgeActor, err := openKnowledgeService(ctx, cfg)
	if err != nil {
		return err
	}
	defer knowledgeStore.Close()
	maestroStore, err := maestrosqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open maestro store: %w", err)
	}
	defer maestroStore.Close()
	maestroService, err := maestroapp.NewService(maestroStore, maestrogoal.LegacyPlanner{}, nil, nil, uuid.NewString, time.Now)
	if err != nil {
		return fmt.Errorf("configure maestro harness: %w", err)
	}
	channelStore, err := channelsqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open channel mapping store: %w", err)
	}
	defer channelStore.Close()
	channelGateway, err := channelapp.NewGateway(channelStore, maestroService)
	if err != nil {
		return fmt.Errorf("configure channel gateway: %w", err)
	}
	executionStore, err := executionsqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open execution store: %w", err)
	}
	defer executionStore.Close()
	executions, err := executionapp.NewService(executionStore, uuid.NewString, time.Now)
	if err != nil {
		return fmt.Errorf("configure execution service: %w", err)
	}
	health := bootstrap.NewProviderHealthRegistry(bootstrap.RuntimeOptions{
		CodexPath:        firstNonEmpty(cfg.CodexPath, os.Getenv("AGENTFLOW_CODEX_PATH")),
		ClaudePath:       firstNonEmpty(cfg.ClaudePath, os.Getenv("AGENTFLOW_CLAUDE_PATH")),
		PiPath:           firstNonEmpty(cfg.PiPath, os.Getenv("AGENTFLOW_PI_PATH")),
		OpencodePath:     firstNonEmpty(cfg.OpencodePath, os.Getenv("AGENTFLOW_OPENCODE_PATH")),
		FakeProviderPath: firstNonEmpty(cfg.FakeProviderPath, os.Getenv("AGENTFLOW_FAKE_PROVIDER_PATH")),
	})
	manager := NewManagerWithStoreAndExecutionService(cfg, runSupervisor, logger, store, executions)
	reconciler := newExecutionReconciler(executions, logger)
	healSupervisor := NewHealSupervisor(manager, runSupervisor)
	manager.SetHealSupervisor(healSupervisor)
	breaker := NewCircuitBreaker(CircuitBreakerConfig{}, health, nil, logger, defaultProviderNames(health)...)
	breaker.Start(ctx)
	manager.SetCircuitBreaker(breaker)
	server := NewServer(cfg, manager, startedAt, stop, logger, health)
	server.SetKnowledgeService(knowledgeService, knowledgeActor)
	server.SetChannelGateway(channelGateway)
	manager.SetKnowledge(knowledgeruntime.Context{Service: knowledgeService}, knowledgeActor)
	workspaces, err := bootstrap.NewWorkspaceService(filepath.Dir(cfg.DBPath))
	if err != nil {
		return fmt.Errorf("configure workspace resolver: %w", err)
	}
	resolver, err := resourceapp.NewResolver(workspaces)
	if err != nil {
		return fmt.Errorf("configure resource resolver: %w", err)
	}
	server.SetWorkflowDefinitionScopeResolver(resolver)

	root := suture.New("agentflowd", suture.Spec{
		EventHook: func(event suture.Event) {
			logger.Info("suture event", "event", fmt.Sprint(event))
		},
		Timeout: 10 * time.Second,
	})
	root.Add(runSupervisor)
	root.Add(manager)
	root.Add(reconciler)
	root.Add(server)
	logger.Info("agentflowd starting", "socket", cfg.SocketPath, "run_root", cfg.RunRoot)
	err = root.Serve(ctx)
	breaker.Stop()
	if err == nil || errors.Is(err, suture.ErrDoNotRestart) {
		logger.Info("agentflowd stopped")
		return nil
	}
	return err
}

// defaultProviderNames returns the names known to the health
// registry in a stable order. Used to seed the breaker.
func defaultProviderNames(health *coreports.MultiProviderHealth) []string {
	if health == nil {
		return nil
	}
	return health.Names()
}
