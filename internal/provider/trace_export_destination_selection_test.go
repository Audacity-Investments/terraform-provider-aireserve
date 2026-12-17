package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const traceAddr = "aireserve_trace_export_destination.out"

func traceValue(name string, want knownvalue.Check) statecheck.StateCheck {
	return statecheck.ExpectKnownValue(traceAddr, tfjsonpath.New(name), want)
}

func TestTraceExportDestinationSelection(t *testing.T) {
	h := newHarness(t)
	cfg := func(filters string) string {
		return h.config(`
resource "aireserve_trace_export_destination" "out" {
  kind              = "otlp"
  name              = "Reports"
  endpoint          = "https://collector.example.com"
  secret_wo         = "example-token-1234"
  secret_wo_version = "1"
  ` + filters + `
}
data "aireserve_trace_export_destination" "out" {
  id = aireserve_trace_export_destination.out.id
  depends_on = [aireserve_trace_export_destination.out]
}`)
	}
	const filters = `
  sampling_rate       = 0.25
  allowed_workspace_ids = ["00000000-0000-4000-8000-000000000003"]
  allowed_team_ids    = ["00000000-0000-4000-8000-000000000001"]
  allowed_api_key_ids = ["00000000-0000-4000-8000-000000000002"]
  allowed_models      = ["gpt-5.4-mini", "gpt-5.4"]`
	h.fake.onCall = func(op string, in map[string]any) {
		switch op {
		case "add_trace_export_destination":
			if in["samplingRate"] != 0.25 || in["allowedWorkspaceIds"] == nil || in["allowedTeamIds"] == nil || in["allowedApiKeyIds"] == nil || in["allowedModels"] == nil {
				t.Error("destination created without its selection")
			}
		case "update_trace_export_destination":
			if models, ok := in["allowedModels"]; ok && models == nil {
				if rate, present := in["samplingRate"]; !present || rate != nil {
					t.Error("removing the sampling override should send explicit null")
				}
			}
			for k := range in {
				switch k {
				case "destinationId", "samplingRate", "allowedWorkspaceIds", "allowedTeamIds", "allowedApiKeyIds", "allowedModels":
				default:
					t.Errorf("filter-only update included %s", k)
				}
			}
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg(filters), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("sampling_rate", knownvalue.Float64Exact(0.25)),
				expectSet(traceAddr, "allowed_workspace_ids", "00000000-0000-4000-8000-000000000003"),
				expectSet("data."+traceAddr, "allowed_workspace_ids", "00000000-0000-4000-8000-000000000003"),
				traceValue("allowed_team_ids", knownvalue.SetSizeExact(1)),
				traceValue("allowed_api_key_ids", knownvalue.SetSizeExact(1)),
				traceValue("allowed_models", knownvalue.SetSizeExact(2)),
				traceValue("secret_wo", knownvalue.Null()),
				statecheck.ExpectKnownValue("data."+traceAddr, tfjsonpath.New("sampling_rate"), knownvalue.Float64Exact(0.25)),
				statecheck.ExpectKnownValue("data."+traceAddr, tfjsonpath.New("allowed_models"), knownvalue.SetSizeExact(2)),
			}},
			{Config: cfg(strings.Replace(filters, `"gpt-5.4-mini", "gpt-5.4"`, `"gpt-5.4", "gpt-5.4-mini"`, 1)), PlanOnly: true},
			{ResourceName: traceAddr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secret_wo_version"}},
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					defer h.fake.mu.Unlock()
					for _, d := range h.fake.destinations {
						d.Selection["samplingRate"] = 1.0
						d.Selection["allowedWorkspaceIds"] = nil
						d.Selection["allowedModels"] = nil
					}
				},
				Config: cfg(filters),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(traceAddr, plancheck.ResourceActionUpdate),
				}},
			},
			{Config: cfg(`
  sampling_rate       = 0
  allowed_api_key_ids = ["00000000-0000-4000-8000-000000000002"]
  allowed_models      = ["gpt-5.4"]`), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("sampling_rate", knownvalue.Float64Exact(0)),
				traceValue("allowed_workspace_ids", knownvalue.Null()),
				traceValue("allowed_team_ids", knownvalue.Null()),
				traceValue("allowed_models", knownvalue.SetSizeExact(1)),
				statecheck.ExpectKnownValue("data."+traceAddr, tfjsonpath.New("sampling_rate"), knownvalue.Float64Exact(0)),
			}},
			{Config: cfg(""), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("sampling_rate", knownvalue.Float64Exact(1)),
				statecheck.ExpectKnownValue("data."+traceAddr, tfjsonpath.New("sampling_rate"), knownvalue.Float64Exact(1)),
				traceValue("allowed_team_ids", knownvalue.Null()),
				traceValue("allowed_api_key_ids", knownvalue.Null()),
				traceValue("allowed_models", knownvalue.Null()),
				traceValue("secret_suffix", knownvalue.StringExact("1234")),
			}},
			{Config: cfg(""), PlanOnly: true},
		},
	})
	if n := h.fake.callCount("update_trace_export_destination"); n != 3 {
		t.Errorf("got %d updates, want drift repair, selection edit and clear", n)
	}
}

