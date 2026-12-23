package resilience

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"golang.org/x/time/rate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const secondsPerMinute = 60.0

// limiterKeySeparator joins a client address and, for an organization-scoped
// class, the organization into one budget key.
const limiterKeySeparator = "|"

// errFmtRateLimitClassNotConfigured reports a policy class with no budget in the configuration.
const errFmtRateLimitClassNotConfigured = "gateway.rate_limit.classes.%s is not configured but %s uses it"

// ClientAddressResolver names the client a request's budget is kept under.
type ClientAddressResolver interface {
	ClientAddress(ctx context.Context) string
}

// MethodRateLimiter limits each sensitive RPC per client, by the budget of the
// RPC's limit class.
type MethodRateLimiter struct {
	buckets   map[string]*clientBuckets // per class, so a flood of one class cannot evict another's budgets
	classOf   map[string]string
	orgScoped map[string]bool // classes whose budget is also kept per organization
	budgets   map[string]config.GatewayRateLimitClass
	clients   ClientAddressResolver
	stopCh    chan struct{}
	closeOnce sync.Once
}

// NewMethodRateLimiter limits every method of classOf (full method name to
// limit class) by its class budget in cfg; a class without a budget is a
// configuration error. A class in orgScoped keeps one budget per client and
// requested organization, so callers that share one address, such as a
// platform service in front of the gateway, do not share one budget.
func NewMethodRateLimiter(cfg config.GatewayRateLimitConfig, classOf map[string]string, orgScoped map[string]bool, clients ClientAddressResolver) (*MethodRateLimiter, error) {
	for method, class := range classOf {
		if _, ok := cfg.Classes[class]; !ok {
			return nil, fmt.Errorf(errFmtRateLimitClassNotConfigured, class, method)
		}
	}
	buckets := make(map[string]*clientBuckets, len(cfg.Classes))
	for class := range cfg.Classes {
		buckets[class] = newClientBuckets(cfg.MaxClients)
	}
	rl := &MethodRateLimiter{
		buckets:   buckets,
		classOf:   classOf,
		orgScoped: orgScoped,
		budgets:   cfg.Classes,
		clients:   clients,
		stopCh:    make(chan struct{}),
	}
	go rl.cleanup(cfg.CleanupInterval)
	return rl, nil
}

// StreamInterceptor returns a gRPC stream interceptor that rate-limits the
// methods of the policy.
func (rl *MethodRateLimiter) StreamInterceptor() grpc.StreamServerInterceptor {
	return func(srv interface{}, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		class, limited := rl.classOf[info.FullMethod]
		if !limited {
			return handler(srv, ss)
		}
		if !rl.limiter(class, rl.budgetKey(ss.Context(), class)).Allow() {
			return status.Error(codes.ResourceExhausted,
				grpcerrors.ResolveErrorMessage(grpcerrors.ErrTokenRateLimitExceeded))
		}
		return handler(srv, ss)
	}
}

// Close stops the background cleanup goroutine. Safe to call multiple times.
func (rl *MethodRateLimiter) Close() {
	rl.closeOnce.Do(func() {
		close(rl.stopCh)
	})
}

// budgetKey names the budget a request of class is counted against. The
// organization comes from the request before authorization; a caller naming
// an organization it does not belong to is refused after the limiter, so a
// made-up organization only spends a budget, it never mints a certificate.
func (rl *MethodRateLimiter) budgetKey(ctx context.Context, class string) string {
	key := rl.clients.ClientAddress(ctx)
	if !rl.orgScoped[class] {
		return key
	}
	return key + limiterKeySeparator + requestedOrganization(ctx)
}

func requestedOrganization(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	if values := md.Get(grpcerrors.MetadataKeyOrganizationID); len(values) > 0 {
		return values[0]
	}
	return ""
}

func (rl *MethodRateLimiter) limiter(class, key string) *rate.Limiter {
	budget := rl.budgets[class]
	return rl.buckets[class].get(key, func() *rate.Limiter {
		return rate.NewLimiter(rate.Limit(float64(budget.RequestsPerMin)/secondsPerMinute), budget.Burst)
	})
}

func (rl *MethodRateLimiter) cleanup(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-rl.stopCh:
			return
		case <-ticker.C:
			for _, buckets := range rl.buckets {
				buckets.dropIdle()
			}
		}
	}
}
