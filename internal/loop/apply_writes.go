package loop

import (
	"encoding/json"
	"fmt"
)

var allowedApplyWriteKeys = map[string]struct{}{
	"discoveries":   {},
	"plan_changes":  {},
	"spawned_tasks": {},
	"stop":          {},
}

func validateWritesKeys(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var writes map[string]json.RawMessage
	if err := json.Unmarshal(raw, &writes); err != nil {
		return fmt.Errorf("loop apply: parse writes: %w", err)
	}
	for key := range writes {
		if _, ok := allowedApplyWriteKeys[key]; !ok {
			return fmt.Errorf("loop apply: unknown writes key %q", key)
		}
	}
	return nil
}
