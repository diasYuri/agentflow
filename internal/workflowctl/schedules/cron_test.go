package schedules

import (
	"testing"
	"time"
)

func TestNormalizeExpressionCollapsesWhitespace(t *testing.T) {
	got := NormalizeExpression("  0   *   *   *   *  ")
	want := "0 * * * *"
	if got != want {
		t.Errorf("NormalizeExpression() = %q, want %q", got, want)
	}
}

func TestValidateExpressionAcceptsValidCron(t *testing.T) {
	if err := ValidateExpression("0 9 * * 1"); err != nil {
		t.Errorf("ValidateExpression(valid) = %v", err)
	}
}

func TestValidateExpressionRejectsTooFewFields(t *testing.T) {
	if err := ValidateExpression("0 9 * *"); err == nil {
		t.Error("expected error for 4 fields")
	}
}

func TestValidateExpressionRejectsTooManyFields(t *testing.T) {
	if err := ValidateExpression("0 9 * * * 0"); err == nil {
		t.Error("expected error for 6 fields")
	}
}

func TestValidateExpressionRejectsInvalidField(t *testing.T) {
	if err := ValidateExpression("70 * * * *"); err == nil {
		t.Error("expected error for minute > 59")
	}
}

func TestMatchesReturnsTrueForMatchingTime(t *testing.T) {
	now := time.Date(2024, 1, 15, 9, 0, 0, 0, time.UTC)
	matched, err := Matches(now, "0 9 * * *")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !matched {
		t.Error("expected match")
	}
}

func TestMatchesReturnsFalseForNonMatchingTime(t *testing.T) {
	now := time.Date(2024, 1, 15, 10, 0, 0, 0, time.UTC)
	matched, err := Matches(now, "0 9 * * *")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if matched {
		t.Error("expected no match")
	}
}

func TestMatchesHandlesWeekdayZeroAndSeven(t *testing.T) {
	// Sunday = 0 in time.Weekday(), mapped to 7 for matching
	sunday := time.Date(2024, 1, 7, 0, 0, 0, 0, time.UTC) // Sunday
	matched, err := Matches(sunday, "0 0 * * 7")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !matched {
		t.Error("expected match for Sunday with weekday=7")
	}
}

func TestMatchesHandlesRanges(t *testing.T) {
	now := time.Date(2024, 1, 15, 12, 30, 0, 0, time.UTC)
	matched, err := Matches(now, "30 9-17 * * 1-5")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !matched {
		t.Error("expected match for weekday at 12:30")
	}
}

func TestMatchesHandlesSteps(t *testing.T) {
	now := time.Date(2024, 1, 15, 12, 0, 0, 0, time.UTC)
	matched, err := Matches(now, "*/15 * * * *")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !matched {
		t.Error("expected match for minute 0 with step 15")
	}
}

func TestMatchesRejectsInvalidExpression(t *testing.T) {
	_, err := Matches(time.Now(), "invalid")
	if err == nil {
		t.Error("expected error for invalid expression")
	}
}
func TestMatchesHandlesWeekdayZeroForSunday(t *testing.T) {
	sunday := time.Date(2024, 1, 7, 0, 0, 0, 0, time.UTC)
	matched, err := Matches(sunday, "0 0 * * 0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !matched {
		t.Error("expected match for Sunday with weekday=0")
	}
}
