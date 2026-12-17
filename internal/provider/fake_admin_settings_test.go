package provider

import (
	"slices"
	"strings"
)

// fakeSettings is the organization-settings and model-governance state the
// fake admin keeps for aireserve_organization_settings and
// aireserve_model_governance. Each op's reply mirrors the server's rules in
// apps/web/lib/ops/domains/org-settings.ts, models-routing.ts and
// model-access.ts: texts are trimmed and empty means none, retention is
// 1..3650 or null, the governance write needs at least one field, and the
// allow lists distinguish null (no list) from [] (allow nothing).
type fakeSettings struct {
	context, instructions               string
	contextEnabled, instructionsEnabled bool
	contentLoggingDisabled              bool
	retentionDays                       *float64
	compactionDefault                   bool
	zeroRetentionOnly, prcBlocked       bool
	trainingBlocked, unverifiedBlocked  bool
	selectionLocked                     bool
	allowedModels, allowedMakers        []string // nil = no allow list
	blockedModels, blockedMakers        []string
	allowedProviders                    []string // nil = any provider
	blockedProviders                    []string
	federationPolicies                  []map[string]any
	originCountries, processingRegions  []string
	// compactionOp mirrors a server that has (true) or predates (false) the
	// set_compaction_default operation.
	compactionOp bool
}

func newFakeSettings() *fakeSettings {
	return &fakeSettings{
		blockedModels: []string{}, blockedMakers: []string{}, blockedProviders: []string{},
		originCountries: []string{}, processingRegions: []string{},
		compactionOp: true,
	}
}

// fakeKnownProviders is what set_allowed_providers / set_blocked_providers accept.
var fakeKnownProviders = map[string]bool{
	"anthropic": true, "openai": true, "bedrock": true, "vertex": true, "azure": true,
	"fireworks": true, "together": true, "deepinfra": true, "baseten": true, "novita": true,
}

func textView(text string, enabled bool) map[string]any {
	var t any
	if text != "" {
		t = text
	}
	return map[string]any{"text": t, "enabled": enabled, "active": enabled && text != ""}
}

func nilOrList(values []string) any {
	if values == nil {
		return nil
	}
	return values
}

