package content

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwpath "github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

func TestSchemaContracts(t *testing.T) {
	want := map[string]resource.Resource{"hermes_profile_soul": NewSoulResource(), "hermes_custom_skill": NewSkillResource(), "hermes_skill_file": NewSkillFileResource(), "hermes_team_file": NewTeamFileResource()}
	for name, instance := range want {
		var metadata resource.MetadataResponse
		instance.Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
		if metadata.TypeName != name {
			t.Fatalf("type name = %q, want %q", metadata.TypeName, name)
		}
		var response resource.SchemaResponse
		instance.Schema(context.Background(), resource.SchemaRequest{}, &response)
		if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
			t.Fatalf("%s schema validation diagnostics: %v", name, diagnostics)
		}
		for _, attribute := range []string{"id", "content"} {
			if _, ok := response.Schema.Attributes[attribute]; !ok {
				t.Fatalf("%s schema is missing %q", name, attribute)
			}
		}
	}
}

func TestSoulLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SoulResource{client: client}

	state, diagnostics := createResource(t, instance, map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "content": text("You are concise.")})
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if got, _ := fake.soul("assistant"); got != "You are concise." || attribute(t, state, "id") != "assistant" {
		t.Fatalf("created soul = %q, id = %q", got, attribute(t, state, "id"))
	}

	fake.setSoul("assistant", "Edited in the dashboard.")
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "content") != "Edited in the dashboard." {
		t.Fatalf("Read content = %q, removed = %v, diagnostics = %v", attribute(t, state, "content"), removed, diagnostics)
	}

	state, diagnostics = updateResource(t, instance, state, map[string]tftypes.Value{"id": text("assistant"), "profile": text("assistant"), "content": text("You are thorough.")})
	if got, _ := fake.soul("assistant"); diagnostics.HasError() || got != "You are thorough." {
		t.Fatalf("updated soul = %q, diagnostics = %v", got, diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if got, exists := fake.soul("assistant"); got != "" || !exists {
		t.Fatalf("soul after destroy = %q (exists %v), want an empty file", got, exists)
	}

	fake.dropSoul("assistant")
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing SOUL.md: removed = %v, diagnostics = %v", removed, diagnostics)
	}

	imported, diagnostics := importResource(t, instance, "assistant")
	if diagnostics.HasError() || attribute(t, imported, "profile") != "assistant" || attribute(t, imported, "id") != "assistant" {
		t.Fatalf("import state profile = %q, diagnostics = %v", attribute(t, imported, "profile"), diagnostics)
	}
}

func TestCustomSkillLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SkillResource{client: client}
	plan := map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "name": text("release-notes"), "category": text("writing"), "content": text("first")}

	state, diagnostics := createResource(t, instance, plan)
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if got, _ := fake.skill("assistant/release-notes"); got != "first" || attribute(t, state, "id") != "assistant/release-notes" || !fake.called("POST /api/skills") {
		t.Fatalf("created skill = %q, id = %q", got, attribute(t, state, "id"))
	}

	plan["content"] = text("second")
	state, diagnostics = updateResource(t, instance, state, plan)
	if got, _ := fake.skill("assistant/release-notes"); diagnostics.HasError() || got != "second" || attribute(t, state, "id") != "assistant/release-notes" {
		t.Fatalf("updated skill = %q, id = %q, diagnostics = %v", got, attribute(t, state, "id"), diagnostics)
	}

	fake.setSkill("assistant/release-notes", "edited")
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "content") != "edited" {
		t.Fatalf("Read content = %q, removed = %v, diagnostics = %v", attribute(t, state, "content"), removed, diagnostics)
	}

	diagnostics = deleteResource(instance, state)
	if diagnostics.HasError() || diagnostics.WarningsCount() != 1 {
		t.Fatalf("Delete diagnostics = %v, want exactly one warning", diagnostics)
	}
	if _, exists := fake.skill("assistant/release-notes"); !exists {
		t.Fatal("destroy removed the skill, but Hermes has no delete API for it")
	}

	fake.dropSkill("assistant/release-notes")
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing skill: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestCustomSkillAdoptsExistingSkill(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.setSkill("default/release-notes", "written by hand")
	instance := &SkillResource{client: client}

	_, diagnostics := createResource(t, instance, map[string]tftypes.Value{"id": unknown(), "profile": text("default"), "name": text("release-notes"), "category": null(), "content": text("managed")})
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if got, _ := fake.skill("default/release-notes"); got != "managed" || fake.called("POST /api/skills") {
		t.Fatalf("adopted skill = %q, created anew = %v", got, fake.called("POST /api/skills"))
	}
}

