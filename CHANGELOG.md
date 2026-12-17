# Changelog

All notable changes to the `aireserve` Terraform provider. The version is
`VERSION`; a release is the `terraform-vX.Y.Z` tag in `aireserve-sdk`, mirrored
to `Audacity-Investments/terraform-provider-aireserve` for the Terraform Registry.

## 0.6.1

Fixes for the provider block list. Upgrade from 0.6.0 before declaring a
pooled provider in `blocked_providers` or `excluded_providers`.

- In 0.6.0, `aireserve_model_governance` failed to apply with a pooled
  provider (`same_weights_pool` on `aireserve_providers`, such as `deepinfra`)
  in `blocked_providers`: "Provider produced inconsistent result after apply".
- In 0.6.0, changing `blocked_providers` cleared the exclusions
  `aireserve_routing` declared, and changing `provider_preference` without
  `excluded_providers` unblocked a pooled provider blocked through
  `aireserve_model_governance`.
- `blocked_providers` on `aireserve_model_governance` and
  `provider_preference.excluded_providers` on `aireserve_routing` share one
  list for pooled providers (`same_weights_pool` on `aireserve_providers`,
  such as `deepinfra`). Each resource adds the pooled providers it declares
  and removes the ones it stops declaring. Neither removes a provider the
  other, or the portal, excluded, and neither reports one as drift. An
  import takes over none of them. Declare each pooled provider in one of the
  two; moving one from one resource to the other in a single apply keeps it
  blocked. The `aireserve_model_governance` data source lists every blocked
  provider and the `aireserve_routing` data source every exclusion.

## 0.6.0

This is the first Registry release since 0.1.0. It includes the previously
unpublished 0.2–0.5 work in one upgrade, with 35 resources and 38 data sources.
Use Terraform 1.11.1 or newer and a gateway that supports the new admin operations.

### Upgrading from 0.1.0

- Before the first plan, rename `secret` and `secret_version` on
  `aireserve_trace_export_destination` to `secret_wo` and `secret_wo_version`.
  Keep the version value unchanged. The provider upgrades existing state
  in place without resending the secret.
- Existing credentials stay in the default workspace. Omit `workspace_id`
  for them. Review SCIM mappings before granting team access: every active
  mapping can grant access, not just the one selecting the billing home.

### Credentials and access

- Manage credential workspaces and direct user or team grants. Scope inference
  keys, provider keys and cloud accounts to a workspace. Import provider keys
  and cloud accounts without rotating them. Use a separate resource address
  to change workspace, model provider or cloud platform.
- Set `ip_allowlist`, `allowed_countries` and `paused` at key creation.
  Choose `byok_mode` per inference key and restrict provider keys by model,
  team, user or key ID. The provider verifies mint capabilities during
  planning. Resolve network rules and use a future expiry before replacing
  a key. Replacement keys do not inherit omitted restrictions.
- Creating or replacing a provider key or cloud account requires `createOnly`.
  Use in-place rotation instead of `-replace` to avoid disconnecting a
  working credential before its replacement is verified.
- Editing a provider key's policy or rotating its secret requires `expectedPolicy`
  on the gateway. A concurrent policy change rejects the update. Refresh and
  review a new plan before retrying.
- Create trace destinations paused and select requests by workspace, usage
  team, API key, served model and deterministic `sampling_rate`. Read the
  non-secret settings of each destination, including the Langfuse v4 OTLP
  project ID when configured in the portal.
- Manage federation policies, SCIM role sync and model jurisdiction. Read
  credential inventories, home team rosters, key usage and effective guardrails.

### Workload identity

- Workload identity for CI: `federation_policy_id` with `oidc_token` or
  `oidc_token_file` (environment `AIRESERVE_FEDERATION_POLICY_ID`,
  `AIRESERVE_OIDC_TOKEN`, `AIRESERVE_OIDC_TOKEN_FILE`) exchanges the pipeline's
  OIDC token for a short-lived management token at `/mcp/oauth/token`
  (RFC 8693), at configure time so a wrong policy fails the plan with the
  server's reason, and again before the token runs out or after the gateway
  refuses it; a token file is read fresh on every exchange. Exclusive with
  `management_token`. Needs a server with federation policies.
- `.github/workflows/terraform-workload-identity.yml`: the acceptance run,
  a plan against UAT from a GitHub Actions job with `id-token: write` and no
  stored secret, once `UAT_FEDERATION_POLICY_ID` names a policy.

### Rate limits and guardrails

