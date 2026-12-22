package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Rate-limit fixture values for the loader validation tests.
const (
	invalidZeroLimit    = 0
	testRequestsPerMin  = 5
	testBurst           = 3
	testLockoutWindow   = 15 * time.Minute
	testCleanupInterval = 10 * time.Minute
)

// testConfigWithoutGRPCWeb sets a gRPC port and nothing about gRPC-web.
const testConfigWithoutGRPCWeb = `
grpc:
  port: 9090
`

func writeTestConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return path
}

func TestLoadGateway_EnablesGRPCWebWhenTheKeyIsAbsent(t *testing.T) {
	cfg, err := LoadGateway(writeTestConfig(t, testConfigWithoutGRPCWeb))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.GRPC.Web.Enabled {
		t.Error("the gateway is the browser ingress: a config without grpc.web.enabled must still serve gRPC-web")
	}
}

func TestLoadCore_KeepsGRPCWebOffWhenTheKeyIsAbsent(t *testing.T) {
	cfg, err := Load(writeTestConfig(t, testConfigWithoutGRPCWeb))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.GRPC.Web.Enabled {
		t.Error("KC-Core leaves gRPC-web to the gateway by default")
	}
}

func TestLoad_RegistryProviderTokenFromEnv(t *testing.T) {
	// Write a minimal config YAML with token: "" (mirrors production config.yaml)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := `
registry_provider:
  enabled: true
  api_url: "https://api.github.com"
  token: ""
`
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	const testToken = "ghp_test1234567890"

	t.Setenv("KILOCENTER_REGISTRY_PROVIDER_TOKEN", testToken)

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.RegistryProvider.Token != testToken {
		t.Errorf("RegistryProvider.Token = %q, want %q", cfg.RegistryProvider.Token, testToken)
	}
}

func TestLoad_RegistryProviderTokenFromEnv_NoYAMLKey(t *testing.T) {
	// Config YAML with no token key at all — env var should still work via BindEnv
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := `
registry_provider:
  enabled: true
  api_url: "https://api.github.com"
`
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	const testToken = "ghp_nokey_test9876"

	t.Setenv("KILOCENTER_REGISTRY_PROVIDER_TOKEN", testToken)

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.RegistryProvider.Token != testToken {
		t.Errorf("RegistryProvider.Token = %q, want %q", cfg.RegistryProvider.Token, testToken)
	}
}

func TestLoad_RegistryProviderTokenEmpty_WhenNoEnv(t *testing.T) {
	// No env var set — token should remain empty
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := `
registry_provider:
  enabled: true
  api_url: "https://api.github.com"
  token: ""
`
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	// Ensure env var is not set
	t.Setenv("KILOCENTER_REGISTRY_PROVIDER_TOKEN", "")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.RegistryProvider.Token != "" {
		t.Errorf("RegistryProvider.Token = %q, want empty", cfg.RegistryProvider.Token)
	}
}

// writeSCEUIConfig writes a minimal config file, optionally including a protocol.sc_eui value.
func writeSCEUIConfig(t *testing.T, scEUIYAML string) string {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := "general:\n  server_name: \"test\"\n"
	if scEUIYAML != "" {
		yaml += "protocol:\n  sc_eui: \"" + scEUIYAML + "\"\n"
	}
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return cfgPath
}

// clearSCEUIEnv unsets both Service Center EUI environment variables for the test.
func clearSCEUIEnv(t *testing.T) {
	t.Helper()
	t.Setenv(EnvProtocolSCEUI, "")
	t.Setenv(EnvLegacyServiceCenterEUI, "")
}

func TestLoad_SCEUIDefault(t *testing.T) {
	clearSCEUIEnv(t)
	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Protocol.SCEUI != DefaultProtocolSCEUI {
		t.Errorf("SCEUI = %q, want %q", cfg.Protocol.SCEUI, DefaultProtocolSCEUI)
	}
	if cfg.Protocol.SCEUIValue != 0x4B43000000000001 {
		t.Errorf("SCEUIValue = %#016x, want 0x4B43000000000001", cfg.Protocol.SCEUIValue)
	}
	if cfg.Protocol.SCEUILegacyEnvUsed {
		t.Error("SCEUILegacyEnvUsed = true, want false for default")
	}
}

func TestLoad_RoamingAndDeliveryDefaults(t *testing.T) {
	clearSCEUIEnv(t)
	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	roaming := cfg.Protocol.Roaming
	if roaming.CacheEnabled != DefaultProtocolRoamingCacheEnabled || roaming.CacheTTL != DefaultProtocolRoamingCacheTTL ||
		roaming.CacheMaxSize != DefaultProtocolRoamingCacheMaxSize || roaming.EnableAuditTrail != DefaultProtocolRoamingEnableAuditTrail {
		t.Errorf("protocol.roaming = %+v, want the documented defaults", roaming)
	}
	if cfg.Protocol.Delivery.MaxBackoff != DefaultProtocolDeliveryMaxBackoff {
		t.Errorf("protocol.delivery.max_backoff = %v, want %v", cfg.Protocol.Delivery.MaxBackoff, DefaultProtocolDeliveryMaxBackoff)
	}
	if cfg.Protocol.Delivery.ReceptionWindow != DefaultProtocolDeliveryReceptionWindow {
		t.Errorf("protocol.delivery.reception_window = %v, want %v", cfg.Protocol.Delivery.ReceptionWindow, DefaultProtocolDeliveryReceptionWindow)
	}
	if cfg.Protocol.DownlinkExpiry.Lifetime != DefaultProtocolDownlinkLifetime ||
		cfg.Protocol.DownlinkExpiry.SweepInterval != DefaultProtocolDownlinkExpirySweepInterval ||
		cfg.Protocol.DownlinkExpiry.BatchSize != DefaultProtocolDownlinkExpiryBatchSize ||
		!slices.Equal(cfg.Protocol.DownlinkExpiry.RevokeNotHeldCodes, DefaultProtocolDownlinkRevokeNotHeldCodes) {
		t.Errorf("protocol.downlink_expiry = %+v, want the documented defaults", cfg.Protocol.DownlinkExpiry)
	}
	if cfg.Protocol.SCACIResumeMaxPendingOperations != DefaultProtocolSCACIResumeMaxPendingOperations {
		t.Errorf("protocol.scaci_resume_max_pending_operations = %d, want %d",
			cfg.Protocol.SCACIResumeMaxPendingOperations, DefaultProtocolSCACIResumeMaxPendingOperations)
	}
}

// TestLoad_RevokeNotHeldCodesFromEnvironment: an operator names the codes of
// its stations as a comma-separated environment variable.
func TestLoad_RevokeNotHeldCodesFromEnvironment(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv("KILOCENTER_PROTOCOL_DOWNLINK_EXPIRY_REVOKE_NOT_HELD_CODES", "2,3")
	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if want := []int{2, 3}; !slices.Equal(cfg.Protocol.DownlinkExpiry.RevokeNotHeldCodes, want) {
		t.Errorf("revoke_not_held_codes = %v, want %v", cfg.Protocol.DownlinkExpiry.RevokeNotHeldCodes, want)
	}
}

func TestLoad_SCEUIFromFile(t *testing.T) {
	clearSCEUIEnv(t)
	cfg, err := Load(writeSCEUIConfig(t, "CA-FE-CA-FE-CA-FE-CA-FE"))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Protocol.SCEUIValue != 0xCAFECAFECAFECAFE {
		t.Errorf("SCEUIValue = %#016x, want 0xCAFECAFECAFECAFE", cfg.Protocol.SCEUIValue)
	}
	if cfg.Protocol.SCEUI != "CAFECAFECAFECAFE" {
		t.Errorf("SCEUI = %q, want canonical %q", cfg.Protocol.SCEUI, "CAFECAFECAFECAFE")
	}
}

func TestLoad_SCEUIModernEnvWinsOverFile(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvProtocolSCEUI, "0102030405060708")
	cfg, err := Load(writeSCEUIConfig(t, "CAFECAFECAFECAFE"))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Protocol.SCEUIValue != 0x0102030405060708 {
		t.Errorf("SCEUIValue = %#016x, want 0x0102030405060708", cfg.Protocol.SCEUIValue)
	}
}

func TestLoad_SCEUILegacyEnvDecimal(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvLegacyServiceCenterEUI, "1234567890")
	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Protocol.SCEUIValue != 1234567890 {
		t.Errorf("SCEUIValue = %d, want 1234567890", cfg.Protocol.SCEUIValue)
	}
	if cfg.Protocol.SCEUI != "00000000499602D2" {
		t.Errorf("SCEUI = %q, want canonical %q", cfg.Protocol.SCEUI, "00000000499602D2")
	}
	if !cfg.Protocol.SCEUILegacyEnvUsed {
		t.Error("SCEUILegacyEnvUsed = false, want true")
	}
}

func TestLoad_SCEUILegacyEnvHexHighBit(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvLegacyServiceCenterEUI, "0xCAFECAFECAFECAFE")
	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Protocol.SCEUIValue != 0xCAFECAFECAFECAFE {
		t.Errorf("SCEUIValue = %#016x, want 0xCAFECAFECAFECAFE", cfg.Protocol.SCEUIValue)
	}
	if !cfg.Protocol.SCEUILegacyEnvUsed {
		t.Error("SCEUILegacyEnvUsed = false, want true")
	}
}

func TestLoad_SCEUIMalformedModernEnvFails(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvProtocolSCEUI, "not-an-eui")
	t.Setenv(EnvLegacyServiceCenterEUI, "0x4B43000000000001")
	if _, err := Load(writeSCEUIConfig(t, "CAFECAFECAFECAFE")); err == nil {
		t.Fatal("expected load failure for malformed modern env value, got nil")
	}
}

func TestLoad_SCEUIMalformedFileFails(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvLegacyServiceCenterEUI, "0x4B43000000000001")
	if _, err := Load(writeSCEUIConfig(t, "ZZZZ")); err == nil {
		t.Fatal("expected load failure for malformed file value, got nil")
	}
}

func TestLoad_SCEUIMalformedLegacyFails(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvLegacyServiceCenterEUI, "banana")
	if _, err := Load(writeSCEUIConfig(t, "")); err == nil {
		t.Fatal("expected load failure for malformed legacy env value, got nil")
	}
}

func TestLoad_SCEUILegacyIgnoredWhenModernEnvSet(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvProtocolSCEUI, "CAFECAFECAFECAFE")
	t.Setenv(EnvLegacyServiceCenterEUI, "banana")
	cfg, err := Load(writeSCEUIConfig(t, ""))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Protocol.SCEUIValue != 0xCAFECAFECAFECAFE {
		t.Errorf("SCEUIValue = %#016x, want 0xCAFECAFECAFECAFE", cfg.Protocol.SCEUIValue)
	}
	if cfg.Protocol.SCEUILegacyEnvUsed {
		t.Error("SCEUILegacyEnvUsed = true, want false when modern env supplies the value")
	}
}

func TestLoad_SCEUILegacyIgnoredWhenFileSet(t *testing.T) {
	clearSCEUIEnv(t)
	t.Setenv(EnvLegacyServiceCenterEUI, "1234567890")
	cfg, err := Load(writeSCEUIConfig(t, "0102030405060708"))
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.Protocol.SCEUIValue != 0x0102030405060708 {
		t.Errorf("SCEUIValue = %#016x, want 0x0102030405060708", cfg.Protocol.SCEUIValue)
	}
	if cfg.Protocol.SCEUILegacyEnvUsed {
		t.Error("SCEUILegacyEnvUsed = true, want false when file supplies the value")
	}
}

func TestInternalTrustStartupFailsWithGRPCWeb(t *testing.T) {
	cfg := &Config{
		General: GeneralConfig{ServerName: "test", TenantID: DefaultGeneralTenantID},
		Storage: StorageConfig{Type: "postgres", Host: "localhost", Port: DefaultStoragePort},
		GRPC: GRPCConfig{
			InternalTrustEnabled: flagEnabled,
			Web:                  GRPCWebConfig{Enabled: flagEnabled},
		},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation error for internal_trust_enabled + web.enabled")
	}
	if !strings.Contains(err.Error(), "internal_trust") {
		t.Errorf("expected error about internal trust conflict, got: %v", err)
	}
}

// validBaseConfig returns a minimal Config that passes general and storage validation.
func validBaseConfig() *Config {
	return &Config{
		General:      GeneralConfig{ServerName: "test", TenantID: DefaultGeneralTenantID},
		Storage:      StorageConfig{Type: "postgres", Host: "localhost", Port: DefaultStoragePort},
		Certificates: defaultCertificateConfig(),
		Auth:         AuthConfig{LoginLockout: validLoginLockout()},
	}
}

// testConfigLocalLoginWithoutRegistration turns local login on for the
// identity service on loopback and says nothing about self-registration.
const testConfigLocalLoginWithoutRegistration = `
grpc:
  host: 127.0.0.1
auth:
  enabled: true
  local_login_enabled: true
  hmac_secret: this-is-a-secret-that-is-at-least-32-bytes-long!
`

func TestLoadIdentity_KeepsSelfRegistrationOffWhenTheKeyIsAbsent(t *testing.T) {
	t.Setenv("KILOCENTER_AUTH_REGISTRATION_ENABLED", "")

	cfg, err := LoadIdentity(writeTestConfig(t, testConfigLocalLoginWithoutRegistration))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !cfg.Auth.LocalLoginEnabled {
		t.Fatal("fixture must enable local login, or the registration default is not what is under test")
	}
	if cfg.Auth.RegistrationEnabled {
		t.Error("self-registration must stay off unless auth.registration_enabled is set")
	}
}

func TestValidate_RegistrationRequiresLocalLogin(t *testing.T) {
	cfg := validBaseConfig()
	cfg.Auth.RegistrationEnabled = flagEnabled
	cfg.Auth.LocalLoginEnabled = flagDisabled

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation error when registration_enabled=true without local_login_enabled")
	}
	if !strings.Contains(err.Error(), "registration_enabled requires local_login_enabled") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidate_RegistrationWithLocalLoginPasses(t *testing.T) {
	cfg := validBaseConfig()
	cfg.Auth.Enabled = flagEnabled
	cfg.Auth.RegistrationEnabled = flagEnabled
	cfg.Auth.LocalLoginEnabled = flagEnabled
	cfg.Auth.HMACSecret = "this-is-a-secret-that-is-at-least-32-bytes-long!"

	err := cfg.Validate()
	if err != nil {
		t.Fatalf("expected no error for valid registration config, got: %v", err)
	}
}

func rateLimitConfig(class GatewayRateLimitClass) GatewayRateLimitConfig {
	return GatewayRateLimitConfig{
		Enabled:         flagEnabled,
		CleanupInterval: testCleanupInterval,
		MaxClients:      DefaultGatewayRateLimitMaxClients,
		Classes:         map[string]GatewayRateLimitClass{RateLimitClassCredential: class},
	}
}

func TestValidate_RateLimitRequestsPerMinPositive(t *testing.T) {
	cfg := validBaseConfig()
	cfg.Gateway.RateLimit = rateLimitConfig(GatewayRateLimitClass{RequestsPerMin: invalidZeroLimit, Burst: testBurst})

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation error for requests_per_min=0")
	}
	if !strings.Contains(err.Error(), "classes.credential.requests_per_min must be positive") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidate_RateLimitBurstPositive(t *testing.T) {
	cfg := validBaseConfig()
	cfg.Gateway.RateLimit = rateLimitConfig(GatewayRateLimitClass{RequestsPerMin: testRequestsPerMin, Burst: invalidZeroLimit})

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation error for burst=0")
	}
	if !strings.Contains(err.Error(), "classes.credential.burst must be positive") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidate_RateLimitCleanupIntervalPositive(t *testing.T) {
	cfg := validBaseConfig()
	cfg.Gateway.RateLimit = rateLimitConfig(GatewayRateLimitClass{RequestsPerMin: testRequestsPerMin, Burst: testBurst})
	cfg.Gateway.RateLimit.CleanupInterval = invalidZeroLimit

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected validation error for cleanup_interval=0")
	}
	if !strings.Contains(err.Error(), "cleanup_interval must be positive") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestLoadGateway_DefaultsBudgetEveryRateLimitClass(t *testing.T) {
	cfg, err := LoadGateway("")
	if err != nil {
		t.Fatalf("load gateway defaults: %v", err)
	}
	want := map[string]GatewayRateLimitClass{
		RateLimitClassRegistration: {RequestsPerMin: DefaultGatewayRateLimitRegistrationRequestsPerMin, Burst: DefaultGatewayRateLimitRegistrationBurst},
		RateLimitClassCredential:   {RequestsPerMin: DefaultGatewayRateLimitCredentialRequestsPerMin, Burst: DefaultGatewayRateLimitCredentialBurst},
		RateLimitClassRefresh:      {RequestsPerMin: DefaultGatewayRateLimitRefreshRequestsPerMin, Burst: DefaultGatewayRateLimitRefreshBurst},
		RateLimitClassCertificate:  {RequestsPerMin: DefaultGatewayRateLimitCertificateRequestsPerMin, Burst: DefaultGatewayRateLimitCertificateBurst},
	}
	for class, budget := range want {
		if got := cfg.Gateway.RateLimit.Classes[class]; got != budget {
			t.Errorf("class %s: got %+v, want %+v", class, got, budget)
		}
	}
	if cfg.Gateway.RateLimit.MaxClients != DefaultGatewayRateLimitMaxClients {
		t.Errorf("max_clients: got %d, want %d", cfg.Gateway.RateLimit.MaxClients, DefaultGatewayRateLimitMaxClients)
	}
	if len(cfg.Gateway.RateLimit.TrustedProxies) != 0 {
		t.Errorf("no proxy is trusted by default, got %v", cfg.Gateway.RateLimit.TrustedProxies)
	}
	if len(cfg.Gateway.RateLimit.CloudflareProxies) != 0 {
		t.Errorf("no Cloudflare range by default, got %v", cfg.Gateway.RateLimit.CloudflareProxies)
	}
}

func TestValidate_RateLimitMaxClientsPositive(t *testing.T) {
	cfg := validBaseConfig()
	cfg.Gateway.RateLimit = rateLimitConfig(GatewayRateLimitClass{RequestsPerMin: testRequestsPerMin, Burst: testBurst})
	cfg.Gateway.RateLimit.MaxClients = invalidZeroLimit

	err := cfg.Validate()
	if err == nil || err.Error() != ErrRateLimitMaxClientsPositive {
		t.Fatalf("expected %q, got %v", ErrRateLimitMaxClientsPositive, err)
	}
}

// testConfigWithEarlierClasses budgets the classes a deployment configured
// before the certificate class existed.
const testConfigWithEarlierClasses = `
gateway:
  rate_limit:
    classes:
      registration: {requests_per_min: 5, burst: 3}
      credential: {requests_per_min: 20, burst: 10}
      refresh: {requests_per_min: 300, burst: 60}
`

// A deployment that lists its classes keeps the default budget of a class
// it does not list, so the gateway still starts after a class is added.
func TestLoadGateway_DefaultsAClassTheConfigDoesNotList(t *testing.T) {
	cfg, err := LoadGateway(writeTestConfig(t, testConfigWithEarlierClasses))
	if err != nil {
		t.Fatalf("load gateway config: %v", err)
	}
	want := GatewayRateLimitClass{RequestsPerMin: DefaultGatewayRateLimitCertificateRequestsPerMin, Burst: DefaultGatewayRateLimitCertificateBurst}
	if got := cfg.Gateway.RateLimit.Classes[RateLimitClassCertificate]; got != want {
		t.Errorf("certificate class: got %+v, want %+v", got, want)
	}
}

func TestLoadGateway_ReadsTrustedProxiesFromTheEnvironment(t *testing.T) {
	t.Setenv("KILOCENTER_GATEWAY_RATE_LIMIT_TRUSTED_PROXIES", "172.29.240.10/32,10.0.0.0/8")

	cfg, err := LoadGateway("")
	if err != nil {
		t.Fatalf("load gateway: %v", err)
	}

	want := []string{"172.29.240.10/32", "10.0.0.0/8"}
	if got := cfg.Gateway.RateLimit.TrustedProxies; !reflect.DeepEqual(got, want) {
		t.Errorf("trusted proxies: got %v, want %v", got, want)
	}
}

func TestLoadGateway_ReadsCloudflareProxiesFromTheEnvironment(t *testing.T) {
	t.Setenv("KILOCENTER_GATEWAY_RATE_LIMIT_CLOUDFLARE_PROXIES", "104.16.0.0/13,2a06:98c0::/29")

	cfg, err := LoadGateway("")
	if err != nil {
		t.Fatalf("load gateway: %v", err)
	}

	want := []string{"104.16.0.0/13", "2a06:98c0::/29"}
	if got := cfg.Gateway.RateLimit.CloudflareProxies; !reflect.DeepEqual(got, want) {
		t.Errorf("Cloudflare proxies: got %v, want %v", got, want)
	}
}

func validLoginLockout() LoginLockoutConfig {
	return LoginLockoutConfig{
		MaxFailures:        DefaultAuthLoginLockoutMaxFailures,
		AccountMaxFailures: DefaultAuthLoginLockoutAccountMaxFailures,
		Window:             testLockoutWindow,
		KnownClientTTL:     testLockoutWindow,
	}
}

func TestValidate_LocalLoginRequiresALoginLockout(t *testing.T) {
	with := func(change func(*LoginLockoutConfig)) LoginLockoutConfig {
		lockout := validLoginLockout()
		change(&lockout)
		return lockout
	}
	for name, lockout := range map[string]LoginLockoutConfig{
		"max_failures":         with(func(l *LoginLockoutConfig) { l.MaxFailures = invalidZeroLimit }),
		"account_max_failures": with(func(l *LoginLockoutConfig) { l.AccountMaxFailures = l.MaxFailures - 1 }),
		"window":               with(func(l *LoginLockoutConfig) { l.Window = invalidZeroLimit }),
		"known_client_ttl":     with(func(l *LoginLockoutConfig) { l.KnownClientTTL = invalidZeroLimit }),
	} {
		t.Run(name, func(t *testing.T) {
			cfg := validBaseConfig()
			cfg.Auth.Enabled = flagEnabled
			cfg.Auth.LocalLoginEnabled = flagEnabled
			cfg.Auth.HMACSecret = "this-is-a-secret-that-is-at-least-32-bytes-long!"
			cfg.Auth.LoginLockout = lockout

			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), "auth.login_lockout."+name) {
				t.Fatalf("expected a login_lockout.%s error, got %v", name, err)
			}
		})
	}
}

func TestValidate_RateLimitDisabledSkipsValidation(t *testing.T) {
	cfg := validBaseConfig()
	cfg.Gateway.RateLimit.Enabled = flagDisabled

	err := cfg.Validate()
	if err != nil {
		t.Fatalf("expected no error when rate limiting disabled, got: %v", err)
	}
}

func TestLoad_RegistryProviderBlueprintPathDefaultsEmpty(t *testing.T) {
	// Manufacturer directories sit at the registry root, so no path prefix is added.
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := `
registry_provider:
  enabled: true
`
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	t.Setenv("KILOCENTER_REGISTRY_PROVIDER_BLUEPRINT_PATH", "")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.RegistryProvider.BlueprintPath != "" {
		t.Errorf("RegistryProvider.BlueprintPath = %q, want empty", cfg.RegistryProvider.BlueprintPath)
	}
}

func TestLoad_RegistryProviderBlueprintPathFromEnv(t *testing.T) {
	// A registry that nests blueprints under a prefix is supported without a rebuild.
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml := `
registry_provider:
  enabled: true
  blueprint_path: ""
`
	if err := os.WriteFile(cfgPath, []byte(yaml), 0644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	const wantPath = "blueprints/"

	t.Setenv("KILOCENTER_REGISTRY_PROVIDER_BLUEPRINT_PATH", wantPath)

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.RegistryProvider.BlueprintPath != wantPath {
		t.Errorf("RegistryProvider.BlueprintPath = %q, want %q", cfg.RegistryProvider.BlueprintPath, wantPath)
	}
}

func TestLoad_DeniedCertFingerprintsFromEnvWithoutAYAMLKey(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("protocol:\n  bsci_port: 5000\n"), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	const first = "aa00000000000000000000000000000000000000000000000000000000000000"
	const second = "bb00000000000000000000000000000000000000000000000000000000000000"
	t.Setenv("KILOCENTER_PROTOCOL_BSCI_TLS_DENIED_CERT_FINGERPRINTS", first+","+second)
	t.Setenv("KILOCENTER_PROTOCOL_SCACI_TLS_DENIED_CERT_FINGERPRINTS", first)

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if got := cfg.Protocol.BSCITLS.DeniedCertFingerprints; len(got) != 2 || got[0] != first || got[1] != second {
		t.Errorf("BSCI denied fingerprints = %v, want [%s %s]", got, first, second)
	}
	if got := cfg.Protocol.SCACITLS.DeniedCertFingerprints; len(got) != 1 || got[0] != first {
		t.Errorf("SCACI denied fingerprints = %v, want [%s]", got, first)
	}
}
