package grpc

import "testing"

func TestCompleteCEOnboarding_NeedsAuthentication(t *testing.T) {
	for _, method := range []string{
		"/kilocenter.api.v1.CoreService/CompleteCEOnboarding",
		"/kilocenter.api.v1.KiloCenterService/CompleteCEOnboarding",
	} {
		if IsPublicMethod(method) {
			t.Errorf("%s must not skip authentication: it changes the installation's federation identity", method)
		}
	}
}
