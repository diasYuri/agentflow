package goal

import "encoding/json"

// defaultMarshalJSON is the production JSON encoder used by
// marshalJSON. It is exposed as a package-level var so tests
// can substitute a deterministic encoder (e.g. a sorter for
// map keys) without depending on a particular call order.
func defaultMarshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
