package opencode

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/diasYuri/agentflow/internal/core/ports"
	"github.com/diasYuri/agentflow/internal/core/workflow"
)

func TestResolveOpencodePath(t *testing.T) {
	t.Setenv("OPENCODE_PATH", "/tmp/opencode-from-env")

	if actual := resolveOpencodePath("/tmp/opencode-from-constructor"); actual != "/tmp/opencode-from-constructor" {
		t.Fatalf("constructor path did not win: %q", actual)
	}
	if actual := resolveOpencodePath(""); actual != "/tmp/opencode-from-env" {
		t.Fatalf("env path did not win: %q", actual)
	}
}

func TestMergeOpencodeEnvPreservesProcessEnv(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	t.Setenv("OPENCODE_API_KEY", "from-process")

	env := mergeOpencodeEnv(map[string]string{
		"CUSTOM_ENV":            "preserved",
		"OPENCODE_API_KEY":      "from-workflow",
	})

	if env["CUSTOM_ENV"] != "preserved" {
		t.Fatalf("custom env lost: %#v", env["CUSTOM_ENV"])
	}
	if env["PATH"] != "/usr/bin" {
		t.Fatalf("path not preserved: %#v", env["PATH"])
	}
	if env["OPENCODE_API_KEY"] != "from-workflow" {
		t.Fatalf("workflow env did not override process env: %#v", env["OPENCODE_API_KEY"])
	}
}

