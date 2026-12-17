package provider

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestRuleInventoryPagination(t *testing.T) {
	const first = `{"page":1,"totalCount":2,"truncated":true,"rules":[{"kind":"team","id":"a"}]}`
	for _, source := range []*listDataSource{dataRulesDataSource, chatHistoryRulesDataSource, guardrailRulesDataSource} {
		for _, tc := range []struct {
			name  string
			pages []string
			want  int // -1 means the read must fail
		}{
			{"empty inventory", []string{`{"page":1,"totalCount":0,"truncated":false,"rules":[]}`}, 0},
			{"distinct targets", []string{first, `{"page":2,"totalCount":2,"truncated":false,"rules":[{"kind":"person","id":"a"}]}`}, 2},
			{"empty truncated page", []string{first, `{"page":2,"totalCount":2,"truncated":true,"rules":[]}`}, -1},
			{"repeated page", []string{first, first}, -1},
			{"repeated target", []string{first, `{"page":2,"totalCount":2,"truncated":false,"rules":[{"kind":"team","id":"a"}]}`}, -1},
			{"wrong terminal page", []string{first, `{"page":3,"totalCount":2,"truncated":false,"rules":[{"kind":"team","id":"b"}]}`}, -1},
			{"repeated terminal page", []string{first, `{"page":1,"totalCount":2,"truncated":false,"rules":[{"kind":"team","id":"b"}]}`}, -1},
			{"missing final rule", []string{first, `{"page":2,"totalCount":2,"truncated":false,"rules":[]}`}, -1},
			{"changed total", []string{first, `{"page":2,"totalCount":1,"truncated":false,"rules":[]}`}, -1},
		} {
			t.Run(source.suffix+"/"+tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var in struct{ Page int }
					if r.URL.Path != "/v1/admin/list_"+source.suffix || json.NewDecoder(r.Body).Decode(&in) != nil || in.Page < 1 || in.Page > len(tc.pages) {
						t.Errorf("unexpected request to %s for page %d", r.URL.Path, in.Page)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					_ = json.NewEncoder(w).Encode(executed("rules", json.RawMessage(tc.pages[in.Page-1])).body)
				}))
				defer server.Close()
				var diags diag.Diagnostics
				got := source.read(t.Context(), admin.New(server.URL, testToken), &diags)
				if tc.want < 0 {
					if got != nil || !diags.HasError() || diags[0].Summary() != "Incomplete rule inventory" {
						t.Fatalf("expected a diagnostic and no partial inventory, got %v, %v", got, diags)
					}
					return
				}
				if diags.HasError() {
					t.Fatal(diags)
				}
				var rules types.List
				switch m := got.(type) {
				case *dataRulesListModel:
					rules = m.Rules
				case *chatHistoryListModel:
					rules = m.Rules
				case *guardrailRulesListModel:
					if m.Rules == nil || len(m.Rules) != tc.want {
						t.Fatalf("got %v, want a list with %d rules", m.Rules, tc.want)
					}
					return
				}
				if !known(rules) || len(rules.Elements()) != tc.want {
					t.Fatalf("got %v, want a list with %d rules", rules, tc.want)
				}
			})
		}
	}
}