// dispatchSettings answers the organization settings and governance ops;
// false for one it does not know.
func (f *fakeAdmin) dispatchSettings(op string, in map[string]any) (reply, bool) {
	s := f.settings
	switch op {
	case "get_model_jurisdiction_policy", "set_model_jurisdiction_policy":
		if op == "set_model_jurisdiction_policy" {
			expected, _ := in["expected"].(map[string]any)
			oldCountries, ok1 := strs(expected, "allowedOriginCountries")
			oldRegions, ok2 := strs(expected, "allowedProcessingRegions")
			countries, ok3 := strs(in, "allowedOriginCountries")
			regions, ok4 := strs(in, "allowedProcessingRegions")
			if !ok1 || !ok2 || !ok3 || !ok4 {
				return refused(400, "invalid_input", "Both lists and their expected values are required"), true
			}
			if !sameStrings(oldCountries, s.originCountries) || !sameStrings(oldRegions, s.processingRegions) {
				return failed("Policy changed since the last read"), true
			}
			for _, c := range countries {
				if c != "US" && c != "FR" && c != "CN" {
					return refused(400, "invalid_input", `"`+c+`" isn't a supported model origin country.`), true
				}
			}
			s.originCountries, s.processingRegions = countries, regions
		}
		return executed("Model jurisdiction", map[string]any{
			"allowedOriginCountries": s.originCountries, "allowedProcessingRegions": s.processingRegions,
		}), true
	case "create_federation_policy":
		for _, row := range s.federationPolicies {
			if row["name"] == in["name"] {
				return failed("Policy name already in use"), true
			}
		}
		row := map[string]any{
			"policyId": f.nextID(""), "name": in["name"], "issuer": strings.TrimRight(str(in, "issuer"), "/"),
			"audience": in["audience"], "subjectPattern": in["subjectPattern"], "scopes": in["scopes"],
			"maxTokenMinutes": in["maxTokenMinutes"], "createdAt": fakeNow, "createdByEmail": "admin@example.org", "lastUsedAt": nil,
		}
		s.federationPolicies = append(s.federationPolicies, row)
		return executed("Added", map[string]any{"policy": row}), true
	case "list_federation_policies":
		n := len(s.federationPolicies)
		return executed("Policies", map[string]any{"items": s.federationPolicies[:min(n, 25)], "totalCount": n, "truncated": n > 25}), true
	case "get_federation_policy", "delete_federation_policy":
		for i, row := range s.federationPolicies {
			if row["policyId"] == in["policyId"] {
				if op == "delete_federation_policy" {
					s.federationPolicies = slices.Delete(s.federationPolicies, i, i+1)
					return executed("Deleted", nil), true
				}
				return executed("Policy", map[string]any{"policy": row}), true
			}
		}
		if op == "delete_federation_policy" {
			return refused(400, "invalid_input", "No policy with that id"), true
		}
		return notFound("No policy with that id"), true
	case "get_org_settings":
		var retention any
		if s.retentionDays != nil {
			retention = *s.retentionDays
		}
		return executed("settings", map[string]any{
			"_note":                "untrusted text",
			"context":              textView(s.context, s.contextEnabled),
			"instructions":         textView(s.instructions, s.instructionsEnabled),
			"contentLogging":       map[string]any{"enabled": !s.contentLoggingDisabled},
			"contentRetentionDays": retention,
			"dataRules": map[string]any{
				"zeroRetentionOnly": s.zeroRetentionOnly, "prcModelsBlocked": s.prcBlocked,
				"trainingModelsBlocked": s.trainingBlocked, "unverifiedRetentionModelsBlocked": s.unverifiedBlocked,
			},
			"compactionDefault": s.compactionDefault,
		}), true
	case "update_org_context", "update_org_instructions":
		_, hasText := in["text"]
		_, hasEnabled := in["enabled"]
		if !hasText && !hasEnabled {
			return refused(400, "invalid_input", "Give a text, an enabled flag, or both"), true
		}
		text, enabled := &s.context, &s.contextEnabled
		if op == "update_org_instructions" {
			text, enabled = &s.instructions, &s.instructionsEnabled
		}
		if hasText {
			*text = strings.TrimSpace(str(in, "text"))
		}
		if hasEnabled {
			*enabled, _ = in["enabled"].(bool)
		}
		return executed("updated", nil), true
	case "set_content_logging":
		enabled, _ := in["enabled"].(bool)
		s.contentLoggingDisabled = !enabled
		return executed("set", nil), true
	case "set_content_retention":
		if in["days"] == nil {
			s.retentionDays = nil
			return executed("cleared", nil), true
		}
		days, ok := num(in, "days")
		if !ok || days < 1 || days > 3650 {
			return refused(400, "invalid_input", "days must be 1 to 3650, or null"), true
		}
		s.retentionDays = &days
		return executed("set", nil), true
	case "set_compaction_default":
		if !s.compactionOp {
			return reply{}, false
		}
		s.compactionDefault, _ = in["enabled"].(bool)
		return executed("set", map[string]any{"compactionDefault": s.compactionDefault}), true
	case "set_org_data_rules":
		touched := 0
		set := func(key string, target *bool) {
			if v, ok := in[key].(bool); ok {
				*target = v
				touched++
			}
		}
		set("zeroRetentionOnly", &s.zeroRetentionOnly)
		set("prcModelsBlocked", &s.prcBlocked)
		set("trainingModelsBlocked", &s.trainingBlocked)
		set("unverifiedRetentionModelsBlocked", &s.unverifiedBlocked)
		if touched == 0 {
			return refused(400, "invalid_input", "Name at least one data rule to set"), true
		}
		return executed("rules set", nil), true

	case "get_model_governance":
		return executed("governance", map[string]any{
			"selectionLocked":    s.selectionLocked,
			"allowedModelIds":    nilOrList(s.allowedModels),
			"blockedModelIds":    s.blockedModels,
			"allowedModelMakers": nilOrList(s.allowedMakers),
			"blockedModelMakers": s.blockedMakers,
			"allowedProviders":   nilOrList(s.allowedProviders),
			"blockedProviders":   s.blockedProviders,
			"defaultModelId":     f.org.defaultModel,
		}), true
	case "set_model_governance":
		if len(in) == 0 {
			return refused(400, "invalid_input", "Name at least one governance field"), true
		}
		for key := range in {
			switch key {
			case "modelSelectionLocked", "blockedModelIds", "allowedModelIds", "blockedModelMakers", "allowedModelMakers":
			default:
				return refused(400, "invalid_input", "Unrecognized key: "+key), true
			}
		}
		if v, ok := in["modelSelectionLocked"].(bool); ok {
			s.selectionLocked = v
		}
		if v, ok := strs(in, "blockedModelIds"); ok {
			if len(v) > 100 {
				return refused(400, "invalid_input", "At most 100 model ids"), true
			}
			s.blockedModels = v
		}
		if raw, present := in["allowedModelIds"]; present {
			if raw == nil {
				s.allowedModels = nil
			} else if v, ok := strs(in, "allowedModelIds"); ok {
				s.allowedModels = v
			}
		}
		if v, ok := strs(in, "blockedModelMakers"); ok {
			for _, maker := range v {
				if !fakeIsMaker(maker) {
					return refused(400, "invalid_input", "Unknown model maker"), true
				}
			}
			s.blockedMakers = v
		}
		if raw, present := in["allowedModelMakers"]; present {
			if raw == nil {
				s.allowedMakers = nil
			} else if v, ok := strs(in, "allowedModelMakers"); ok {
				for _, maker := range v {
					if !fakeIsMaker(maker) {
						return refused(400, "invalid_input", "Unknown model maker"), true
					}
				}
				s.allowedMakers = v
			}
		}
		return executed("governance set", nil), true
	case "list_models":
		return f.listModels(in), true
	case "list_serving_providers":
		rows := make([]map[string]any, 0, len(fakeServingProviders))
		for _, p := range fakeServingProviders {
			rows = append(rows, map[string]any{"slug": p.slug, "label": p.label, "sameWeightsPool": p.pool})
		}
		return executed("providers", map[string]any{"providers": rows, "totalCount": len(rows)}), true
	case "set_allowed_providers", "set_blocked_providers":
		providers, ok := strs(in, "providers")
		if !ok {
			return refused(400, "invalid_input", "providers is required"), true
		}
		for _, p := range providers {
			if !fakeKnownProviders[p] {
				return refused(400, "invalid_input", "Unknown serving provider: "+p), true
			}
		}
		if op == "set_allowed_providers" {
			if len(providers) == 0 {
				s.allowedProviders = nil
			} else {
				s.allowedProviders = providers
			}
			return executed("allowed providers set", map[string]any{"allowedProviders": nilOrList(s.allowedProviders)}), true
		}
		// The block list is one list in two stores, as on the server: a
		// pooled provider is one of the provider preference's exclusions,
		// every other provider is in the governance's blockedProviders, and
		// get_model_governance answers only the latter.
		blocked, excluded := []string{}, []string{}
		for _, p := range providers {
			if fakePooledProvider(p) {
				excluded = append(excluded, p)
			} else {
				blocked = append(blocked, p)
			}
		}
		if shares, ok := f.org.preference["providerShares"].(map[string]any); ok {
			for _, p := range excluded {
				if _, in := shares[p]; in {
					return failed(p + " takes a share of your traffic split. Remove it from the split on the Router page first."), true
				}
			}
		}
		var unpinned any
		if pin, ok := f.org.preference["pinnedProvider"].(string); ok && contains(excluded, pin) {
			f.org.preference["pinnedProvider"] = nil
			unpinned = pin
		}
		s.blockedProviders = blocked
		f.org.preference["excludedProviders"] = excluded
		return executed("blocked providers set", map[string]any{"blockedProviders": providers, "unpinnedProvider": unpinned}), true
	}
	return reply{}, false
}

