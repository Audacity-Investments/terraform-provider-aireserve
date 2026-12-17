package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// An imported credential is manageable by ID without knowing its value. The
// admin API has no partial credential write: a reconnect also replaces the
// secret. Never let an unrelated edit (or dropping the version) do that.
func checkCredentialPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, idField, secretField string, connectionFields ...string) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var secret, revision types.String
	versionField := secretField + "_version"
	d := &resp.Diagnostics
	d.Append(req.Config.GetAttribute(ctx, path.Root(secretField), &secret)...)
	d.Append(req.Plan.GetAttribute(ctx, path.Root(versionField), &revision)...)
	changed := func(field string) bool {
		var before, after types.String
		d.Append(req.State.GetAttribute(ctx, path.Root(field), &before)...)
		d.Append(req.Plan.GetAttribute(ctx, path.Root(field), &after)...)
		return !after.IsUnknown() && !after.Equal(before)
	}
	create := req.State.Raw.IsNull()
	// Replacement would delete the working credential before createOnly can
	// report a conflict in the new slot. Keep rotation within one identity.
	if !create && changed(idField) {
		d.AddAttributeError(path.Root(idField), "Immutable credential type",
			"Use a separate resource address for a different "+idField+". Create or import it before removing the original credential.")
		return
	}
	if !create && revision.IsUnknown() {
		// Terraform checks the plan again when the rotation decision is known.
		return
	}
	rotate := !create && !revision.IsNull() && changed(versionField)
	if create || rotate {
		if secret.IsNull() || (known(secret) && secret.ValueString() == "") {
			d.AddAttributeError(path.Root(secretField), "Missing credential", "Supply "+secretField+" to create or rotate the credential. To adopt the existing credential, import by ID and omit both the secret and its version.")
		}
		return
	}
	for _, field := range connectionFields {
		if changed(field) {
			d.AddAttributeError(path.Root(versionField), "New credential version required", "Changing "+field+" reconnects the whole account. Set "+secretField+" and change "+versionField+" together to confirm.")
			return
		}
	}
}

// Terraform plans the create half of -replace with null prior state.
// Check the new write's capabilities before removing a working credential.
// A plain destroy must still work without permission to create one.
func checkCredentialCreate(ctx context.Context, client *admin.Client, op string, workspace types.String, policy bool, resp *resource.ModifyPlanResponse) {
	if resp.Diagnostics.HasError() {
		return
	}
	fields := []string{"createOnly"}
	if !workspace.IsNull() {
		fields = append(fields, "workspaceId")
	}
	if policy {
		fields = append(fields, providerPolicyInputs...)
	}
	if err := client.RequireInputs(ctx, op, fields); err != nil {
		resp.Diagnostics.AddError("Cannot verify AI Reserve controls", err.Error())
	}
}

func (r *cloudAccountResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	checkCredentialPlan(ctx, req, resp, "platform", "secret_wo", "auth_kind", "host", "location", "region", "access_key_id", "tenant_id", "entra_client_id", "subscription_id", "resource_group", "account_name")
	if !req.Plan.Raw.IsNull() && req.State.Raw.IsNull() {
		var workspace types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("workspace_id"), &workspace)...)
		checkCredentialCreate(ctx, r.client, "connect_cloud_account", workspace, false, resp)
	}
}

func (r *providerKeyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	checkCredentialPlan(ctx, req, resp, "model_provider", "key_wo")
	if !req.Plan.Raw.IsNull() && req.State.Raw.IsNull() {
		var config providerKeyModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
		checkCredentialCreate(ctx, r.client, "set_provider_key", config.WorkspaceID, config.policyConfigured(), resp)
	}
}
