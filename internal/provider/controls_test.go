package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/Audacity-Investments/terraform-provider-aireserve/internal/admin"
)

func TestControlWritesRequireDeployedSupport(t *testing.T) {
	var gets, writes atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/admin/ops" {
			gets.Add(1)
			if r.Header.Get("Authorization") != "Bearer example" {
				t.Error("catalog must use the configured principal")
			}
			_, _ = w.Write([]byte(`{"ops":[{"id":"set_provider_key","inputSchema":{"properties":{"createOnly":{}}}}]}`))
			return
		}
		writes.Add(1)
		_, _ = w.Write([]byte(`{"status":"executed","ok":true}`))
	}))
	defer api.Close()
	client := admin.New(api.URL, "example")
	for op, body := range map[string]map[string]any{
		"create_client_api_key":           {"byokMode": "required"},
		"create_team_api_key":             {"byokMode": "disabled"},
		"set_provider_key":                {"key": "example", "createOnly": true, "enabled": false},
		"connect_cloud_account":           {"createOnly": true},
		"add_trace_export_destination":    {"samplingRate": 0.0},
		"update_trace_export_destination": {"allowedTeamIds": nil},
	} {
		var diags diag.Diagnostics
		if _, ok := call(context.Background(), client, op, body, nil, &diags); ok || !diags.HasError() {
			t.Errorf("did not refuse unsupported fields on %s", op)
		}
	}
	if gets.Load() != 1 || writes.Load() != 0 {
		t.Fatalf("catalog reads=%d, writes=%d", gets.Load(), writes.Load())
	}
	var diags diag.Diagnostics
	if _, ok := call(context.Background(), client, "set_provider_key", map[string]any{"createOnly": true}, nil, &diags); !ok {
		t.Fatalf("supported operation refused: %v", diags)
	}
	if gets.Load() != 1 || writes.Load() != 1 {
		t.Fatal("expected one supported write and no extra catalog read")
	}
}
