package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

func TestSchemaContract(t *testing.T) {
	var response frameworkresource.SchemaResponse
	NewResource().Schema(context.Background(), frameworkresource.SchemaRequest{}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", response.Diagnostics)
	}
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "name", "url", "auth", "bearer_token_env", "enabled", "tools_include", "tools_exclude", "transport"} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("schema is missing %q", name)
		}
	}
}

func TestValidateConfig(t *testing.T) {
	valid := resourceModel{
		Profile: types.StringValue("assistant"),
		Name:    types.StringValue("docs"),
		URL:     types.StringValue("https://docs.example.com/mcp"),
		Auth:    types.StringValue("oauth"),
	}
	if err := validateConfig(valid); err != nil {
		t.Fatalf("valid MCP config: %v", err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*resourceModel)
	}{
		{name: "default profile is still explicit but valid", mutate: func(model *resourceModel) { model.Profile = types.StringValue("default") }},
		{name: "invalid profile", mutate: func(model *resourceModel) { model.Profile = types.StringValue("Assistant") }},
		{name: "invalid name", mutate: func(model *resourceModel) { model.Name = types.StringValue("docs/server") }},
		{name: "invalid URL", mutate: func(model *resourceModel) { model.URL = types.StringValue("docs") }},
		{name: "header requires an environment reference", mutate: func(model *resourceModel) { model.Auth = types.StringValue("header") }},
		{name: "bearer reference requires header auth", mutate: func(model *resourceModel) {
			model.BearerTokenEnv = types.StringValue("DOCS_MCP_TOKEN")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := valid
			test.mutate(&candidate)
			err := validateConfig(candidate)
			if test.name == "default profile is still explicit but valid" {
				if err != nil {
					t.Fatalf("default profile: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateConfig(%#v) succeeded, want an error", candidate)
			}
		})
	}
}

func TestBearerTokenFromPlanReadsOnlyNamedEnvironmentVariable(t *testing.T) {
	t.Setenv("HERMES_TEST_MCP_TOKEN", "token-value")
	token, err := bearerTokenFromPlan(resourceModel{
		Auth:           types.StringValue("header"),
		BearerTokenEnv: types.StringValue("HERMES_TEST_MCP_TOKEN"),
	})
	if err != nil || token != "token-value" {
		t.Fatalf("bearerTokenFromPlan = (%q, %v)", token, err)
	}

	if _, err := bearerTokenFromPlan(resourceModel{
		Auth:           types.StringValue("header"),
		BearerTokenEnv: types.StringValue("HERMES_MISSING_MCP_TOKEN"),
	}); err == nil {
		t.Fatal("missing bearer token environment variable unexpectedly succeeded")
	}

}

func TestResourceCreateUpdateAndReadLifecycle(t *testing.T) {
	client := &fakeMCPClient{}
	instance := &Resource{client: client}
	plan := resourceModel{
		Profile: types.StringValue("assistant"),
		Name:    types.StringValue("docs"),
		URL:     types.StringValue("http://docs.example.com/mcp"),
		Auth:    types.StringValue("none"),
		Enabled: types.BoolValue(true),
	}
	planState := mcpState(t, plan)
	createResponse := frameworkresource.CreateResponse{State: planState}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}, &createResponse)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", createResponse.Diagnostics)
	}
	var created resourceModel
	createResponse.Diagnostics.Append(createResponse.State.Get(context.Background(), &created)...)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("decode Create state: %v", createResponse.Diagnostics)
	}
	if created.ID.ValueString() != "assistant:docs" || created.Transport.ValueString() != "http" {
		t.Fatalf("created state = %#v, want profile-scoped HTTP identity", created)
	}

	updatedPlan := created
	updatedPlan.Enabled = types.BoolValue(false)
	updatedPlanState := mcpState(t, updatedPlan)
	updateResponse := frameworkresource.UpdateResponse{State: createResponse.State}
	instance.Update(context.Background(), frameworkresource.UpdateRequest{
		Plan:  tfsdk.Plan(updatedPlanState),
		State: createResponse.State,
	}, &updateResponse)
	if updateResponse.Diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", updateResponse.Diagnostics)
	}
	if client.servers[0].Enabled {
		t.Fatal("MCP server remained enabled after update")
	}

	readRequest := frameworkresource.ReadRequest{State: updateResponse.State}
	readResponse := frameworkresource.ReadResponse{State: readRequest.State}
	instance.Read(context.Background(), readRequest, &readResponse)
	if readResponse.Diagnostics.HasError() {
		t.Fatalf("Read diagnostics: %v", readResponse.Diagnostics)
	}
	var read resourceModel
	readResponse.Diagnostics.Append(readResponse.State.Get(context.Background(), &read)...)
	if readResponse.Diagnostics.HasError() || read.Enabled.ValueBool() {
		t.Fatalf("read state = %#v, want disabled server", read)
	}
}

