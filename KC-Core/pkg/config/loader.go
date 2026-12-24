// Package config provides configuration types and loading for KiloCenter modules.
// This exported loader can be used by other modules.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Kiloiot/kilo-service-center/KC-DB/common/validation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/spf13/viper"
)

// keyGRPCWebEnabled is the configuration key whose default differs per binary.
const keyGRPCWebEnabled = "grpc.web.enabled"

// Load loads the KC-Core configuration from file and environment variables.
func Load(configPath string) (*Config, error) {
	return load(configPath, setDefaults, (*Config).validateCore)
}

// LoadIdentity loads the KC-Identity configuration: KC-Core's defaults and
// the rules of KC-Identity's internal listener.
func LoadIdentity(configPath string) (*Config, error) {
	return load(configPath, setDefaults, (*Config).validateIdentity)
}

// LoadGateway loads the KC-Gateway configuration. The gateway is the browser
// ingress, so gRPC-web defaults to on there while KC-Core leaves it off.
func LoadGateway(configPath string) (*Config, error) {
	return load(configPath, setGatewayDefaults, (*Config).validateGateway)
}

func setGatewayDefaults(v *viper.Viper) {
	setDefaults(v)
	v.SetDefault(keyGRPCWebEnabled, DefaultGatewayGRPCWebEnabled)
}

