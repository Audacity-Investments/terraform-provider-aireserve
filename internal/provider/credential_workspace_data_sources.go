package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func newCredentialWorkspaceDataSource() datasource.DataSource {
	type workspace struct {
		ID        types.String `tfsdk:"id"`
		Name      types.String `tfsdk:"name"`
		IsDefault types.Bool   `tfsdk:"is_default"`
		UserIDs   types.Set    `tfsdk:"user_ids"`
		TeamIDs   types.Set    `tfsdk:"team_ids"`
	}
	return &lookupDataSource[workspace]{
		suffix: "credential_workspace",
		description: "One credential workspace by UUID (`get_credential_workspace`). Only direct grants are listed, " +
			"not implicit access to `default` or users who have access through a team.",
		attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Workspace UUID in lowercase, or the organization UUID for `default`.",
				Required:            true,
				Validators:          []validator.String{credentialWorkspaceIDCheck},
			},
			"name":       cString("Workspace name."),
			"is_default": cBool("Whether this is the organization's read-only default workspace."),
			"user_ids":   schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Directly granted user UUIDs."},
			"team_ids":   schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Directly granted team UUIDs."},
		},
		read: func(ctx context.Context, client *admin.Client, m *workspace, diags *diag.Diagnostics) {
			read, err := getCredentialWorkspace(ctx, client, m.ID.ValueString())
			if err != nil {
				diags.AddError("AI Reserve get_credential_workspace failed", err.Error())
				return
			}
			m.Name = types.StringValue(read.Name)
			m.IsDefault = types.BoolValue(*read.IsDefault)
			m.UserIDs, m.TeamIDs = stringSet(read.UserIDs), stringSet(read.TeamIDs)
		},
	}
}

func newCredentialWorkspacesDataSource() datasource.DataSource {
	return &listDataSource{
		suffix:      "credential_workspaces",
		description: "All credential workspaces in the organization, including `default` (`list_credential_workspaces`, all pages).",
		attributes: map[string]schema.Attribute{
			"workspaces": cRows("Workspaces in server order.", map[string]schema.Attribute{
				"id":         cString("Workspace UUID. The default workspace uses the organization UUID."),
				"name":       cString("Workspace name."),
				"is_default": cBool("Whether this is the organization's read-only default workspace."),
			}),
			"total_count": cInt("Number of workspaces, including the default."),
		},
		read: listCredentialWorkspaces,
	}
}

func listCredentialWorkspaces(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) any {
	rows := []credentialWorkspaceSummary{}
	seen := make(map[string]bool)
	for page := 1; ; page++ {
		var read struct {
			Workspaces []credentialWorkspaceSummary `json:"workspaces"`
			Page       int                          `json:"page"`
			TotalCount int                          `json:"totalCount"`
			Truncated  bool                         `json:"truncated"`
		}
		if _, ok := call(ctx, client, "list_credential_workspaces", map[string]any{"page": page}, &read, diags); !ok {
			return nil
		}
		count := len(rows) + len(read.Workspaces)
		if read.Page != page || read.Workspaces == nil || (read.Truncated && len(read.Workspaces) == 0) ||
			count > read.TotalCount || read.Truncated != (count < read.TotalCount) {
			diags.AddError("Incomplete credential workspace list", "AI Reserve did not return the requested page or a consistent workspace count. Retry the read.")
			return nil
		}
		for _, w := range read.Workspaces {
			if !credentialWorkspaceUUID.MatchString(w.ID) || w.Name == "" || w.IsDefault == nil || seen[w.ID] {
				diags.AddError("Invalid credential workspace list", "AI Reserve returned an incomplete or repeated workspace. Retry the read.")
				return nil
			}
			seen[w.ID] = true
			rows = append(rows, w)
		}
		if !read.Truncated {
			return struct {
				ID         string                       `tfsdk:"id"`
				Workspaces []credentialWorkspaceSummary `tfsdk:"workspaces"`
				TotalCount int                          `tfsdk:"total_count"`
			}{organizationID, rows, read.TotalCount}
		}
	}
}
