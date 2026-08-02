package maestro

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	coremaestro "github.com/diasYuri/agentflow/internal/core/maestro"
	"github.com/diasYuri/agentflow/internal/core/ports"
	coreworkspace "github.com/diasYuri/agentflow/internal/core/workspace"
)

const (
	DefaultTraceRetention = 90 * 24 * time.Hour
	DefaultMinimumSamples = 20
	DefaultMinimumQuality = 0.80
)

type ObservabilityService struct {
	repository ports.MaestroObservabilityRepository
	newID      IDGenerator
	now        Clock
}

func NewObservabilityService(repository ports.MaestroObservabilityRepository, newID IDGenerator, now Clock) (*ObservabilityService, error) {
	if repository == nil || newID == nil {
		return nil, fmt.Errorf("maestro observability repository and id generator are required")
	}
	if now == nil {
		now = time.Now
	}
	return &ObservabilityService{repository: repository, newID: newID, now: now}, nil
}

func (s *ObservabilityService) RecordTrace(ctx context.Context, trace coremaestro.Trace) error {
	if trace.ID == "" {
		trace.ID = s.newID()
	}
	if trace.OccurredAt.IsZero() {
		trace.OccurredAt = s.now().UTC()
	}
	if trace.Version == 0 {
		trace.Version = 1
	}
	return s.repository.SaveTrace(ctx, trace)
}

func (s *ObservabilityService) EvaluateTrace(ctx context.Context, trace coremaestro.Trace, actor coremaestro.Actor, evidence []coremaestro.Evidence) (coremaestro.Evaluation, error) {
	if err := trace.Validate(); err != nil {
		return coremaestro.Evaluation{}, err
	}
	status, score, summary := coremaestro.EvaluationPassed, 1.0, "execution completed without incidents"
	if trace.Status != coremaestro.TraceSucceeded || trace.IncidentCount > 0 {
		status, score, summary = coremaestro.EvaluationFailed, 0, "execution failed or recorded an incident"
	}
	evaluation := coremaestro.Evaluation{ID: s.newID(), TraceID: trace.ID, Scope: trace.Scope, Actor: actor, ObjectiveID: trace.ObjectiveID, TaskID: trace.TaskID, OutputRef: nonEmpty(trace.TurnID, trace.ID), Evidence: evidence, Status: status, Summary: summary, Rubric: "deterministic/v1", Score: score, Confidence: 1, CreatedAt: s.now().UTC(), Version: 1}
	if err := s.repository.SaveEvaluationRecord(ctx, evaluation); err != nil {
		return coremaestro.Evaluation{}, err
	}
	return evaluation, nil
}

func (s *ObservabilityService) Scorecards(ctx context.Context, valueScope coreworkspace.Context, taskClass string) ([]coremaestro.Scorecard, error) {
	traces, err := s.repository.ListTraces(ctx, valueScope, time.Time{}, time.Time{})
	if err != nil {
		return nil, err
	}
	type bucket struct{ values []coremaestro.Trace }
	buckets := map[string]*bucket{}
	for _, trace := range traces {
		if taskClass != "" && trace.TaskClass != taskClass {
			continue
		}
		key := trace.TaskClass + "\x00" + trace.Provider + "\x00" + trace.Model
		if buckets[key] == nil {
			buckets[key] = &bucket{}
		}
		buckets[key].values = append(buckets[key].values, trace)
	}
	result := make([]coremaestro.Scorecard, 0, len(buckets))
	for _, bucket := range buckets {
		first := bucket.values[0]
		card := coremaestro.Scorecard{Scope: first.Scope, TaskClass: first.TaskClass, Provider: first.Provider, Model: first.Model, SampleSize: len(bucket.values)}
		for _, trace := range bucket.values {
			if trace.Status == coremaestro.TraceSucceeded {
				card.SuccessRate += 1
				card.QualityScore += 1
			}
			card.AverageCostUSD += trace.Usage.CostUSD
			card.AverageLatency += trace.Duration
			if trace.IncidentCount > 0 {
				card.IncidentRate += 1
			}
			if trace.OccurredAt.After(card.UpdatedAt) {
				card.UpdatedAt = trace.OccurredAt
			}
		}
		card.SuccessRate /= float64(card.SampleSize)
		card.QualityScore /= float64(card.SampleSize)
		card.AverageCostUSD /= float64(card.SampleSize)
		card.AverageLatency /= time.Duration(card.SampleSize)
		card.IncidentRate /= float64(card.SampleSize)
		if err := s.repository.SaveScorecard(ctx, card); err != nil {
			return nil, err
		}
		result = append(result, card)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].TaskClass != result[j].TaskClass {
			return result[i].TaskClass < result[j].TaskClass
		}
		if result[i].Provider != result[j].Provider {
			return result[i].Provider < result[j].Provider
		}
		return result[i].Model < result[j].Model
	})
	return result, nil
}

