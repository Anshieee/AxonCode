package agent

import "context"

// ChildSupervisor gives the application a cancellation scope for each real
// invocation. Plan IDs alone are not unique across nested workflows or turns.
type ChildSupervisor interface {
	StartChild(parent context.Context, node, model string) (context.Context, func(error))
}
type childScope struct{}

func WithChildSupervisor(ctx context.Context, supervisor ChildSupervisor) context.Context {
	return context.WithValue(ctx, childScope{}, supervisor)
}

func runSubAgent(ctx context.Context, in subAgentInput) (result subAgentResult) {
	if owner, ok := ctx.Value(childScope{}).(ChildSupervisor); ok {
		child, finish := owner.StartChild(ctx, in.NodeID, in.Entry.Model)
		defer func() { finish(result.Err) }()
		ctx = child
	}
	return executeSubAgent(ctx, in)
}
