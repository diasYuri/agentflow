package pi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

type errWriteCloser struct {
	err error
}

func (w *errWriteCloser) Write([]byte) (int, error) { return 0, w.err }
func (w *errWriteCloser) Close() error              { return nil }

type blockingErrorReader struct {
	release chan struct{}
	err     error
}

func (r *blockingErrorReader) Read([]byte) (int, error) {
	<-r.release
	return 0, r.err
}

func TestShouldRunTurn_coverInternalErrorPaths(t *testing.T) {
	t.Run("should return write errors when the prompt cannot be serialized", func(t *testing.T) {
		session := &rpcSession{
			stdin:  &testWriteCloser{},
			reader: bufio.NewReader(strings.NewReader("")),
		}
		session.stdin = &errWriteCloser{err: errors.New("write failed")}
		_, _, err := session.runTurn(context.Background(), "prompt", "hello")
		if err == nil || !strings.Contains(err.Error(), "write failed") {
			t.Fatalf("expected write failure, got %v", err)
		}
	})

	t.Run("should surface read failures while waiting for agent_end", func(t *testing.T) {
		session := newRPCSession(`{"type":"response","id":"ignored","command":"prompt","success":true}
{"id":"prompt","type":"response","command":"prompt","success":true}
`)
		_, _, err := session.runTurn(context.Background(), "prompt", "hello")
		if err == nil {
			t.Fatal("expected agent_end failure")
		}
	})

	t.Run("should surface request failures while fetching assistant text", func(t *testing.T) {
		session := newRPCSession(`{"id":"prompt","type":"response","command":"prompt","success":true}
{"type":"agent_end","session_id":"1"}
`)
		_, _, err := session.runTurn(context.Background(), "prompt", "hello")
		if err == nil {
			t.Fatal("expected assistant text request failure")
		}
	})

	t.Run("should reject assistant text that exceeds the maximum size", func(t *testing.T) {
		huge := strings.Repeat("x", maxTextBytes+1)
		session := newRPCSession(fmt.Sprintf(`{"id":"prompt","type":"response","command":"prompt","success":true}
{"type":"agent_end","session_id":"1"}
{"id":"agentflow-text","type":"response","command":"get_last_assistant_text","success":true,"data":{"text":%q}}
`, huge))
		_, _, err := session.runTurn(context.Background(), "prompt", "hello")
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size error, got %v", err)
		}
	})
}

func TestShouldRequestResponse_returnWriteErrorWhenCommandCannotBeWritten(t *testing.T) {
	session := &rpcSession{
		stdin:  &errWriteCloser{err: errors.New("write failed")},
		reader: bufio.NewReader(strings.NewReader("")),
	}
	if _, err := session.requestResponse(context.Background(), "stats", "get_session_stats"); err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("expected write failure, got %v", err)
	}
}

func TestShouldReadMessage_coverParseAndContextErrors(t *testing.T) {
	t.Run("should return context error before reading", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		msg, raw, err := newRPCSession("{}\n").readMessage(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context canceled, got %v", err)
		}
		if msg != nil || raw != nil {
			t.Fatalf("unexpected message data: %#v %#v", msg, raw)
		}
	})

	t.Run("should wrap invalid json line errors", func(t *testing.T) {
		msg, raw, err := newRPCSession("not-json\n").readMessage(context.Background())
		if err == nil || !strings.Contains(err.Error(), "parse pi rpc line") {
			t.Fatalf("expected parse error, got %v", err)
		}
		if msg != nil || raw != nil {
			t.Fatalf("unexpected parsed data: %#v %#v", msg, raw)
		}
	})

	t.Run("should return context cancellation after a read failure when cancellation arrives mid-read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		reader := &blockingErrorReader{release: make(chan struct{}), err: io.ErrUnexpectedEOF}
		go func() {
			time.Sleep(25 * time.Millisecond)
			cancel()
			close(reader.release)
		}()
		session := &rpcSession{reader: bufio.NewReader(reader)}
		msg, raw, err := session.readMessage(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context canceled, got %v", err)
		}
		if msg != nil || raw != nil {
			t.Fatalf("unexpected message data: %#v %#v", msg, raw)
		}
	})
}
