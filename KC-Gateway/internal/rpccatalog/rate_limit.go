package rpccatalog

import (
	"path"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
)

// rateLimitPolicy is the limit class of every RPC that accepts a credential,
// creates an account or signs a base station certificate. A proxied method with the same name, such as its
// KiloCenterService twin, shares the class.
var rateLimitPolicy = map[string]string{
	pb.IdentityService_RegisterAccount_FullMethodName:  config.RateLimitClassRegistration,
	pb.CoreService_CompleteCEOnboarding_FullMethodName: config.RateLimitClassRegistration,
	pb.IdentityService_Login_FullMethodName:            config.RateLimitClassCredential,
	pb.IdentityService_RefreshTokens_FullMethodName:    config.RateLimitClassRefresh,
	pb.IdentityService_ChangePassword_FullMethodName:   config.RateLimitClassCredential,
	pb.IdentityService_ExchangeOIDC_FullMethodName:     config.RateLimitClassCredential,
	pb.IdentityService_ExchangeOAuth2_FullMethodName:   config.RateLimitClassCredential,
	pb.CoreService_GenerateCertificate_FullMethodName:  config.RateLimitClassCertificate,
}

// organizationScopedClasses are the limit classes whose budget is kept per
// client and organization: a certificate is issued for an organization's
// station, and on a platform every organization reaches the gateway from the
// same service address.
var organizationScopedClasses = map[string]bool{
	config.RateLimitClassCertificate: true,
}

// OrganizationScopedRateLimitClasses returns the limit classes whose budget
// is kept per client and organization.
func OrganizationScopedRateLimitClasses() map[string]bool {
	scoped := make(map[string]bool, len(organizationScopedClasses))
	for class := range organizationScopedClasses {
		scoped[class] = true
	}
	return scoped
}

// RateLimitClasses returns the limit class of every proxied RPC the policy
// covers, keyed by full method name.
func RateLimitClasses() map[string]string {
	classByName := make(map[string]string, len(rateLimitPolicy))
	for fullMethod, class := range rateLimitPolicy {
		classByName[path.Base(fullMethod)] = class
	}
	classes := make(map[string]string)
	for _, desc := range Proxied() {
		for _, method := range desc.Methods {
			if class, ok := classByName[method.MethodName]; ok {
				classes[FullMethod(desc, method.MethodName)] = class
			}
		}
	}
	return classes
}