func TestCustomSkillImport(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &SkillResource{client: client}

	imported, diagnostics := importResource(t, instance, "assistant/release-notes")
	if diagnostics.HasError() || attribute(t, imported, "profile") != "assistant" || attribute(t, imported, "name") != "release-notes" {
		t.Fatalf("import state = %q/%q, diagnostics = %v", attribute(t, imported, "profile"), attribute(t, imported, "name"), diagnostics)
	}
	for _, invalid := range []string{"", "assistant", "/release-notes", "assistant/"} {
		if _, diagnostics = importResource(t, instance, invalid); !diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func TestSkillFileLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SkillFileResource{client: client}
	const target = "/opt/data/profiles/assistant/skills/vendor/team/review/SKILL.md"
	plan := map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "path": text("team/review/SKILL.md"), "content": text("first")}

	state, diagnostics := createResource(t, instance, plan)
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if got, _ := fake.file(target); got != "first" || attribute(t, state, "id") != target {
		t.Fatalf("created file = %q, id = %q", got, attribute(t, state, "id"))
	}

	plan["id"], plan["content"] = text(target), text("second")
	state, diagnostics = updateResource(t, instance, state, plan)
	if got, _ := fake.file(target); diagnostics.HasError() || got != "second" {
		t.Fatalf("updated file = %q, diagnostics = %v", got, diagnostics)
	}

	fake.setFile(target, "edited")
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "content") != "edited" {
		t.Fatalf("Read content = %q, removed = %v, diagnostics = %v", attribute(t, state, "content"), removed, diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if _, exists := fake.file(target); exists {
		t.Fatal("destroy left the skill file in place")
	}
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete of an already missing file: %v", diagnostics)
	}
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing file: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestSkillFilePath(t *testing.T) {
	if got, err := skillFilePath("/opt/data", "default", "team/review/SKILL.md"); err != nil || got != "/opt/data/skills/vendor/team/review/SKILL.md" {
		t.Fatalf("default profile path = %q, %v", got, err)
	}
	if got, err := skillFilePath("/opt/data", "assistant", "team/./review/../review/notes.md"); err != nil || got != "/opt/data/profiles/assistant/skills/vendor/team/review/notes.md" {
		t.Fatalf("named profile path = %q, %v", got, err)
	}
	for _, invalid := range [][2]string{{"assistant", ""}, {"assistant", "."}, {"assistant", ".."}, {"assistant", "../other/SKILL.md"}, {"assistant", "a/../../SKILL.md"}, {"assistant", "/etc/passwd"}, {"Assistant", "a.md"}, {"../x", "a.md"}, {"", "a.md"}} {
		if got, err := skillFilePath("/opt/data", invalid[0], invalid[1]); err == nil {
			t.Fatalf("skillFilePath(%q, %q) = %q, want an error", invalid[0], invalid[1], got)
		}
	}
}

func TestSkillFileRejectsEscapingPath(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SkillFileResource{client: client}

	_, diagnostics := createResource(t, instance, map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "path": text("../../.env"), "content": text("x")})
	if !diagnostics.HasError() || fake.called("POST /api/files/upload") {
		t.Fatalf("escaping path: diagnostics = %v, uploaded = %v", diagnostics, fake.called("POST /api/files/upload"))
	}
}

func TestTeamFileLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &TeamFileResource{client: client}
	const target = "/opt/data/team/projects/example.yaml"
	plan := map[string]tftypes.Value{"id": unknown(), "path": text("projects/example.yaml"), "content": text("name: first\n")}

	state, diagnostics := createResource(t, instance, plan)
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if got, _ := fake.file(target); got != "name: first\n" || attribute(t, state, "id") != target {
		t.Fatalf("created file = %q, id = %q", got, attribute(t, state, "id"))
	}

	plan["id"], plan["content"] = text(target), text("name: second\n")
	state, diagnostics = updateResource(t, instance, state, plan)
	if got, _ := fake.file(target); diagnostics.HasError() || got != "name: second\n" {
		t.Fatalf("updated file = %q, diagnostics = %v", got, diagnostics)
	}

	fake.setFile(target, "name: edited\n")
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "content") != "name: edited\n" {
		t.Fatalf("Read content = %q, removed = %v, diagnostics = %v", attribute(t, state, "content"), removed, diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if _, exists := fake.file(target); exists {
		t.Fatal("destroy left the team file in place")
	}
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing file: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestTeamFilePath(t *testing.T) {
	if got, err := fullPath("/opt/data", "policies/./review.md"); err != nil || got != "/opt/data/team/policies/review.md" {
		t.Fatalf("team path = %q, %v", got, err)
	}
	for _, invalid := range []string{"", ".", "..", "../secrets.yaml", "a/../../secrets.yaml", "/etc/passwd"} {
		if got, err := fullPath("/opt/data", invalid); err == nil {
			t.Fatalf("fullPath(%q) = %q, want an error", invalid, got)
		}
	}
}

func TestFilesFollowConfiguredDataDir(t *testing.T) {
	fake, client := newFakeHermes(t)
	client.SetDataDir("/srv/hermes")

	team := &TeamFileResource{client: client}
	state, diagnostics := createResource(t, team, map[string]tftypes.Value{"id": unknown(), "path": text("projects/example.yaml"), "content": text("a: 1\n")})
	if got, _ := fake.file("/srv/hermes/team/projects/example.yaml"); diagnostics.HasError() || got != "a: 1\n" || attribute(t, state, "id") != "/srv/hermes/team/projects/example.yaml" {
		t.Fatalf("team file: content = %q, id = %q, diagnostics = %v", got, attribute(t, state, "id"), diagnostics)
	}

	skills := &SkillFileResource{client: client}
	const named = "/srv/hermes/profiles/assistant/skills/vendor/a/SKILL.md"
	const unnamed = "/srv/hermes/skills/vendor/a/SKILL.md"
	if _, diagnostics = createResource(t, skills, map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "path": text("a/SKILL.md"), "content": text("x")}); diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if _, diagnostics = createResource(t, skills, map[string]tftypes.Value{"id": unknown(), "profile": text("default"), "path": text("a/SKILL.md"), "content": text("y")}); diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if got, _ := fake.file(named); got != "x" {
		t.Fatalf("named profile file = %q", got)
	}
	if got, _ := fake.file(unnamed); got != "y" {
		t.Fatalf("default profile file = %q", got)
	}
	if _, exists := fake.file("/opt/data/team/projects/example.yaml"); exists {
		t.Fatal("a file was written under the default data directory")
	}
}

func TestDataDirDefault(t *testing.T) {
	_, client := newFakeHermes(t)
	if client.DataDir() != "/opt/data" {
		t.Fatalf("default data dir = %q", client.DataDir())
	}
	client.SetDataDir(" ")
	if client.DataDir() != "/opt/data" {
		t.Fatalf("blank data dir = %q, want the default", client.DataDir())
	}
}

func TestSkillFileImport(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SkillFileResource{client: client}
	const target = "/opt/data/profiles/assistant/skills/vendor/team/review/SKILL.md"
	fake.setFile(target, "from hermes")

	imported, diagnostics := importResource(t, instance, "assistant:team/review/SKILL.md")
	if diagnostics.HasError() || attribute(t, imported, "profile") != "assistant" || attribute(t, imported, "path") != "team/review/SKILL.md" || attribute(t, imported, "id") != target {
		t.Fatalf("import state: profile = %q, path = %q, id = %q, diagnostics = %v", attribute(t, imported, "profile"), attribute(t, imported, "path"), attribute(t, imported, "id"), diagnostics)
	}
	state, removed, diagnostics := readResource(instance, imported)
	if diagnostics.HasError() || removed || attribute(t, state, "content") != "from hermes" {
		t.Fatalf("Read after import: content = %q, removed = %v, diagnostics = %v", attribute(t, state, "content"), removed, diagnostics)
	}
	for _, invalid := range []string{"", "assistant", "assistant:", "assistant:../x", "Assistant:a.md", ":a.md", "assistant:/etc/passwd"} {
		if _, diagnostics = importResource(t, instance, invalid); !diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func TestTeamFileImport(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &TeamFileResource{client: client}
	const target = "/opt/data/team/projects/example.yaml"
	fake.setFile(target, "name: imported\n")

	imported, diagnostics := importResource(t, instance, "projects/example.yaml")
	if diagnostics.HasError() || attribute(t, imported, "path") != "projects/example.yaml" || attribute(t, imported, "id") != target {
		t.Fatalf("import state: path = %q, id = %q, diagnostics = %v", attribute(t, imported, "path"), attribute(t, imported, "id"), diagnostics)
	}
	state, removed, diagnostics := readResource(instance, imported)
	if diagnostics.HasError() || removed || attribute(t, state, "content") != "name: imported\n" {
		t.Fatalf("Read after import: content = %q, removed = %v, diagnostics = %v", attribute(t, state, "content"), removed, diagnostics)
	}
	for _, invalid := range []string{"", ".", "../x", "/etc/passwd"} {
		if _, diagnostics = importResource(t, instance, invalid); !diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func null() tftypes.Value { return tftypes.NewValue(tftypes.String, nil) }

func unknown() tftypes.Value { return tftypes.NewValue(tftypes.String, tftypes.UnknownValue) }

func stateFor(t *testing.T, instance resource.Resource, values map[string]tftypes.Value) tfsdk.State {
	t.Helper()
	var response resource.SchemaResponse
	instance.Schema(context.Background(), resource.SchemaRequest{}, &response)
	objectType := response.Schema.Type().TerraformType(context.Background())
	if values == nil {
		return tfsdk.State{Raw: tftypes.NewValue(objectType, nil), Schema: response.Schema}
	}
	return tfsdk.State{Raw: tftypes.NewValue(objectType, values), Schema: response.Schema}
}

func attribute(t *testing.T, state tfsdk.State, name string) string {
	t.Helper()
	var value types.String
	if diagnostics := state.GetAttribute(context.Background(), fwpath.Root(name), &value); diagnostics.HasError() {
		t.Fatalf("read attribute %q: %v", name, diagnostics)
	}
	return value.ValueString()
}

func createResource(t *testing.T, instance resource.Resource, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	plan := stateFor(t, instance, values)
	response := resource.CreateResponse{State: plan}
	instance.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan(plan)}, &response)
	return response.State, response.Diagnostics
}

func updateResource(t *testing.T, instance resource.Resource, prior tfsdk.State, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	plan := stateFor(t, instance, values)
	response := resource.UpdateResponse{State: prior}
	instance.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan(plan), State: prior}, &response)
	return response.State, response.Diagnostics
}

func readResource(instance resource.Resource, state tfsdk.State) (tfsdk.State, bool, diag.Diagnostics) {
	response := resource.ReadResponse{State: state}
	instance.Read(context.Background(), resource.ReadRequest{State: state}, &response)
	if response.State.Raw.IsNull() {
		return state, true, response.Diagnostics
	}
	return response.State, false, response.Diagnostics
}

func deleteResource(instance resource.Resource, state tfsdk.State) diag.Diagnostics {
	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	return response.Diagnostics
}

func importResource(t *testing.T, instance resource.ResourceWithImportState, id string) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	response := resource.ImportStateResponse{State: stateFor(t, instance, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, &response)
	return response.State, response.Diagnostics
}

// fakeHermes is an in-memory stand-in for the dashboard routes the content
// resources use: profile SOUL.md, skill content, and the managed files API.
type fakeHermes struct {
	mu     sync.Mutex
	souls  map[string]string
	skills map[string]string
	files  map[string]string
	calls  []string
	// categories is the category Hermes lists for a skill, keyed like skills.
	categories map[string]string
	// failList makes the skill inventory route answer with a server error.
	failList bool
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{souls: map[string]string{}, skills: map[string]string{}, files: map[string]string{}, categories: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) soul(profile string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.souls[profile]
	return value, ok
}

func (f *fakeHermes) setSoul(profile, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.souls[profile] = value
}

func (f *fakeHermes) dropSoul(profile string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.souls, profile)
}

func (f *fakeHermes) skill(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.skills[key]
	return value, ok
}

func (f *fakeHermes) setSkill(key, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.skills[key] = value
}

func (f *fakeHermes) setSkillCategory(key, category string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.categories[key] = category
}

func (f *fakeHermes) dropSkill(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.skills, key)
}