// fakeIsMaker mirrors the server's exact-label rule for maker names.
func fakeIsMaker(name string) bool {
	switch name {
	case "Anthropic", "OpenAI", "Google", "xAI", "Meta", "Mistral", "DeepSeek", "Alibaba", "Moonshot":
		return true
	}
	return false
}

// fakePooledProvider reports a provider that serves open weights other
// providers also serve: the only kind the provider preference can exclude.
func fakePooledProvider(slug string) bool {
	for _, p := range fakeServingProviders {
		if p.slug == slug {
			return p.pool
		}
	}
	return slug == "baseten" || slug == "novita"
}

// fakeServingProviders is list_serving_providers' answer, sorted by label as
// the server sorts it.
var fakeServingProviders = []struct {
	slug, label string
	pool        bool
}{
	{"bedrock", "Amazon Bedrock", false},
	{"anthropic", "Anthropic", false},
	{"azure", "Azure AI Foundry", false},
	{"deepinfra", "DeepInfra", true},
	{"fireworks", "Fireworks AI", true},
	{"vertex", "Google Cloud Vertex AI", false},
	{"openai", "OpenAI", false},
	{"together", "Together AI", true},
}

// fakeCatalogModel is one row of the fake's model catalog.
type fakeCatalogModel struct {
	id, name, maker string
	servingProvider *string
	computeProvider *string
	input, output   float64
	catalogID       *string
	family, autoID  string
	familyCatalogID *string
	legs            [][2]string // provider, modelId
}