func TestResourceCreateHeaderAuthenticationUsesEnvironmentReference(t *testing.T) {
	t.Setenv("HERMES_TEST_MCP_TOKEN", "secret-token")
	client := &fakeMCPClient{}
	instance := &Resource{client: client}
	plan := resourceModel{
		Profile:        types.StringValue("assistant"),
		Name:           types.StringValue("homeassistant"),
		URL:            types.StringValue("http://homeassistant/mcp"),
		Auth:           types.StringValue("header"),
		BearerTokenEnv: types.StringValue("HERMES_TEST_MCP_TOKEN"),
		Enabled:        types.BoolValue(true),
	}
	response := frameworkresource.CreateResponse{State: mcpState(t, plan)}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(response.State)}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", response.Diagnostics)
	}
	if len(client.requests) != 1 || client.requests[0].BearerToken != "secret-token" {
		t.Fatalf("create requests = %#v, want one request with resolved token", client.requests)
	}
	if client.requests[0].BearerToken == stringValue(plan.BearerTokenEnv) {
		t.Fatal("provider sent the environment variable name as the bearer token")
	}
	var state resourceModel
	response.Diagnostics.Append(response.State.Get(context.Background(), &state)...)
	if response.Diagnostics.HasError() {
		t.Fatalf("decode Create state: %v", response.Diagnostics)
	}
	if state.BearerTokenEnv.ValueString() != "HERMES_TEST_MCP_TOKEN" {
		t.Fatalf("bearer token state = %q, want environment reference", state.BearerTokenEnv.ValueString())
	}
}

func TestReadRemovesMissingServer(t *testing.T) {
	instance := &Resource{client: &fakeMCPClient{}}
	state := mcpState(t, resourceModel{
		ID: types.StringValue("assistant:docs"), Profile: types.StringValue("assistant"), Name: types.StringValue("docs"),
		URL: types.StringValue("http://docs/mcp"), Auth: types.StringValue("none"), Enabled: types.BoolValue(true),
	})
	response := frameworkresource.ReadResponse{State: state}
	instance.Read(context.Background(), frameworkresource.ReadRequest{State: state}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Read diagnostics: %v", response.Diagnostics)
	}
	if !response.State.Raw.IsKnown() || !response.State.Raw.IsNull() {
		t.Fatal("missing server did not become a null state")
	}
}

func TestParseID(t *testing.T) {
	profile, name, err := parseID("assistant:docs")
	if err != nil || profile != "assistant" || name != "docs" {
		t.Fatalf("parseID = (%q, %q, %v)", profile, name, err)
	}
	for _, id := range []string{"", "assistant", "Assistant:docs", "assistant:docs/server"} {
		if _, _, err := parseID(id); err == nil {
			t.Fatalf("parseID(%q) succeeded, want error", id)
		}
	}
}

type fakeMCPClient struct {
	servers   []hermes.MCPServer
	requests  []hermes.MCPServerRequest
	toolCalls int
	toolsErr  error
}

func (f *fakeMCPClient) SetMCPServerTools(_ context.Context, _, name string, include, exclude []string) error {
	f.toolCalls++
	if f.toolsErr != nil {
		return f.toolsErr
	}
	for index := range f.servers {
		if f.servers[index].Name == name {
			filter := hermes.MCPToolsFilter{Include: include}
			if include == nil {
				filter.Exclude = exclude
			}
			f.servers[index].Tools = filter
		}
	}
	return nil
}

func (f *fakeMCPClient) ListMCPServers(context.Context, string) ([]hermes.MCPServer, error) {
	return append([]hermes.MCPServer(nil), f.servers...), nil
}

func (f *fakeMCPClient) CreateMCPServer(_ context.Context, request hermes.MCPServerRequest) error {
	f.requests = append(f.requests, request)
	f.servers = append(f.servers, hermes.MCPServer{
		Name: request.Name, Transport: "http", URL: request.URL, Auth: request.Auth, Enabled: true,
	})
	return nil
}

func (f *fakeMCPClient) DeleteMCPServer(_ context.Context, _, name string) error {
	for index := range f.servers {
		if f.servers[index].Name == name {
			f.servers = append(f.servers[:index], f.servers[index+1:]...)
			return nil
		}
	}
	return nil
}

func (f *fakeMCPClient) SetMCPServerEnabled(_ context.Context, _, name string, enabled bool) error {
	for index := range f.servers {
		if f.servers[index].Name == name {
			f.servers[index].Enabled = enabled
			return nil
		}
	}
	return nil
}

func mcpState(t *testing.T, model resourceModel) tfsdk.State {
	t.Helper()
	schema := resourceSchema(context.Background(), frameworkresource.SchemaRequest{})
	return tfsdk.State{
		Raw:    tftypes.NewValue(schema.Type().TerraformType(context.Background()), mcpTerraformValue(model)),
		Schema: schema,
	}
}

