package provider

import (
	"context"
	"sync"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

// The organization's provider block list is one list the server keeps in two
// places. A pooled provider (one that serves open weights other providers
// also serve, `same_weights_pool` on aireserve_providers) is one of the
// provider preference's excludedProviders; every other provider is in the
// governance's blockedProviders. Two resources write the pooled half:
//
//   - set_blocked_providers (aireserve_model_governance.blocked_providers)
//     replaces the WHOLE list, both halves;
//   - update_provider_preference (aireserve_routing.provider_preference
//     .excluded_providers) replaces the pooled half.
//
// So each write would undo the other's pooled providers, and each read would
// report the other's as drift. Both resources therefore hold to one rule for
// the pooled half: a resource adds the pooled providers it declares, removes
// the ones it stops declaring, and never removes one it did not declare. A
// write sends its declared list plus every pooled provider excluded now that
// the resource's prior state did not hold; a read reports, of the pooled
// half, only what the resource's state already holds.

// blockListMu makes a resource's read of the pooled half and the write built
// from it one step within this provider process, where Terraform applies the
// two resources in parallel. It also guards declaredInApply.
var blockListMu sync.Mutex

// declaredInApply is what each of the two resources last wrote as its
// declared providers in this provider process, per admin client. One apply
// is one process, so it tells a resource that stops declaring a provider
// whether the other resource has just taken it over: moving `deepinfra` from
// blocked_providers to excluded_providers (or back) in a single apply must
// leave it blocked whichever of the two writes Terraform runs first.
var declaredInApply = map[*admin.Client]map[string][]string{}

const (
	blockListGovernance = "model_governance"
	blockListRouting    = "routing"
)

// pooledWrite is the list a resource sends: its declared providers, then
// every pooled provider excluded now that it may not remove. It may remove
// only what its prior state held, less what the other resource declared in
// this apply. Call with blockListMu held.
func pooledWrite(client *admin.Client, resource string, declared, excluded, held []string) []string {
	var mine []string
	for _, slug := range held {
		taken := false
		for other, theirs := range declaredInApply[client] {
			if other != resource && containsString(theirs, slug) {
				taken = true
			}
		}
		if !taken {
			mine = append(mine, slug)
		}
	}
	return withUndeclared(declared, excluded, mine)
}

// noteDeclared records an acknowledged write. Call with blockListMu held.
func noteDeclared(client *admin.Client, resource string, declared []string) {
	if declaredInApply[client] == nil {
		declaredInApply[client] = map[string][]string{}
	}
	declaredInApply[client][resource] = append([]string{}, declared...)
}

// excludedProviders reads the pooled half of the block list.
func excludedProviders(ctx context.Context, client *admin.Client, diags *diag.Diagnostics) ([]string, bool) {
	var read routingRead
	if _, ok := call(ctx, client, "get_routing_overview", map[string]any{}, &read, diags); !ok {
		return nil, false
	}
	return read.ProviderPreference.ExcludedProviders, true
}

// withUndeclared is what a write sends: the declared providers, then every
// pooled provider excluded now that this resource did not hold before.
func withUndeclared(declared, excluded, held []string) []string {
	out := append([]string{}, declared...)
	for _, slug := range excluded {
		if !containsString(held, slug) && !containsString(out, slug) {
			out = append(out, slug)
		}
	}
	return out
}

// stillExcluded is what a read reports of the pooled half: the providers
// this resource holds that are still excluded, in the order it holds them.
func stillExcluded(held, excluded []string) []string {
	var out []string
	for _, slug := range held {
		if containsString(excluded, slug) {
			out = append(out, slug)
		}
	}
	return out
}

func containsString(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