func strp(s string) *string { return &s }

var fakeCatalog = []fakeCatalogModel{
	{id: "claude-opus-4", name: "Claude Opus 4", maker: "Anthropic", servingProvider: strp("anthropic"), input: 15, output: 75, catalogID: strp("anthropic/claude-opus-4")},
	{id: "gpt-5", name: "GPT-5", maker: "OpenAI", servingProvider: strp("openai"), input: 1.25, output: 10, catalogID: strp("openai/gpt-5")},
	{id: "gpt-5-pro", name: "GPT-5 Pro", maker: "OpenAI", servingProvider: strp("openai"), input: 15, output: 120, catalogID: strp("openai/gpt-5-pro")},
	{
		id: "deepseek-v4-flash", name: "DeepSeek V4 Flash", maker: "DeepSeek", servingProvider: strp("fireworks"), computeProvider: strp("Fireworks AI"),
		input: 0.2, output: 0.8, catalogID: strp("deepseek/deepseek-v4-flash"),
		family: "deepseek-v4-flash", autoID: "deepseek-v4-flash:auto", familyCatalogID: strp("deepseek/deepseek-v4-flash"),
		legs: [][2]string{{"fireworks", "deepseek-v4-flash"}, {"together", "deepseek-v4-flash-together"}, {"deepinfra", "deepseek-v4-flash-deepinfra"}},
	},
	{id: "auto", name: "Auto Routing", maker: "AI Reserve", servingProvider: nil, catalogID: nil},
}

// blockedBy mirrors the server's organization view: a model is blocked when
// the governance's lists say so.
func (s *fakeSettings) blocks(m *fakeCatalogModel) bool {
	for _, b := range s.blockedModels {
		if b == m.id {
			return true
		}
	}
	for _, b := range s.blockedMakers {
		if b == m.maker {
			return true
		}
	}
	if s.allowedMakers != nil && !contains(s.allowedMakers, m.maker) {
		return true
	}
	if s.allowedModels != nil && !contains(s.allowedModels, m.id) {
		return true
	}
	if m.servingProvider != nil {
		if contains(s.blockedProviders, *m.servingProvider) {
			return true
		}
		if s.allowedProviders != nil && !contains(s.allowedProviders, *m.servingProvider) {
			return true
		}
	}
	return false
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (f *fakeAdmin) listModels(in map[string]any) reply {
	s := f.settings
	maker, provider, q := str(in, "maker"), str(in, "provider"), strings.ToLower(str(in, "q"))
	if maker != "" && !fakeIsMaker(maker) && maker != "AI Reserve" {
		return refused(400, "invalid_input", "Not a model-maker registry label")
	}
	if provider != "" && !fakeKnownProviders[provider] {
		return refused(400, "invalid_input", "Unknown serving provider: "+provider)
	}
	includeBlocked := true
	if v, ok := in["includeBlocked"].(bool); ok {
		includeBlocked = v
	}
	rows := make([]map[string]any, 0, len(fakeCatalog))
	for i := range fakeCatalog {
		m := &fakeCatalog[i]
		if maker != "" && m.maker != maker {
			continue
		}
		if provider != "" && (m.servingProvider == nil || *m.servingProvider != provider) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(m.id), q) && !strings.Contains(strings.ToLower(m.name), q) {
			continue
		}
		blocked := s.blocks(m)
		if blocked && !includeBlocked {
			continue
		}
		var pricing any
		if m.input > 0 || m.output > 0 {
			pricing = map[string]any{"inputPer1mTokens": m.input, "outputPer1mTokens": m.output}
		}
		var options any
		if m.family != "" {
			legs := make([]map[string]any, 0, len(m.legs))
			for _, leg := range m.legs {
				legs = append(legs, map[string]any{"provider": leg[0], "modelId": leg[1]})
			}
			options = map[string]any{"family": m.family, "autoModelId": m.autoID, "catalogModelId": m.familyCatalogID, "providers": legs}
		}
		rows = append(rows, map[string]any{
			"id": m.id, "name": m.name, "maker": m.maker, "servingProvider": m.servingProvider, "computeProvider": m.computeProvider,
			"blocked": blocked, "pricing": pricing, "catalogId": m.catalogID, "servingOptions": options,
		})
	}
	return executed("models", map[string]any{
		"models": rows, "orgDefaultModelId": f.org.defaultModel, "selectionLocked": s.selectionLocked, "totalCount": len(rows),
	})
}
