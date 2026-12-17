package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestOrganizationSettingsLifecycle(t *testing.T) {
	h := newHarness(t)
	// What the portal set before Terraform arrived.
	h.fake.settings.instructions = "Answer in English."
	h.fake.settings.instructionsEnabled = true
	h.fake.settings.prcBlocked = true
	thirty := 30.0
	h.fake.settings.retentionDays = &thirty

	full := func(retention string, zdr bool) string {
		return h.config(`
resource "aireserve_organization_settings" "org" {
  context                 = "Acme builds payment software."
  context_enabled         = true
  content_logging_enabled = true
  content_retention_days  = ` + retention + `
  zero_retention_only     = ` + boolString(zdr) + `
  training_models_blocked = true
}
data "aireserve_organization_settings" "org" { depends_on = [aireserve_organization_settings.org] }`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			// Create adopts the singleton: only the declared differences are
			// written, the undeclared instructions and PRC rule are read as is.
			{
				Config: full("90", false),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("id"), knownvalue.StringExact("organization")),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("context_active"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("instructions"), knownvalue.StringExact("Answer in English.")),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("instructions_enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("prc_models_blocked"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("content_retention_days"), knownvalue.Int64Exact(90)),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("compaction_default"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("data.aireserve_organization_settings.org", tfjsonpath.New("training_models_blocked"), knownvalue.Bool(true)),
				},
			},
			// Nothing changed: an empty plan, even with undeclared settings on the server.
			{
				Config: full("90", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Two changes, two ops: the retention window lifted (0 = keep
			// until purged) and one data rule turned on.
			{
				Config: full("0", true),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("content_retention_days"), knownvalue.Int64Exact(0)),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("zero_retention_only"), knownvalue.Bool(true)),
				},
			},
			{ResourceName: "aireserve_organization_settings.org", ImportState: true, ImportStateId: "organization", ImportStateVerify: true},
			// Drift: content logging turned off in the portal is planned back on.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					h.fake.settings.contentLoggingDisabled = true
					h.fake.mu.Unlock()
				},
				Config: full("0", true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_organization_settings.org", plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("content_logging_enabled"), knownvalue.Bool(true)),
				},
			},
		},
	})
	if n := h.fake.callCount("update_org_context"); n != 1 {
		t.Errorf("update_org_context called %d times, want 1 (create)", n)
	}
	if n := h.fake.callCount("update_org_instructions"); n != 0 {
		t.Errorf("update_org_instructions called %d times, want 0 (never declared)", n)
	}
	if n := h.fake.callCount("set_content_retention"); n != 2 {
		t.Errorf("set_content_retention called %d times, want 2 (create 90, then cleared)", n)
	}
	if n := h.fake.callCount("set_org_data_rules"); n != 2 {
		t.Errorf("set_org_data_rules called %d times, want 2 (create training, then zdr)", n)
	}
	if n := h.fake.callCount("set_content_logging"); n != 1 {
		t.Errorf("set_content_logging called %d times, want 1 (the drift repair; create found it on)", n)
	}
	if n := h.fake.callCount("set_compaction_default"); n != 0 {
		t.Errorf("set_compaction_default called %d times, want 0 (never declared)", n)
	}
	if h.fake.settings.prcBlocked != true {
		t.Error("an undeclared data rule was changed")
	}
}

// Clearing a text is `""`; the plan stays empty afterwards even though the
// server returns null for an empty text.
func TestOrganizationSettingsClearsText(t *testing.T) {
	h := newHarness(t)
	h.fake.settings.context = "old context"
	h.fake.settings.contextEnabled = true
	cfg := h.config(`
resource "aireserve_organization_settings" "org" {
  context = ""
}`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("context"), knownvalue.StringExact("")),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("context_active"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue("aireserve_organization_settings.org", tfjsonpath.New("context_enabled"), knownvalue.Bool(true)),
				},
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
	if h.fake.settings.context != "" {
		t.Errorf("context = %q, want cleared", h.fake.settings.context)
	}
}

// A server that predates set_compaction_default refuses the declared value
// with the operation's name, and the rest of the settings are untouched.
func TestOrganizationSettingsCompactionNeedsTheOp(t *testing.T) {
	h := newHarness(t)
	h.fake.settings.compactionOp = false
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_organization_settings" "org" {
  compaction_default = true
}`),
			ExpectError: regexpMust(`set_compaction_default failed[\s\S]*unknown_op`),
		}},
	})
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
