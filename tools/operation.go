package tools

import (
	"errors"
	"strings"
)

// Effect describes one invocation. An unclassified tool or operation is denied.
type Effect uint8

const (
	Unknown Effect = iota
	Query
	Modify
	AlwaysConfirm
)

func (t Tool) Effect(args map[string]any) (Effect, error) {
	if t.Operation != nil {
		return t.Operation(args)
	}
	if t.ReadOnly {
		return Query, nil
	}
	return Unknown, nil
}

// Mutation also covers opaque external calls registered by the MCP manager.
func Mutation(map[string]any) (Effect, error) { return Modify, nil }

func updateEffect(args map[string]any) (Effect, error) {
	raw, present := args["dry_run"]
	if !present {
		return Modify, nil
	}
	preview, ok := raw.(bool)
	if !ok {
		return Unknown, errors.New("dry_run 必须为布尔值")
	}
	if _, batch := args["edits"]; !batch {
		return Unknown, errors.New("dry_run 仅用于 edits")
	}
	if preview {
		return Query, nil
	}
	return Modify, nil
}

func graphEffect(args map[string]any) (Effect, error) {
	op, _ := args["op"].(string)
	switch strings.ToLower(strings.TrimSpace(op)) {
	case "symbols", "def", "refs", "callers", "callees", "implementers", "subtypes", "supertypes", "impact", "imports", "outline", "diagnostics", "projects":
		return Query, nil
	case "reindex":
		return Modify, nil
	}
	return Unknown, nil
}

func workflowEffect(args map[string]any) (Effect, error) {
	// The workflow handler decodes into a struct. Reject case aliases that
	// encoding/json could otherwise use to override the reviewed action.
	for key := range args {
		if key != "action" && strings.EqualFold(key, "action") {
			return Unknown, nil
		}
	}
	action, _ := args["action"].(string)
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "list":
		return Query, nil
	case "create":
		return Modify, nil
	case "run":
		return AlwaysConfirm, nil
	}
	return Unknown, nil
}
