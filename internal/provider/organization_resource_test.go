package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/tenzir/terraform-provider-tenzir/internal/client"
)

func TestOrganizationCreation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		plan          types.String
		accountStatus int
		account       string
		createStatus  int
		wantRequests  []string
		wantError     string
	}{
		{
			name: "authenticated user owns a Community organization", plan: types.StringNull(),
			account:      `{"_tag":"User","user":{"id":"caller-id"}}`,
			wantRequests: []string{"GET /api/account", "POST /api/users/caller-id/organizations"},
		},
		{
			name: "legacy marker never creates or falls back to Community", plan: types.StringValue(provisionedPlan),
			wantError: "Cannot create a provisioned organization",
		},
		{
			name: "omitted computed marker", plan: types.StringUnknown(),
			account:      `{"_tag":"User","user":{"id":"caller-id"}}`,
			wantRequests: []string{"GET /api/account", "POST /api/users/caller-id/organizations"},
		},
		{
			name: "account lookup failure stops creation", plan: types.StringNull(),
			accountStatus: http.StatusUnauthorized, account: `{"_tag":"Unauthorized"}`,
			wantRequests: []string{"GET /api/account"},
			wantError:    "Cannot tell who the provider authenticates as",
		},
		{
			name: "non-user credential cannot own an organization", plan: types.StringNull(),
			account:      `{"_tag":"Organization"}`,
			wantRequests: []string{"GET /api/account"},
			wantError:    "No user to own the organization",
		},
		{
			name: "creation refusal reaches Terraform", plan: types.StringNull(),
			account: `{"_tag":"User","user":{"id":"caller-id"}}`, createStatus: http.StatusForbidden,
			wantRequests: []string{"GET /api/account", "POST /api/users/caller-id/organizations"},
			wantError:    "Cannot create the organization",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			var got []string
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == client.WellKnownPath {
					_ = json.NewEncoder(w).Encode(map[string]string{"apiUrl": server.URL + "/api"})
					return
				}
				got = append(got, r.Method+" "+r.URL.Path)
				if r.Method == "GET" && r.URL.Path == "/api/account" {
					if tc.accountStatus != 0 {
						w.WriteHeader(tc.accountStatus)
					}
					_, _ = w.Write([]byte(tc.account))
					return
				}
				if r.Method != "POST" || r.URL.Path != "/api/users/caller-id/organizations" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				if string(body) != `{"slug":"acme","name":"Acme","iconUrl":"https://example.com/icon.png"}` {
					t.Errorf("creation metadata: %s", body)
				}
				if tc.createStatus != 0 {
					w.WriteHeader(tc.createStatus)
					_, _ = w.Write([]byte(`{"_tag":"Forbidden"}`))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": "org-id", "slug": "acme", "name": "Acme", "iconUrl": "https://example.com/icon.png",
					"edition": "community", "memberCount": 1,
				})
			}))
			t.Cleanup(server.Close)
			c, err := client.New(ctx, client.Config{URL: server.URL, APIKey: "tnzu_fake"})
			if err != nil {
				t.Fatal(err)
			}
			r := &organizationResource{client: c}
			var schemaResp fwresource.SchemaResponse
			r.Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
			model := organizationResourceModel{
				ID: types.StringUnknown(), Slug: types.StringValue("acme"), Name: types.StringValue("Acme"),
				IconURL: types.StringValue("https://example.com/icon.png"), Plan: tc.plan,
			}
			req := fwresource.CreateRequest{Plan: tfsdk.Plan{Schema: schemaResp.Schema}}
			if diags := req.Plan.Set(ctx, &model); diags.HasError() {
				t.Fatal(diags)
			}
			resp := fwresource.CreateResponse{State: tfsdk.State{Schema: schemaResp.Schema}}
			r.Create(ctx, req, &resp)
			if !reflect.DeepEqual(got, tc.wantRequests) {
				t.Errorf("requests: got %v, want %v", got, tc.wantRequests)
			}
			if tc.wantError != "" {
				if !resp.Diagnostics.HasError() || !strings.Contains(fmt.Sprint(resp.Diagnostics), tc.wantError) {
					t.Fatalf("want error %q, got %v", tc.wantError, resp.Diagnostics)
				}
				return
			}
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			var state organizationResourceModel
			if diags := resp.State.Get(ctx, &state); diags.HasError() {
				t.Fatal(diags)
			}
			model.Plan = types.StringNull()
			model.ID = types.StringValue("org-id")
			if state != model {
				t.Errorf("state: got %+v, want %+v", state, model)
			}
		})
	}
}