func TestTraceExportDestinationSelectionAdoption(t *testing.T) {
	h := newHarness(t)
	h.fake.destinations["existing"] = &fakeDestination{
		ID: "existing", Kind: "webhook", Name: "Existing", Enabled: false, Secret: "stored-1234",
		Config: map[string]any{"url": "https://collector.example.com/events"},
		Selection: map[string]any{
			"samplingRate": 0.0, "allowedTeamIds": []string{"00000000-0000-4000-8000-000000000001"},
			"allowedWorkspaceIds": []string{testCredentialScope},
			"allowedApiKeyIds":    []string{"00000000-0000-4000-8000-000000000002"}, "allowedModels": []string{"gpt-5.4"},
		},
	}
	// Legacy get responses omit selection entirely.
	h.fake.destinations["legacy"] = &fakeDestination{ID: "legacy", Kind: "otlp", Name: "Legacy", Enabled: true}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "update_trace_export_destination" && (len(in) != 2 || in["name"] != "Renamed") {
			t.Error("renaming an imported destination should only send its ID and name")
		}
	}
	cfg := func(name string) string {
		return h.config(`
import {
  to = aireserve_trace_export_destination.out
  id = "existing"
}
resource "aireserve_trace_export_destination" "out" {
  kind = "webhook"
  name = "` + name + `"
  url  = "https://collector.example.com/events"
}
data "aireserve_trace_export_destination" "legacy" { id = "legacy" }`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("Existing"), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("enabled", knownvalue.Bool(false)), traceValue("sampling_rate", knownvalue.Float64Exact(0)),
				statecheck.ExpectKnownValue("data.aireserve_trace_export_destination.legacy", tfjsonpath.New("sampling_rate"), knownvalue.Float64Exact(1)),
			}},
			{Config: cfg("Existing"), PlanOnly: true},
			{Config: cfg("Renamed"), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("enabled", knownvalue.Bool(false)), traceValue("sampling_rate", knownvalue.Float64Exact(0)),
				expectSet(traceAddr, "allowed_workspace_ids", testCredentialScope),
				traceValue("allowed_team_ids", knownvalue.SetSizeExact(1)),
				traceValue("allowed_api_key_ids", knownvalue.SetSizeExact(1)),
				traceValue("allowed_models", knownvalue.SetSizeExact(1)),
				traceValue("secret_suffix", knownvalue.StringExact("1234")),
			}},
		},
	})
	if h.fake.callCount("update_trace_export_destination") != 1 || h.fake.callCount("set_trace_export_destination_enabled") != 0 {
		t.Error("expected only a rename after import")
	}
}