func (f *fakeHermes) file(name string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	value, ok := f.files[name]
	return value, ok
}

func (f *fakeHermes) setFile(name, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[name] = value
}

func (f *fakeHermes) called(call string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, seen := range f.calls {
		if seen == call {
			return true
		}
	}
	return false
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)

	var body struct {
		Name     string `json:"name"`
		Category string `json:"category"`
		Content  string `json:"content"`
		Profile  string `json:"profile"`
		Path     string `json:"path"`
		DataURL  string `json:"data_url"`
	}
	if r.Method != http.MethodGet {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	query := r.URL.Query()

	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case strings.HasPrefix(r.URL.Path, "/api/profiles/") && strings.HasSuffix(r.URL.Path, "/soul"):
		profile := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/profiles/"), "/soul")
		if r.Method == http.MethodPut {
			f.souls[profile] = body.Content
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		content, exists := f.souls[profile]
		writeJSON(w, http.StatusOK, map[string]any{"content": content, "exists": exists})
	case r.URL.Path == "/api/skills/content" && r.Method == http.MethodGet:
		content, ok := f.skills[query.Get("profile")+"/"+query.Get("name")]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Skill not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"content": content})
	case r.URL.Path == "/api/skills/content" && r.Method == http.MethodPut:
		key := body.Profile + "/" + body.Name
		if _, ok := f.skills[key]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Skill not found"})
			return
		}
		f.skills[key] = body.Content
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/skills" && r.Method == http.MethodPost:
		key := body.Profile + "/" + body.Name
		if _, ok := f.skills[key]; ok {
			writeJSON(w, http.StatusConflict, map[string]any{"detail": "Skill already exists"})
			return
		}
		f.skills[key] = body.Content
		f.categories[key] = body.Category
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/skills" && r.Method == http.MethodGet:
		if f.failList {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"detail": "boom"})
			return
		}
		listed := []map[string]any{}
		for key := range f.skills {
			if profile, name, _ := strings.Cut(key, "/"); profile == query.Get("profile") {
				listed = append(listed, map[string]any{"name": name, "category": f.categories[key], "enabled": true})
			}
		}
		writeJSON(w, http.StatusOK, listed)
	case r.URL.Path == "/api/files/upload" && r.Method == http.MethodPost:
		_, encoded, _ := strings.Cut(body.DataURL, ",")
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "Invalid data URL"})
			return
		}
		f.files[body.Path] = string(raw)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/files/read" && r.Method == http.MethodGet:
		content, ok := f.files[query.Get("path")]
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Path not found"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data_url": "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte(content))})
	case r.URL.Path == "/api/files" && r.Method == http.MethodDelete:
		if _, ok := f.files[body.Path]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Path not found"})
			return
		}
		delete(f.files, body.Path)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func TestCustomSkillCategoryIsRecordedWhenNotConfigured(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.setSkill("assistant/release-notes", "written by hand")
	fake.setSkillCategory("assistant/release-notes", "writing")
	instance := &SkillResource{client: client}

	// category is Optional and Computed, so an unset category reaches Create as unknown.
	state, diagnostics := createResource(t, instance, map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "name": text("release-notes"), "category": unknown(), "content": text("managed")})
	if diagnostics.HasError() || attribute(t, state, "category") != "writing" {
		t.Fatalf("category after adopting = %q, diagnostics = %v", attribute(t, state, "category"), diagnostics)
	}

	state, diagnostics = updateResource(t, instance, state, map[string]tftypes.Value{"id": text("assistant/release-notes"), "profile": text("assistant"), "name": text("release-notes"), "category": unknown(), "content": text("changed")})
	if diagnostics.HasError() || attribute(t, state, "category") != "writing" {
		t.Fatalf("category after update = %q, diagnostics = %v", attribute(t, state, "category"), diagnostics)
	}
}

