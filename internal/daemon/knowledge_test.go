package daemon

import (
	"context"
	"testing"

	"github.com/diasYuri/agentflow/internal/adapters/knowledge/embedding"
)

func TestEmbeddingProvider(t *testing.T) {
	t.Setenv("AGENTFLOW_EMBEDDINGS_PROVIDER", "")
	t.Setenv("AGENTFLOW_EMBEDDINGS_MODEL", "")
	t.Setenv("AGENTFLOW_EMBEDDINGS_BASE_URL", "")
	t.Setenv("AGENTFLOW_EMBEDDINGS_API_KEY_ENV", "")

	tests := []struct {
		name     string
		cfg      Config
		provider any
		wantErr  bool
	}{
		{name: "empty", provider: nil},
		{name: "disabled", cfg: Config{EmbeddingProvider: "disabled"}, provider: nil},
		{name: "openai compatible", cfg: Config{EmbeddingProvider: "openai-compatible", EmbeddingModel: "test-model"}, provider: embedding.OpenAICompatible{}},
		{name: "ollama", cfg: Config{EmbeddingProvider: "ollama", EmbeddingModel: "test-model"}, provider: embedding.Ollama{}},
		{name: "invalid", cfg: Config{EmbeddingProvider: "unknown"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider, _, err := embeddingProvider(tt.cfg)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("embeddingProvider() error = %v", err)
			}
			if tt.provider == nil {
				if provider != nil {
					t.Fatalf("provider = %T, want nil", provider)
				}
				return
			}
			switch tt.provider.(type) {
			case embedding.OpenAICompatible:
				if _, ok := provider.(embedding.OpenAICompatible); !ok {
					t.Fatalf("provider = %T, want OpenAICompatible", provider)
				}
			case embedding.Ollama:
				if _, ok := provider.(embedding.Ollama); !ok {
					t.Fatalf("provider = %T, want Ollama", provider)
				}
			}
		})
	}
}

func TestOpenKnowledgeServiceWithoutEmbeddings(t *testing.T) {
	for _, provider := range []string{"", "disabled", "openai-compatible", "ollama"} {
		t.Run(providerOrDefault(provider), func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.DBPath = t.TempDir() + "/knowledge.sqlite"
			cfg.EmbeddingProvider = provider
			cfg.EmbeddingModel = "test-model"
			store, service, _, err := openKnowledgeService(context.Background(), cfg)
			if err != nil {
				t.Fatalf("openKnowledgeService() error = %v", err)
			}
			if service == nil {
				t.Fatal("service is nil")
			}
			if err := store.Close(); err != nil {
				t.Fatalf("close store: %v", err)
			}
		})
	}
}

func TestOpenKnowledgeServiceRejectsInvalidEmbeddingProvider(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DBPath = t.TempDir() + "/knowledge.sqlite"
	cfg.EmbeddingProvider = "invalid"
	store, service, _, err := openKnowledgeService(context.Background(), cfg)
	if err == nil || store != nil || service != nil {
		t.Fatalf("store=%#v service=%#v err=%v", store, service, err)
	}
}

func providerOrDefault(provider string) string {
	if provider == "" {
		return "default"
	}
	return provider
}
