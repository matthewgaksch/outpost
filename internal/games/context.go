package games

import "context"

type containerUserKey struct{}
type proxyContextKey struct{}
type backendProxyContextKey struct{}

// ProxyRouteTarget describes one route configured on a Velocity proxy.
type ProxyRouteTarget struct {
	Name            string
	BackendServerID string
	Address         string
	Domains         []string
	IsDefault       bool
}

// ProxyContext provides cross-server routing and secret info to the Velocity driver.
type ProxyContext struct {
	Secret string
	// NetworkName and ExtraNetworks are the per-backend networks the proxy
	// joins: one private network for each linked Outpost backend.
	NetworkName   string
	ExtraNetworks []string
	Routes        []ProxyRouteTarget
}

// ProxyBackendNetworkName names the private Docker network shared by exactly
// one Velocity proxy and one of its backends. Backends never share a network
// with each other, so one compromised backend cannot reach another backend
// with the shared forwarding secret.
func ProxyBackendNetworkName(proxyShortID, backendShortID string) string {
	return "outpost-proxy-" + proxyShortID + "-" + backendShortID
}

// LegacyProxyNetworkName is the single shared network used before backends
// were isolated; it is removed when the proxy next starts.
func LegacyProxyNetworkName(proxyShortID string) string {
	return "outpost-proxy-" + proxyShortID
}

// BackendProxyContext provides parent Velocity proxy info to a linked Minecraft Java backend.
type BackendProxyContext struct {
	ProxyID      string
	ProxyShortID string
	ProxySecret  string
	NetworkName  string
	HasGeyser    bool
	ProxyDataDir string
}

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

func WithProxyContext(ctx context.Context, pc ProxyContext) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, proxyContextKey{}, pc)
}

func ProxyContextFrom(ctx context.Context) *ProxyContext {
	if ctx == nil {
		return nil
	}
	pc, ok := ctx.Value(proxyContextKey{}).(ProxyContext)
	if !ok {
		return nil
	}
	return &pc
}

func WithBackendProxyContext(ctx context.Context, bpc BackendProxyContext) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, backendProxyContextKey{}, bpc)
}

func BackendProxyContextFrom(ctx context.Context) *BackendProxyContext {
	if ctx == nil {
		return nil
	}
	bpc, ok := ctx.Value(backendProxyContextKey{}).(BackendProxyContext)
	if !ok {
		return nil
	}
	return &bpc
}
