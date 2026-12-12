package games

import "context"

type containerUserKey struct{}

func WithContainerUser(ctx context.Context, user string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, containerUserKey{}, user)
}

func ContainerUserFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	user, _ := ctx.Value(containerUserKey{}).(string)
	return user
}