func TestTraceExportDestinationPauseOrdering(t *testing.T) {
	h := newHarness(t)
	h.fake.onCall = func(op string, in map[string]any) {
		switch op {
		case "add_trace_export_destination":
			if in["enabled"] != false {
				t.Error("a paused destination must be disabled in its initial write")
			}
			if _, present := in["samplingRate"]; present {
				t.Error("an omitted sampling rate must leave the server default in place")
			}
		case "update_trace_export_destination":
			if h.fake.destinations[str(in, "destinationId")].Enabled {
				t.Error("a combined edit and toggle must edit while paused")
			}
		}
	}
	cfg := func(enabled, version, extra string) string {
		return h.config(`resource "aireserve_trace_export_destination" "out" {
  kind              = "webhook"
  name              = "Reports"
  url               = "https://collector.example.com/events"
  enabled           = ` + enabled + `
  secret_wo_version = "` + version + `"
  ` + extra + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("false", "1", `secret_wo = "webhook-test-secret-1234"`), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("enabled", knownvalue.Bool(false)), traceValue("sampling_rate", knownvalue.Float64Exact(1)),
			}},
			{Config: cfg("true", "1", "sampling_rate = 0.25"), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("enabled", knownvalue.Bool(true)), traceValue("sampling_rate", knownvalue.Float64Exact(0.25)),
			}},
			{Config: cfg("false", "1", "sampling_rate = 0"), ConfigStateChecks: []statecheck.StateCheck{
				traceValue("enabled", knownvalue.Bool(false)), traceValue("sampling_rate", knownvalue.Float64Exact(0)),
			}},
			// The server rejects clearing a webhook secret; do not resume.
			{Config: cfg("true", "2", "sampling_rate = 0"), ExpectError: regexpMust(`Only an otlp destination can run without a\s+secret`)},
		},
	})
	if n := h.fake.callCount("set_trace_export_destination_enabled"); n != 2 {
		t.Errorf("got %d toggles, want only the successful resume and pause", n)
	}
}

func TestTraceExportDestinationSelectionAfterPartialFailure(t *testing.T) {
	for _, fail := range []string{"update_trace_export_destination", "set_trace_export_destination_enabled", "get_trace_export_destination"} {
		t.Run(fail, func(t *testing.T) {
			h := newHarness(t)
			cfg := func(extra string) string {
				return h.config(`
resource "aireserve_trace_export_destination" "out" {
  kind = "otlp"
  name = "Reports"
  endpoint = "https://collector.example.com"
  ` + extra + `
}`)
			}
			paused := cfg("enabled = false")
			edit := cfg(`enabled = true
  sampling_rate = 0.25
  allowed_models = ["gpt-5.4"]`)
			editing := false
			h.fake.onCall = func(op string, in map[string]any) {
				if op == "update_trace_export_destination" {
					editing = true
				}
				if editing && op == fail {
					in["destinationId"] = "missing"
					h.fake.onCall = nil
				}
			}
			final := resource.TestStep{Config: paused, ConfigStateChecks: []statecheck.StateCheck{
				traceValue("allowed_models", knownvalue.Null()),
				traceValue("sampling_rate", knownvalue.Float64Exact(1)),
			}}
			if fail == "update_trace_export_destination" {
				// A rejected edit gives Terraform no ownership of a restriction
				// added independently before the next refresh.
				final.PreConfig = func() {
					h.fake.mu.Lock()
					defer h.fake.mu.Unlock()
					for _, d := range h.fake.destinations {
						d.Selection["allowedModels"] = []string{"gpt-5.4-mini"}
						d.Selection["samplingRate"] = 0.5
					}
				}
				final.ConfigStateChecks = []statecheck.StateCheck{
					expectSet(traceAddr, "allowed_models", "gpt-5.4-mini"),
					traceValue("sampling_rate", knownvalue.Float64Exact(0.5)),
				}
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				Steps: []resource.TestStep{
					{Config: paused},
					{Config: edit, ExpectError: regexpMust(fail + `\s+failed`)},
					final,
				},
			})
		})
	}
}

func TestTraceExportDestinationUndoPartialUpdateWithoutRefresh(t *testing.T) {
	const toggle = "set_trace_export_destination_enabled"
	const edit = "update_trace_export_destination"
	const read = "get_trace_export_destination"
	const paused = `enabled = false`
	const active = `enabled = true`
	const selection = `
  sampling_rate = 0.25
  allowed_models = ["gpt-5.4"]`
	for _, tc := range []struct {
		name, before, after, fail string
		toggles, edits            int
	}{
		{"pause then rejected edit", active, paused + selection, edit, 2, 1},
		{"resume then failed read", paused, active, read, 2, 0},
		{"edited then refused resume", paused, active + selection, toggle, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			cfg := func(attributes string) string {
				return h.config(`resource "aireserve_trace_export_destination" "out" {
  kind = "otlp"
  name = "Reports"
  endpoint = "https://collector.example.com"
  ` + attributes + `
}`)
			}
			started := false
			h.fake.onCall = func(op string, in map[string]any) {
				if op == toggle || op == edit {
					started = true
				}
				if started && op == tc.fail {
					in["destinationId"] = "missing"
					h.fake.onCall = nil
				}
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: h.factories,
				AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
				Steps: []resource.TestStep{
					{Config: cfg(tc.before)},
					{Config: cfg(tc.after), ExpectError: regexpMust(tc.fail + `\s+failed`)},
					// Undo from state alone. Never replay an edit that did not commit.
					{Config: cfg(tc.before), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(traceAddr, plancheck.ResourceActionUpdate),
					}}, ConfigStateChecks: []statecheck.StateCheck{
						traceValue("enabled", knownvalue.Bool(tc.before == active)),
						traceValue("sampling_rate", knownvalue.Float64Exact(1)),
						traceValue("allowed_models", knownvalue.Null()),
					}},
				},
			})
			if got := h.fake.callCount(toggle); got != tc.toggles {
				t.Errorf("got %d toggles, want %d", got, tc.toggles)
			}
			if got := h.fake.callCount(edit); got != tc.edits {
				t.Errorf("got %d edits, want %d", got, tc.edits)
			}
		})
	}
}

