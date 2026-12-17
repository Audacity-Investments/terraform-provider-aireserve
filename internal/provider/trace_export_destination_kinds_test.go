package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestTraceExportDestinationLangfusePresetImport(t *testing.T) {
	h := newHarness(t)
	const endpoint = "https://cloud.langfuse.com/api/public/otel"
	h.fake.destinations["spans"] = &fakeDestination{
		ID: "spans", Name: "Spans", Kind: "otlp", Enabled: true, Secret: "fixture-only-5678",
		Config: map[string]any{"endpoint": endpoint, "langfuseProjectId": "project-1"},
	}
	h.fake.onCall = func(op string, in map[string]any) {
		if op == "update_trace_export_destination" && (len(in) != 2 || in["destinationId"] != "spans" || in["samplingRate"] != 0.25) {
			t.Error("sampling change must not resubmit the preset or its secret")
		}
	}
	config := func(sampling string) string {
		return h.config(`
import {
  to = aireserve_trace_export_destination.out
  id = "spans"
}
resource "aireserve_trace_export_destination" "out" {
  kind = "otlp"
  name = "Spans"
  ` + sampling + `
}`)
	}
	checks := []statecheck.StateCheck{
		traceValue("langfuse_project_id", knownvalue.StringExact("project-1")),
		traceValue("endpoint", knownvalue.StringExact(endpoint)),
		traceValue("secret_wo", knownvalue.Null()),
		traceValue("secret_suffix", knownvalue.StringExact("5678")),
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{Config: config(""), ConfigStateChecks: checks},
			{Config: config("sampling_rate = 0.25"), ConfigStateChecks: checks},
			{Config: config("sampling_rate = 0.25"), PlanOnly: true},
		},
	})
	if h.fake.callCount("update_trace_export_destination") != 1 {
		t.Fatal("expected exactly one sampling change after import")
	}
}

func TestTraceExportDestinationReadsPublicSettings(t *testing.T) {
	h := newHarness(t)
	const base = "https://cloud.langfuse.com"
	for _, d := range []fakeDestination{
		{ID: "ingestion", Kind: "langfuse", Config: map[string]any{"baseUrl": base, "publicKey": "pk-lf-1234"}},
		{ID: "spans", Kind: "otlp", Config: map[string]any{"endpoint": base + "/api/public/otel", "langfuseProjectId": "project-1"}},
		{ID: "lake", Kind: "s3", Config: map[string]any{"bucket": "trace-lake", "region": "auto", "prefix": "prod/", "endpoint": "https://objects.example.com"}},
		{ID: "runs", Kind: "langsmith", Config: map[string]any{"endpoint": "https://api.smith.langchain.com", "project": "production"}},
	} {
		d.Name, d.Secret = d.ID, "fixture-only-5678"
		h.fake.destinations[d.ID] = &d
	}
	value := func(id, field, expected string) statecheck.StateCheck {
		return statecheck.ExpectKnownValue("data.aireserve_trace_export_destination."+id, tfjsonpath.New(field), knownvalue.StringExact(expected))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{{
			Config: h.config(`
data "aireserve_trace_export_destination" "ingestion" { id = "ingestion" }
data "aireserve_trace_export_destination" "spans" { id = "spans" }
data "aireserve_trace_export_destination" "lake" { id = "lake" }
data "aireserve_trace_export_destination" "runs" { id = "runs" }`),
			ConfigStateChecks: []statecheck.StateCheck{
				value("ingestion", "base_url", base),
				value("ingestion", "public_key", "pk-lf-1234"),
				value("spans", "langfuse_project_id", "project-1"),
				value("spans", "endpoint", base+"/api/public/otel"),
				value("lake", "bucket", "trace-lake"),
				value("lake", "region", "auto"),
				value("lake", "prefix", "prod/"),
				value("lake", "endpoint", "https://objects.example.com"),
				value("lake", "secret_suffix", "5678"),
				value("runs", "project", "production"),
				value("runs", "endpoint", "https://api.smith.langchain.com"),
				statecheck.ExpectKnownValue("data.aireserve_trace_export_destination.spans", tfjsonpath.New("public_key"), knownvalue.Null()),
				statecheck.ExpectKnownValue("data.aireserve_trace_export_destination.ingestion", tfjsonpath.New("langfuse_project_id"), knownvalue.Null()),
			},
		}},
	})
}