- Rate limits (AIR-1879): a `rate_limit` object with `requests_per_minute`,
  `requests_per_day`, `tokens_per_minute` and `tokens_per_day` on
  `aireserve_api_key` (`set_api_key_rate_limit`), `aireserve_team_budget` (on
  the team's budget row through `set_team_cap`) and `aireserve_user_spend_cap`
  (`set_user_spend_cap`). A rate-limit write sends all four windows, with
  undeclared windows set to null. Removing a previously configured block
  clears all four windows on API keys and team budgets. `aireserve_user_spend_cap`
  writes all four as null without a block, except for any values supplied via
  the deprecated top-level `requests_per_minute` and `requests_per_day`.
  The two spellings cannot name the same window, and an import reads
  everything into `rate_limit`. The key and team data sources read `rate_limit`
  back; `aireserve_user_spend_caps` rows gain
  `tokens_per_minute` and `tokens_per_day`. Import a team budget with existing
  limits before omitting `rate_limit` to review their removal in the plan.
- Request guardrails (AIR-1880): `aireserve_organization_guardrails` (the
  policy every level starts from: `secrets`, `pii`, `injection` modes and the
  `injection_allowlist`; a category left out is `off`; destroy forgets) and
  `aireserve_team_guardrails`, `aireserve_member_guardrails`,
  `aireserve_api_key_guardrails` (a level's own declaration, null = inherit,
  at least one category or the allowlist declared, destroy sets the level back
  to inherit), with the computed `effective` and `effective_from` saying what
  holds and where it comes from. A level can only tighten; a looser mode is
  kept as declared and ignored. Over the `guardrails` operations
  (`get_org_guardrails`, `set_org_guardrails` and the team, member and
  api_key pairs).

### Organization settings, model governance and key controls

- `aireserve_organization_settings`: the organization's chat context and
  instructions, content logging and retention (`0` days keeps content until it
  is purged by hand), the compaction default and the four organization-wide
  data rules, over `get_org_settings` and its sibling writes. Only a declared
  argument is managed. `compaction_default` needs a server with
  `set_compaction_default`.
- `aireserve_model_governance`: the selection lock and the allow-only and
  block lists of models, makers and serving providers every scope inherits,
  over `get_model_governance`, `set_model_governance`, `set_allowed_providers`
  and `set_blocked_providers`. The resource declares the whole governance.
- Data sources `aireserve_organization_settings` and `aireserve_model_governance`.
- `aireserve_api_key` gains `limit_usd` with `limit_reset` (`daily`, `weekly`,
  `monthly`, or all time), `expires_at`, up to five `tags` and, for an
  organization key, `end_customer_id`, plus the computed `limit_remaining_usd`,
  `window_usage_usd`, `window_started_at` and `expired`. The controls ride on
  the create and update in place through `set_api_key_limit`,
  `set_api_key_expiry` and `set_api_key_tags`. `aireserve_api_keys` filters by
  `team_id`, `user_id`, `tag`, `include_revoked` and `include_expired`, and
  leaves revoked and expired keys out by default as the server now does.
- `aireserve_trace_export_destination` takes three more kinds: `langfuse`
  (`base_url`, `public_key`; the secret key write-only), `s3` (`bucket`,
  `region`, `prefix`, optional `endpoint`; the credential write-only as one
  string `ACCESS_KEY_ID:SECRET_ACCESS_KEY`) and `langsmith` (`endpoint`,
  `project`; the API key write-only). They need a server with the kinds.
- Data sources `aireserve_models` (filters `maker`, `serving_provider`, `query`,
  `include_blocked`), `aireserve_model` (one id; an unlisted id fails the plan)
  and `aireserve_providers`, over the new `list_models` and
  `list_serving_providers` operations, so a policy never copies an id by hand.

### SCIM

`aireserve_scim_group_mapping`, `aireserve_scim_org_role_mapping` and six
SCIM data sources manage mappings and report directory status. Your identity
provider still manages the group rosters. Keep an active, populated group
mapped to `enterprise_admin` and verify access after membership changes.

### Other new resources and data sources

- Resources: `aireserve_user_spend_cap`, `aireserve_customer_budget`,
  `aireserve_organization_spend_cap`, `aireserve_unassigned_pool_cap`,
  `aireserve_provider_key`, `aireserve_cloud_account`,
  `aireserve_team_model_policy`, `aireserve_user_model_policy`,
  `aireserve_api_key_model_policy`, `aireserve_customer_model_policy`,
  `aireserve_team_data_rules`, `aireserve_member_data_rules`,
  `aireserve_api_key_data_rules`, `aireserve_team_chat_history`,
  `aireserve_member_chat_history`, `aireserve_organization_branding`,
  `aireserve_routing`, `aireserve_member`.
- Destroying an `aireserve_member` deactivates the member and moves them to
  Unassigned, so the team they were placed on can be destroyed in the same
  apply. A deactivated member still counts as a member of their team.
- Data sources: `aireserve_teams`, `aireserve_api_keys`, `aireserve_org_users`,
  `aireserve_provider_keys`, `aireserve_cloud_accounts`,
  `aireserve_trace_export_destinations`, `aireserve_wallet`,
  `aireserve_customer_budgets`, `aireserve_user_spend_caps`,
  `aireserve_data_rules`, `aireserve_chat_history_rules`, `aireserve_routing`,
  `aireserve_organization_branding`.

### Changed

- Provider keys use `key_wo` and `key_wo_version`; cloud accounts and trace
  destinations use `secret_wo` and `secret_wo_version`. Use ephemeral inputs
  for write-only values. Inference keys minted by Terraform are still stored
  as sensitive values in state.
- The provider refuses a `management_token` or `base_url` that is not known at
  plan time (for example a resource attribute), naming the fix, instead of
  reading it as empty.
- `allowed_makers` / `blocked_makers` on the model policy resources document
  that maker names are spelled as the catalog spells them (`Anthropic`,
  `OpenAI`); the shipped example was corrected.

### Release process

- GoReleaser's `keep-existing` preserves release notes. Reruns still attempt
  uploads: missing assets can be added, but existing filenames fail rather
  than being replaced. Publish a new version to change a released artifact.
- The provider's `LICENSE` is mirrored with the source.

## 0.1.0 (2026-12-11)

- First release: `aireserve_team`, `aireserve_team_budget`, `aireserve_api_key`,
  `aireserve_trace_export_destination`, and the `aireserve_team`,
  `aireserve_api_key`, `aireserve_trace_export_destination` data sources, over
  the admin API with a management token.
