package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestTraceExportDestinationLifecycle(t *testing.T) {
	h := newHarness(t)
	otlp := func(name, secret, version, enabled string) string {
		return h.config(`
resource "aireserve_trace_export_destination" "hc" {
  kind              = "otlp"
  name              = "` + name + `"
  endpoint          = "https://api.honeycomb.io"
  auth_header       = "x-honeycomb-team"
  secret_wo         = "` + secret + `"
  secret_wo_version = "` + version + `"
  enabled           = ` + enabled + `
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: otlp("Honeycomb", "hc-token-aaaa", "1", "true"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("has_secret"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("aaaa")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					// Write-only: the secret is never in state, even as a sensitive value.
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("secret_wo"), knownvalue.Null()),
				},
			},
			// A changed secret with the same version is invisible: no update call.
			{
				Config:   otlp("Honeycomb", "hc-token-bbbb", "1", "true"),
				PlanOnly: true,
			},
			// Rotate: bump the version, the new value is sent, the suffix proves it landed.
			{
				Config: otlp("Honeycomb", "hc-token-bbbb", "2", "true"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("bbbb")),
				},
			},
			// Rename and pause.
			{
				Config: otlp("Honeycomb prod", "hc-token-bbbb", "2", "false"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("name"), knownvalue.StringExact("Honeycomb prod")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.hc", tfjsonpath.New("enabled"), knownvalue.Bool(false)),
				},
			},
			{
				ResourceName:            "aireserve_trace_export_destination.hc",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"secret_wo_version"},
			},
		},
	})
	if n := h.fake.callCount("add_trace_export_destination"); n != 1 {
		t.Errorf("add called %d times, want 1", n)
	}
	if n := h.fake.callCount("update_trace_export_destination"); n != 2 {
		t.Errorf("update called %d times, want 2 (rotate, rename)", n)
	}
	if n := h.fake.callCount("set_trace_export_destination_enabled"); n != 1 {
		t.Errorf("set enabled called %d times, want 1", n)
	}
	if n := h.fake.callCount("remove_trace_export_destination"); n != 1 {
		t.Errorf("remove called %d times, want 1", n)
	}
}

func TestTraceExportDestinationDatadogAndKindChangeReplaces(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_trace_export_destination" "dd" {
  kind    = "datadog"
  name    = "Datadog"
  site    = "datadoghq.eu"
  service = "gateway"
  tags    = ["env:prod", "team:platform"]
  secret_wo = "dd-api-key-1234"
}
data "aireserve_trace_export_destination" "dd" { id = aireserve_trace_export_destination.dd.id }`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.dd", tfjsonpath.New("service"), knownvalue.StringExact("gateway")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.dd", tfjsonpath.New("tags"), knownvalue.ListExact([]knownvalue.Check{
						knownvalue.StringExact("env:prod"), knownvalue.StringExact("team:platform"),
					})),
					statecheck.ExpectKnownValue("data.aireserve_trace_export_destination.dd", tfjsonpath.New("site"), knownvalue.StringExact("datadoghq.eu")),
					statecheck.ExpectKnownValue("data.aireserve_trace_export_destination.dd", tfjsonpath.New("has_secret"), knownvalue.Bool(true)),
				},
			},
			{
				Config: h.config(`
resource "aireserve_trace_export_destination" "dd" {
  kind   = "webhook"
  name   = "Datadog"
  url    = "https://hooks.example.com/aireserve"
  secret_wo = "webhook-signing-secret-1234"
}`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.dd", tfjsonpath.New("kind"), knownvalue.StringExact("webhook")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.dd", tfjsonpath.New("site"), knownvalue.Null()),
				},
			},
		},
	})
	if n := h.fake.callCount("add_trace_export_destination"); n != 2 {
		t.Errorf("add called %d times, want 2 (kind change replaces)", n)
	}
}

func TestTraceExportDestinationSecretRequiredIsTheServersWord(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
resource "aireserve_trace_export_destination" "dd" {
  kind = "datadog"
  name = "Datadog"
  site = "datadoghq.com"
}`),
			ExpectError: regexpMust(`add_trace_export_destination failed[\s\S]*datadog needs secret[\s\S]*invalid_input`),
		}},
	})
}
