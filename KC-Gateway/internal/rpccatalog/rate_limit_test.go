package rpccatalog

import (
	"path"
	"testing"

	"github.com/stretchr/testify/assert"

	pb "github.com/Kiloiot/kilo-service-center/KC-Core/api/gen/kilocenter/v1"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
)

func TestRateLimitClasses_CoversEveryPolicyMethodAndItsTwin(t *testing.T) {
	classes := RateLimitClasses()
	for fullMethod, class := range rateLimitPolicy {
		assert.Equal(t, class, classes[fullMethod], "%s is not a proxied method", fullMethod)
		twin := FullMethod(pb.KiloCenterService_ServiceDesc, path.Base(fullMethod))
		assert.Equal(t, class, classes[twin], "the KiloCenterService twin of %s must share its class", fullMethod)
	}
}

func TestRateLimitClasses_NamesTheCredentialRefreshAndRegistrationRPCs(t *testing.T) {
	classes := RateLimitClasses()
	for _, method := range []string{
		pb.KiloCenterService_Login_FullMethodName,
		pb.KiloCenterService_ChangePassword_FullMethodName,
		pb.IdentityService_ExchangeOIDC_FullMethodName,
		pb.KiloCenterService_ExchangeOAuth2_FullMethodName,
	} {
		assert.Equal(t, config.RateLimitClassCredential, classes[method], method)
	}
	for _, method := range []string{
		pb.IdentityService_RegisterAccount_FullMethodName,
		pb.KiloCenterService_CompleteCEOnboarding_FullMethodName,
	} {
		assert.Equal(t, config.RateLimitClassRegistration, classes[method], method)
	}
	for _, method := range []string{
		pb.IdentityService_RefreshTokens_FullMethodName,
		pb.KiloCenterService_RefreshTokens_FullMethodName,
	} {
		assert.Equal(t, config.RateLimitClassRefresh, classes[method], method)
	}
	for _, method := range []string{
		pb.CoreService_GenerateCertificate_FullMethodName,
		pb.KiloCenterService_GenerateCertificate_FullMethodName,
	} {
		assert.Equal(t, config.RateLimitClassCertificate, classes[method], method)
	}
	assert.NotContains(t, classes, pb.KiloCenterService_DownloadBaseStationCertificate_FullMethodName,
		"downloading a stored certificate signs nothing")
	assert.NotContains(t, classes, pb.CoreService_GetEndPoint_FullMethodName)
}
