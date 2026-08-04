package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	corechannel "github.com/diasYuri/agentflow/internal/core/channel"
	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

func TestStoreResolvesOnlyActiveMapping(t *testing.T) {
	store, err := Open(context.Background(), t.TempDir()+"/channel.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	value := corechannel.IdentityMapping{ID: "mapping-1", Channel: "slack", ExternalWorkspaceID: "T1", ExternalUserID: "U1", Actor: coremaestro.Actor{ID: "actor-1", Kind: coremaestro.ActorUser}, WorkspaceID: coreworkspace.DefaultWorkspaceID, Actions: []string{"objective.create"}, CreatedAt: time.Now().UTC()}
	if err := store.CreateChannelIdentityMapping(context.Background(), value); err != nil {
		t.Fatal(err)
	}
	got, err := store.ResolveChannelIdentityMapping(context.Background(), "slack", "T1", "U1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Actor.ID != "actor-1" {
		t.Fatalf("actor=%q", got.Actor.ID)
	}
	if err := store.RevokeChannelIdentityMapping(context.Background(), value.ID); err != nil {
		t.Fatal(err)
	}
	_, err = store.ResolveChannelIdentityMapping(context.Background(), "slack", "T1", "U1")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err=%v, want ErrNotFound", err)
	}
	replacement := value
	replacement.ID = "mapping-2"
	replacement.Actor.ID = "actor-2"
	if err := store.CreateChannelIdentityMapping(context.Background(), replacement); err != nil {
		t.Fatalf("recreate mapping: %v", err)
	}
	got, err = store.ResolveChannelIdentityMapping(context.Background(), "slack", "T1", "U1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "mapping-2" || got.Actor.ID != "actor-2" {
		t.Fatalf("replacement=%+v", got)
	}
}