func TestCustomSkillWithoutCategoryStaysNull(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SkillResource{client: client}

	state, diagnostics := createResource(t, instance, map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "name": text("flat"), "category": unknown(), "content": text("body")})
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if got := attribute(t, state, "category"); got != "" {
		t.Fatalf("category = %q, want null for a skill Hermes lists without one", got)
	}
	var value types.String
	if state.GetAttribute(context.Background(), fwpath.Root("category"), &value); !value.IsNull() {
		t.Fatalf("category is %s, want null", value)
	}

	// A failing skill inventory must not fail a refresh; the category just stays null.
	fake.mu.Lock()
	fake.failList = true
	fake.mu.Unlock()
	if _, _, diagnostics = readResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Read with a failing inventory: %v", diagnostics)
	}
}

func TestCustomSkillImportReadsCategory(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.setSkill("assistant/release-notes", "body")
	fake.setSkillCategory("assistant/release-notes", "writing")
	instance := &SkillResource{client: client}

	imported, diagnostics := importResource(t, instance, "assistant/release-notes")
	if diagnostics.HasError() {
		t.Fatalf("import diagnostics: %v", diagnostics)
	}
	state, removed, diagnostics := readResource(instance, imported)
	if diagnostics.HasError() || removed {
		t.Fatalf("Read after import: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	if attribute(t, state, "category") != "writing" || attribute(t, state, "content") != "body" {
		t.Fatalf("imported category = %q, content = %q", attribute(t, state, "category"), attribute(t, state, "content"))
	}
}

func TestCustomSkillReadKeepsRecordedCategory(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SkillResource{client: client}
	state, diagnostics := createResource(t, instance, map[string]tftypes.Value{"id": unknown(), "profile": text("assistant"), "name": text("release-notes"), "category": text("writing"), "content": text("body")})
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	// The skill is never moved after creation, so a different category on the server is not drift.
	fake.setSkillCategory("assistant/release-notes", "elsewhere")
	state, _, diagnostics = readResource(instance, state)
	if diagnostics.HasError() || attribute(t, state, "category") != "writing" {
		t.Fatalf("category after Read = %q, diagnostics = %v", attribute(t, state, "category"), diagnostics)
	}
}
