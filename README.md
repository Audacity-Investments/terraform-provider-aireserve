# Terraform Provider for AI Reserve

Manage an AI Reserve organization's teams, budgets, API keys and trace export
destinations as code. Every resource is one or more operations on the
[admin API](https://docs.aireserve.com/capabilities/admin-api), run as the
management token's owner, so Terraform can do exactly what an enterprise admin
can do by hand, and every change lands in the organization's activity log.

```hcl
terraform {
  required_providers {
    aireserve = {
      source  = "Audacity-Investments/aireserve"
      version = "~> 0.1"
    }
  }
}

provider "aireserve" {} # AIRESERVE_MCP_TOKEN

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

| Resource | Admin operations | OpenRouter equivalent |
|---|---|---|
| `aireserve_team` | `create_team`, `get_team`, `rename_team`, `delete_team` | `openrouter_workspace` |
| `aireserve_team_budget` | `set_team_cap`, `remove_team_cap` | `openrouter_workspace_budget` |
| `aireserve_api_key` | `create_client_api_key` / `create_team_api_key`, `set_api_key_paused`, `set_api_key_compaction`, `revoke_client_api_key` | `openrouter_api_key` |
| `aireserve_trace_export_destination` | `add_trace_export_destination`, `update_trace_export_destination`, `set_trace_export_destination_enabled`, `remove_trace_export_destination` | `openrouter_observability_destination` |

Each resource has a matching read-only data source. Full reference docs are in
[`docs/`](./docs) and are what the Terraform Registry renders.

## Secrets

- `aireserve_api_key.key` is the gateway key, minted once. It is kept in state
  as a sensitive value so outputs and other resources can use it; it is null on
  an imported key, since the server never reads a key back.
- `aireserve_trace_export_destination.secret` is write-only (Terraform 1.11+):
  it never enters the plan or the state file. Bump `secret_version` to send a
  new value.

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