func (s *ObservabilityService) Route(ctx context.Context, request coremaestro.RoutingDecision, policy coremaestro.RoutingPolicy) (coremaestro.RoutingDecision, error) {
	if err := policy.Validate(); err != nil {
		return coremaestro.RoutingDecision{}, err
	}
	if request.ID == "" {
		request.ID = s.newID()
	}
	if request.CreatedAt.IsZero() {
		request.CreatedAt = s.now().UTC()
	}
	if request.Version == 0 {
		request.Version = 1
	}
	request.Mode, request.Candidates = policy.Mode, append([]coremaestro.RoutingCandidate(nil), policy.Allowed...)
	if policy.MinimumSamples == 0 {
		policy.MinimumSamples = DefaultMinimumSamples
	}
	if policy.MinimumQuality == 0 {
		policy.MinimumQuality = DefaultMinimumQuality
	}
	if policy.Mode == coremaestro.RoutingManual {
		if request.Selected.Provider == "" {
			request.Selected = policy.Fallback
			request.Fallback = true
		}
		request.Reason, request.Applied = "manual routing retains the requested selection", false
		return s.saveDecision(ctx, request)
	}
	cards, err := s.Scorecards(ctx, request.Scope, request.TaskClass)
	if err != nil {
		return coremaestro.RoutingDecision{}, err
	}
	eligible := make([]coremaestro.Scorecard, 0)
	for _, candidate := range policy.Allowed {
		if candidate.Capacity <= 0 {
			continue
		}
		for _, card := range cards {
			if card.Provider != candidate.Provider || card.Model != candidate.Model || card.SampleSize < policy.MinimumSamples || card.QualityScore < policy.MinimumQuality {
				continue
			}
			if policy.MaximumCostUSD > 0 && card.AverageCostUSD > policy.MaximumCostUSD {
				continue
			}
			eligible = append(eligible, card)
		}
	}
	if len(eligible) == 0 {
		request.Selected, request.Fallback, request.Reason = policy.Fallback, true, "no allowed candidate has sufficient comparable evidence"
	} else {
		sort.SliceStable(eligible, func(i, j int) bool {
			if eligible[i].QualityScore != eligible[j].QualityScore {
				return eligible[i].QualityScore > eligible[j].QualityScore
			}
			if eligible[i].AverageCostUSD != eligible[j].AverageCostUSD {
				return eligible[i].AverageCostUSD < eligible[j].AverageCostUSD
			}
			return eligible[i].AverageLatency < eligible[j].AverageLatency
		})
		request.Selected, request.Reason = coremaestro.RoutingCandidate{Provider: eligible[0].Provider, Model: eligible[0].Model}, "highest quality allowed candidate with sufficient evidence"
	}
	request.Applied = policy.Mode == coremaestro.RoutingAutomatic
	if policy.Mode == coremaestro.RoutingShadow {
		request.Reason = "shadow recommendation: " + request.Reason
	}
	return s.saveDecision(ctx, request)
}

func (s *ObservabilityService) saveDecision(ctx context.Context, decision coremaestro.RoutingDecision) (coremaestro.RoutingDecision, error) {
	if strings.TrimSpace(decision.TaskClass) == "" {
		return coremaestro.RoutingDecision{}, fmt.Errorf("routing task class is required")
	}
	if err := s.repository.SaveRoutingDecision(ctx, decision); err != nil {
		return coremaestro.RoutingDecision{}, err
	}
	return decision, nil
}

func (s *ObservabilityService) PurgeExpired(ctx context.Context) error {
	return s.repository.PurgeTracesBefore(ctx, s.now().UTC().Add(-DefaultTraceRetention))
}

type CreateDatasetInput struct {
	Scope  coreworkspace.Context
	Actor  coremaestro.Actor
	Name   string
	Rubric string
	Cases  []coremaestro.EvaluationCase
}

func (s *ObservabilityService) CreateDataset(ctx context.Context, input CreateDatasetInput) (coremaestro.EvaluationDataset, error) {
	value := coremaestro.EvaluationDataset{ID: s.newID(), Scope: input.Scope.Normalize(), Actor: input.Actor, Name: strings.TrimSpace(input.Name), Rubric: strings.TrimSpace(input.Rubric), Cases: input.Cases, CreatedAt: s.now().UTC(), Version: 1}
	if err := s.repository.SaveEvaluationDataset(ctx, value); err != nil {
		return coremaestro.EvaluationDataset{}, err
	}
	return value, nil
}

