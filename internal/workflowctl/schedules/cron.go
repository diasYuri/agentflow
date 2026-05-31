package schedules

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const cronFieldCount = 5

type cronFieldSpec struct {
	min int
	max int
}

func cronFieldSpecByIndex(idx int) cronFieldSpec {
	switch idx {
	case 0:
		return cronFieldSpec{min: 0, max: 59}
	case 1:
		return cronFieldSpec{min: 0, max: 23}
	case 2:
		return cronFieldSpec{min: 1, max: 31}
	case 3:
		return cronFieldSpec{min: 1, max: 12}
	case 4:
		return cronFieldSpec{min: 0, max: 7}
	default:
		return cronFieldSpec{min: 0, max: 0}
	}
}

type cronValueSet struct {
	any    bool
	values map[int]struct{}
}

func (s cronValueSet) matches(value int) bool {
	if s.any {
		return true
	}
	_, ok := s.values[value]
	return ok
}

func NormalizeExpression(expr string) string {
	fields := strings.Fields(strings.TrimSpace(expr))
	return strings.Join(fields, " ")
}

func ValidateExpression(expr string) error {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != cronFieldCount {
		return fmt.Errorf("cron expression must have %d fields: minute hour day month weekday", cronFieldCount)
	}
	for idx, field := range fields {
		if _, err := parseCronField(field, cronFieldSpecByIndex(idx), idx); err != nil {
			return fmt.Errorf("invalid cron field %d (%q): %w", idx+1, field, err)
		}
	}
	return nil
}

func Matches(now time.Time, expr string) (bool, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != cronFieldCount {
		return false, fmt.Errorf("cron expression must have %d fields", cronFieldCount)
	}
	allowed := []int{
		now.Minute(),
		now.Hour(),
		now.Day(),
		int(now.Month()),
		int(now.Weekday()),
	}
	if allowed[4] == 0 {
		allowed[4] = 7
	}
	for idx, field := range fields {
		set, err := parseCronField(field, cronFieldSpecByIndex(idx), idx)
		if err != nil {
			return false, err
		}
		if !set.matches(allowed[idx]) {
			return false, nil
		}
	}
	return true, nil
}

func parseCronField(field string, spec cronFieldSpec, fieldIndex int) (cronValueSet, error) {
	field = strings.TrimSpace(field)
	if field == "" {
		return cronValueSet{}, fmt.Errorf("empty field")
	}
	if field == "*" {
		return cronValueSet{any: true}, nil
	}
	set := cronValueSet{values: map[int]struct{}{}}
	parts := strings.Split(field, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return cronValueSet{}, fmt.Errorf("empty list item")
		}
		step := 1
		if head, tail, ok := strings.Cut(part, "/"); ok {
			part = head
			parsedStep, err := strconv.Atoi(tail)
			if err != nil || parsedStep <= 0 {
				return cronValueSet{}, fmt.Errorf("invalid step %q", tail)
			}
			step = parsedStep
		}
		start, end := spec.min, spec.max
		if part != "*" {
			if lo, hi, ok := strings.Cut(part, "-"); ok {
				var err error
				start, err = strconv.Atoi(lo)
				if err != nil {
					return cronValueSet{}, fmt.Errorf("invalid range start %q", lo)
				}
				end, err = strconv.Atoi(hi)
				if err != nil {
					return cronValueSet{}, fmt.Errorf("invalid range end %q", hi)
				}
			} else {
				parsed, err := strconv.Atoi(part)
				if err != nil {
					return cronValueSet{}, fmt.Errorf("invalid value %q", part)
				}
				start, end = parsed, parsed
			}
		}
		if start < spec.min || end > spec.max || start > end {
			return cronValueSet{}, fmt.Errorf("value out of range %d-%d", spec.min, spec.max)
		}
		for value := start; value <= end; value += step {
			set.values[value] = struct{}{}
		}
		// Sunday can be represented as 0 or 7 in cron; store both for matching.
		if fieldIndex == 4 {
			if _, ok := set.values[0]; ok {
				set.values[7] = struct{}{}
			}
		}
	}
	return set, nil
}
