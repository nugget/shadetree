package account

import "context"

// principalKey is the context key for a request's Principal; being an
// unexported type, no other package can collide with it.
type principalKey struct{}

// NewContext returns a copy of ctx carrying p, the caller a request
// authenticated as, so the code that handles the request can act as them.
func NewContext(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the Principal that [NewContext] put in ctx, or false
// when ctx carries none.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}
