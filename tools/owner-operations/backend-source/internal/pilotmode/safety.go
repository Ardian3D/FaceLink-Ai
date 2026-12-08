package pilotmode

import "context"

type safetyContextKey struct{}

func SafetyContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, safetyContextKey{}, true)
}
func IsSafety(ctx context.Context) bool { return ctx.Value(safetyContextKey{}) == true }
