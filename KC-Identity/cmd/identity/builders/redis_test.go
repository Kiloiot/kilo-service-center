package builders

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	pkgconfig "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	authadapters "github.com/Kiloiot/kilo-service-center/KC-Identity/internal/adapters/auth"
)

func TestRedisRequired_ByRedisSettingOrExternalSignIn(t *testing.T) {
	tests := []struct {
		name   string
		redis  bool
		oidc   bool
		oauth2 bool
		want   bool
	}{
		{name: "nothing on", want: false},
		{name: "redis turned on without SSO", redis: true, want: true},
		{name: "oidc", oidc: true, want: true},
		{name: "oauth2", oauth2: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &pkgconfig.Config{}
			cfg.Redis.Enabled = tt.redis
			cfg.Auth.OIDC.Enabled = tt.oidc
			cfg.Auth.OAuth2.Enabled = tt.oauth2
			assert.Equal(t, tt.want, redisRequired(cfg))
		})
	}
}

func TestNewLoginFailureStore_MemoryWithoutRedis(t *testing.T) {
	store := newLoginFailureStore(nil, pkgconfig.LoginLockoutConfig{Window: time.Minute, KnownClientTTL: time.Hour})
	assert.IsType(t, &authadapters.MemoryLoginFailureStore{}, store)
}