// load reads the file and environment over the defaults applyDefaults sets
// and checks the result with the binary's validate.
func load(configPath string, applyDefaults func(*viper.Viper), validate func(*Config) error) (*Config, error) {
	v := viper.New()

	// Set config name and paths
	if configPath != "" {
		v.SetConfigFile(configPath)
	} else {
		v.SetConfigName("config")
		v.SetConfigType("yaml")
		v.AddConfigPath(".")
		v.AddConfigPath("./config")
		v.AddConfigPath("/etc/kilocenter")
	}

	// Set environment variable prefix
	v.SetEnvPrefix("KILOCENTER")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if err := bindRegistryProviderEnv(v); err != nil {
		return nil, err
	}

	// Read config file
	if err := v.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf(ErrConfigReadFmt, err)
		}
		// Config file not found; use defaults and environment
	}

	// Set defaults
	applyDefaults(v)

	// Unmarshal config
	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf(ErrConfigUnmarshalFmt, err)
	}

	// Apply issuer/audience defaults ONLY for local auth (not JWKS)
	// When using external JWKS, issuer/audience come from the IdP config
	if cfg.Auth.Enabled && cfg.Auth.LocalLoginEnabled && cfg.Auth.JWKSEndpoint == "" {
		if cfg.Auth.Issuer == "" {
			cfg.Auth.Issuer = AuthDefaultIssuer
		}
		if cfg.Auth.Audience == "" {
			cfg.Auth.Audience = AuthDefaultAudience
		}
	}

	if err := resolveServiceCenterEUI(v, &cfg); err != nil {
		return nil, err
	}

	if err := validate(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// resolveServiceCenterEUI resolves the Service Center EUI at load time with precedence:
// KILOCENTER_PROTOCOL_SC_EUI env var > explicit protocol.sc_eui file value >
// legacy SERVICE_CENTER_EUI env var (base-0 decimal/0x syntax) > centralized default.
// A malformed value at the highest consulted level fails the load; lower-priority sources
// are never used as a silent fallback for a malformed higher-priority value.
func resolveServiceCenterEUI(v *viper.Viper, cfg *Config) error {
	setCanonical := func(value uint64, legacy bool) {
		cfg.Protocol.SCEUI = mioty.FormatEUI64(value)
		cfg.Protocol.SCEUIValue = value
		cfg.Protocol.SCEUILegacyEnvUsed = legacy
	}

	if raw, ok := os.LookupEnv(EnvProtocolSCEUI); ok && raw != "" {
		value, err := validation.ParseEUI(raw)
		if err != nil {
			return fmt.Errorf(ErrSCEUIInvalidFmt, EnvProtocolSCEUI, err)
		}
		setCanonical(value, false)
		return nil
	}

	if v.InConfig(ConfigKeyProtocolSCEUI) && cfg.Protocol.SCEUI != "" {
		value, err := validation.ParseEUI(cfg.Protocol.SCEUI)
		if err != nil {
			return fmt.Errorf(ErrSCEUIInvalidFmt, ConfigKeyProtocolSCEUI, err)
		}
		setCanonical(value, false)
		return nil
	}

	if raw, ok := os.LookupEnv(EnvLegacyServiceCenterEUI); ok && raw != "" {
		value, err := strconv.ParseUint(raw, 0, 64)
		if err != nil {
			return fmt.Errorf(ErrSCEUIInvalidFmt, EnvLegacyServiceCenterEUI, err)
		}
		setCanonical(value, true)
		return nil
	}

	value, err := validation.ParseEUI(DefaultProtocolSCEUI)
	if err != nil {
		return fmt.Errorf(ErrSCEUIInvalidFmt, ConfigKeyProtocolSCEUI, err)
	}
	setCanonical(value, false)
	return nil
}

// setDefaults sets ALL default configuration values.
// Contains all defaults from internal/config/config.go plus bootstrap defaults.
func setDefaults(v *viper.Viper) {
	// General defaults
	v.SetDefault("general.server_name", DefaultGeneralServerName)
	v.SetDefault("general.environment", DefaultGeneralEnvironment)
	v.SetDefault("general.log_level", DefaultGeneralLogLevel)
	v.SetDefault("general.log_format", DefaultGeneralLogFormat)
	v.SetDefault("general.health_check_port", DefaultGeneralHealthCheckPort)
	v.SetDefault("general.tenant_id", DefaultGeneralTenantID)
	v.SetDefault("general.edition", DefaultEdition)

	// Organization resolution defaults
	v.SetDefault("general.org_enforcement_enabled", DefaultGeneralOrgEnforcementEnabled)
	v.SetDefault("general.org_cache_ttl_minutes", DefaultGeneralOrgCacheTTLMinutes)
	v.SetDefault("general.org_cache_max_entries", DefaultGeneralOrgCacheMaxEntries)
	v.SetDefault("general.activity_window_hours", DefaultEndpointActivityWindowHours)
	v.SetDefault("general.station_limit_per_company", DefaultStationLimitPerCompany)

	// Protocol defaults - BSSCI
	v.SetDefault("protocol.bsci_host", DefaultProtocolBSCIHost)
	v.SetDefault("protocol.bsci_port", DefaultProtocolBSCIPort)
	v.SetDefault("protocol.bsci_tls.enabled", DefaultProtocolBSCITLSEnabled)
	v.SetDefault("protocol.bsci_tls.cert_file", DefaultProtocolBSCITLSCertFile)
	v.SetDefault("protocol.bsci_tls.key_file", DefaultProtocolBSCITLSKeyFile)
	v.SetDefault("protocol.bsci_tls.ca_file", DefaultProtocolBSCITLSCAFile)
	v.SetDefault("protocol.bsci_tls.min_version", DefaultProtocolBSCITLSMinVersion)
	v.SetDefault("protocol.bsci_tls.denied_cert_fingerprints", []string{})
	v.SetDefault("protocol.management_port", DefaultProtocolManagementPort)
	v.SetDefault("protocol.scaci_enabled", DefaultProtocolSCACIEnabled)
	v.SetDefault("protocol.scaci_port", DefaultProtocolSCACIPort)
	v.SetDefault("protocol.scaci_tls.min_version", DefaultProtocolSCACITLSMinVersion)
	v.SetDefault("protocol.scaci_tls.denied_cert_fingerprints", []string{})
	v.SetDefault("protocol.scaci_log_ping_operations", DefaultProtocolSCACILogPingOps)
	v.SetDefault("protocol.scaci_log_status_operations", DefaultProtocolSCACILogStatusOps)
	v.SetDefault("protocol.scaci_resume_max_pending_operations", DefaultProtocolSCACIResumeMaxPendingOperations)
	v.SetDefault("protocol.downlink_window.transport", DefaultProtocolDownlinkWindowTransport)
	v.SetDefault("protocol.downlink_window.lead", DefaultProtocolDownlinkWindowLead)
	v.SetDefault("protocol.downlink_window.max_clock_sample_age", DefaultProtocolDownlinkWindowMaxClockSampleAge)
	v.SetDefault("protocol.new_endpoint_rules", string(DefaultProtocolNewEndpointRules))
	v.SetDefault("protocol.permanent_network_key_scope", string(DefaultProtocolPermanentNetworkKeyScope))
	// Service Center Identity
	v.SetDefault("protocol.sc_vendor", DefaultProtocolSCVendor)
	v.SetDefault("protocol.sc_model", DefaultProtocolSCModel)
	v.SetDefault("protocol.ack_timeout", DefaultProtocolAckTimeout)
	v.SetDefault("protocol.connection_establishment_timeout", DefaultProtocolConnectionEstablishmentTimeout)
	v.SetDefault("protocol.socket_write_timeout", DefaultProtocolSocketWriteTimeout)
	v.SetDefault("protocol.max_pending_connections", DefaultProtocolMaxPendingConnections)
	v.SetDefault("protocol.traffic_limit.enforce", DefaultProtocolTrafficLimitEnforce)
	v.SetDefault("protocol.traffic_limit.uplink.per_second", DefaultProtocolTrafficLimitPerSecond)
	v.SetDefault("protocol.traffic_limit.uplink.burst", DefaultProtocolTrafficLimitBurst)
	v.SetDefault("protocol.traffic_limit.attach.per_second", DefaultProtocolTrafficLimitPerSecond)
	v.SetDefault("protocol.traffic_limit.attach.burst", DefaultProtocolTrafficLimitBurst)
	v.SetDefault("protocol.traffic_limit.report.per_second", DefaultProtocolTrafficLimitPerSecond)
	v.SetDefault("protocol.traffic_limit.report.burst", DefaultProtocolTrafficLimitBurst)
	v.SetDefault("protocol.tls_handshake_timeout", DefaultProtocolTLSHandshakeTimeout)
	v.SetDefault("protocol.max_pending_per_source", DefaultProtocolMaxPendingPerSource)
	v.SetDefault("protocol.proxy_trusted_proxies", []string{})
	v.SetDefault("protocol.status_request_interval", DefaultProtocolStatusRequestInterval)
	v.SetDefault("protocol.status_request_initial_delay", DefaultProtocolStatusRequestInitialDelay)
	v.SetDefault("protocol.dlrx_query_timeout", DefaultProtocolDLRXQueryTimeout)
	v.SetDefault("protocol.dlrx_cleanup_interval", DefaultProtocolDLRXCleanupInterval)
	v.SetDefault("protocol.duplicate_window", DefaultProtocolDuplicateWindow)
	v.SetDefault("protocol.bsci_certificate_poll_interval", DefaultProtocolCertificatePollInterval)
	v.SetDefault("protocol.delivery.poll_interval", DefaultProtocolDeliveryPollInterval)
	v.SetDefault("protocol.delivery.batch_size", DefaultProtocolDeliveryBatchSize)
	v.SetDefault("protocol.delivery.retry_backoff", DefaultProtocolDeliveryRetryBackoff)
	v.SetDefault("protocol.delivery.max_backoff", DefaultProtocolDeliveryMaxBackoff)
	v.SetDefault("protocol.delivery.reception_window", DefaultProtocolDeliveryReceptionWindow)
	v.SetDefault("protocol.downlink_expiry.lifetime", DefaultProtocolDownlinkLifetime)
	v.SetDefault("protocol.downlink_expiry.sweep_interval", DefaultProtocolDownlinkExpirySweepInterval)
	v.SetDefault("protocol.downlink_expiry.batch_size", DefaultProtocolDownlinkExpiryBatchSize)
	v.SetDefault("protocol.downlink_expiry.revoke_not_held_codes", DefaultProtocolDownlinkRevokeNotHeldCodes)
	v.SetDefault("protocol.roaming.cache_enabled", DefaultProtocolRoamingCacheEnabled)
	v.SetDefault("protocol.roaming.cache_ttl", DefaultProtocolRoamingCacheTTL)
	v.SetDefault("protocol.roaming.cache_max_size", DefaultProtocolRoamingCacheMaxSize)
	v.SetDefault("protocol.roaming.enable_audit_trail", DefaultProtocolRoamingEnableAuditTrail)

	// Federation relay defaults
	v.SetDefault("protocol.federation.enabled", DefaultFederationEnabled)
	v.SetDefault("protocol.federation.heartbeat_interval", fmt.Sprintf("%ds", DefaultFederationHeartbeatIntervalSeconds))
	v.SetDefault("protocol.federation.reconnect_max_backoff", fmt.Sprintf("%ds", DefaultFederationReconnectMaxBackoffSeconds))
	v.SetDefault("protocol.federation.ingress_grpc_port", DefaultFederationIngressGRPCPort)
	v.SetDefault("protocol.federation.revocation_poll_interval", fmt.Sprintf("%ds", DefaultFederationRevocationPollIntervalSeconds))
	v.SetDefault("protocol.federation.tls.enabled", DefaultFederationTLSEnabled)
	v.SetDefault("protocol.federation.tls.insecure_skip_verify", DefaultFederationTLSInsecureSkipVerify)

	// Propagation reconciliation defaults (string format for time.Duration per Viper convention)

	// Storage defaults
	v.SetDefault("storage.type", DefaultStorageType)
	v.SetDefault("storage.host", DefaultStorageHost)
	v.SetDefault("storage.port", DefaultStoragePort)
	v.SetDefault("storage.database", DefaultStorageDatabase)
	v.SetDefault("storage.username", DefaultStorageUsername)
	v.SetDefault("storage.password", DefaultStoragePassword)
	v.SetDefault("storage.ssl_mode", DefaultStorageSSLMode)
	v.SetDefault("storage.max_connections", DefaultStorageMaxConnections)
	v.SetDefault("storage.max_idle_conns", DefaultStorageMaxIdleConns)
	v.SetDefault("storage.conn_max_lifetime", DefaultStorageConnMaxLifetime)
	v.SetDefault("storage.conn_max_idle_time", DefaultStorageConnMaxIdleTime)
	v.SetDefault("storage.enable_migrations", DefaultStorageEnableMigrations)

	// MQTT defaults
	v.SetDefault("mqtt.enabled", DefaultMQTTEnabled)
	v.SetDefault("mqtt.host", DefaultMQTTHost)
	v.SetDefault("mqtt.port", DefaultMQTTPort)
	v.SetDefault("mqtt.client_id", DefaultMQTTClientID)
	v.SetDefault("mqtt.keep_alive", DefaultMQTTKeepAlive)
	v.SetDefault("mqtt.clean_session", DefaultMQTTCleanSession)
	v.SetDefault("mqtt.max_reconnect_interval", DefaultMQTTMaxReconnectInterval)
	v.SetDefault("mqtt.topic_prefix", DefaultMQTTTopicPrefix)
	v.SetDefault("mqtt.enable_command_subscriptions", DefaultMQTTEnableCommandSubscriptions)
	v.SetDefault("mqtt.tls.enabled", DefaultMQTTTLSEnabled)
	v.SetDefault("mqtt.tls.insecure_skip_verify", DefaultMQTTTLSInsecureSkipVerify)

	// Monitoring defaults
	v.SetDefault("monitoring.metrics_enabled", DefaultMonitoringMetricsEnabled)
	v.SetDefault("monitoring.metrics_port", DefaultMonitoringMetricsPort)
	v.SetDefault("monitoring.metrics_path", DefaultMonitoringMetricsPath)
	v.SetDefault("monitoring.tracing_enabled", DefaultMonitoringTracingEnabled)
	v.SetDefault("monitoring.tracing_sample_rate", DefaultMonitoringTracingSampleRate)

	// gRPC defaults
	v.SetDefault("grpc.enabled", DefaultGRPCEnabled)
	v.SetDefault("grpc.port", DefaultGRPCPort)
	v.SetDefault("grpc.host", DefaultGRPCHost)
	v.SetDefault("grpc.internal_trust_enabled", DefaultGRPCInternalTrustEnabled)
	v.SetDefault("grpc.stream_poll_interval", DefaultGRPCStreamPollInterval)
	v.SetDefault("grpc.stream_batch_size", DefaultGRPCStreamBatchSize)
	v.SetDefault("grpc.stream_overlap", DefaultGRPCStreamOverlap)
	v.SetDefault("grpc.count_cache_ttl", DefaultGRPCCountCacheTTL)
	v.SetDefault("grpc.rbac_role_cache_ttl_seconds", DefaultRBACRoleCacheTTLSeconds)

	// gRPC-web defaults
	v.SetDefault("grpc.enable_reflection", DefaultGRPCEnableReflection)
	v.SetDefault("grpc.enable_health", DefaultGRPCEnableHealth)
	v.SetDefault(keyGRPCWebEnabled, DefaultGRPCWebEnabled)
	v.SetDefault("grpc.web.allowed_origins", DefaultGRPCWebAllowedOrigins)
	v.SetDefault("grpc.web.allowed_headers", DefaultGRPCWebAllowedHeaders)
	v.SetDefault("grpc.web.expose_headers", DefaultGRPCWebExposeHeaders)
	v.SetDefault("grpc.web.allow_credentials", DefaultGRPCWebAllowCredentials)
	v.SetDefault("grpc.web.max_age", GRPCWebDefaultMaxAgeSeconds)
	v.SetDefault("grpc.web.allow_all_origins", DefaultGRPCWebAllowAllOrigins)
	v.SetDefault("grpc.web.allowed_methods", GRPCWebDefaultAllowedMethods)

	// HTTP server timeout defaults
	v.SetDefault("grpc.http.read_timeout", HTTPDefaultReadTimeoutString)
	v.SetDefault("grpc.http.write_timeout", HTTPDefaultWriteTimeoutString)
	v.SetDefault("grpc.http.idle_timeout", HTTPDefaultIdleTimeoutString)

	// Auth defaults
	v.SetDefault("auth.enabled", DefaultAuthEnabled)
	v.SetDefault("auth.jwks_endpoint", DefaultAuthJWKSEndpoint)
	v.SetDefault("auth.issuer", DefaultAuthIssuer)     // Empty default; validate against issuer when set
	v.SetDefault("auth.audience", DefaultAuthAudience) // Empty default; validate against audience when set
	v.SetDefault("auth.tenant_claim", DefaultAuthTenantClaim)
	v.SetDefault("auth.algorithm", DefaultAuthAlgorithm)

	// Local authentication defaults
	v.SetDefault("auth.registration_enabled", DefaultAuthRegistrationEnabled)
	v.SetDefault("auth.local_login_enabled", DefaultAuthLocalLoginEnabled)
	v.SetDefault("auth.hmac_secret", DefaultAuthHMACSecret)
	v.SetDefault("auth.access_token_ttl", DefaultAuthAccessTokenTTL)
	v.SetDefault("auth.refresh_token_ttl", DefaultAuthRefreshTokenTTL)
	v.SetDefault("auth.refresh_token_enabled", DefaultAuthRefreshTokenEnabled)
	v.SetDefault("auth.login_url", DefaultAuthLoginURL)
	v.SetDefault("auth.login_label", AuthDefaultLoginLabel) // Existing constant
	v.SetDefault("auth.login_redirect", DefaultAuthLoginRedirect)
	v.SetDefault("auth.login_lockout.max_failures", DefaultAuthLoginLockoutMaxFailures)
	v.SetDefault("auth.login_lockout.account_max_failures", DefaultAuthLoginLockoutAccountMaxFailures)
	v.SetDefault("auth.login_lockout.window", DefaultAuthLoginLockoutWindowStr)
	v.SetDefault("auth.login_lockout.known_client_ttl", DefaultAuthLoginLockoutKnownClientTTLStr)
	v.SetDefault("auth.logout_url", DefaultAuthLogoutURL)

	// External authentication provider defaults

	// OIDC provider defaults
	v.SetDefault("auth.oidc.enabled", DefaultAuthOIDCEnabled)
	v.SetDefault("auth.oidc.provider_url", DefaultAuthOIDCProviderURL)
	v.SetDefault("auth.oidc.client_id", DefaultAuthOIDCClientID)
	v.SetDefault("auth.oidc.client_secret", DefaultAuthOIDCClientSecret)
	v.SetDefault("auth.oidc.redirect_url", DefaultAuthOIDCRedirectURL)
	v.SetDefault("auth.oidc.scopes", AuthDefaultOIDCScopes)   // Existing constant
	v.SetDefault("auth.oidc.login_label", AuthOIDCLoginLabel) // Existing constant
	v.SetDefault("auth.oidc.login_redirect", DefaultAuthOIDCLoginRedirect)
	v.SetDefault("auth.oidc.logout_url", DefaultAuthOIDCLogoutURL)
	v.SetDefault("auth.oidc.registration_enabled", DefaultAuthOIDCRegistrationEnabled)
	v.SetDefault("auth.oidc.registration_callback_url", DefaultAuthOIDCRegistrationCallbackURL)
	v.SetDefault("auth.oidc.assume_email_verified", DefaultAuthOIDCAssumeEmailVerified)
	v.SetDefault("auth.oidc.state_ttl", AuthDefaultStateTTLString) // Existing constant
	v.SetDefault("auth.oidc.nonce_ttl", AuthDefaultNonceTTLString) // Existing constant
	v.SetDefault("auth.oidc.external_org_claim", DefaultAuthOIDCExternalOrgClaim)

	// OAuth2 provider defaults
	v.SetDefault("auth.oauth2.enabled", DefaultAuthOAuth2Enabled)
	v.SetDefault("auth.oauth2.authorize_url", DefaultAuthOAuth2AuthorizeURL)
	v.SetDefault("auth.oauth2.token_url", DefaultAuthOAuth2TokenURL)
	v.SetDefault("auth.oauth2.userinfo_url", DefaultAuthOAuth2UserinfoURL)
	v.SetDefault("auth.oauth2.client_id", DefaultAuthOAuth2ClientID)
	v.SetDefault("auth.oauth2.client_secret", DefaultAuthOAuth2ClientSecret)
	v.SetDefault("auth.oauth2.public_client", DefaultAuthOAuth2PublicClient)
	v.SetDefault("auth.oauth2.redirect_url", DefaultAuthOAuth2RedirectURL)
	v.SetDefault("auth.oauth2.scopes", AuthDefaultOAuth2Scopes)   // Existing constant
	v.SetDefault("auth.oauth2.login_label", AuthOAuth2LoginLabel) // Existing constant
	v.SetDefault("auth.oauth2.login_redirect", DefaultAuthOAuth2LoginRedirect)
	v.SetDefault("auth.oauth2.logout_url", DefaultAuthOAuth2LogoutURL)
	v.SetDefault("auth.oauth2.registration_enabled", DefaultAuthOAuth2RegistrationEnabled)
	v.SetDefault("auth.oauth2.assume_email_verified", DefaultAuthOAuth2AssumeEmailVerified)
	v.SetDefault("auth.oauth2.state_ttl", AuthDefaultStateTTLString)  // Existing constant
	v.SetDefault("auth.oauth2.pkce_method", AuthDefaultPKCEMethod)    // Existing constant
	v.SetDefault("auth.oauth2.user_id_claim", AuthDefaultUserIDClaim) // Existing constant
	v.SetDefault("auth.oauth2.email_claim", AuthDefaultEmailClaim)    // Existing constant

	// Redis defaults (required when OIDC or OAuth2 enabled)
	v.SetDefault("redis.enabled", false)
	v.SetDefault("redis.host", DefaultRedisHost)
	v.SetDefault("redis.port", DefaultRedisPort)
	v.SetDefault("redis.password", DefaultRedisPassword)
	v.SetDefault("redis.database", DefaultRedisDatabase)
	v.SetDefault("redis.pool_size", DefaultRedisPoolSize)

	// Alert service defaults
	v.SetDefault("alerts.recent_alerts_limit", DefaultAlertsRecentAlertsLimit)

	// Certificate service defaults
	v.SetDefault("certificates.certgen_path", DefaultCertificatesCertGenPath)
	v.SetDefault("certificates.certs_dir", DefaultCertificatesCertsDir)
	v.SetDefault("certificates.temp_dir", DefaultCertificatesTempDir)
	v.SetDefault("certificates.server_validity_days", DefaultCertificatesServerValidityDays)
	v.SetDefault("certificates.cleanup_interval_min", DefaultCertificatesCleanupIntervalMin)

	// Registry provider defaults
	v.SetDefault("registry_provider.enabled", DefaultRegistryProviderEnabled)
	v.SetDefault("registry_provider.api_url", DefaultRegistryProviderAPIURL)
	v.SetDefault("registry_provider.base_branch", DefaultRegistryProviderBaseBranch)
	v.SetDefault("registry_provider.branch_prefix", DefaultRegistryProviderBranchPrefix)
	v.SetDefault("registry_provider.blueprint_path", DefaultRegistryProviderBlueprintPath)
	v.SetDefault("registry_provider.file_extension", DefaultRegistryProviderFileExtension)
	v.SetDefault("registry_provider.http_timeout", DefaultRegistryProviderHTTPTimeout)
	v.SetDefault("registry_provider.token", DefaultRegistryProviderToken)
	v.SetDefault("registry_provider.auth_mode", DefaultRegistryProviderAuthMode)

	// Status monitoring defaults
	v.SetDefault("status.timeout", DefaultStatusTimeoutString)

	// Gateway defaults
	v.SetDefault("gateway.upstream_address", DefaultGatewayUpstreamAddress)
	v.SetDefault("gateway.identity_address", DefaultGatewayIdentityAddress)
	v.SetDefault("gateway.health_port", DefaultGatewayHealthPort)

	// Gateway rate limit defaults
	v.SetDefault("gateway.rate_limit.enabled", DefaultGatewayRateLimitEnabled)
	v.SetDefault("gateway.rate_limit.cleanup_interval", DefaultGatewayRateLimitCleanupStr)
	v.SetDefault("gateway.rate_limit.trusted_proxies", []string{})
	v.SetDefault("gateway.rate_limit.cloudflare_proxies", []string{})
	v.SetDefault("gateway.rate_limit.max_clients", DefaultGatewayRateLimitMaxClients)
	setRateLimitClassDefault(v, RateLimitClassRegistration, DefaultGatewayRateLimitRegistrationRequestsPerMin, DefaultGatewayRateLimitRegistrationBurst)
	setRateLimitClassDefault(v, RateLimitClassCredential, DefaultGatewayRateLimitCredentialRequestsPerMin, DefaultGatewayRateLimitCredentialBurst)
	setRateLimitClassDefault(v, RateLimitClassRefresh, DefaultGatewayRateLimitRefreshRequestsPerMin, DefaultGatewayRateLimitRefreshBurst)
	setRateLimitClassDefault(v, RateLimitClassCertificate, DefaultGatewayRateLimitCertificateRequestsPerMin, DefaultGatewayRateLimitCertificateBurst)

	// Gateway resilience defaults
	v.SetDefault("gateway.resilience.dial_timeout", DefaultGatewayResilienceDialTimeoutStr)
	v.SetDefault("gateway.resilience.rpc_timeout", DefaultGatewayResilienceRPCTimeoutStr)
	v.SetDefault("gateway.resilience.max_retries", DefaultGatewayResilienceMaxRetries)
	v.SetDefault("gateway.resilience.retry_backoff", DefaultGatewayResilienceRetryBackoffStr)
	v.SetDefault("gateway.resilience.retry_max_backoff", DefaultGatewayResilienceRetryMaxBackoffStr)
	v.SetDefault("gateway.resilience.cb_max_requests", DefaultGatewayResilienceCBMaxRequests)
	v.SetDefault("gateway.resilience.cb_interval", DefaultGatewayResilienceCBIntervalStr)
	v.SetDefault("gateway.resilience.cb_timeout", DefaultGatewayResilienceCBTimeoutStr)
	v.SetDefault("gateway.resilience.cb_failure_threshold", DefaultGatewayResilienceCBFailureThreshold)

	// Internal auth defaults
	v.SetDefault("internal_auth.peer_secret", DefaultInternalAuthPeerSecret)

	// Identity service defaults
	v.SetDefault("identity.address", DefaultIdentityAddress)
}

// Viper key fragments addressing one gateway rate-limit class.
const (
	rateLimitClassesKey           = "gateway.rate_limit.classes."
	rateLimitRequestsPerMinSuffix = ".requests_per_min"
	rateLimitBurstSuffix          = ".burst"
)

// setRateLimitClassDefault registers the default budget of one gateway rate-limit class.
func setRateLimitClassDefault(v *viper.Viper, class string, requestsPerMin, burst int) {
	key := rateLimitClassesKey + class
	v.SetDefault(key+rateLimitRequestsPerMinSuffix, requestsPerMin)
	v.SetDefault(key+rateLimitBurstSuffix, burst)
}