func mcpTerraformValue(model resourceModel) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"id":               tftypes.NewValue(tftypes.String, terraformString(model.ID)),
		"profile":          tftypes.NewValue(tftypes.String, terraformString(model.Profile)),
		"name":             tftypes.NewValue(tftypes.String, terraformString(model.Name)),
		"url":              tftypes.NewValue(tftypes.String, terraformString(model.URL)),
		"auth":             tftypes.NewValue(tftypes.String, terraformString(model.Auth)),
		"bearer_token_env": tftypes.NewValue(tftypes.String, terraformString(model.BearerTokenEnv)),
		"enabled":          tftypes.NewValue(tftypes.Bool, terraformBool(model.Enabled)),
		"tools_include":    terraformList(model.ToolsInclude),
		"tools_exclude":    terraformList(model.ToolsExclude),
		"transport":        tftypes.NewValue(tftypes.String, terraformString(model.Transport)),
	}
}

func terraformString(value types.String) any {
	if value.IsNull() {
		return nil
	}
	return value.ValueString()
}

func terraformList(value types.List) tftypes.Value {
	listType := tftypes.List{ElementType: tftypes.String}
	if value.IsNull() {
		return tftypes.NewValue(listType, nil)
	}
	elements := []tftypes.Value{}
	for _, element := range value.Elements() {
		elements = append(elements, tftypes.NewValue(tftypes.String, element.(types.String).ValueString()))
	}
	return tftypes.NewValue(listType, elements)
}

func stringsList(values ...string) types.List {
	elements := []attr.Value{}
	for _, value := range values {
		elements = append(elements, types.StringValue(value))
	}
	return types.ListValueMust(types.StringType, elements)
}

func terraformBool(value types.Bool) any {
	if value.IsNull() {
		return nil
	}
	return value.ValueBool()
}

func TestToolsFilterLifecycle(t *testing.T) {
	client := &fakeMCPClient{}
	instance := &Resource{client: client}
	plan := resourceModel{
		Profile:      types.StringValue("assistant"),
		Name:         types.StringValue("docs"),
		URL:          types.StringValue("http://docs.example.com/mcp"),
		Auth:         types.StringValue("none"),
		Enabled:      types.BoolValue(true),
		ToolsInclude: stringsList("search", "fetch"),
		ToolsExclude: types.ListNull(types.StringType),
	}
	planState := mcpState(t, plan)
	create := frameworkresource.CreateResponse{State: planState}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", create.Diagnostics)
	}
	if client.toolCalls != 1 || len(client.servers[0].Tools.Include) != 2 {
		t.Fatalf("tool calls = %d, filter = %#v, want one call with the include list", client.toolCalls, client.servers[0].Tools)
	}
	var created resourceModel
	create.Diagnostics.Append(create.State.Get(context.Background(), &created)...)
	if create.Diagnostics.HasError() || !created.ToolsInclude.Equal(plan.ToolsInclude) || !created.ToolsExclude.IsNull() {
		t.Fatalf("created state = %#v (%v)", created, create.Diagnostics)
	}

	// Switch to an exclude list.
	next := created
	next.ToolsInclude = types.ListNull(types.StringType)
	next.ToolsExclude = stringsList("danger")
	nextState := mcpState(t, next)
	update := frameworkresource.UpdateResponse{State: create.State}
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(nextState), State: create.State}, &update)
	if update.Diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", update.Diagnostics)
	}
	if client.toolCalls != 2 || client.servers[0].Tools.Include != nil || len(client.servers[0].Tools.Exclude) != 1 {
		t.Fatalf("tool calls = %d, filter = %#v, want the exclude list only", client.toolCalls, client.servers[0].Tools)
	}

	// Removing both lists clears the filter.
	cleared := next
	cleared.ToolsExclude = types.ListNull(types.StringType)
	clearedState := mcpState(t, cleared)
	update = frameworkresource.UpdateResponse{State: update.State}
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(clearedState), State: update.State}, &update)
	if update.Diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", update.Diagnostics)
	}
	if client.toolCalls != 3 || client.servers[0].Tools.Include != nil || client.servers[0].Tools.Exclude != nil {
		t.Fatalf("tool calls = %d, filter = %#v, want a cleared filter", client.toolCalls, client.servers[0].Tools)
	}
}

