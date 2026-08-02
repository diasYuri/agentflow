package toolfabric

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	coretool "github.com/diasYuri/agentflow/internal/core/toolfabric"
)

type Registry struct {
	mu    sync.RWMutex
	tools map[string]coretool.Descriptor
}

func NewRegistry(descriptors ...coretool.Descriptor) (*Registry, error) {
	registry := &Registry{tools: map[string]coretool.Descriptor{}}
	for _, descriptor := range descriptors {
		if err := registry.Register(descriptor); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

func (r *Registry) Register(descriptor coretool.Descriptor) error {
	if err := descriptor.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[descriptor.Name]; exists {
		return fmt.Errorf("tool descriptor %q is already registered", descriptor.Name)
	}
	r.tools[descriptor.Name] = descriptor
	return nil
}

func (r *Registry) ListTools(_ context.Context, _ coretool.PolicyContext) ([]coretool.Descriptor, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tools := make([]coretool.Descriptor, 0, len(r.tools))
	for _, descriptor := range r.tools {
		tools = append(tools, descriptor)
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	return tools, nil
}

func (r *Registry) GetTool(_ context.Context, name string) (coretool.Descriptor, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	descriptor, ok := r.tools[name]
	if !ok {
		return coretool.Descriptor{}, coretool.ErrDescriptorNotFound
	}
	return descriptor, nil
}

type Resolver struct{ Resolver coretool.Resolver }

func (r Resolver) ResolveToolPolicy(_ context.Context, policy coretool.PolicyContext, descriptor coretool.Descriptor, cost int64) (coretool.PolicyDecision, error) {
	return r.Resolver.Resolve(policy, descriptor, cost)
}

type ApprovalGate struct {
	mu        sync.Mutex
	approvals map[string]coretool.Approval
	now       func() time.Time
}

func NewApprovalGate(now func() time.Time) *ApprovalGate {
	if now == nil {
		now = time.Now
	}
	return &ApprovalGate{approvals: map[string]coretool.Approval{}, now: now}
}

func (g *ApprovalGate) RequestToolApproval(_ context.Context, approval coretool.Approval) (coretool.Approval, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if approval.ID == "" || approval.InvocationID == "" || approval.ActionDigest == "" || !approval.ExpiresAt.After(g.now().UTC()) {
		return coretool.Approval{}, fmt.Errorf("invalid tool approval")
	}
	if _, exists := g.approvals[approval.ID]; exists {
		return coretool.Approval{}, fmt.Errorf("tool approval already exists")
	}
	g.approvals[approval.ID] = approval
	return approval, nil
}

func (g *ApprovalGate) GetToolApproval(_ context.Context, id string) (coretool.Approval, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	approval, ok := g.approvals[id]
	if !ok {
		return coretool.Approval{}, coretool.ErrApprovalRequired
	}
	return approval, nil
}

func (g *ApprovalGate) ApproveToolApproval(_ context.Context, id, actor string) (coretool.Approval, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	approval, ok := g.approvals[id]
	if !ok {
		return coretool.Approval{}, coretool.ErrApprovalRequired
	}
	if !approval.ExpiresAt.After(g.now().UTC()) {
		return coretool.Approval{}, coretool.ErrApprovalExpired
	}
	if approval.Status != coretool.ApprovalPending {
		return coretool.Approval{}, coretool.ErrApprovalAlreadyUsed
	}
	approval.Status, approval.DecidedBy = coretool.ApprovalApproved, actor
	g.approvals[id] = approval
	return approval, nil
}

func (g *ApprovalGate) ConsumeToolApproval(_ context.Context, id string, invocation coretool.Invocation, _ coretool.PolicyContext) (coretool.Approval, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	approval, ok := g.approvals[id]
	if !ok {
		return coretool.Approval{}, coretool.ErrApprovalRequired
	}
	if err := approval.ValidFor(invocation, g.now().UTC()); err != nil {
		return coretool.Approval{}, err
	}
	approval.Status = coretool.ApprovalConsumed
	g.approvals[id] = approval
	return approval, nil
}

type Broker struct {
	NewID func() string
	Now   func() time.Time
	TTL   time.Duration
}

func (b Broker) GrantToolAccess(_ context.Context, invocation coretool.Invocation, descriptor coretool.Descriptor, _ coretool.PolicyDecision) (coretool.SecretGrant, error) {
	if b.NewID == nil {
		return coretool.SecretGrant{}, fmt.Errorf("tool grant id generator is required")
	}
	now := b.Now
	if now == nil {
		now = time.Now
	}
	ttl := b.TTL
	if ttl <= 0 {
		ttl = time.Minute
	}
	return coretool.SecretGrant{ID: b.NewID(), InvocationID: invocation.ID, Capabilities: []string{descriptor.Capability}, ExpiresAt: now().UTC().Add(ttl)}, nil
}

func (Broker) RevokeToolGrant(context.Context, coretool.SecretGrant) error { return nil }

type ExecutorFunc func(context.Context, coretool.Descriptor, coretool.Invocation, coretool.SecretGrant) (coretool.Result, error)

type Executor struct{ Handlers map[string]ExecutorFunc }

func (e Executor) ExecuteTool(ctx context.Context, descriptor coretool.Descriptor, invocation coretool.Invocation, grant coretool.SecretGrant) (coretool.Result, error) {
	handler := e.Handlers[descriptor.Name]
	if handler == nil {
		return coretool.Result{}, fmt.Errorf("tool executor for %q is unavailable", descriptor.Name)
	}
	return handler(ctx, descriptor, invocation, grant)
}

type InvocationStore struct {
	mu                sync.RWMutex
	invocations       map[string]coretool.Invocation
	idempotency       map[string]string
	events            []coretool.Event
	incidents         map[string]coretool.Incident
	attempts          []coretool.RecoveryAttempt
	recoveryApprovals map[string]coretool.RecoveryApproval
	now               func() time.Time
}

func NewInvocationStore() *InvocationStore {
	return &InvocationStore{invocations: map[string]coretool.Invocation{}, idempotency: map[string]string{}, incidents: map[string]coretool.Incident{}, recoveryApprovals: map[string]coretool.RecoveryApproval{}, now: time.Now}
}

func (s *InvocationStore) FindToolInvocationByIdempotency(_ context.Context, scope coretool.PolicyContext, key string) (coretool.Invocation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.idempotency[idempotencyKey(scope, key)]
	if !ok {
		return coretool.Invocation{}, coretool.ErrInvocationNotFound
	}
	return s.invocations[id], nil
}

func (s *InvocationStore) CreateToolInvocation(_ context.Context, invocation coretool.Invocation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := idempotencyKey(invocation.Context, invocation.IdempotencyKey)
	if _, exists := s.idempotency[key]; exists {
		return fmt.Errorf("tool invocation idempotency key already exists")
	}
	s.invocations[invocation.ID], s.idempotency[key] = invocation, invocation.ID
	return nil
}

func (s *InvocationStore) UpdateToolInvocation(_ context.Context, invocation coretool.Invocation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.invocations[invocation.ID]; !exists {
		return coretool.ErrInvocationNotFound
	}
	s.invocations[invocation.ID] = invocation
	return nil
}

func (s *InvocationStore) AppendToolEvent(_ context.Context, event coretool.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
	return nil
}

func (s *InvocationStore) GetToolInvocation(_ context.Context, scope coretool.PolicyContext, id string) (coretool.Invocation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	invocation, ok := s.invocations[id]
	if !ok || idempotencyKey(invocation.Context, "") != idempotencyKey(scope, "") {
		return coretool.Invocation{}, coretool.ErrInvocationNotFound
	}
	return invocation, nil
}

func (s *InvocationStore) GetToolInvocationForApproval(_ context.Context, policy coretool.PolicyContext, id string) (coretool.Invocation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	invocation, ok := s.invocations[id]
	if !ok || !sameApprovalContext(invocation.Context, policy) {
		return coretool.Invocation{}, coretool.ErrInvocationNotFound
	}
	return invocation, nil
}

func (s *InvocationStore) Events() []coretool.Event {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]coretool.Event(nil), s.events...)
}

func (s *InvocationStore) CreateToolIncident(_ context.Context, incident coretool.Incident) error {
	if err := incident.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.incidents[incident.ID]; exists {
		return fmt.Errorf("tool incident already exists")
	}
	s.incidents[incident.ID] = incident
	return nil
}

func (s *InvocationStore) UpdateToolIncident(_ context.Context, incident coretool.Incident) error {
	if err := incident.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.incidents[incident.ID]; !exists {
		return coretool.ErrIncidentNotFound
	}
	s.incidents[incident.ID] = incident
	return nil
}

func (s *InvocationStore) AppendToolRecoveryAttempt(_ context.Context, attempt coretool.RecoveryAttempt) error {
	if err := attempt.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.incidents[attempt.IncidentID]; !exists {
		return coretool.ErrIncidentNotFound
	}
	s.attempts = append(s.attempts, attempt)
	return nil
}

func (s *InvocationStore) GetToolIncident(_ context.Context, policy coretool.PolicyContext, id string) (coretool.Incident, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	incident, ok := s.incidents[id]
	if !ok || idempotencyKey(incident.Context, "") != idempotencyKey(policy, "") {
		return coretool.Incident{}, coretool.ErrIncidentNotFound
	}
	return incident, nil
}

func (s *InvocationStore) ListToolIncidents(_ context.Context, policy coretool.PolicyContext, limit int) ([]coretool.Incident, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 {
		limit = 50
	}
	incidents := make([]coretool.Incident, 0, limit)
	for _, incident := range s.incidents {
		if idempotencyKey(incident.Context, "") == idempotencyKey(policy, "") {
			incidents = append(incidents, incident)
		}
	}
	sort.Slice(incidents, func(i, j int) bool { return incidents[i].CreatedAt.Before(incidents[j].CreatedAt) })
	if len(incidents) > limit {
		incidents = incidents[:limit]
	}
	return incidents, nil
}

func (s *InvocationStore) RecoveryAttempts() []coretool.RecoveryAttempt {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]coretool.RecoveryAttempt(nil), s.attempts...)
}

