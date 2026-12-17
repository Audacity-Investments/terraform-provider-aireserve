package provider

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestBlockListHelpers(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		declared, excluded, held, out []string
	}{
		{"nothing excluded", []string{"bedrock"}, nil, nil, []string{"bedrock"}},
		{"keeps what it never held", []string{"bedrock"}, []string{"fireworks"}, nil, []string{"bedrock", "fireworks"}},
		{"drops what it stops declaring", []string{"bedrock"}, []string{"deepinfra", "fireworks"}, []string{"deepinfra"}, []string{"bedrock", "fireworks"}},
		{"no duplicate of a declared one", []string{"deepinfra"}, []string{"deepinfra"}, nil, []string{"deepinfra"}},
		{"none declared", nil, []string{"fireworks"}, nil, []string{"fireworks"}},
		{"none at all", nil, nil, nil, []string{}},
	} {
		if got := withUndeclared(tc.declared, tc.excluded, tc.held); !reflect.DeepEqual(got, tc.out) {
			t.Errorf("withUndeclared %s: got %v, want %v", tc.name, got, tc.out)
		}
	}
	if got := stillExcluded([]string{"together", "deepinfra"}, []string{"deepinfra", "fireworks", "together"}); !reflect.DeepEqual(got, []string{"together", "deepinfra"}) {
		t.Errorf("stillExcluded keeps the held order: got %v", got)
	}
	if got := stillExcluded([]string{"deepinfra"}, nil); got != nil {
		t.Errorf("stillExcluded with nothing excluded: got %v", got)
	}
}

// Moving a provider from one resource to the other in one apply leaves it
// blocked whichever resource Terraform writes first.
func TestBlockListTransferEitherOrder(t *testing.T) {
	type write struct {
		resource       string
		declared, held []string
	}
	governance := write{blockListGovernance, []string{"together"}, []string{"vertex", "deepinfra", "together"}}
	routing := write{blockListRouting, []string{"deepinfra"}, nil}
	back := []write{
		{blockListGovernance, []string{"together", "deepinfra"}, []string{"together"}},
		{blockListRouting, nil, []string{"deepinfra"}},
	}
	pooled := func(slugs []string) []string {
		var out []string
		for _, slug := range slugs {
			if fakePooledProvider(slug) {
				out = append(out, slug)
			}
		}
		sort.Strings(out)
		return out
	}
	for name, order := range map[string][]write{
		"governance first": {governance, routing}, "routing first": {routing, governance},
		"back, governance first": {back[0], back[1]}, "back, routing first": {back[1], back[0]},
	} {
		client := admin.New("http://127.0.0.1:0", testToken)
		excluded := []string{"deepinfra", "together"}
		for _, w := range order {
			blockListMu.Lock()
			excluded = pooled(pooledWrite(client, w.resource, w.declared, excluded, w.held))
			noteDeclared(client, w.resource, w.declared)
			blockListMu.Unlock()
		}
		if !reflect.DeepEqual(excluded, []string{"deepinfra", "together"}) {
			t.Errorf("%s: excluded %v, want deepinfra and together", name, excluded)
		}
	}
}

// blockListStores is the fake's block list as the server keeps it: the
// governance half and the provider preference's exclusions, each sorted.
func blockListStores(h *harness) (blocked, excluded []string) {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	blocked = append([]string{}, h.fake.settings.blockedProviders...)
	excluded = append([]string{}, h.fake.org.preference["excludedProviders"].([]string)...)
	sort.Strings(blocked)
	sort.Strings(excluded)
	return blocked, excluded
}

func expectBlockList(t *testing.T, h *harness, when string, blocked, excluded []string) {
	t.Helper()
	gotBlocked, gotExcluded := blockListStores(h)
	if !reflect.DeepEqual(gotBlocked, blocked) || !reflect.DeepEqual(gotExcluded, excluded) {
		t.Errorf("%s: blocked %v excluded %v, want blocked %v excluded %v", when, gotBlocked, gotExcluded, blocked, excluded)
	}
}

func exactList(values ...string) knownvalue.Check {
	checks := make([]knownvalue.Check, len(values))
	for i, v := range values {
		checks[i] = knownvalue.StringExact(v)
	}
	return knownvalue.ListExact(checks)
}

