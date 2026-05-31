package inputs

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParse_noInputs(t *testing.T) {
	got, err := Parse(nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty map, got %v", got)
	}
}

func TestParse_withFlagsOnly(t *testing.T) {
	got, err := Parse([]string{"name=build", "count=42", "enabled=true"}, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]any{"name": "build", "count": 42, "enabled": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestParse_withJSONFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "inputs.json")
	if err := os.WriteFile(path, []byte(`{"env":"prod","count":5}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Parse(nil, path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]any{"env": "prod", "count": float64(5)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestParse_flagsOverrideJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "inputs.json")
	if err := os.WriteFile(path, []byte(`{"env":"prod","count":5}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Parse([]string{"env=dev"}, path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got["env"] != "dev" {
		t.Fatalf("expected flag to override JSON, got env=%v", got["env"])
	}
}

func TestParse_missingJSONFile(t *testing.T) {
	_, err := Parse(nil, "/nonexistent/file.json")
	if err == nil {
		t.Error("expected error for missing JSON file")
	}
}

func TestParseVars(t *testing.T) {
	got, err := ParseVars([]string{"region=us-east", "debug=true"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]any{"region": "us-east", "debug": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestParsePairs_empty(t *testing.T) {
	got, err := ParsePairs(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty map, got %v", got)
	}
}

func TestParsePairs_invalidPair(t *testing.T) {
	_, err := ParsePairs([]string{"novalue"})
	if err == nil {
		t.Error("expected error for invalid pair")
	}
}

func TestParsePairs_emptyKey(t *testing.T) {
	_, err := ParsePairs([]string{"=value"})
	if err == nil {
		t.Error("expected error for empty key")
	}
}

func TestParseScalar_true(t *testing.T) {
	if ParseScalar("true") != true {
		t.Error("expected true")
	}
}

func TestParseScalar_false(t *testing.T) {
	if ParseScalar("false") != false {
		t.Error("expected false")
	}
}

func TestParseScalar_integer(t *testing.T) {
	if ParseScalar("42") != 42 {
		t.Error("expected 42")
	}
}

func TestParseScalar_negativeInteger(t *testing.T) {
	if ParseScalar("-7") != -7 {
		t.Error("expected -7")
	}
}

func TestParseScalar_float(t *testing.T) {
	if ParseScalar("3.14") != 3.14 {
		t.Error("expected 3.14")
	}
}

func TestParseScalar_jsonArray(t *testing.T) {
	got := ParseScalar(`["a","b"]`)
	want := []any{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestParseScalar_jsonObject(t *testing.T) {
	got := ParseScalar(`{"key":"val"}`)
	want := map[string]any{"key": "val"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestParseScalar_string(t *testing.T) {
	if ParseScalar("hello") != "hello" {
		t.Error("expected 'hello'")
	}
}
