package pi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type testWriteCloser struct {
	bytes.Buffer
}

func (w *testWriteCloser) Close() error { return nil }

type failingReader struct {
	err error
}

func (r failingReader) Read([]byte) (int, error) {
	return 0, r.err
}

func newRPCSession(input string) *rpcSession {
	return &rpcSession{
		stdin:  &testWriteCloser{},
		reader: bufio.NewReader(strings.NewReader(input)),
	}
}

func writeScenarioPi(t *testing.T, dir string, mode string) string {
	t.Helper()

	path := filepath.Join(dir, "pi-scenario")
	script := `#!/bin/sh
set -eu

turn=0
mode="${FAKE_PI_MODE:-}"

while IFS= read -r line; do
  case "$line" in
    *'"type":"prompt"'*)
      turn=$((turn + 1))
      printf '%s\n' '{"id":"agentflow-prompt","type":"response","command":"prompt","success":true}'
      case "$mode" in
        retry-empty-agent-error)
          if [ "$turn" -eq 1 ]; then
            printf '%s\n' '{"type":"agent_end","session_id":"scenario"}'
          else
            printf '%s\n' '{"type":"agent_end","messages":[{"role":"assistant","content":[],"stopReason":"error","errorMessage":"Connection error."}]}'
          fi
          ;;
        *)
          printf '%s\n' '{"type":"agent_end","session_id":"scenario"}'
          ;;
      esac
      ;;
    *'"type":"get_last_assistant_text"'*)
      case "$mode" in
        retry-run-error)
          if [ "$turn" -eq 1 ]; then
            printf '%s\n' '{"id":"agentflow-text","type":"response","command":"get_last_assistant_text","success":true,"data":{"text":"not-json"}}'
          else
            exit 0
          fi
          ;;
        retry-empty-agent-error)
          if [ "$turn" -eq 1 ]; then
            printf '%s\n' '{"id":"agentflow-text","type":"response","command":"get_last_assistant_text","success":true,"data":{"text":"not-json"}}'
          else
            printf '%s\n' '{"id":"agentflow-text","type":"response","command":"get_last_assistant_text","success":true,"data":{}}'
          fi
          ;;
        *)
          printf '%s\n' '{"id":"agentflow-text","type":"response","command":"get_last_assistant_text","success":true,"data":{"text":"{\"status\":\"ok\",\"source\":\"fake-pi\"}"}}'
          ;;
      esac
      ;;
    *'"type":"get_session_stats"'*)
      case "$mode" in
        stats-error)
          printf '%s\n' '{"id":"agentflow-stats","type":"response","command":"get_session_stats","success":false,"error":"stats unavailable"}'
          exit 0
          ;;
        exit-nonzero)
          printf '%s\n' '{"id":"agentflow-stats","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"input":3,"output":4,"total":7}}}'
          exit 7
          ;;
        wait-timeout)
          printf '%s\n' '{"id":"agentflow-stats","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"input":3,"output":4,"total":7}}}'
          sleep 5
          exit 0
          ;;
        *)
          printf '%s\n' '{"id":"agentflow-stats","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"input":3,"output":4,"total":7}}}'
          exit 0
          ;;
      esac
      ;;
  esac
done
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_PI_MODE", mode)
	return path
}

func TestShouldResolvePiPath_preferLookPathAndFallbackWhenMissing(t *testing.T) {
	t.Setenv("AGENTFLOW_PI_PATH", "")
	t.Setenv("PI_PATH", "")

	dir := t.TempDir()
	fakePi := filepath.Join(dir, "pi")
	if err := os.WriteFile(fakePi, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if got := resolvePiPath(""); got != fakePi {
		t.Fatalf("expected lookpath result, got %q", got)
	}

	t.Setenv("PATH", t.TempDir())
	if got := resolvePiPath(""); got != "pi" {
		t.Fatalf("expected fallback path, got %q", got)
	}
}

func TestShouldWriteCommand_returnErrorWhenMarshalFails(t *testing.T) {
	s := &rpcSession{stdin: &testWriteCloser{}}
	if err := s.writeCommand(map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("expected marshal error")
	}
}

func TestShouldWriteCommand_writeJsonLineWhenCommandIsSerializable(t *testing.T) {
	stdin := &testWriteCloser{}
	s := &rpcSession{stdin: stdin}
	if err := s.writeCommand(map[string]any{"id": "prompt", "type": "prompt"}); err != nil {
		t.Fatal(err)
	}
	if got := stdin.String(); got != "{\"id\":\"prompt\",\"type\":\"prompt\"}\n" {
		t.Fatalf("unexpected command payload: %q", got)
	}
}

func TestShouldReadJSONLRecord_coverBufferFullTrimmingAndUnexpectedEOF(t *testing.T) {
	t.Run("should trim carriage returns after a buffered read", func(t *testing.T) {
		reader := bufio.NewReaderSize(strings.NewReader("hello\r\n"), 4)
		got, err := readJSONLRecord(reader, 32)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "hello" {
			t.Fatalf("unexpected record: %q", got)
		}
	})

	t.Run("should handle buffer full reads before newline", func(t *testing.T) {
		reader := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", 64)+"\n"), 8)
		got, err := readJSONLRecord(reader, 128)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 64 {
			t.Fatalf("unexpected record length: %d", len(got))
		}
	})

	t.Run("should return unexpected eof for partial records", func(t *testing.T) {
		reader := bufio.NewReader(strings.NewReader("partial"))
		_, err := readJSONLRecord(reader, 32)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("expected unexpected eof, got %v", err)
		}
	})

	t.Run("should return underlying reader errors", func(t *testing.T) {
		reader := bufio.NewReader(failingReader{err: fmt.Errorf("boom")})
		_, err := readJSONLRecord(reader, 32)
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected underlying error, got %v", err)
		}
	})
}

func TestShouldWaitForPromptAccepted_coverEventAndFailurePaths(t *testing.T) {
	t.Run("should skip non-response records until the prompt is accepted", func(t *testing.T) {
		session := newRPCSession(`{"type":"agent_start","session_id":"1"}
{"id":"wrong","type":"response","command":"prompt","success":true}
{"id":"prompt-1","type":"response","command":"prompt","success":true}
`)
		session.captureRawEvents = true
		if err := session.waitForPromptAccepted(context.Background(), "prompt-1"); err != nil {
			t.Fatal(err)
		}
		if len(session.rawEvents) != 1 || session.rawEvents[0].Type != "agent_start" {
			t.Fatalf("unexpected raw events: %#v", session.rawEvents)
		}
	})

	t.Run("should return response error when the prompt is rejected", func(t *testing.T) {
		session := newRPCSession(`{"id":"prompt-1","type":"response","command":"prompt","success":false,"error":"rejected"}
`)
		err := session.waitForPromptAccepted(context.Background(), "prompt-1")
		if err == nil || !strings.Contains(err.Error(), "rejected") {
			t.Fatalf("expected rejection error, got %v", err)
		}
	})
}

func TestShouldWaitForAgentEnd_coverEventAndEOFPaths(t *testing.T) {
	t.Run("should process events until agent_end arrives", func(t *testing.T) {
		session := newRPCSession(`{"type":"response","id":"ignored","command":"prompt","success":true}
{"type":"message_update","message":{"role":"assistant","content":"working"}}
{"type":"agent_end","session_id":"1"}
`)
		session.captureRawEvents = true
		if err := session.waitForAgentEnd(context.Background()); err != nil {
			t.Fatal(err)
		}
		if session.lastAssistantText != "working" {
			t.Fatalf("unexpected assistant text: %q", session.lastAssistantText)
		}
		if len(session.rawEvents) != 2 {
			t.Fatalf("unexpected raw events: %#v", session.rawEvents)
		}
	})

	t.Run("should return read errors before agent_end", func(t *testing.T) {
		session := newRPCSession("")
		_, _, err := session.readMessage(context.Background())
		if err == nil {
			t.Fatal("expected eof")
		}
	})
}

func TestShouldRequestResponse_coverMismatchAndFailurePaths(t *testing.T) {
	t.Run("should skip mismatched response ids and return the matching response", func(t *testing.T) {
		session := newRPCSession(`{"type":"message_update","message":{"role":"assistant","content":"working"}}
{"id":"wrong","type":"response","command":"get_session_stats","success":true}
{"id":"stats","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"input":1,"output":2,"total":3}}}
`)
		msg, err := session.requestResponse(context.Background(), "stats", "get_session_stats")
		if err != nil {
			t.Fatal(err)
		}
		if msg == nil || msg.ID != "stats" {
			t.Fatalf("unexpected response: %#v", msg)
		}
	})

	t.Run("should return response errors for failed requests", func(t *testing.T) {
		session := newRPCSession(`{"id":"stats","type":"response","command":"get_session_stats","success":false,"error":"not available"}
`)
		_, err := session.requestResponse(context.Background(), "stats", "get_session_stats")
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("expected request failure, got %v", err)
		}
	})
}