// A pooled provider declared in blocked_providers is stored as an exclusion
// of the provider preference, which get_model_governance does not answer:
// the resource reads it back from there, repairs it when it is lifted by
// hand, and leaves alone an exclusion it never declared.
func TestModelGovernancePooledBlockedProvider(t *testing.T) {
	h := newHarness(t)
	cfg := func(blocked string) string {
		return h.config(`
resource "aireserve_model_governance" "org" {
  blocked_providers = ` + blocked + `
}
data "aireserve_model_governance" "org" { depends_on = [aireserve_model_governance.org] }
data "aireserve_routing" "org" { depends_on = [aireserve_model_governance.org] }`)
	}
	empty := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(`["deepinfra", "bedrock"]`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("blocked_providers"), exactList("deepinfra", "bedrock")),
					// The routing data source holds nothing and shows every exclusion.
					statecheck.ExpectKnownValue("data.aireserve_routing.org", tfjsonpath.New("provider_preference").AtMapKey("excluded_providers"), exactList("deepinfra")),
				},
			},
			{
				PreConfig: func() { expectBlockList(t, h, "after create", []string{"bedrock"}, []string{"deepinfra"}) },
				Config:    cfg(`["deepinfra", "bedrock"]`), ConfigPlanChecks: empty,
			},
			// Excluded by hand on the Router page: not this resource's, so no
			// drift, and the data source lists the whole block list.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.preference["excludedProviders"] = []string{"deepinfra", "together"}
					h.fake.mu.Unlock()
				},
				Config: cfg(`["deepinfra", "bedrock"]`), ConfigPlanChecks: empty,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.aireserve_model_governance.org", tfjsonpath.New("blocked_providers"), exactList("bedrock", "deepinfra", "together")),
				},
			},
			// The declared exclusion lifted by hand is drift, and is put back.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.org.preference["excludedProviders"] = []string{"together"}
					h.fake.mu.Unlock()
				},
				Config: cfg(`["deepinfra", "bedrock"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_model_governance.org", plancheck.ResourceActionUpdate),
				}},
			},
			// No longer declared: removed. The one set by hand stays.
			{
				PreConfig: func() { expectBlockList(t, h, "after repair", []string{"bedrock"}, []string{"deepinfra", "together"}) },
				Config:    cfg(`["bedrock"]`),
			},
			{
				PreConfig: func() { expectBlockList(t, h, "after undeclaring", []string{"bedrock"}, []string{"together"}) },
				Config:    cfg(`["bedrock"]`), ConfigPlanChecks: empty,
			},
		},
	})
}

// aireserve_model_governance and aireserve_routing both write the pooled
// half of the block list. Neither removes what the other declared, in either
// order of change, and neither reports the other's providers as drift.
func TestBlockListSharedByGovernanceAndRouting(t *testing.T) {
	h := newHarness(t)
	cfg := func(blocked, preference string) string {
		return h.config(`
resource "aireserve_model_governance" "org" {
  blocked_providers = ` + blocked + `
}
resource "aireserve_routing" "org" {
  provider_preference = ` + preference + `
}`)
	}
	empty := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}
	excluded := tfjsonpath.New("provider_preference").AtMapKey("excluded_providers")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(`["bedrock", "deepinfra"]`, `{ preset = "balanced", excluded_providers = ["fireworks"] }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_model_governance.org", tfjsonpath.New("blocked_providers"), exactList("bedrock", "deepinfra")),
					statecheck.ExpectKnownValue("aireserve_routing.org", excluded, exactList("fireworks")),
				},
			},
			{
				PreConfig: func() {
					expectBlockList(t, h, "both declared", []string{"bedrock"}, []string{"deepinfra", "fireworks"})
				},
				Config: cfg(`["bedrock", "deepinfra"]`, `{ preset = "balanced", excluded_providers = ["fireworks"] }`), ConfigPlanChecks: empty,
			},
			// The governance changes: the routing's exclusion survives.
			{
				Config: cfg(`["vertex", "deepinfra", "together"]`, `{ preset = "balanced", excluded_providers = ["fireworks"] }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_routing.org", plancheck.ResourceActionNoop),
				}},
			},
			{
				PreConfig: func() {
					expectBlockList(t, h, "governance changed", []string{"vertex"}, []string{"deepinfra", "fireworks", "together"})
				},
				Config: cfg(`["vertex", "deepinfra", "together"]`, `{ preset = "balanced", excluded_providers = ["fireworks"] }`), ConfigPlanChecks: empty,
			},
			// The routing changes and stops declaring exclusions: its own goes,
			// the governance's stay.
			{
				Config: cfg(`["vertex", "deepinfra", "together"]`, `{ preset = "cheapest" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("aireserve_model_governance.org", plancheck.ResourceActionNoop),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_routing.org", excluded, knownvalue.Null()),
				},
			},
			{
				PreConfig: func() {
					expectBlockList(t, h, "routing changed", []string{"vertex"}, []string{"deepinfra", "together"})
				},
				Config: cfg(`["vertex", "deepinfra", "together"]`, `{ preset = "cheapest" }`), ConfigPlanChecks: empty,
			},
			// An import takes over none of the exclusions, so the plan that
			// follows it removes none.
			{
				ResourceName: "aireserve_routing.org", ImportState: true, ImportStateId: "organization",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					for key, value := range states[0].Attributes {
						if strings.HasPrefix(key, "provider_preference.excluded_providers") && value != "0" {
							return fmt.Errorf("import took over an exclusion: %s = %s", key, value)
						}
					}
					return nil
				},
			},
			// Both change at once, each dropping its own and adding another.
			{Config: cfg(`["together"]`, `{ preset = "cheapest", excluded_providers = ["deepinfra"] }`)},
			{
				PreConfig: func() {
					expectBlockList(t, h, "both changed", []string{}, []string{"deepinfra", "together"})
				},
				Config: cfg(`["together"]`, `{ preset = "cheapest", excluded_providers = ["deepinfra"] }`), ConfigPlanChecks: empty,
			},
			{Config: cfg(`[]`, `{ preset = "cheapest" }`)},
		},
	})
	expectBlockList(t, h, "all undeclared", []string{}, []string{})
}

// A block list the server acknowledged is in state even when the read back
// fails, so the resource can still remove the pooled provider it added.
func TestModelGovernanceKeepsAcknowledgedBlockListWhenReadFails(t *testing.T) {
	h := newHarness(t)
	url, fail := routingFailure(t, h, "get_model_governance")
	t.Setenv(admin.BaseURLEnv, url)
	cfg := func(blocked string) string {
		return h.config(`
resource "aireserve_model_governance" "org" {
  blocked_providers = ` + blocked + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		Steps: []resource.TestStep{
			{Config: cfg(`["bedrock"]`)},
			{Config: cfg(`["bedrock", "deepinfra"]`), PreConfig: fail, ExpectError: regexpMust("get_model_governance failed")},
			{
				PreConfig: func() { expectBlockList(t, h, "write acknowledged", []string{"bedrock"}, []string{"deepinfra"}) },
				Config:    cfg(`["bedrock", "vertex"]`),
			},
		},
	})
	expectBlockList(t, h, "after the next update", []string{"bedrock", "vertex"}, []string{})
}
