package workflow

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	WorkflowVersion1 = "1"
	WorkflowVersion2 = "2"
)

type WorkflowSpec struct {
	Version     string                `json:"version" yaml:"version"`
	Name        string                `json:"name" yaml:"name"`
	Description string                `json:"description,omitempty" yaml:"description"`
	Inputs      map[string]InputSpec  `json:"inputs,omitempty" yaml:"inputs"`
	Vars        map[string]any        `json:"vars,omitempty" yaml:"vars"`
	Secrets     map[string]SecretSpec `json:"secrets,omitempty" yaml:"secrets"`
	Defaults    DefaultsSpec          `json:"defaults,omitempty" yaml:"defaults"`
	Execution   ExecutionSpec         `json:"execution,omitempty" yaml:"execution"`
	Nodes       []NodeSpec            `json:"nodes" yaml:"nodes"`
	Worktree    WorktreeSpec          `json:"worktree,omitempty" yaml:"worktree"`

	// V2 fields (modeled, not yet executed). The YAML tags
	// use `omitempty` so a v1 spec — even one that the
	// orchestrator LLM mistakenly populated with empty
	// collections like `imports: []` — round-trips through
	// `MarshalYAML` → `yaml.Decode` without re-introducing
	// the v2 fields as non-nil empty slices. The v1
	// validator rejects non-nil imports/outputs/hooks/steps,
	// so leaving them in YAML (as `[]` for nil slices) would
	// cause the loader to see a non-nil empty slice and the
	// use-case validator to reject the spec at launch time.
	Imports []ImportSpec                `json:"imports,omitempty" yaml:"imports,omitempty"`
	Outputs map[string]OutputSpec       `json:"outputs,omitempty" yaml:"outputs,omitempty"`
	Hooks   []HookSpec                  `json:"hooks,omitempty" yaml:"hooks,omitempty"`
	Steps   map[string]ReusableStepSpec `json:"steps,omitempty" yaml:"steps,omitempty"`
}

type ImportSpec struct {
	Path string `json:"path" yaml:"path"`
}

func (i *ImportSpec) UnmarshalYAML(value *yaml.Node) error {
	if value == nil {
		return nil
	}
	switch value.Kind {
	case yaml.ScalarNode:
		i.Path = strings.TrimSpace(value.Value)
		return nil
	case yaml.MappingNode:
		type importSpecAlias ImportSpec
		var raw importSpecAlias
		if err := value.Decode(&raw); err != nil {
			return err
		}
		*i = ImportSpec(raw)
		return nil
	default:
		return fmt.Errorf("import must be a string or mapping")
	}
}

type OutputSpec struct {
	Value  any            `json:"value,omitempty" yaml:"value"`
	Type   string         `json:"type,omitempty" yaml:"type"`
	Schema map[string]any `json:"schema,omitempty" yaml:"schema"`
}

type HookPhase string

const (
	HookPhaseBeforeRun    HookPhase = "before_run"
	HookPhaseAfterSuccess HookPhase = "after_success"
	HookPhaseAfterFailure HookPhase = "after_failure"
	HookPhaseAfterRun     HookPhase = "after_run"
)

func IsValidHookPhase(phase string) bool {
	switch HookPhase(phase) {
	case HookPhaseBeforeRun, HookPhaseAfterSuccess, HookPhaseAfterFailure, HookPhaseAfterRun:
		return true
	default:
		return false
	}
}

type HookSpec struct {
	Phase      string            `json:"phase" yaml:"phase"`
	Kind       string            `json:"kind" yaml:"kind"`
	Command    string            `json:"command,omitempty" yaml:"command"`
	Env        map[string]string `json:"env,omitempty" yaml:"env"`
	WorkingDir string            `json:"working_dir,omitempty" yaml:"working_dir"`
	Timeout    int               `json:"timeout,omitempty" yaml:"timeout"`
}

type ReusableStepSpec struct {
	Parameters []string   `json:"parameters,omitempty" yaml:"parameters"`
	Nodes      []NodeSpec `json:"nodes,omitempty" yaml:"nodes"`
}

