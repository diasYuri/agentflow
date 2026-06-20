package pi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestProcessEventCapsRawEventsAtMaxCapturedRawEvents feeds more
// events than the cap allows and confirms the buffer stays
// bounded, with the oldest entries dropped (preserving the most
// recent context).
func TestProcessEventCapsRawEventsAtMaxCapturedRawEvents(t *testing.T) {
	s := &rpcSession{captureRawEvents: true}

	// Feed 2*maxCapturedRawEvents + 16 events so the buffer
	// crosses the cap multiple times.
	total := 2*maxCapturedRawEvents + 16
	for i := 0; i < total; i++ {
		raw := []byte(fmt.Sprintf(`{"type":"ev_%d"}`, i))
		var msg rpcMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		if err := s.processEvent(&msg, raw); err != nil {
			t.Fatalf("processEvent at %d: %v", i, err)
		}
	}

	if len(s.rawEvents) > maxCapturedRawEvents {
		t.Fatalf("rawEvents grew past cap: %d > %d", len(s.rawEvents), maxCapturedRawEvents)
	}
	if len(s.rawEvents) < maxCapturedRawEvents/2 {
		t.Fatalf("rawEvents dropped too aggressively: %d < %d", len(s.rawEvents), maxCapturedRawEvents/2)
	}

	// The last event recorded must be the most recent one we
	// fed, regardless of the cap.
	last := s.rawEvents[len(s.rawEvents)-1]
	if last.Type != fmt.Sprintf("ev_%d", total-1) {
		t.Fatalf("expected last event ev_%d, got %q", total-1, last.Type)
	}
}

// TestProcessEventRawEventsDisabledNoCapture confirms the cap
// only applies when captureRawEvents is on.
func TestProcessEventRawEventsDisabledNoCapture(t *testing.T) {
	s := &rpcSession{captureRawEvents: false}
	for i := 0; i < 5; i++ {
		raw := []byte(fmt.Sprintf(`{"type":"ev_%d"}`, i))
		var msg rpcMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		if err := s.processEvent(&msg, raw); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.rawEvents) != 0 {
		t.Fatalf("rawEvents should be empty when capture disabled, got %d", len(s.rawEvents))
	}
}

// TestSafeBufferCapsWithRotation writes more than the cap and
// confirms the buffer stays bounded and the oldest content is
// dropped.
func TestSafeBufferCapsWithRotation(t *testing.T) {
	const cap = 1024
	s := newSafeBuffer(cap)

	// Write 4x the cap in 100-byte chunks.
	chunk := bytes.Repeat([]byte("x"), 100)
	for i := 0; i < (cap/100)*4; i++ {
		if _, err := s.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}

	// The buffer itself must not exceed the cap by more than
	// one chunk (the Write appends before trimming, so during
	// the call it can briefly be cap + len(p)).
	if s.buf.Len() > cap+len(chunk) {
		t.Fatalf("safeBuffer exceeded cap+chunk: %d > %d", s.buf.Len(), cap+len(chunk))
	}
	if s.dropped == 0 {
		t.Fatal("expected dropped bytes to be tracked")
	}
}

// TestSafeBufferTruncationMarker confirms String() surfaces a
// visible marker when content was dropped, so error messages
// and logs make the truncation obvious.
func TestSafeBufferTruncationMarker(t *testing.T) {
	s := newSafeBuffer(16)
	if got := s.String(); got != "" {
		t.Fatalf("empty buffer should produce empty string, got %q", got)
	}
	if _, err := s.Write(bytes.Repeat([]byte("a"), 64)); err != nil {
		t.Fatal(err)
	}
	got := s.String()
	if !strings.HasPrefix(got, "...[truncated ") {
		t.Fatalf("expected truncation marker, got %q", got)
	}
	if !strings.HasSuffix(got, strings.Repeat("a", 16)) {
		t.Fatalf("expected to retain last 16 bytes of content, got suffix %q", got[len(got)-16:])
	}
}

// TestSafeBufferZeroMaxIsUncapped preserves the pre-cap behavior
// for callers that want an unbounded buffer (none today, but the
// negative / zero path is exercised so future callers don't get
// a surprise).
func TestSafeBufferZeroMaxIsUncapped(t *testing.T) {
	s := newSafeBuffer(0)
	if _, err := s.Write(bytes.Repeat([]byte("y"), 8192)); err != nil {
		t.Fatal(err)
	}
	if s.buf.Len() != 8192 {
		t.Fatalf("expected 8192 bytes, got %d", s.buf.Len())
	}
	if s.dropped != 0 {
		t.Fatalf("expected no drops with zero max, got %d", s.dropped)
	}
	if !strings.Contains(s.String(), "yyyy") {
		t.Fatal("expected full content in String()")
	}
}
