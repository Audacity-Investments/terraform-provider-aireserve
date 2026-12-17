package provider

import (
	"context"
	"encoding/json"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Match metering/cidr: bare hosts become /32 or /128, ranges have host
// bits masked, and IPv4-mapped hosts (but not ranges) unwrap to IPv4.
func canonicalIP(entry string) string {
	entry = strings.TrimSpace(entry)
	if addr, err := netip.ParseAddr(entry); err == nil && addr.Zone() == "" {
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()).String()
	}
	if prefix, err := netip.ParsePrefix(entry); err == nil && !prefix.Addr().Is4In6() {
		return prefix.Masked().String()
	}
	return ""
}

var countryCode = regexp.MustCompile(`^[A-Za-z]{2}$`)

func canonicalCountry(entry string) string {
	entry = strings.TrimSpace(entry)
	if !countryCode.MatchString(entry) {
		return ""
	}
	return strings.ToUpper(entry)
}

// Terraform must keep the user's spelling while it describes exactly the
// stored set. A server-side change to that set must still surface as drift.
func networkSet(prior types.Set, stored []string, canonical func(string) string) types.Set {
	if known(prior) {
		var normalized []string
		for _, entry := range prior.Elements() {
			value := canonical(entry.(types.String).ValueString())
			if !slices.Contains(normalized, value) {
				normalized = append(normalized, value)
			}
		}
		if sameStrings(normalized, stored) {
			return prior
		}
	}
	return stringSet(stored)
}

func validateNetworkList(name string, values types.Set, canonical func(string) string, problem string, diags *diag.Diagnostics) {
	for _, entry := range values.Elements() {
		if !entry.IsUnknown() && canonical(entry.(types.String).ValueString()) == "" {
			diags.AddAttributeError(path.Root(name), "Invalid "+name+" entry", problem)
			return
		}
	}
}

// A mint-only change exposes the prior lists even when refresh is disabled
// and an older provider wrote the state without private markers.
func replaceAPIKey(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	// Imported keys have no secret in state. A missing owner or category in
	// the adopting config must not revoke someone else's working key.
	var secret types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("key"), &secret)...)
	if secret.IsNull() {
		resp.Diagnostics.AddAttributeError(req.Path, "Cannot replace an imported API key",
			"Match the key's existing mint-only settings. To issue a different key, declare it at a separate resource address.")
		return
	}
	var workspace types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("workspace_id"), &workspace)...)
	requireReplacementWorkspace(workspace, &resp.Diagnostics)
	requireReplacementExpiry(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.RequiresReplace = true
	for _, field := range []string{"ip_allowlist", "allowed_countries"} {
		var prior, config types.Set
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(field), &prior)...)
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(field), &config)...)
		// Even a newly added set can contain unresolved entries.
		if len(prior.Elements()) > 0 || !config.IsNull() {
			requireReplacementList(field, config, &resp.Diagnostics)
		}
	}
}

// An in-place update can recheck the workspace at apply. A replacement
// can revoke the key before the dependency providing its ID resolves.
func requireReplacementWorkspace(workspace types.String, diags *diag.Diagnostics) {
	if workspace.IsUnknown() {
		diags.AddAttributeError(path.Root("workspace_id"), "Immutable credential workspace",
			"Resolve `workspace_id` before replacing this API key. Apply the dependency change separately or declare a new key at a different resource address.")
	}
}

func requireReplacementList(field string, list types.Set, diags *diag.Diagnostics) {
	switch {
	case list.IsNull():
		diags.AddAttributeError(path.Root(field), "Replacement would drop a network restriction",
			"Declare `"+field+"` for the replacement key. Use `[]` only to explicitly remove this restriction.")
	case list.IsUnknown() || slices.ContainsFunc(list.Elements(), attr.Value.IsUnknown):
		// The set can resolve to null, or an entry can fail validation,
		// after Terraform has already revoked the old key.
		diags.AddAttributeError(path.Root(field), "Unknown replacement network restriction",
			"Resolve `"+field+"` before replacing this key, or declare a separate key first.")
	}
}

const priorAPIKey = "prior_api_key"

// With -replace, Terraform skips replaceAPIKey on unchanged attributes and
// replans as a create without prior attributes. Private state distinguishes
// an existing key (even one with no restrictions) from a first mint.
func (m *apiKeyModel) rememberReplacementGuards(ctx context.Context, private privateWriter, diags *diag.Diagnostics) {
	diags.Append(private.SetKey(ctx, priorAPIKey, []byte("true"))...)
	for field, list := range map[string]types.Set{"ip_allowlist": m.IPAllowlist, "allowed_countries": m.AllowedCountries} {
		var marker []byte
		if len(list.Elements()) > 0 {
			marker = []byte("true")
		}
		diags.Append(private.SetKey(ctx, field, marker)...)
	}
}

func (cfg *apiKeyModel) checkForcedReplacement(ctx context.Context, req resource.ModifyPlanRequest, diags *diag.Diagnostics) {
	prior, d := req.Private.GetKey(ctx, priorAPIKey)
	diags.Append(d...)
	if len(prior) > 0 {
		requireReplacementWorkspace(cfg.WorkspaceID, diags)
		requireReplacementExpiry(ctx, req.Plan, diags)
	}
	check := func(field string, list types.Set) {
		marker, d := req.Private.GetKey(ctx, field)
		diags.Append(d...)
		if len(marker) > 0 || (len(prior) > 0 && !list.IsNull()) {
			requireReplacementList(field, list, diags)
		}
	}
	check("ip_allowlist", cfg.IPAllowlist)
	check("allowed_countries", cfg.AllowedCountries)
}

// Mint and update use the same fields. Omission preserves the current
// restriction (including on import); only an explicit [] clears it.
func (plan *apiKeyModel) networkInput(ctx context.Context, input map[string]any, prior *apiKeyModel, diags *diag.Diagnostics) {
	if known(plan.IPAllowlist) && (prior == nil || !plan.IPAllowlist.Equal(prior.IPAllowlist)) {
		input["ipAllowlist"] = setStrings(ctx, plan.IPAllowlist, diags)
	}
	if known(plan.AllowedCountries) && (prior == nil || !plan.AllowedCountries.Equal(prior.AllowedCountries)) {
		input["allowedCountries"] = setStrings(ctx, plan.AllowedCountries, diags)
	}
}

func (r *apiKeyResource) setNetworkRules(ctx context.Context, plan, prior *apiKeyModel, diags *diag.Diagnostics) bool {
	input := map[string]any{"keyId": plan.ID.ValueString()}
	plan.networkInput(ctx, input, prior, diags)
	if diags.HasError() {
		return false
	}
	if len(input) == 1 {
		return true
	}
	// A requested clear must be echoed as null or [] before we resume.
	// Decoding straight into []string would also accept an omitted field.
	var stored map[string]json.RawMessage
	if _, ok := call(ctx, r.client, "set_api_key_network_rules", input, &stored, diags); !ok {
		return false
	}
	confirmed := func(field string, want types.Set, canonical func(string) string) bool {
		if _, requested := input[field]; !requested {
			return true
		}
		raw, present := stored[field]
		var entries []string
		if !present || json.Unmarshal(raw, &entries) != nil || !networkSet(want, entries, canonical).Equal(want) {
			diags.AddError("Network rules did not take effect", "AI Reserve did not confirm the requested `"+field+"` value. Check the key before using it.")
			return false
		}
		return true
	}
	return confirmed("ipAllowlist", plan.IPAllowlist, canonicalIP) && confirmed("allowedCountries", plan.AllowedCountries, canonicalCountry)
}