type NodeOutputSpec struct {
	Type   string         `json:"type,omitempty" yaml:"type"`
	Schema map[string]any `json:"schema,omitempty" yaml:"schema"`
}

type WorktreeSpec struct {
	Enabled  bool                `json:"enabled,omitempty" yaml:"enabled"`
	Provider string              `json:"provider,omitempty" yaml:"provider"`
	Base     string              `json:"base,omitempty" yaml:"base"`
	Merge    WorktreeMergeSpec   `json:"merge,omitempty" yaml:"merge"`
	Cleanup  WorktreeCleanupSpec `json:"cleanup,omitempty" yaml:"cleanup"`
}

type WorktreeMergeSpec struct {
	Strategy   string `json:"strategy,omitempty" yaml:"strategy"`
	OnConflict string `json:"on_conflict,omitempty" yaml:"on_conflict"`
}

type WorktreeCleanupSpec struct {
	OnSuccess *bool  `json:"on_success,omitempty" yaml:"on_success"`
	OnFailure string `json:"on_failure,omitempty" yaml:"on_failure"`
}

type InputSpec struct {
	Type     string         `json:"type" yaml:"type"`
	Required bool           `json:"required,omitempty" yaml:"required"`
	Default  any            `json:"default,omitempty" yaml:"default"`
	Schema   map[string]any `json:"schema,omitempty" yaml:"schema"`
}

type SecretSpec struct {
	Env      string `json:"env" yaml:"env"`
	Required bool   `json:"required,omitempty" yaml:"required"`
}

type DefaultsSpec struct {
	Timeout    int    `json:"timeout,omitempty" yaml:"timeout"`
	Retries    int    `json:"retries,omitempty" yaml:"retries"`
	WorkingDir string `json:"working_dir,omitempty" yaml:"working_dir"`
}

type ExecutionSpec struct {
	MaxConcurrency     int    `json:"max_concurrency,omitempty" yaml:"max_concurrency"`
	FailFast           *bool  `json:"fail_fast,omitempty" yaml:"fail_fast"`
	PauseWhenFail      bool   `json:"pause_when_fail,omitempty" yaml:"pause_when_fail"`
	OutputDir          string `json:"output_dir,omitempty" yaml:"output_dir"`
	MaxNodeOutputBytes int64  `json:"max_node_output_bytes,omitempty" yaml:"max_node_output_bytes"`
}

type GoToIfSpec struct {
	When   string `json:"when" yaml:"when"`
	Target string `json:"target" yaml:"target"`
}

type NodeKind string

const (
	NodeKindAgent     NodeKind = "agent"
	NodeKindApproval  NodeKind = "approval"
	NodeKindBash      NodeKind = "bash"
	NodeKindExtension NodeKind = "extension"
	NodeKindTransform NodeKind = "transform"
	NodeKindNoop      NodeKind = "noop"
	NodeKindMap       NodeKind = "map"
)

