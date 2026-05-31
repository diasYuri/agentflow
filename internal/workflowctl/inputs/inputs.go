// Package inputs provides shared utilities for parsing workflow inputs and
// variable overrides from CLI flags and JSON files.
package inputs

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Parse combines explicit --input flags with an optional --input-json file.
// Values from --input flags override keys from the JSON file.
func Parse(inputFlags []string, inputJSONPath string) (map[string]any, error) {
	result := map[string]any{}

	if inputJSONPath != "" {
		data, err := os.ReadFile(inputJSONPath)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, err
		}
	}

	parsedFlags, err := ParsePairs(inputFlags)
	if err != nil {
		return nil, err
	}
	for key, value := range parsedFlags {
		result[key] = value
	}

	return result, nil
}

// ParseVars parses --var flags into a map.
func ParseVars(varFlags []string) (map[string]any, error) {
	return ParsePairs(varFlags)
}

// ParsePairs parses a slice of "key=value" strings into a map.
// Each value is parsed through ParseScalar to infer booleans, integers,
// floats, and JSON values.
func ParsePairs(pairs []string) (map[string]any, error) {
	out := map[string]any{}
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("invalid key=value pair %q", pair)
		}
		out[key] = ParseScalar(value)
	}
	return out, nil
}

// ParseScalar attempts to parse a string value into a typed value.
// It tries boolean, integer, float, and JSON decoding in that order,
// falling back to the raw string.
func ParseScalar(value string) any {
	if value == "true" {
		return true
	}
	if value == "false" {
		return false
	}
	if i, err := strconv.Atoi(value); err == nil {
		return i
	}
	if f, err := strconv.ParseFloat(value, 64); err == nil {
		return f
	}
	var decoded any
	if err := json.Unmarshal([]byte(value), &decoded); err == nil {
		return decoded
	}
	return value
}