// The three destination kinds added in December 2026: each with its own
// settings, the server's defaults read back without a plan diff, and the S3
// credential as one write-only string.
func TestTraceExportDestinationLangfuseS3LangSmith(t *testing.T) {
	h := newHarness(t)
	cfg := func(prefix string) string {
		return h.config(`
resource "aireserve_trace_export_destination" "lf" {
  kind              = "langfuse"
  name              = "Langfuse"
  public_key        = "pk-lf-1234"
  secret_wo         = "sk-lf-aaaa"
  secret_wo_version = "1"
}

resource "aireserve_trace_export_destination" "lake" {
  kind              = "s3"
  name              = "Trace lake"
  bucket            = "acme-ai-traces"
  region            = "eu-west-1"` + prefix + `
  secret_wo         = "AKIAEXAMPLE:wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
  secret_wo_version = "1"
}

resource "aireserve_trace_export_destination" "ls" {
  kind              = "langsmith"
  name              = "LangSmith"
  endpoint          = "https://eu.api.smith.langchain.com"
  project           = "gateway-prod"
  secret_wo         = "lsv2_pt_bbbb"
  secret_wo_version = "1"
}`)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: cfg(""),
				ConfigStateChecks: []statecheck.StateCheck{
					// Defaults the server filled in are read back.
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.lf", tfjsonpath.New("base_url"), knownvalue.StringExact("https://cloud.langfuse.com")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.lf", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("aaaa")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.lake", tfjsonpath.New("prefix"), knownvalue.StringExact("aireserve-traces/")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.lake", tfjsonpath.New("endpoint"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.lake", tfjsonpath.New("secret_suffix"), knownvalue.StringExact("EKEY")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.ls", tfjsonpath.New("endpoint"), knownvalue.StringExact("https://eu.api.smith.langchain.com")),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.ls", tfjsonpath.New("project"), knownvalue.StringExact("gateway-prod")),
					// The otlp and datadog fields stay null on these kinds.
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.lf", tfjsonpath.New("site"), knownvalue.Null()),
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.ls", tfjsonpath.New("auth_header"), knownvalue.Null()),
				},
			},
			// Defaults read back do not plan a change.
			{Config: cfg(""), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			// A declared prefix is stored folder-style by the server (`llm/traces/`);
			// state keeps it as declared, so the next plan is empty.
			{
				Config: cfg(`
  prefix            = "llm/traces"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("aireserve_trace_export_destination.lake", tfjsonpath.New("prefix"), knownvalue.StringExact("llm/traces")),
				},
			},
			{
				Config: cfg(`
  prefix            = "llm/traces"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			// Changed in the portal: drift.
			{
				PreConfig: func() {
					h.fake.mu.Lock()
					for _, d := range h.fake.destinations {
						if d.Kind == "s3" {
							d.Config["prefix"] = "other/"
						}
					}
					h.fake.mu.Unlock()
				},
				Config: cfg(`
  prefix            = "llm/traces"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("aireserve_trace_export_destination.lake", plancheck.ResourceActionUpdate)},
				},
			},
			// Import reads the stored form, which differs from the declared one.
			{
				ResourceName:            "aireserve_trace_export_destination.lake",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"secret_wo_version", "prefix"},
			},
		},
	})
	if n := h.fake.callCount("add_trace_export_destination"); n != 3 {
		t.Errorf("add called %d times, want 3", n)
	}
	if n := h.fake.callCount("update_trace_export_destination"); n != 2 {
		t.Errorf("update called %d times, want 2 (the prefix, then the drift repair)", n)
	}
}

// The server's shape rules reach the plan as its own words: a kind without
// its required field, and an S3 credential that is not a pair.
func TestTraceExportDestinationKindRefusals(t *testing.T) {
	h := newHarness(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: h.factories,
		Steps: []resource.TestStep{
			{
				Config: h.config(`
resource "aireserve_trace_export_destination" "ls" {
  kind      = "langsmith"
  name      = "LangSmith"
  secret_wo = "lsv2_pt_bbbb"
}`),
				ExpectError: regexpMust(`add_trace_export_destination failed[\s\S]*langsmith needs project`),
			},
			{
				Config: h.config(`
resource "aireserve_trace_export_destination" "lake" {
  kind      = "s3"
  name      = "Trace lake"
  bucket    = "acme-ai-traces"
  region    = "eu-west-1"
  secret_wo = "just-a-secret-key"
}`),
				ExpectError: regexpMust(`add_trace_export_destination failed[\s\S]*ACCESS_KEY_ID:SECRET_ACCESS_KEY`),
			},
			{
				Config: h.config(`
resource "aireserve_trace_export_destination" "x" {
  kind = "honeycomb"
  name = "Honeycomb"
}`),
				ExpectError: regexpMust(`kind value must be one of`),
			},
		},
	})
}
