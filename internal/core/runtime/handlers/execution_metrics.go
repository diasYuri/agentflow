package handlers

import (
	"sync"

	coreports "github.com/diasYuri/agentflow/internal/core/ports"
	corerun "github.com/diasYuri/agentflow/internal/core/run"
)

type executionMetrics struct {
	mu            sync.Mutex
	agentCalls    int
	bashCalls     int
	retries       int
	nodeMetrics   map[string]corerun.NodeMetrics
	agentUsage    []corerun.AgentUsage
	timeline      []corerun.TimelineEntry
	artifactCount int
	firstError    string
}

func newExecutionMetrics() *executionMetrics {
	return &executionMetrics{nodeMetrics: map[string]corerun.NodeMetrics{}}
}

func (m *executionMetrics) incrementAgentCalls(nodeID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.agentCalls++
	if nm, ok := m.nodeMetrics[nodeID]; ok {
		nm.AgentCalls++
		m.nodeMetrics[nodeID] = nm
		return
	}
	m.nodeMetrics[nodeID] = corerun.NodeMetrics{NodeID: nodeID, AgentCalls: 1}
}

func (m *executionMetrics) incrementBashCalls(nodeID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bashCalls++
	if nm, ok := m.nodeMetrics[nodeID]; ok {
		nm.BashCalls++
		m.nodeMetrics[nodeID] = nm
		return
	}
	m.nodeMetrics[nodeID] = corerun.NodeMetrics{NodeID: nodeID, BashCalls: 1}
}

func (m *executionMetrics) incrementRetries() {
	m.mu.Lock()
	m.retries++
	m.mu.Unlock()
}

func (m *executionMetrics) agentCallsValue() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.agentCalls
}

func (m *executionMetrics) bashCallsValue() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bashCalls
}

func (m *executionMetrics) retriesValue() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.retries
}

func (m *executionMetrics) recordNodeMetrics(result corerun.NodeResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := result.NodeID
	metrics := corerun.NodeMetrics{
		NodeID:        result.NodeID,
		InstanceID:    result.InstanceID,
		DurationMS:    result.Duration.Milliseconds(),
		Attempts:      result.Attempts,
		Retries:       0,
		StdoutBytes:   int64(len(result.Stdout)),
		StderrBytes:   int64(len(result.Stderr)),
		ArtifactCount: len(result.Artifacts),
		FirstError:    result.Error,
	}
	if result.Attempts > 0 {
		metrics.Retries = result.Attempts - 1
	}
	if existing, ok := m.nodeMetrics[key]; ok {
		existing.DurationMS += metrics.DurationMS
		existing.Attempts += metrics.Attempts
		existing.Retries += metrics.Retries
		existing.StdoutBytes += metrics.StdoutBytes
		existing.StderrBytes += metrics.StderrBytes
		existing.ArtifactCount += metrics.ArtifactCount
		existing.BashCalls = max(existing.BashCalls, metrics.BashCalls)
		existing.AgentCalls = max(existing.AgentCalls, metrics.AgentCalls)
		if existing.FirstError == "" && metrics.FirstError != "" {
			existing.FirstError = metrics.FirstError
		}
		m.nodeMetrics[key] = existing
		return
	}
	m.nodeMetrics[key] = metrics
}

func (m *executionMetrics) recordFirstError(message string) {
	if message == "" {
		return
	}
	m.mu.Lock()
	if m.firstError == "" {
		m.firstError = message
	}
	m.mu.Unlock()
}

func (m *executionMetrics) recordAgentUsage(provider, model string, usage *coreports.Usage, costUSD float64) {
	if usage == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.agentUsage = append(m.agentUsage, corerun.AgentUsage{
		Provider:     provider,
		Model:        model,
		InputTokens:  int64(usage.InputTokens),
		OutputTokens: int64(usage.OutputTokens),
		TotalTokens:  int64(usage.TotalTokens),
		CostUSD:      costUSD,
	})
}

func (m *executionMetrics) recordArtifact(count int) {
	m.mu.Lock()
	m.artifactCount += count
	m.mu.Unlock()
}

func (m *executionMetrics) addTimeline(entry corerun.TimelineEntry) {
	m.mu.Lock()
	m.timeline = append(m.timeline, entry)
	m.mu.Unlock()
}

func (m *executionMetrics) nodeMetricsMap() map[string]corerun.NodeMetrics {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]corerun.NodeMetrics, len(m.nodeMetrics))
	for k, v := range m.nodeMetrics {
		out[k] = v
	}
	return out
}

func (m *executionMetrics) agentUsageValues() []corerun.AgentUsage {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]corerun.AgentUsage, len(m.agentUsage))
	copy(out, m.agentUsage)
	return out
}

func (m *executionMetrics) timelineValues() []corerun.TimelineEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]corerun.TimelineEntry, len(m.timeline))
	copy(out, m.timeline)
	return out
}

func (m *executionMetrics) artifactCountValue() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.artifactCount
}

func (m *executionMetrics) firstErrorValue() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.firstError
}

func (m *executionMetrics) restore(metrics corerun.CheckpointMetrics) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.agentCalls = metrics.AgentCalls
	m.bashCalls = metrics.BashCalls
	m.retries = metrics.Retries
	if metrics.NodeMetrics != nil {
		m.nodeMetrics = metrics.NodeMetrics
	}
	if metrics.AgentUsage != nil {
		m.agentUsage = metrics.AgentUsage
	}
	if metrics.Timeline != nil {
		m.timeline = metrics.Timeline
	}
	m.artifactCount = metrics.ArtifactCount
	m.firstError = metrics.FirstError
}
