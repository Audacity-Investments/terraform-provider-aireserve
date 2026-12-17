# Terraform Provider for AI Reserve

Manage an AI Reserve organization as code: teams, members, budgets and spend
caps, rate limits, API keys and network rules, OIDC federation policies,
credential workspaces and grants, provider keys and cloud accounts, model access and jurisdiction policies,
data rules, request guardrails, chat history retention, routing,
branding, organization settings, trace export destinations (OTLP, webhook,
Datadog, Langfuse, S3, LangSmith) and what the groups your identity provider
pushes through SCIM grant.
Every resource is one or more operations on the
[admin API](https://docs.aireserve.com/capabilities/admin-api), run as the
management token's owner. Every change lands in the organization's activity log.

Use Terraform 1.11.1 or newer. If upgrading from 0.1.0, follow the
[trace secret migration](./CHANGELOG.md#upgrading-from-010) before planning.
The new operations require a matching gateway deployment. The provider
cannot add server capabilities or grant permissions to the caller.

```hcl
terraform {
  required_version = ">= 1.11.1"
  required_providers {
    aireserve = {
      source  = "Audacity-Investments/aireserve"
      version = "~> 0.6.0"
    }
  }
}

provider "aireserve" {} # AIRESERVE_MCP_TOKEN, or workload identity: AIRESERVE_FEDERATION_POLICY_ID + AIRESERVE_OIDC_TOKEN

resource "aireserve_team" "platform" {
  name = "Platform"
}

resource "aireserve_team_budget" "platform" {
  team_id        = aireserve_team.platform.id
  allocation_usd = 5000
}

resource "aireserve_api_key" "ci" {
  name    = "CI pipeline"
  team_id = aireserve_team.platform.id
}

output "ci_key" {
  value     = aireserve_api_key.ci.key
  sensitive = true
}
```

| Resource | Admin operations |
|---|---|
| `aireserve_team` | `create_team`, `get_team`, `rename_team`, `delete_team` |
| `aireserve_team_budget` | `set_team_cap`, `remove_team_cap` |
| `aireserve_credential_workspace` | `create_credential_workspace`, `get_credential_workspace`, `rename_credential_workspace`, `delete_credential_workspace` |
| `aireserve_credential_workspace_grant` | `get_credential_workspace`, `set_credential_workspace_grant` |
| `aireserve_api_key` | `create_client_api_key` / `create_team_api_key`, `get_client_api_key`, `set_api_key_paused`, `set_api_key_compaction`, `set_api_key_byok_mode`, `set_api_key_limit`, `set_api_key_expiry`, `set_api_key_tags`, `set_api_key_rate_limit`, `set_api_key_network_rules`, `revoke_client_api_key` |
| `aireserve_federation_policy` | `create_federation_policy`, `get_federation_policy`, `delete_federation_policy` |
| `aireserve_trace_export_destination` | `add_trace_export_destination`, `update_trace_export_destination`, `set_trace_export_destination_enabled`, `remove_trace_export_destination` |
| `aireserve_member` | `invite_user`, `get_org_user`, `update_member_profile`, `set_user_org_role`, `assign_member_team`, `set_member_active` |
| `aireserve_user_spend_cap` | `set_user_spend_cap`, `get_user_spend_cap`, `remove_user_spend_cap` |
| `aireserve_customer_budget` | `set_customer_budget`, `get_customer_budget`, `remove_customer_budget` |
| `aireserve_organization_spend_cap` (singleton `organization`) | `set_client_spend_cap`, `get_client_spend_summary` |
| `aireserve_unassigned_pool_cap` (singleton `unassigned`) | `set_unassigned_pool_cap`, `get_team_allocations`, `remove_unassigned_pool_cap` |
| `aireserve_provider_key` | `set_provider_key`, `set_provider_key_policy`, `get_provider_key`, `remove_provider_key` |
| `aireserve_cloud_account` | `connect_cloud_account`, `get_cloud_account`, `disconnect_cloud_account` |
| `aireserve_team_model_policy`, `aireserve_user_model_policy`, `aireserve_api_key_model_policy`, `aireserve_customer_model_policy` | `set_*_model_policy`, `get_*_model_policy` |
| `aireserve_team_data_rules`, `aireserve_member_data_rules`, `aireserve_api_key_data_rules` | `set_*_data_rules`, `get_*_data_rules` |
| `aireserve_team_chat_history`, `aireserve_member_chat_history` | `set_*_chat_history`, `get_*_chat_history` |
| `aireserve_organization_branding` (singleton `organization`) | `set_whitelabeling`, `set_window_title`, `get_org_branding` |
| `aireserve_routing` (singleton `organization`) | `set_org_default_model`, `update_provider_preference`, `update_tier_routing`, `update_router_selections`, `update_router_tuning`, `set_router_endpoint`, `clear_router_endpoint`, `get_routing_overview` |
| `aireserve_organization_settings` (singleton `organization`) | `update_org_context`, `update_org_instructions`, `set_content_logging`, `set_content_retention`, `set_compaction_default`, `set_org_data_rules`, `get_org_settings` |
| `aireserve_model_governance` (singleton `organization`) | `set_model_governance`, `set_allowed_providers`, `set_blocked_providers`, `get_model_governance` |
| `aireserve_model_jurisdiction_policy` (singleton `organization`) | `get_model_jurisdiction_policy`, `set_model_jurisdiction_policy` |
| `aireserve_scim_group_mapping` | `set_scim_group_mapping`, `get_scim_group_mapping`, `remove_scim_group_mapping` |
| `aireserve_scim_org_role_mapping` | `set_scim_org_role_mapping`, `list_scim_org_role_mappings`, `remove_scim_org_role_mapping` |
| `aireserve_scim_role_mapping_enabled` (singleton `organization`) | `get_scim_directory`, `list_scim_org_role_mappings`, `list_scim_groups`, `set_scim_role_mapping_enabled` |

| Data source | Admin operation |
|---|---|
| `aireserve_team`, `aireserve_api_key`, `aireserve_trace_export_destination` | `get_team`, `get_client_api_key`, `get_trace_export_destination` |
| `aireserve_teams` | `get_team_allocations` |
| `aireserve_credential_workspace`, `aireserve_credential_workspaces` | `get_credential_workspace`, `list_credential_workspaces` (all pages) |
| `aireserve_api_keys` | `list_client_api_keys` |
| `aireserve_api_key_usage` | `get_client_api_key_usage` (up to 25 keys by cost) |
| `aireserve_federation_policies` | `list_federation_policies` (up to 25 policies) |
| `aireserve_org_users`, `aireserve_team_members` | `list_org_users` (all pages) |
| `aireserve_member` | `get_org_user` |
| `aireserve_provider_key` | `get_provider_key` |
| `aireserve_provider_keys` | `list_provider_keys` |
| `aireserve_cloud_account` | `get_cloud_account` |
| `aireserve_cloud_accounts` | `list_cloud_accounts` |
| `aireserve_trace_export_destinations` | `list_trace_export_destinations` |
| `aireserve_wallet` | `get_wallet_summary` |
| `aireserve_customer_budgets` | `get_customer_budget` |
| `aireserve_user_spend_caps` | `list_user_spend_caps` |
| `aireserve_data_rules` | `list_data_rules` |
| `aireserve_guardrails` | `get_org_guardrails`, `get_team_guardrails`, `get_member_guardrails`, `get_api_key_guardrails` |
| `aireserve_guardrail_rules` | `list_guardrail_rules` (all pages) |
| `aireserve_chat_history_rules` | `list_chat_history_rules` |
| `aireserve_routing` | `get_routing_overview` |
| `aireserve_organization_branding` | `get_org_branding` |
| `aireserve_organization_settings` | `get_org_settings` |
| `aireserve_model_governance` | `get_model_governance` |
| `aireserve_model_jurisdiction_policy` | `get_model_jurisdiction_policy` |
| `aireserve_models`, `aireserve_model` | `list_models` |
| `aireserve_providers` | `list_serving_providers` |
| `aireserve_scim_directory` | `get_scim_directory` |
| `aireserve_scim_groups` | `list_scim_groups` |
| `aireserve_scim_group_mapping` | `get_scim_group_mapping` |
| `aireserve_scim_group_mappings` | `list_scim_group_mappings` |
| `aireserve_scim_org_role_mappings` | `list_scim_org_role_mappings` |
| `aireserve_scim_sync_issues` | `list_scim_sync_issues` |

## Import and access controls

- Omit `workspace_id` for the default credential workspace. Use a custom
  workspace's UUID on its inference keys, provider keys and cloud connections.
  Ownership is immutable. Import inference keys by UUID and scoped provider
  keys or cloud connections by `<workspace UUID>/<slug>`. Default imports
  still take just the slug. A credential workspace is not a separate wallet,
  reporting boundary or compute workspace.
- Grant one user or team at a time. A person can inherit access through
  several teams. For directory users, every active SCIM mapping counts while
  the directory is enabled. Review existing mappings before upgrading:
  even a lower-priority mapping can grant access. A retained home placement
  alone does not give a directory user access.
- `aireserve_member.team_id` and `data.aireserve_team_members` report the
  home team for billing and policy. The identity provider manages its group
  rosters. For local accounts, manage additional teams in the portal or
  grant workspace access directly in Terraform.
- Removing a grant does not revoke independent service keys. Retained key
  history prevents workspace deletion even after revocation. Remove grants
  explicitly. To stop managing the workspace without deleting it, use
  `removed` with `destroy = false`.
- On an existing `aireserve_api_key`, omitting `ip_allowlist` or
  `allowed_countries` preserves that list. To remove one restriction, set it
  to `[]`. The server applies network rules and pause status at issuance.
  Replacement keys do not inherit omitted restrictions. For rotation, create
  a second key with explicit controls, verify the application has switched
  to it, then revoke the old key.
- Set `byok_mode = "required"` on the inference key to refuse wallet fallback.
  `disabled` uses platform credentials only; `preferred` and the default
  `inherit` permit eligible customer credentials. Restrict a provider key to
  specific teams, people, keys or models without rotating it. Every configured
  dimension must match. Cloud connections follow the workspace and key mode
  but do not share direct provider key filters. Changing `model_provider`
  or `platform` requires a separate resource address.
- On trace exports, declare `allowed_workspace_ids`, `allowed_team_ids`,
  `allowed_api_key_ids`, `allowed_models` and `sampling_rate` to select requests.
  The team filter matches the team recorded on the usage event. As with
  BYOK, extra teams that grant access do not qualify. A new destination can
  start paused (`enabled = false`). Removing a managed filter clears it;
  an unconfigured restriction on import is preserved.
- `aireserve_federation_policy` is immutable. Replacing it changes the policy
  ID. Use a different login to replace or remove the provider's own policy.
- `aireserve_scim_role_mapping_enabled` requires an existing directory.
  Verify membership and precedence in an active `enterprise_admin` group
  before enabling: roles change immediately.
- `aireserve_model_jurisdiction_policy` requires both sets. Import an existing
  restriction as `organization` before changing it. A concurrent edit rejects
  the write; review a new plan.

Destroy leaves routing, organization settings, model governance, organization
guardrails, model jurisdiction and the SCIM role mapping switch unchanged.
Other singletons clear their settings. See the [Registry reference](./docs).

## Native organization example

[Engineering](./examples/native-organization) connects a synced directory group
to a team, its allocation and a production workspace. The capped CI key must
use BYOK. The provider key and paused OTLP destination both require that key
and its owning team. Once enabled, the destination samples 25% of matching
requests. Removing a mapping ends that access path even if `keep_members`
preserves the home team. Move any remaining members before deleting the team.

The [SCIM mapping example](./examples/resources/aireserve_scim_group_mapping)
maps one pushed group to two teams. The [inventory example](./examples/data-sources/aireserve_scim_group_mappings)
groups all active mappings by group ID, including those with no home placements.

### Check a deployment

From this directory, use a clean copy of the example without a local provider
override. Installation and validation need no AI Reserve credentials:

```bash
terraform -chdir=examples/native-organization init -backend=false
terraform -chdir=examples/native-organization validate
```

For a live plan, use an isolated test organization and set `AIRESERVE_BASE_URL`
to its gateway origin (no `/v1` path). The default is production. Supply
`AIRESERVE_MCP_TOKEN`, `TF_VAR_engineering_group_id` (a synced group's external
ID), `TF_VAR_upstream_key` and `TF_VAR_collector_endpoint` through your test
environment. Run `terraform -chdir=examples/native-organization plan -input=false`
and review the proposed budget and access changes before applying. Protect
state and retain the workspace when cleaning up: revoked keys leave history.

After applying, verify that a second plan is empty and the destination stays
paused. To check policy changes, confirm `GET /v1/admin/ops` advertises
`expectedPolicy` on both `set_provider_key_policy` and `set_provider_key`.
Set `enabled = false` on the test provider key and check that the plan updates
only that resource in place. After applying, the application key in `required`
mode must not fall back to the wallet. Restore the provider key with an
explicit `enabled = true`; omitting it preserves the pause. If another admin
changed the policy, review a fresh plan before retrying.

## Secrets

Use Terraform 1.11.1 or later. Version 1.11.0 fails to serialize plans combining sensitive and ephemeral inputs ([upstream fix](https://github.com/hashicorp/terraform/issues/36619)). Do not remove either protection.

- `aireserve_api_key.key` is the gateway key, minted once. It is kept in state
  as a sensitive value so outputs and other resources can use it; it is null on
  an imported key, since the server never reads a key back.
- `aireserve_trace_export_destination.secret_wo`, `aireserve_provider_key.key_wo`
  and `aireserve_cloud_account.secret_wo` are write-only (Terraform 1.11.1+): they
  never enter the plan or the state file. Bump `secret_wo_version` /
  `key_wo_version` to send a new value. For an existing provider key, declare
  just `model_provider` and import by that name; for an existing cloud account,
  declare `platform` and `auth_kind` and import by platform. Omit the secret
  and version until rotation. Reconnecting a cloud account requires the full
  configuration and a new secret version. Provider key rotations and policy
  edits require `expectedPolicy` support on the gateway. If the policy changed
  after planning, refresh and review a new plan.
* When upgrading from 0.1.0 to 0.6.0, rename `secret` and `secret_version` on
  trace export destinations to `secret_wo` and `secret_wo_version` **before**
  planning. Keep the same version value. Terraform upgrades the state in place,
  but it cannot rename arguments in your configuration.

### Pulumi bridge

Terraform's write-only guarantee does not extend to Pulumi stack inputs. In a local
create/read/destroy test with `terraform-provider` bridge 1.5.1, a synthetic BYOK
`keyWo` marked as a Pulumi secret was encrypted in the checkpoint, **not omitted**.
Anyone authorized to decrypt the checkpoint could recover it. Protect backend
access, encryption keys, history and backups. If policy forbids credential bytes
in state, issue and rotate outside Pulumi and import only the metadata. Do not
manage the same object in both stacks.

## Development

```bash
cd terraform
go vet ./...
go test ./...        # hermetic: a fake admin API speaks the real envelope
go build -o terraform-provider-aireserve .
```

The acceptance tests run against an in-process fake of `/v1/admin/{opId}` and
need no credentials. To run a plan against a local build, point Terraform at
the binary with a `dev_overrides` block in `~/.terraformrc`:

```hcl
provider_installation {
  dev_overrides {
    "Audacity-Investments/aireserve" = "/absolute/path/to/terraform"
  }
  direct {}
}
```

Reference docs are generated from the schemas and `examples/`:

```bash
go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.23.0 generate --provider-name aireserve --rendered-provider-name "AI Reserve"
```

CI fails if `docs/` is out of date.

## Releasing

Bump [`VERSION`](./VERSION) and merge to `main`. `release-sdks.yml` tags
`terraform-vX.Y.Z`, and `publish-terraform-provider.yml` mirrors this directory
into `Audacity-Investments/terraform-provider-aireserve`, builds every
platform with goreleaser, signs the checksums with the registry GPG key and
publishes the GitHub release the Terraform Registry installs from. The binary's
reported version comes from that tag. See [`RELEASING.md`](../RELEASING.md).