type RecordReplayInput struct {
	Scope     coreworkspace.Context
	Actor     coremaestro.Actor
	DatasetID string
	Evidence  []coremaestro.Evidence
	Passed    bool
}

func (s *ObservabilityService) RecordReplay(ctx context.Context, input RecordReplayInput) (coremaestro.Replay, error) {
	dataset, err := s.repository.GetEvaluationDataset(ctx, input.Scope.Normalize(), strings.TrimSpace(input.DatasetID))
	if err != nil {
		return coremaestro.Replay{}, err
	}
	value := coremaestro.Replay{ID: s.newID(), Scope: dataset.Scope, Actor: input.Actor, DatasetID: dataset.ID, Evidence: input.Evidence, Passed: input.Passed, CreatedAt: s.now().UTC(), Version: 1}
	if err := s.repository.SaveReplay(ctx, value); err != nil {
		return coremaestro.Replay{}, err
	}
	return value, nil
}

type ProposeHarnessChangeInput struct {
	Scope     coreworkspace.Context
	Actor     coremaestro.Actor
	Kind      string
	Reference string
	DatasetID string
	ReplayID  string
	Evidence  []coremaestro.Evidence
}

func (s *ObservabilityService) ProposeHarnessChange(ctx context.Context, input ProposeHarnessChangeInput) (coremaestro.HarnessChangeProposal, error) {
	replay, err := s.repository.GetReplay(ctx, input.Scope.Normalize(), strings.TrimSpace(input.ReplayID))
	if err != nil {
		return coremaestro.HarnessChangeProposal{}, err
	}
	if !replay.Passed || replay.DatasetID != strings.TrimSpace(input.DatasetID) {
		return coremaestro.HarnessChangeProposal{}, fmt.Errorf("harness change requires a passed replay for its dataset")
	}
	value := coremaestro.HarnessChangeProposal{ID: s.newID(), Scope: replay.Scope, Actor: input.Actor, Kind: strings.TrimSpace(input.Kind), Reference: strings.TrimSpace(input.Reference), DatasetID: replay.DatasetID, ReplayID: replay.ID, Evidence: input.Evidence, Status: coremaestro.HarnessChangeProposed, CreatedAt: s.now().UTC(), UpdatedAt: s.now().UTC(), Version: 1}
	if err := s.repository.SaveHarnessChangeProposal(ctx, value); err != nil {
		return coremaestro.HarnessChangeProposal{}, err
	}
	return value, nil
}

func (s *ObservabilityService) PromoteHarnessChange(ctx context.Context, value coremaestro.HarnessChangeProposal, actor coremaestro.Actor, approved bool) (coremaestro.HarnessChangeProposal, error) {
	if !approved {
		return coremaestro.HarnessChangeProposal{}, fmt.Errorf("harness change promotion requires explicit approval")
	}
	if err := actor.Validate(); err != nil {
		return coremaestro.HarnessChangeProposal{}, err
	}
	if value.Status != coremaestro.HarnessChangeProposed {
		return coremaestro.HarnessChangeProposal{}, coremaestro.ErrInvalidTransition
	}
	value.Actor, value.Status, value.UpdatedAt, value.Version = actor, coremaestro.HarnessChangePromoted, s.now().UTC(), value.Version+1
	if err := s.repository.UpdateHarnessChangeProposal(ctx, value, value.Version-1); err != nil {
		return coremaestro.HarnessChangeProposal{}, err
	}
	return value, nil
}

func (s *ObservabilityService) RevokeHarnessChange(ctx context.Context, value coremaestro.HarnessChangeProposal, actor coremaestro.Actor) (coremaestro.HarnessChangeProposal, error) {
	if err := actor.Validate(); err != nil {
		return coremaestro.HarnessChangeProposal{}, err
	}
	if value.Status != coremaestro.HarnessChangeProposed && value.Status != coremaestro.HarnessChangePromoted {
		return coremaestro.HarnessChangeProposal{}, coremaestro.ErrInvalidTransition
	}
	value.Actor, value.Status, value.UpdatedAt, value.Version = actor, coremaestro.HarnessChangeRevoked, s.now().UTC(), value.Version+1
	if err := s.repository.UpdateHarnessChangeProposal(ctx, value, value.Version-1); err != nil {
		return coremaestro.HarnessChangeProposal{}, err
	}
	return value, nil
}
