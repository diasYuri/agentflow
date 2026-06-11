package run

import "testing"

func TestRunSourceNormalize(t *testing.T) {
	cases := []struct {
		in   RunSource
		want RunSource
	}{
		{"", SourceWorkflow},
		{SourceWorkflow, SourceWorkflow},
		{SourceGoal, SourceGoal},
		{"unknown", SourceWorkflow},
	}
	for _, c := range cases {
		if got := c.in.Normalize(); got != c.want {
			t.Errorf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRunSourceSubdir(t *testing.T) {
	cases := []struct {
		in   RunSource
		want string
	}{
		{SourceWorkflow, ""},
		{SourceGoal, "dynamic"},
		{"", ""},
	}
	for _, c := range cases {
		if got := c.in.Subdir(); got != c.want {
			t.Errorf("Subdir(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRunSourceIsValid(t *testing.T) {
	if !SourceWorkflow.IsValid() {
		t.Error("SourceWorkflow should be valid")
	}
	if !SourceGoal.IsValid() {
		t.Error("SourceGoal should be valid")
	}
	if !RunSource("").IsValid() {
		t.Error("empty RunSource should be valid (treated as default)")
	}
	if RunSource("garbage").IsValid() {
		t.Error("garbage RunSource should be invalid")
	}
}