func (s *InvocationStore) PruneToolRecovery(_ context.Context, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	removed := map[string]struct{}{}
	for id, incident := range s.incidents {
		if incident.CreatedAt.Before(before) {
			delete(s.incidents, id)
			removed[id] = struct{}{}
		}
	}
	if len(removed) == 0 {
		return nil
	}
	attempts := s.attempts[:0]
	for _, attempt := range s.attempts {
		if _, ok := removed[attempt.IncidentID]; !ok {
			attempts = append(attempts, attempt)
		}
	}
	s.attempts = attempts
	for id, approval := range s.recoveryApprovals {
		if _, ok := removed[approval.IncidentID]; ok {
			delete(s.recoveryApprovals, id)
		}
	}
	return nil
}

func (s *InvocationStore) RequestToolRecoveryApproval(_ context.Context, approval coretool.RecoveryApproval) (coretool.RecoveryApproval, error) {
	if approval.ID == "" || approval.IncidentID == "" || !approval.Action.Valid() || approval.ActionDigest == "" || !approval.ExpiresAt.After(s.now().UTC()) {
		return coretool.RecoveryApproval{}, fmt.Errorf("invalid recovery approval")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.recoveryApprovals[approval.ID]; exists {
		return coretool.RecoveryApproval{}, fmt.Errorf("recovery approval already exists")
	}
	s.recoveryApprovals[approval.ID] = approval
	return approval, nil
}

func (s *InvocationStore) GetToolRecoveryApproval(_ context.Context, id string) (coretool.RecoveryApproval, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	approval, ok := s.recoveryApprovals[id]
	if !ok {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalRequired
	}
	return approval, nil
}

func (s *InvocationStore) ApproveToolRecoveryApproval(_ context.Context, id, actor string) (coretool.RecoveryApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	approval, ok := s.recoveryApprovals[id]
	if !ok {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalRequired
	}
	if !approval.ExpiresAt.After(s.now().UTC()) {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalExpired
	}
	if approval.Status != coretool.ApprovalPending {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalAlreadyUsed
	}
	approval.Status, approval.DecidedBy = coretool.ApprovalApproved, actor
	s.recoveryApprovals[id] = approval
	return approval, nil
}

func (s *InvocationStore) ConsumeToolRecoveryApproval(_ context.Context, id string, incident coretool.Incident, action coretool.RecoveryAction) (coretool.RecoveryApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	approval, ok := s.recoveryApprovals[id]
	if !ok {
		return coretool.RecoveryApproval{}, coretool.ErrApprovalRequired
	}
	if err := approval.ValidFor(incident, action, s.now().UTC()); err != nil {
		return coretool.RecoveryApproval{}, err
	}
	approval.Status = coretool.ApprovalConsumed
	s.recoveryApprovals[id] = approval
	return approval, nil
}

func idempotencyKey(context coretool.PolicyContext, key string) string {
	scope := context.Scope.Normalize()
	return string(scope.WorkspaceID) + "\x00" + string(scope.ProjectID) + "\x00" + context.Actor.ID + "\x00" + context.SessionID + "\x00" + context.TaskID + "\x00" + key
}

func sameApprovalContext(left, right coretool.PolicyContext) bool {
	leftScope, rightScope := left.Scope.Normalize(), right.Scope.Normalize()
	return leftScope.WorkspaceID == rightScope.WorkspaceID && leftScope.ProjectID == rightScope.ProjectID && left.SessionID == right.SessionID && left.TaskID == right.TaskID
}
