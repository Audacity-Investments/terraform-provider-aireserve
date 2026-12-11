package provider

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

const testToken = "aireserve_mcp_test"

// harness is one fake server plus the provider factories the test framework
// needs. The tests run with TF_ACC=1 against a `terraform` or `tofu` binary
// on PATH and never touch a real organization.
type harness struct {
	fake      *fakeAdmin
	factories map[string]func() (tfprotov6.ProviderServer, error)
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	fake := newFakeAdmin(testToken)
	t.Cleanup(fake.Close)
	t.Setenv(admin.TokenEnv, testToken)
	t.Setenv(admin.BaseURLEnv, fake.server.URL)
	return &harness{
		fake: fake,
		factories: map[string]func() (tfprotov6.ProviderServer, error){
			"aireserve": providerserver.NewProtocol6WithError(New("test")()),
		},
	}
}

func TestMain(m *testing.M) {
	// The framework skips every acceptance step without TF_ACC; the suite is
	// hermetic, so turn it on for anyone running `go test`.
	if os.Getenv("TF_ACC") == "" {
		_ = os.Setenv("TF_ACC", "1")
	}
	os.Exit(m.Run())
}

func TestProviderRefusesWithoutToken(t *testing.T) {
	fake := newFakeAdmin(testToken)
	defer fake.Close()
	t.Setenv(admin.TokenEnv, "")
	t.Setenv(admin.BaseURLEnv, fake.server.URL)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"aireserve": providerserver.NewProtocol6WithError(New("test")()),
		},
		Steps: []resource.TestStep{{
			Config:      `resource "aireserve_team" "t" { name = "Platform" }`,
			ExpectError: regexpMust("Missing management token"),
		}},
	})
}

func TestProviderSurfacesRefusals(t *testing.T) {
	fake := newFakeAdmin("another-token")
	defer fake.Close()
	t.Setenv(admin.TokenEnv, testToken)
	t.Setenv(admin.BaseURLEnv, fake.server.URL)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"aireserve": providerserver.NewProtocol6WithError(New("test")()),
		},
		Steps: []resource.TestStep{{
			Config:      `resource "aireserve_team" "t" { name = "Platform" }`,
			ExpectError: regexpMust(`create_team failed[\s\S]*invalid_token[\s\S]*HTTP 401`),
		}},
	})
}

func (h *harness) config(body string) string {
	return fmt.Sprintf("provider \"aireserve\" {}\n%s", body)
}