type NodeSpec struct {
	ID              string      `json:"id" yaml:"id"`
	Kind            NodeKind    `json:"kind" yaml:"kind"`
	DependsOn       []string    `json:"depends_on,omitempty" yaml:"depends_on"`
	When            string      `json:"when,omitempty" yaml:"when"`
	Timeout         int         `json:"timeout,omitempty" yaml:"timeout"`
	Retries         int         `json:"retries,omitempty" yaml:"retries"`
	ContinueOnError bool        `json:"continue_on_error,omitempty" yaml:"continue_on_error"`
	GoToIf          *GoToIfSpec `json:"go_to_if,omitempty" yaml:"go_to_if"`
	ForEach         string      `json:"for_each,omitempty" yaml:"for_each"`
	Concurrency     int         `json:"concurrency,omitempty" yaml:"concurrency"`
	MaxItems        int         `json:"max_items,omitempty" yaml:"max_items"`
	FailFast        *bool       `json:"fail_fast,omitempty" yaml:"fail_fast"`

	Permission   *PermissionSpec `json:"permission,omitempty" yaml:"permission"`
	Resilience   *ResilienceSpec `json:"resilience,omitempty" yaml:"resilience"`
	Provider     string          `json:"provider,omitempty" yaml:"provider"`
	Model        string          `json:"model,omitempty" yaml:"model"`
	Prompt       string          `json:"prompt,omitempty" yaml:"prompt"`
	Message      string          `json:"message,omitempty" yaml:"message"`
	System       string          `json:"system,omitempty" yaml:"system"`
	Sandbox      SandboxSpec     `json:"sandbox,omitempty" yaml:"sandbox"`
	OutputSchema map[string]any  `json:"output_schema,omitempty" yaml:"output_schema"`
	Artifacts    []ArtifactSpec  `json:"artifacts,omitempty" yaml:"artifacts"`

	Command    string            `json:"command,omitempty" yaml:"command"`
	Shell      string            `json:"shell,omitempty" yaml:"shell"`
	WorkingDir string            `json:"working_dir,omitempty" yaml:"working_dir"`
	Env        map[string]string `json:"env,omitempty" yaml:"env"`
	Capture    CaptureSpec       `json:"capture,omitempty" yaml:"capture"`
	Extension  string            `json:"extension,omitempty" yaml:"extension"`
	Script     string            `json:"script,omitempty" yaml:"script"`
	Runtime    string            `json:"runtime,omitempty" yaml:"runtime"`
	Mode       string            `json:"mode,omitempty" yaml:"mode"`

	Operation string         `json:"operation,omitempty" yaml:"operation"`
	Input     string         `json:"input,omitempty" yaml:"input"`
	With      map[string]any `json:"with,omitempty" yaml:"with"`
	Nodes     []NodeSpec     `json:"nodes,omitempty" yaml:"nodes"`

	// V2 fields (modeled, not yet executed). The YAML tags
	// use `omitempty` because the YAML loader round-trip
	// (`MarshalYAML` → `yaml.Decode`) does not honor
	// `json:",omitempty"` for map fields. Without the
	// `yaml:",omitempty"` tag, a v1 spec with `Params: nil`
	// would serialize to `params: {}` on disk, the loader
	// would unmarshal it back as a non-nil empty map, and
	// the v1 validator would reject it as "node params are
	// not supported in workflow version \"1\"". This bit
	// the goal generator in production: LLMs commonly emit
	// a `{nodes: [...]}` wrapper without v2 fields, but the
	// YAML roundtrip reintroduced them as `params: {}` /
	// `outputs: {}` on every node and the launcher's
	// use-case validator rejected the spec.
	Ref     string                    `json:"ref,omitempty" yaml:"ref,omitempty"`
	Params  map[string]any            `json:"params,omitempty" yaml:"params,omitempty"`
	Outputs map[string]NodeOutputSpec `json:"outputs,omitempty" yaml:"outputs,omitempty"`
}

type ArtifactSpec struct {
	Name        string `json:"name" yaml:"name"`
	Path        string `json:"path" yaml:"path"`
	MediaType   string `json:"media_type,omitempty" yaml:"media_type"`
	Description string `json:"description,omitempty" yaml:"description"`
}

type SandboxSpec struct {
	Mode string `json:"mode,omitempty" yaml:"mode"`
}

type PermissionSpec struct {
	Write *bool `json:"write,omitempty" yaml:"write"`
}

// ResiliencePolicy controls how the runtime reacts to provider
// subprocess death and unusually long agent calls. Defaults are
// applied at validation time; the runtime never invents a policy.
type ResiliencePolicy string

const (
	ResilienceRestart ResiliencePolicy = "restart"
	ResilienceFail    ResiliencePolicy = "fail"
	ResiliencePause   ResiliencePolicy = "pause"
	ResilienceWarn    ResiliencePolicy = "warn"
)

