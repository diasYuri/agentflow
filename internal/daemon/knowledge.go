package daemon

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	knowledgeauth "github.com/diasYuri/agentflow/internal/adapters/knowledge"
	"github.com/diasYuri/agentflow/internal/adapters/knowledge/embedding"
	knowledgesqlite "github.com/diasYuri/agentflow/internal/adapters/knowledge/sqlite"
	appknowledge "github.com/diasYuri/agentflow/internal/app/knowledge"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
)

func openKnowledgeService(ctx context.Context, cfg Config) (*knowledgesqlite.Store, *appknowledge.Service, coremaestro.Actor, error) {
	store, err := knowledgesqlite.Open(ctx, cfg.DBPath)
	if err != nil {
		return nil, nil, coremaestro.Actor{}, fmt.Errorf("open knowledge store: %w", err)
	}
	authorizer, err := knowledgeauth.NewRBACAuthorizer(store, knowledgeauth.LocalPrincipal)
	if err != nil {
		_ = store.Close()
		return nil, nil, coremaestro.Actor{}, err
	}
	actor := coremaestro.Actor{ID: knowledgeauth.LocalPrincipal(), Kind: coremaestro.ActorUser}
	provider, model, err := embeddingProvider(cfg)
	if err != nil {
		_ = store.Close()
		return nil, nil, coremaestro.Actor{}, err
	}
	var vectors ports.KnowledgeVectorStore
	if provider != nil {
		vectors = store
	}
	service, err := appknowledge.NewHybridService(store, store, authorizer, uuid.NewString, time.Now, provider, vectors, model)
	if err != nil {
		_ = store.Close()
		return nil, nil, coremaestro.Actor{}, err
	}
	return store, service, actor, nil
}

func embeddingProvider(cfg Config) (ports.EmbeddingProvider, string, error) {
	provider := strings.ToLower(strings.TrimSpace(firstNonEmpty(cfg.EmbeddingProvider, os.Getenv("AGENTFLOW_EMBEDDINGS_PROVIDER"))))
	model := strings.TrimSpace(firstNonEmpty(cfg.EmbeddingModel, os.Getenv("AGENTFLOW_EMBEDDINGS_MODEL")))
	baseURL := strings.TrimSpace(firstNonEmpty(cfg.EmbeddingBaseURL, os.Getenv("AGENTFLOW_EMBEDDINGS_BASE_URL")))
	switch provider {
	case "", "disabled":
		return nil, model, nil
	case "openai", "openai-compatible":
		keyEnv := firstNonEmpty(cfg.EmbeddingAPIKeyEnv, os.Getenv("AGENTFLOW_EMBEDDINGS_API_KEY_ENV"), "OPENAI_API_KEY")
		return embedding.OpenAICompatible{BaseURL: baseURL, APIKey: os.Getenv(keyEnv), Model: model}, model, nil
	case "ollama":
		return embedding.Ollama{BaseURL: baseURL, Model: model}, model, nil
	default:
		return nil, "", fmt.Errorf("unsupported embeddings provider %q", provider)
	}
}
