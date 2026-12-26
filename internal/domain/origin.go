package domain

import "context"

type originKey struct{}

// OriginWebPage is the origin of what is done on the web page.
const OriginWebPage = "Web page"

// WithOrigin names the machinery that runs an action by itself: a schedule, a pipeline or a
// rule. The outermost name wins, because that is what the user recognizes.
func WithOrigin(ctx context.Context, name string) context.Context {
	if Origin(ctx) != "" {
		return ctx
	}
	return context.WithValue(ctx, originKey{}, name)
}

// Origin is empty for an action that somebody ran directly.
func Origin(ctx context.Context) string {
	name, _ := ctx.Value(originKey{}).(string)
	return name
}