// TestAccOrganizationAsAdministrator exercises the deprecated setup resources
// on an existing Complimentary organization in a disposable platform.
func TestAccOrganizationAsAdministrator(t *testing.T) {
	if os.Getenv("TENZIR_TEST_ADMINISTRATOR") != "1" {
		t.Skip("needs TENZIR_TEST_ADMINISTRATOR=1 on a disposable platform")
	}
	userID := os.Getenv("TENZIR_TEST_MEMBER_USER_ID")
	config := testAccOrganization() + fmt.Sprintf(`
resource "tenzir_role" "visitor" {
  organization_id = data.tenzir_organization.test.id
  label           = "tf-acc-visitor"
  color           = "neutral"
  policy = jsonencode([
    [{ target = { _tag = "Organization", orgId = data.tenzir_organization.test.id }, relationships = [] }, ["Organization.read"]],
  ])
}

resource "tenzir_organization_member" "test" {
  organization_id = data.tenzir_organization.test.id
  user_id         = %q
  role_ids        = [tenzir_role.visitor.id]
}

resource "tenzir_demo_organization" "test" {
  organization_id = data.tenzir_organization.test.id
  role_id         = tenzir_role.visitor.id
  depends_on      = [tenzir_organization_member.test]
}
`, userID)

	resource.Test(t, resource.TestCase{
		PreCheck: func() {
			testAccPreCheck(t)
			if userID == "" {
				t.Fatal("TENZIR_TEST_MEMBER_USER_ID must identify a non-member")
			}
			setup, err := testAccClient(t).ReadDemoOrgSetup(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if setup != nil {
				t.Fatal("refusing to replace an existing demo organization")
			}
		},
		ProtoV6ProviderFactories: testAccProviders,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tenzir_organization_member.test", "user_id", userID),
					resource.TestCheckResourceAttrPair("tenzir_demo_organization.test", "role_id", "tenzir_role.visitor", "id"),
				),
			},
			{
				ResourceName:      "tenzir_demo_organization.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

// Exercise Terraform's provider protocol without applying or contacting a platform.
func TestLegacyOrganizationPlan(t *testing.T) {
	ctx := context.Background()
	server, err := testAccProviders["tenzir"]()
	if err != nil {
		t.Fatal(err)
	}
	var schema fwresource.SchemaResponse
	NewOrganizationResource().Schema(ctx, fwresource.SchemaRequest{}, &schema)
	planAttr := schema.Schema.Attributes["plan"]
	if !planAttr.IsComputed() || !planAttr.IsOptional() || planAttr.GetDeprecationMessage() == "" {
		t.Fatal("omitting the deprecated plan must retain the prior state value")
	}
	typ := schema.Schema.Type().TerraformType(ctx)
	state := &tfprotov6.DynamicValue{JSON: []byte(`{"id":"org-id","slug":"acme","name":"Acme","plan":"provisioned","icon_url":null}`)}
	for _, plan := range []string{`"provisioned"`, `null`} {
		t.Run(plan, func(t *testing.T) {
			config := &tfprotov6.DynamicValue{JSON: []byte(fmt.Sprintf(`{"id":null,"slug":"acme","name":"Acme","plan":%s,"icon_url":null}`, plan))}
			resp, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
				TypeName:   "tenzir_organization",
				PriorState: state,
				Config:     config,
				// Terraform retains prior values of omitted computed fields.
				ProposedNewState: state,
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, diag := range resp.Diagnostics {
				if diag.Severity == tfprotov6.DiagnosticSeverityError {
					t.Fatal(diag.Summary, diag.Detail)
				}
			}
			want, err := state.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			got, err := resp.PlannedState.Unmarshal(typ)
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.RequiresReplace) > 0 || !got.Equal(want) {
				t.Fatalf("expected no changes; got %s, replacement: %v", got, resp.RequiresReplace)
			}
		})
	}
}

func TestOrganizationUpdateWithoutMarker(t *testing.T) {
	ctx := context.Background()
	r := &organizationResource{client: testPlatformClient(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "POST" || req.URL.Path != "/api/organizations/org-id/update" {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
		}
		fmt.Fprint(w, `{"id":"org-id","slug":"acme","name":"After","edition":"enterprise","complimentary":false}`)
	})}
	var s fwresource.SchemaResponse
	r.Schema(ctx, fwresource.SchemaRequest{}, &s)
	model := organizationResourceModel{ID: types.StringValue("org-id"), Slug: types.StringValue("acme"), Name: types.StringValue("Before")}
	req := fwresource.UpdateRequest{State: tfsdk.State{Schema: s.Schema}, Plan: tfsdk.Plan{Schema: s.Schema}}
	if d := req.State.Set(ctx, &model); d.HasError() {
		t.Fatal(d)
	}
	model.Name = types.StringValue("After")
	model.Plan = types.StringUnknown()
	if d := req.Plan.Set(ctx, &model); d.HasError() {
		t.Fatal(d)
	}
	resp := fwresource.UpdateResponse{State: req.State}
	r.Update(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got organizationResourceModel
	if d := resp.State.Get(ctx, &got); d.HasError() {
		t.Fatal(d)
	}
	model.Plan = types.StringNull()
	if got != model {
		t.Fatalf("update: got %+v, want %+v", got, model)
	}
}

func TestOrganizationImportAndRefresh(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		access string
		marker types.String
	}{
		{"complimentary", `"edition":"enterprise","complimentary":true`, types.StringValue(provisionedPlan)},
		{"legacy", `"edition":"provisioned"`, types.StringValue(provisionedPlan)},
		{"paid", `"edition":"enterprise","complimentary":false`, types.StringNull()},
		{"community", `"edition":"community"`, types.StringNull()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := testPlatformClient(t, func(w http.ResponseWriter, req *http.Request) {
				if req.Method != "GET" || (req.URL.Path != "/api/organizations/acme" && req.URL.Path != "/api/organizations/org-id") {
					t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
				}
				fmt.Fprintf(w, `{"id":"org-id","slug":"acme","name":"Acme",%s}`, tc.access)
			})
			r := &organizationResource{client: c}
			var s fwresource.SchemaResponse
			r.Schema(ctx, fwresource.SchemaRequest{}, &s)
			imp := fwresource.ImportStateResponse{State: tfsdk.State{Schema: s.Schema}}
			r.ImportState(ctx, fwresource.ImportStateRequest{ID: "acme"}, &imp)
			if imp.Diagnostics.HasError() {
				t.Fatal(imp.Diagnostics)
			}
			var model organizationResourceModel
			if d := imp.State.Get(ctx, &model); d.HasError() {
				t.Fatal(d)
			}
			if model.ID.ValueString() != "org-id" || !model.Plan.Equal(tc.marker) {
				t.Fatalf("import: %+v", model)
			}

			// Neither an access change nor a different API spelling should rewrite state.
			for _, marker := range []types.String{types.StringNull(), types.StringValue(provisionedPlan)} {
				model.Plan = marker
				model.Slug = types.StringValue("acme")
				model.Name = types.StringValue("Acme")
				if d := imp.State.Set(ctx, &model); d.HasError() {
					t.Fatal(d)
				}
				resp := fwresource.ReadResponse{State: imp.State}
				r.Read(ctx, fwresource.ReadRequest{State: imp.State}, &resp)
				if resp.Diagnostics.HasError() {
					t.Fatal(resp.Diagnostics)
				}
				if !resp.State.Raw.Equal(imp.State.Raw) {
					t.Fatalf("unexpected change: %v", resp.State.Raw)
				}
			}
		})
	}
}