func TestBuildArgsAlwaysIncludesRunAndFormatJSON(t *testing.T) {
	args, err := buildArgs(ports.AgentRequest{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if args[0] != "run" {
		t.Fatalf("expected first arg 'run', got %#v", args)
	}
	assertArgPair(t, args, "--format", "json")
	if indexOf(args, "--print-logs=false") == -1 {
		t.Fatalf("--print-logs=false missing from args: %#v", args)
	}
}

func TestBuildArgsOmitsPromptFromArgs(t *testing.T) {
	args, err := buildArgs(ports.AgentRequest{Prompt: "should not appear", Sandbox: workflow.SandboxSpec{Mode: "read-only"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range args {
		if arg == "should not appear" {
			t.Fatalf("prompt leaked into args: %#v", args)
		}
	}
}

func TestBuildArgsIncludesModelAgentAndDir(t *testing.T) {
	args, err := buildArgs(ports.AgentRequest{
		Prompt:     "hi",
		Model:      "anthropic/claude-sonnet-4-5",
		WorkingDir: "/tmp/work",
		Metadata:   map[string]any{"opencode_agent": "code-reviewer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertArgPair(t, args, "--model", "anthropic/claude-sonnet-4-5")
	assertArgPair(t, args, "--agent", "code-reviewer")
	assertArgPair(t, args, "--dir", "/tmp/work")
}

func TestSandboxArgsWorkspaceWriteAddsSkipPermissions(t *testing.T) {
	args := sandboxArgs("workspace-write")
	assertArg(t, args, "--dangerously-skip-permissions")
}

func TestSandboxArgsReadOnlyOmitsSkipPermissions(t *testing.T) {
	args := sandboxArgs("read-only")
	if indexOf(args, "--dangerously-skip-permissions") != -1 {
		t.Fatalf("read-only must not skip permissions: %#v", args)
	}
}

func TestSandboxArgsUnknownModeIsEmpty(t *testing.T) {
	if got := sandboxArgs(""); got != nil {
		t.Fatalf("empty mode should yield nil args, got %#v", got)
	}
	if got := sandboxArgs("danger-full-access"); got != nil {
		t.Fatalf("unknown mode should yield nil args, got %#v", got)
	}
}

func TestBuildPromptIncludesSystemAndUserSections(t *testing.T) {
	req := ports.AgentRequest{
		System: "be brief",
		Prompt: "summarize repo",
	}
	out := buildPrompt(req)
	if !strings.HasPrefix(out, "SYSTEM:\nbe brief\n\nUSER:\nsummarize repo") {
		t.Fatalf("prompt does not include system/user sections: %q", out)
	}
}

func TestBuildPromptAppendsSchemaInstruction(t *testing.T) {
	req := ports.AgentRequest{
		Prompt:       "return json",
		OutputSchema: map[string]any{"type": "object"},
	}
	out := buildPrompt(req)
	if !strings.Contains(out, "Respond strictly with a single JSON object") {
		t.Fatalf("schema instruction missing: %q", out)
	}
	if !strings.Contains(out, `"type":"object"`) {
		t.Fatalf("schema body missing: %q", out)
	}
}

func TestParseOpencodeStreamReturnsErrorOnEmptyOutput(t *testing.T) {
	if _, err := parseOpencodeStream([]byte(""), false); err == nil {
		t.Fatal("expected error on empty output")
	}
}

func TestParseOpencodeStreamFailsOnMalformedJSON(t *testing.T) {
	_, err := parseOpencodeStream([]byte("not-json\n"), false)
	if err == nil {
		t.Fatal("expected error on malformed event")
	}
}

func TestParseOpencodeStreamFailsWhenNoResultEvent(t *testing.T) {
	_, err := parseOpencodeStream([]byte(`{"type":"message_start"}`+"\n"), false)
	if err == nil {
		t.Fatal("expected error when no result event present")
	}
}

func TestParseOpencodeStreamReportsErrorEvents(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"message_start"}`,
		`{"type":"error","message":"opencode blew up"}`,
		`{"type":"result","text":"final"}`,
	}, "\n")
	_, err := parseOpencodeStream([]byte(stream), false)
	if err == nil {
		t.Fatal("expected error when error event present")
	}
	if !strings.Contains(err.Error(), "opencode blew up") {
		t.Fatalf("error should include message: %v", err)
	}
}

func TestParseOpencodeStreamExtractsResultText(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"message_start"}`,
		`{"type":"assistant","content":[{"type":"text","text":"partial "}]}`,
		`{"type":"result","text":"final text","usage":{"input_tokens":5,"output_tokens":9},"stopReason":"end_turn"}`,
	}, "\n")
	result, err := parseOpencodeStream([]byte(stream), false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "final text" {
		t.Fatalf("text mismatch: %q", result.Text)
	}
	if result.Usage == nil || result.Usage.InputTokens != 5 || result.Usage.OutputTokens != 9 || result.Usage.TotalTokens != 14 {
		t.Fatalf("usage mismatch: %#v", result.Usage)
	}
	if result.Metadata["opencode_stop_reason"] != "end_turn" {
		t.Fatalf("stop reason missing: %#v", result.Metadata)
	}
	if len(result.RawEvents) != 3 {
		t.Fatalf("expected 3 raw events, got %d", len(result.RawEvents))
	}
}

func TestParseOpencodeStreamFallsBackToAssistantText(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"message_start"}`,
		`{"type":"assistant","content":[{"type":"text","text":"only assistant text"}]}`,
	}, "\n")
	result, err := parseOpencodeStream([]byte(stream), false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "only assistant text" {
		t.Fatalf("text mismatch: %q", result.Text)
	}
}

func TestParseOpencodeStreamParsesStructuredOutput(t *testing.T) {
	stream := `{"type":"result","text":"{\"status\":\"ok\",\"source\":\"fake-opencode\"}"}` + "\n"
	result, err := parseOpencodeStream([]byte(stream), true)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != `{"status":"ok","source":"fake-opencode"}` {
		t.Fatalf("text mismatch: %q", result.Text)
	}
	if !reflect.DeepEqual(result.JSON, map[string]any{"status": "ok", "source": "fake-opencode"}) {
		t.Fatalf("json mismatch: %#v", result.JSON)
	}
}

func TestParseOpencodeStreamCalculatesTotalFromInputAndOutput(t *testing.T) {
	stream := `{"type":"result","text":"hi","usage":{"input_tokens":4,"output_tokens":6}}` + "\n"
	result, err := parseOpencodeStream([]byte(stream), false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Usage == nil || result.Usage.TotalTokens != 10 {
		t.Fatalf("expected total=10, got %#v", result.Usage)
	}
}

func TestParseOpencodeStreamSkipsEmptyLines(t *testing.T) {
	stream := "\n" + `{"type":"result","text":"ok"}` + "\n\n"
	result, err := parseOpencodeStream([]byte(stream), false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Text != "ok" {
		t.Fatalf("text mismatch: %q", result.Text)
	}
}

func TestProviderRejectsEmptyPrompt(t *testing.T) {
	dir := t.TempDir()
	fakeOpencode := writeFakeOpencode(t, dir)
	provider := New(fakeOpencode)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := provider.Run(ctx, ports.AgentRequest{Prompt: "   "})
	if err == nil {
		t.Fatal("expected error for empty prompt")
	}
	pe := ports.AsProviderError(err)
	if pe == nil || pe.Kind != ports.ProviderErrorValidationFailed {
		t.Fatalf("expected ProviderErrorValidationFailed, got %#v", err)
	}
}

func TestProviderSendsPromptViaStdin(t *testing.T) {
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	stdinPath := filepath.Join(dir, "stdin.txt")
	fakeOpencode := writeFakeOpencode(t, dir)
	provider := New(fakeOpencode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	prompt := "first line\nsecond line\n"
	_, err := provider.Run(ctx, ports.AgentRequest{
		Prompt: prompt,
		Env: map[string]string{
			"FAKE_OPENCODE_ARGS_FILE":  argsPath,
			"FAKE_OPENCODE_STDIN_FILE": stdinPath,
		},
		Sandbox: workflow.SandboxSpec{Mode: "read-only"},
	})
	if err != nil {
		t.Fatal(err)
	}

	args := readArgs(t, argsPath)
	for _, arg := range args {
		if arg == prompt || strings.Contains(arg, "first line") {
			t.Fatalf("prompt leaked into args: %#v", args)
		}
	}
	got := readFile(t, stdinPath)
	if !strings.Contains(got, "first line") || !strings.Contains(got, "second line") {
		t.Fatalf("prompt was not forwarded via stdin: %q", got)
	}
}

func TestProviderContractForwardsOpencodeExecutionOptions(t *testing.T) {
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	envPath := filepath.Join(dir, "env.txt")
	pwdPath := filepath.Join(dir, "pwd.txt")
	stdinPath := filepath.Join(dir, "stdin.txt")
	workingDir := filepath.Join(dir, "work")
	if err := os.Mkdir(workingDir, 0o755); err != nil {
		t.Fatal(err)
	}

	fakeOpencode := writeFakeOpencode(t, dir)
	provider := New(fakeOpencode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	prompt := "return structured\ncontract output"
	result, err := provider.Run(ctx, ports.AgentRequest{
		Model:      "anthropic/claude-sonnet-4-5",
		System:     "Do not run shell commands.",
		Prompt:     prompt,
		WorkingDir: workingDir,
		Env: map[string]string{
			"FAKE_OPENCODE_ARGS_FILE": argsPath,
			"FAKE_OPENCODE_ENV_FILE":  envPath,
			"FAKE_OPENCODE_PWD_FILE":  pwdPath,
			"FAKE_OPENCODE_STDIN_FILE": stdinPath,
			"AGENTFLOW_CONTRACT_ENV":  "forwarded",
		},
		Sandbox: workflow.SandboxSpec{Mode: "workspace-write"},
		OutputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status": map[string]any{"type": "string"},
				"source": map[string]any{"type": "string"},
			},
			"required": []any{"status", "source"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	args := readArgs(t, argsPath)
	if len(args) < 1 {
		t.Fatalf("no args recorded")
	}
	if args[0] != "run" {
		t.Fatalf("expected first arg 'run', got %#v", args)
	}
	assertArgPair(t, args, "--format", "json")
	assertArgPair(t, args, "--model", "anthropic/claude-sonnet-4-5")
	assertArg(t, args, "--dangerously-skip-permissions")
	for _, arg := range args {
		if arg == prompt {
			t.Fatalf("prompt leaked into args: %#v", args)
		}
	}

	got := readFile(t, stdinPath)
	if !strings.Contains(got, "SYSTEM:\nDo not run shell commands.") {
		t.Fatalf("system prompt was not prepended via stdin: %q", got)
	}
	if !strings.Contains(got, "Respond strictly with a single JSON object") {
		t.Fatalf("schema instruction was not appended: %q", got)
	}
	if !strings.Contains(got, "USER:\n") {
		t.Fatalf("user section delimiter missing: %q", got)
	}

	if env := strings.TrimSpace(readFile(t, envPath)); env != "forwarded" {
		t.Fatalf("env was not forwarded, got %q", env)
	}
	if pwd := strings.TrimSpace(readFile(t, pwdPath)); !samePath(t, pwd, workingDir) {
		t.Fatalf("working dir mismatch: got %q want %q", pwd, workingDir)
	}
	if indexOf(args, "--dir") == -1 {
		t.Fatalf("--dir missing from args: %#v", args)
	}

	if result.Text != `{"status":"ok","source":"fake-opencode"}` {
		t.Fatalf("text mismatch: %q", result.Text)
	}
	if !reflect.DeepEqual(result.JSON, map[string]any{"status": "ok", "source": "fake-opencode"}) {
		t.Fatalf("json mismatch: %#v", result.JSON)
	}
	if result.Usage == nil || result.Usage.InputTokens != 7 || result.Usage.OutputTokens != 11 || result.Usage.TotalTokens != 18 {
		t.Fatalf("usage mismatch: %#v", result.Usage)
	}
}

func TestProviderSurfacesNonZeroExitAsProcessExited(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode-fail")
	script := "#!/bin/sh\necho 'something went wrong' >&2\nexit 42\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	provider := New(path)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := provider.Run(ctx, ports.AgentRequest{Prompt: "boom"})
	if err == nil {
		t.Fatal("expected error")
	}
	pe := ports.AsProviderError(err)
	if pe == nil || pe.Kind != ports.ProviderErrorProcessExited {
		t.Fatalf("expected ProviderErrorProcessExited, got %#v", err)
	}
	if !strings.Contains(pe.Stderr, "something went wrong") {
		t.Fatalf("expected stderr to be captured, got %q", pe.Stderr)
	}
}

func TestProviderSurfacesMissingBinaryAsSpawnFailed(t *testing.T) {
	provider := New("/this/path/does/not/exist/opencode-fake")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := provider.Run(ctx, ports.AgentRequest{Prompt: "hi"})
	if err == nil {
		t.Fatal("expected error")
	}
	pe := ports.AsProviderError(err)
	if pe == nil || pe.Kind != ports.ProviderErrorProcessSpawnFailed {
		t.Fatalf("expected ProviderErrorProcessSpawnFailed, got %#v", err)
	}
}

func TestProviderHealthSelf(t *testing.T) {
	dir := t.TempDir()
	fakeOpencode := writeFakeOpencode(t, dir)
	provider := New(fakeOpencode)
	if err := provider.ProviderHealthSelf(); err != nil {
		t.Fatalf("expected ok health for fake binary, got %v", err)
	}

	bad := New("/this/path/does/not/exist/opencode-fake")
	if err := bad.ProviderHealthSelf(); err == nil {
		t.Fatal("expected health error for missing binary")
	}
}

func TestProviderRunWithHandleExposesProcessHandle(t *testing.T) {
	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args.txt")
	fakeOpencode := writeFakeOpencode(t, dir)
	provider := New(fakeOpencode)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, handle, err := provider.RunWithHandle(ctx, ports.AgentRequest{
		Prompt: "hi",
		Env:    map[string]string{"FAKE_OPENCODE_ARGS_FILE": argsPath},
	})
	if err != nil {
		t.Fatal(err)
	}
	if handle == nil {
		t.Fatal("expected handle")
	}
	if handle.PID() <= 0 {
		t.Fatalf("expected positive PID, got %d", handle.PID())
	}
	if handle.StartedAt().IsZero() {
		t.Fatalf("expected non-zero startedAt")
	}
}

func TestProviderConformsToPortInterfaces(t *testing.T) {
	var _ ports.AgentProvider = New("")
	var _ ports.AgentProviderWithHandle = New("")
	var _ ports.AgentProviderWithHealth = New("")
}

// --- helpers ---

func writeFakeOpencode(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "opencode-fake")
	script := `#!/bin/sh
set -eu

if [ -n "${FAKE_OPENCODE_ARGS_FILE:-}" ]; then
  : > "$FAKE_OPENCODE_ARGS_FILE"
  for arg in "$@"; do
    printf '%s\n---ARG---\n' "$arg" >> "$FAKE_OPENCODE_ARGS_FILE"
  done
fi
if [ -n "${FAKE_OPENCODE_ENV_FILE:-}" ]; then
  printf '%s\n' "${AGENTFLOW_CONTRACT_ENV:-}" > "$FAKE_OPENCODE_ENV_FILE"
fi
if [ -n "${FAKE_OPENCODE_PWD_FILE:-}" ]; then
  pwd > "$FAKE_OPENCODE_PWD_FILE"
fi
if [ -n "${FAKE_OPENCODE_STDIN_FILE:-}" ]; then
  cat > "$FAKE_OPENCODE_STDIN_FILE"
else
  cat > /dev/null
fi

printf '%s\n' '{"type":"message_start"}'
printf '%s\n' '{"type":"assistant","content":[{"type":"text","text":"partial"}]}'
printf '%s\n' '{"type":"result","text":"{\"status\":\"ok\",\"source\":\"fake-opencode\"}","stopReason":"end_turn","usage":{"input_tokens":7,"output_tokens":11}}'
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	data := strings.TrimSuffix(readFile(t, path), "\n---ARG---\n")
	if data == "" {
		return nil
	}
	return strings.Split(data, "\n---ARG---\n")
}

func samePath(t *testing.T, actual string, expected string) bool {
	t.Helper()
	actualResolved, err := filepath.EvalSymlinks(actual)
	if err != nil {
		t.Fatal(err)
	}
	expectedResolved, err := filepath.EvalSymlinks(expected)
	if err != nil {
		t.Fatal(err)
	}
	return actualResolved == expectedResolved
}

func assertArg(t *testing.T, args []string, key string) {
	t.Helper()
	if indexOf(args, key) == -1 {
		t.Fatalf("arg %s not found in %#v", key, args)
	}
}

func assertArgPair(t *testing.T, args []string, key string, value string) {
	t.Helper()
	for i := 0; i < len(args)-1; i++ {
		if args[i] == key && args[i+1] == value {
			return
		}
	}
	t.Fatalf("pair %s %s not found in %#v", key, value, args)
}

func indexOf(args []string, value string) int {
	for i, arg := range args {
		if arg == value {
			return i
		}
	}
	return -1
}