// ResilienceSpec tunes the runtime's PID-watching supervisor. All
// fields are optional; absent values fall back to system defaults
// (see effectiveResilience).
type ResilienceSpec struct {
	// MaxProcessRestarts bounds how many times the supervisor will
	// restart a process after silent death. 0 = use default.
	MaxProcessRestarts int `json:"max_process_restarts,omitempty" yaml:"max_process_restarts"`
	// WatchdogIntervalSeconds is the cadence at which the watchdog
	// polls the provider handle's Alive(). 0 = use default.
	WatchdogIntervalSeconds int `json:"watchdog_interval_seconds,omitempty" yaml:"watchdog_interval_seconds"`
	// SoftTimeoutSeconds is the wall-clock threshold after which
	// node.long_running warnings begin to be emitted. 0 = use
	// default. Never causes a kill.
	SoftTimeoutSeconds int `json:"soft_timeout_seconds,omitempty" yaml:"soft_timeout_seconds"`
	// OnProcessDead is the policy applied when the watchdog detects
	// silent subprocess death. Empty = use default.
	OnProcessDead ResiliencePolicy `json:"on_process_dead,omitempty" yaml:"on_process_dead"`
	// OnLongRunning is the policy applied when a node exceeds
	// SoftTimeoutSeconds. Empty = use default. "warn" emits events
	// only; "pause" requests a run pause.
	OnLongRunning ResiliencePolicy `json:"on_long_running,omitempty" yaml:"on_long_running"`
}

type CaptureSpec struct {
	Stdout   bool `json:"stdout,omitempty" yaml:"stdout"`
	Stderr   bool `json:"stderr,omitempty" yaml:"stderr"`
	ExitCode bool `json:"exit_code,omitempty" yaml:"exit_code"`
}

func (s WorkflowSpec) NodeByID(id string) (NodeSpec, bool) {
	for _, node := range s.Nodes {
		if node.ID == id {
			return node, true
		}
	}
	return NodeSpec{}, false
}

// ApplyWorktreeDefaults preenche os valores padrão de worktree quando enabled é true
// mas campos opcionais estão vazios.
// ResilienceDefaults returns the system defaults for fields that are
// unset. The runtime uses these when a node has no resilience block.
func ResilienceDefaults() ResilienceSpec {
	return ResilienceSpec{
		MaxProcessRestarts:      3,
		WatchdogIntervalSeconds: 5,
		SoftTimeoutSeconds:      3600,
		OnProcessDead:           ResilienceRestart,
		OnLongRunning:           ResilienceWarn,
	}
}

// EffectiveResilience merges the node's resilience block on top of
// the system defaults. Callers can compare against zero values to
// detect "user said nothing" if they need to.
func EffectiveResilience(node NodeSpec) ResilienceSpec {
	def := ResilienceDefaults()
	if node.Resilience == nil {
		return def
	}
	r := *node.Resilience
	if r.MaxProcessRestarts <= 0 {
		r.MaxProcessRestarts = def.MaxProcessRestarts
	}
	if r.WatchdogIntervalSeconds <= 0 {
		r.WatchdogIntervalSeconds = def.WatchdogIntervalSeconds
	}
	if r.SoftTimeoutSeconds <= 0 {
		r.SoftTimeoutSeconds = def.SoftTimeoutSeconds
	}
	if r.OnProcessDead == "" {
		r.OnProcessDead = def.OnProcessDead
	}
	if r.OnLongRunning == "" {
		r.OnLongRunning = def.OnLongRunning
	}
	return r
}

func ApplyWorktreeDefaults(spec *WorkflowSpec) {
	if !spec.Worktree.Enabled {
		return
	}
	if spec.Worktree.Provider == "" {
		spec.Worktree.Provider = "codex"
	}
	if spec.Worktree.Base == "" {
		spec.Worktree.Base = "current"
	}
	if spec.Worktree.Merge.Strategy == "" {
		spec.Worktree.Merge.Strategy = "deterministic"
	}
	if spec.Worktree.Merge.OnConflict == "" {
		spec.Worktree.Merge.OnConflict = "agent"
	}
	if spec.Worktree.Cleanup.OnFailure == "" {
		spec.Worktree.Cleanup.OnFailure = "keep"
	}
	if spec.Worktree.Cleanup.OnSuccess == nil {
		v := true
		spec.Worktree.Cleanup.OnSuccess = &v
	}
}
