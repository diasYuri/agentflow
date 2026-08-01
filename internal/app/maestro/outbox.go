package maestro

import (
	"context"
	"fmt"

	"github.com/diasYuri/agentflow/internal/core/ports"
)

type OutboxPublisher struct {
	repository ports.MaestroRepository
	sink       ports.MaestroEventSink
}

func NewOutboxPublisher(repository ports.MaestroRepository, sink ports.MaestroEventSink) (*OutboxPublisher, error) {
	if repository == nil || sink == nil {
		return nil, fmt.Errorf("maestro repository and event sink are required")
	}
	return &OutboxPublisher{repository: repository, sink: sink}, nil
}

func (p *OutboxPublisher) Publish(ctx context.Context, consumer string, limit int) (int, error) {
	events, err := p.repository.ReadOutbox(ctx, consumer, limit)
	if err != nil {
		return 0, err
	}
	for _, event := range events {
		if err := p.sink.Publish(ctx, event); err != nil {
			return 0, err
		}
		if err := p.repository.AcknowledgeOutbox(ctx, consumer, event.Cursor); err != nil {
			return 0, err
		}
	}
	return len(events), nil
}