func TestTraceExportDestinationRetryResumeWithoutRefresh(t *testing.T) {
	h := newHarness(t)
	paused := h.config(`resource "aireserve_trace_export_destination" "out" {
  kind = "otlp"
  name = "Reports"
  endpoint = "https://collector.example.com"
  enabled = false
}`)
	updated := h.config(`resource "aireserve_trace_export_destination" "out" {
  kind = "otlp"
  name = "Updated"
  endpoint = "https://new-collector.example.com"
  secret_wo = "example-token-1234"
  secret_wo_version = "1"
  allowed_models = ["gpt-5.4"]
  enabled = true
}`)
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "set_trace_export_destination_enabled" {
			in["destinationId"] = "missing"
			h.fake.onCall = nil
		}
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		AdditionalCLIOptions:     &resource.AdditionalCLIOptions{Plan: resource.PlanOptions{NoRefresh: true}},
		Steps: []resource.TestStep{
			{Config: paused},
			{Config: updated, ExpectError: regexpMust(`set_trace_export_destination_enabled\s+failed`)},
			{Config: updated, ConfigStateChecks: []statecheck.StateCheck{
				traceValue("enabled", knownvalue.Bool(true)),
				traceValue("name", knownvalue.StringExact("Updated")),
				traceValue("endpoint", knownvalue.StringExact("https://new-collector.example.com")),
				traceValue("secret_wo", knownvalue.Null()),
				traceValue("secret_wo_version", knownvalue.StringExact("1")),
				traceValue("secret_suffix", knownvalue.StringExact("1234")),
				expectSet(traceAddr, "allowed_models", "gpt-5.4"),
			}},
		},
	})
	if h.fake.callCount("update_trace_export_destination") != 1 || h.fake.callCount("set_trace_export_destination_enabled") != 2 {
		t.Fatal("retry should only resume delivery, not replay the patch or rotate the secret again")
	}
}

func TestTraceExportDestinationSelectionValidation(t *testing.T) {
	h := newHarness(t)
	cfg := func(filter string) string {
		return h.config(`resource "aireserve_trace_export_destination" "out" {
  kind     = "otlp"
  name     = "Reports"
  endpoint = "https://collector.example.com"
  ` + filter + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: cfg("sampling_rate = -0.1"), PlanOnly: true, ExpectError: regexpMust(`sampling_rate[\s\S]*between 0[\s\S]*1`)},
			{Config: cfg("sampling_rate = 1.1"), PlanOnly: true, ExpectError: regexpMust(`sampling_rate[\s\S]*between 0[\s\S]*1`)},
			{Config: cfg("allowed_api_key_ids = []"), PlanOnly: true, ExpectError: regexpMust(`allowed_api_key_ids[\s\S]*at least 1`)},
			{Config: cfg(`allowed_workspace_ids = ["default"]`), PlanOnly: true, ExpectError: regexpMust(`allowed_workspace_ids[\s\S]*UUID`)},
			{Config: cfg(`allowed_models = [for i in range(101) : "model-${i}"]`), PlanOnly: true, ExpectError: regexpMust(`allowed_models[\s\S]*at most 100`)},
			{Config: cfg("allowed_models = []"), PlanOnly: true, ExpectError: regexpMust(`allowed_models[\s\S]*at least 1`)},
		},
	})
}
