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
	t.Setenv(admin.FederationPolicyEnv, "")
	t.Setenv(admin.OIDCTokenEnv, "")
	t.Setenv(admin.OIDCTokenFileEnv, "")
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
	h := newHarness(t)
	t.Setenv(admin.TokenEnv, "")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config:      `resource "aireserve_team" "t" { name = "Platform" }`,
			ExpectError: regexpMust("Missing management token"),
		}},
	})
}

func TestProviderSurfacesRefusals(t *testing.T) {
	h := newHarness(t)
	t.Setenv(admin.TokenEnv, "another-token")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config:      `resource "aireserve_team" "t" { name = "Platform" }`,
			ExpectError: regexpMust(`create_team failed[\s\S]*invalid_token[\s\S]*HTTP 401`),
		}},
	})
}

// A provider argument that is only known after apply is refused with the fix,
// instead of being read as empty and failing later on the first call.
func TestProviderRefusesUnknownConfiguration(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: `
resource "terraform_data" "gateway" {
  input = "` + h.fake.server.URL + `"
}

provider "aireserve" {
  base_url = terraform_data.gateway.output
}

resource "aireserve_team" "t" { name = "Platform" }`,
			ExpectError: regexpMust(`Unknown base URL[\s\S]*not known at plan time`),
		}},
	})
}

func (h *harness) config(body string) string {
	return fmt.Sprintf("provider \"aireserve\" {}\n%s", body)
}