func TestReadDetectsToolsFilterDrift(t *testing.T) {
	remote := hermes.MCPServer{Name: "docs", Transport: "http", URL: "http://docs/mcp", Auth: "none", Enabled: true}
	remote.Tools = hermes.MCPToolsFilter{Include: []string{"search"}}
	client := &fakeMCPClient{servers: []hermes.MCPServer{remote}}
	instance := &Resource{client: client}
	state := mcpState(t, resourceModel{
		ID: types.StringValue("assistant:docs"), Profile: types.StringValue("assistant"), Name: types.StringValue("docs"),
		URL: types.StringValue("http://docs/mcp"), Auth: types.StringValue("none"), Enabled: types.BoolValue(true),
		ToolsInclude: types.ListNull(types.StringType), ToolsExclude: types.ListNull(types.StringType),
	})
	response := frameworkresource.ReadResponse{State: state}
	instance.Read(context.Background(), frameworkresource.ReadRequest{State: state}, &response)
	var read resourceModel
	response.Diagnostics.Append(response.State.Get(context.Background(), &read)...)
	if response.Diagnostics.HasError() || !read.ToolsInclude.Equal(stringsList("search")) {
		t.Fatalf("read state = %#v (%v), want the remote include list", read, response.Diagnostics)
	}
}

func TestReadKeepsOmittedToolsNullWhenHermesHasNoFilter(t *testing.T) {
	client := &fakeMCPClient{servers: []hermes.MCPServer{{Name: "docs", Transport: "http", URL: "http://docs/mcp", Auth: "none", Enabled: true}}}
	instance := &Resource{client: client}
	state := mcpState(t, resourceModel{
		ID: types.StringValue("assistant:docs"), Profile: types.StringValue("assistant"), Name: types.StringValue("docs"),
		URL: types.StringValue("http://docs/mcp"), Auth: types.StringValue("none"), Enabled: types.BoolValue(true),
		ToolsInclude: types.ListNull(types.StringType), ToolsExclude: types.ListNull(types.StringType),
	})
	response := frameworkresource.ReadResponse{State: state}
	instance.Read(context.Background(), frameworkresource.ReadRequest{State: state}, &response)
	var read resourceModel
	response.Diagnostics.Append(response.State.Get(context.Background(), &read)...)
	if response.Diagnostics.HasError() || !read.ToolsInclude.IsNull() || !read.ToolsExclude.IsNull() {
		t.Fatalf("read state = %#v (%v), want null tool lists", read, response.Diagnostics)
	}
}

func TestCreateRollsBackWhenToolsFilterFails(t *testing.T) {
	client := &fakeMCPClient{toolsErr: errors.New("boom")}
	instance := &Resource{client: client}
	plan := mcpState(t, resourceModel{
		Profile: types.StringValue("assistant"), Name: types.StringValue("docs"), URL: types.StringValue("http://docs/mcp"),
		Auth: types.StringValue("none"), Enabled: types.BoolValue(true),
		ToolsInclude: stringsList("search"), ToolsExclude: types.ListNull(types.StringType),
	})
	response := frameworkresource.CreateResponse{State: plan}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(plan)}, &response)
	if !response.Diagnostics.HasError() {
		t.Fatal("Create succeeded although the tool filter failed")
	}
	if len(client.servers) != 0 {
		t.Fatalf("servers = %#v, want the registration rolled back", client.servers)
	}
}

func TestValidateToolsRefusals(t *testing.T) {
	base := resourceModel{
		Profile: types.StringValue("assistant"), Name: types.StringValue("docs"), URL: types.StringValue("https://docs/mcp"),
		Auth: types.StringValue("none"), ToolsInclude: types.ListNull(types.StringType), ToolsExclude: types.ListNull(types.StringType),
	}
	for _, test := range []struct {
		name   string
		mutate func(*resourceModel)
	}{
		{"include with exclude", func(m *resourceModel) {
			m.ToolsInclude = stringsList("a")
			m.ToolsExclude = stringsList("b")
		}},
		{"empty exclude", func(m *resourceModel) { m.ToolsExclude = stringsList() }},
		{"blank entry", func(m *resourceModel) { m.ToolsInclude = stringsList("") }},
		{"whitespace entry", func(m *resourceModel) { m.ToolsExclude = stringsList(" a") }},
		{"duplicate entry", func(m *resourceModel) { m.ToolsInclude = stringsList("a", "a") }},
	} {
		candidate := base
		test.mutate(&candidate)
		if err := validateConfig(candidate); err == nil {
			t.Errorf("%s: validateConfig succeeded, want an error", test.name)
		}
	}
	empty := base
	empty.ToolsInclude = stringsList()
	if err := validateConfig(empty); err != nil {
		t.Fatalf("an empty include list is valid: %v", err)
	}
}

// An omitted auth is null at validation time; Terraform must still accept it.
func TestValidateConfigAcceptsOmittedAuth(t *testing.T) {
	err := validateConfig(resourceModel{
		Profile: types.StringValue("default"),
		Name:    types.StringValue("docs"),
		URL:     types.StringValue("https://docs.example.com/mcp"),
		Auth:    types.StringNull(),
	})
	if err != nil {
		t.Fatalf("omitted auth: %v", err)
	}
}
