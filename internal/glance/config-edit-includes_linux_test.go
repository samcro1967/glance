package glance

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const includeFixture = "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: clock # keep\n          - type: clock\n"

func configEditIncludeFixture(t *testing.T) (string, string, string) {
	t.Helper()
	root, dir, journal := configEditDiskFixture(t)
	writeEditSourceFixture(t, dir, "glance.yml", includeFixture)
	return root, dir, journal
}

func configEditIncludeFixtureCandidate(t *testing.T, root, action string, value any) *configEditCandidate {
	t.Helper()
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: action}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
	if err != nil {
		t.Fatal(err)
	}
	return candidate
}

func TestConfigEditIncludeRoundTrip(t *testing.T) {
	root, dir, journal := configEditIncludeFixture(t)
	recovery := openTestConfigEditRecovery(t, journal, dir)
	fragment := filepath.Join(dir, "clock.yaml")
	for _, step := range []struct {
		action string
		value  any
	}{
		{configEditExtractInclude, "clock.yaml"},
		{configEditInlineInclude, true},
		{configEditAttachInclude, "clock.yaml"},
		{configEditInlineInclude, true},
	} {
		candidate := configEditIncludeFixtureCandidate(t, root, step.action, step.value)
		record, err := persistConfigEdit(recovery, "include", candidate)
		if err != nil || !candidate.sourcesPersisted() || recovery.finish(record, true) != nil {
			t.Fatalf("%s failed: %v", step.action, err)
		}
		got, err := os.ReadFile(fragment)
		info, statErr := os.Stat(fragment)
		if err != nil || statErr != nil || info.Mode().Perm() != 0o600 || string(got) != "- type: clock # keep\n" {
			t.Fatalf("%s changed the fragment or metadata: %q %v %v", step.action, got, err, statErr)
		}
	}
	got, err := os.ReadFile(root)
	if err != nil || !bytes.Contains(got, []byte("          - type: clock # keep\n")) ||
		!bytes.HasSuffix(got, []byte("          - type: clock\n")) || bytes.Contains(got, []byte("$include:")) {
		t.Fatalf("unexpected inlined source: %q %v", got, err)
	}
}

func TestConfigEditCreationRollbackAndCollision(t *testing.T) {
	for _, phase := range []string{"collision", "rollback", "competing"} {
		t.Run(phase, func(t *testing.T) {
			root, dir, journal := configEditIncludeFixture(t)
			recovery := openTestConfigEditRecovery(t, journal, dir)
			fragment := filepath.Join(dir, "clock.yaml")
			candidate := configEditIncludeFixtureCandidate(t, root, configEditExtractInclude, "clock.yaml")
			original, err := os.Stat(root)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			record, err := persistConfigEdit(recovery, "creation", candidate, func() error {
				calls++
				if calls == 1 && phase == "collision" || calls == 2 && phase == "competing" {
					if err := os.WriteFile(fragment, []byte("external"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if calls == 2 {
					return errConfigEditConflict
				}
				return nil
			})
			pending, readErr := recovery.read(configEditPending)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if phase == "competing" {
				if !errors.Is(err, errConfigEditUncertain) || record == nil || pending == nil {
					t.Fatalf("competing writes must retain evidence: %v", err)
				}
			} else if !errors.Is(err, errConfigEditConflict) || record != nil || pending != nil {
				t.Fatalf("clean refusal must retire evidence: %v", err)
			}
			data, err := os.ReadFile(fragment)
			if phase == "rollback" && !errors.Is(err, os.ErrNotExist) ||
				phase != "rollback" && (err != nil || string(data) != "external") {
				t.Fatalf("wrong creation result: %q %v", data, err)
			}
			data, err = os.ReadFile(root)
			now, statErr := os.Stat(root)
			if err != nil || statErr != nil || !os.SameFile(original, now) || string(data) != includeFixture {
				t.Fatalf("referencing source changed: %v %v", err, statErr)
			}
		})
	}
}

func TestConfigEditCreationCrashRecovery(t *testing.T) {
	for _, phase := range []string{"creation-preimage", "creation-partial", "creation-postimage"} {
		t.Run(phase, func(t *testing.T) {
			root, dir, journal := configEditIncludeFixture(t)
			crashConfigEdit(t, root, journal, phase)
			recovery := openTestConfigEditRecovery(t, journal, dir)
			record, err := recovery.read(configEditPending)
			if err != nil || record == nil || record.Version != 3 || !record.Entries[0].Absent {
				t.Fatalf("missing absent preimage: %v", err)
			}
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			inputs, err := freezeConfigEditInputs(document)
			if err != nil {
				t.Fatal(err)
			}
			if phase == "creation-partial" {
				outcome, err := recovery.reconcileBatchImages(inputs, record, false)
				if outcome != "partial" || !errors.Is(err, errConfigEditUncertain) {
					t.Fatalf("partial generation accepted: %s %v", outcome, err)
				}
			}
			want := strings.TrimPrefix(phase, "creation-")
			if want == "partial" {
				want = "rolled-back"
			}
			outcome, err := recovery.reconcileBatchImages(inputs, record, true)
			if err != nil || outcome != want {
				t.Fatalf("recovery: %s %v", outcome, err)
			}
			_, err = os.Stat(filepath.Join(dir, "clock.yaml"))
			if want == "postimage" && err != nil || want != "postimage" && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected recovered path: %v", err)
			}
			restored, err := os.ReadFile(root)
			if err != nil || (want != "postimage") != (string(restored) == includeFixture) {
				t.Fatalf("wrong recovered reference: %v", err)
			}
		})
	}
}

func TestConfigEditRestrictedTemplates(t *testing.T) {
	for _, mode := range []string{"inline", "included", "expanded-absent"} {
		t.Run(mode, func(t *testing.T) {
			root, dir, journal := configEditDiskFixture(t)
			policy := "server:\n  config-inspector:\n    editor:\n      restricted-templates: true\n"
			fixture := policy + "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n"
			field := "source"
			value := "<p>New content &amp; details</p>\n<ul>\n  <li>First</li>\n</ul>"
			switch mode {
			case "inline":
				fixture += "          - type: html\n            source: |\n              <p>Existing private text</p>\n"
			case "included":
				fixture += "          - type: html\n            source: |\n              $include: card.yml\n"
				writeEditSourceFixture(t, dir, "card.yml", "<p>Existing private text</p>\n")
			case "expanded-absent":
				fixture += "          - type: custom-api\n            editor-template-json-fields: [public.name]\n            template: '<p>Original</p>'\n"
				field = "expanded-template"
				value = `<p>{{ .EditorValue "public.name" }}</p>`
			}
			writeEditSourceFixture(t, dir, "glance.yml", fixture)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "widgets", widgets: []int{0}, parts: []configEditStep{{key: field}}, structure: configEditTemplate}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
			if err != nil {
				t.Fatal(err)
			}
			recovery := openTestConfigEditRecovery(t, journal, dir)
			record, err := persistConfigEdit(recovery, "template", candidate)
			if err != nil || !candidate.sourcesPersisted() || recovery.finish(record, true) != nil {
				t.Fatalf("persistence: %v", err)
			}
			switch mode {
			case "included":
				main, err := os.ReadFile(root)
				if err != nil || string(main) != fixture {
					t.Fatalf("parent changed: %v", err)
				}
			case "inline":
				node := candidate.compiled.config.Pages[0].Columns[0].Widgets[0].(*htmlWidget)
				if strings.TrimRight(string(node.Source), "\n") != value {
					t.Fatal("rendered HTML changed")
				}
			case "expanded-absent":
				node := candidate.compiled.config.Pages[0].Columns[0].Widgets[0].(*customAPIWidget)
				if node.ExpandedTemplate != value || node.Template != "<p>Original</p>" {
					t.Fatal("unexpected template")
				}
			}
		})
	}
}

func TestConfigEditorRestrictedTemplateHTTP(t *testing.T) {
	widgets := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: html\n            source: '<p>fixture-private-text</p>'\n"
	editor, _, _ := configEditorHTTPFixturePolicy(t, widgets, true)
	handler := editor.server.handler
	writer := editorTestCookie(t, editor, "writer", time.Now())
	capability := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	var field configEditorField
	for _, option := range capability.Fields {
		if option.Property == "source.write-template" {
			field = option
		}
		if strings.Contains(fmt.Sprint(option.Value), "fixture-private-text") {
			t.Fatal("template disclosed")
		}
	}
	if field.Handle == "" {
		t.Fatal("missing template capability")
	}
	body := fmt.Sprintf(`{"requestId":"restricted-template-invalid","baseRevision":%q,"operations":[{"handle":%q,"value":%q}]}`,
		capability.Revision, field.Handle, "<script>fixture-rejected-content</script>")
	response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body)
	if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), "restricted-template") ||
		strings.Contains(response.Body.String(), "fixture-rejected-content") {
		t.Fatalf("unsanitized rejection: %d %s", response.Code, response.Body.String())
	}
}

func TestConfigEditIncludeDestinations(t *testing.T) {
	for _, test := range []struct {
		name     string
		selector configEditSelector
	}{
		{"page", configEditSelector{scope: configEditDefinition}},
		{"widget", configEditSelector{region: "widgets", widgets: []int{0}}},
		{"template", configEditSelector{region: "widgets", widgets: []int{0}, parts: []configEditStep{{key: "source"}}}},
		{"quoted-template", configEditSelector{region: "widgets", widgets: []int{0}, parts: []configEditStep{{key: "source"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, dir, journal := configEditDiskFixture(t)
			fixture := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: html\n            source: |\n              <p>Content</p>\n          - type: clock\n"
			if test.name == "quoted-template" {
				fixture = strings.Replace(fixture, "source: |\n              <p>Content</p>", "source: '<p>Content</p>'", 1)
			}
			writeEditSourceFixture(t, dir, "glance.yml", fixture)
			recovery := openTestConfigEditRecovery(t, journal, dir)
			for _, action := range []string{configEditExtractInclude, configEditInlineInclude, configEditAttachInclude} {
				document, err := readConfigEditDocument(root)
				if err != nil {
					t.Fatal(err)
				}
				test.selector.structure = action
				var value any = "fragment.yml"
				if action == configEditInlineInclude {
					value = true
				}
				candidate, err := buildConfigEditCandidate(document, []configEditOperation{{test.selector, value}})
				if err != nil {
					t.Fatalf("%s: %v", action, err)
				}
				record, err := persistConfigEdit(recovery, "destination", candidate)
				if err != nil || !candidate.sourcesPersisted() || recovery.finish(record, true) != nil {
					t.Fatalf("%s: %v", action, err)
				}
			}
		})
	}
}

func TestConfigEditIncludeUnsafeDestinations(t *testing.T) {
	root, dir, journal := configEditIncludeFixture(t)
	selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditExtractInclude}
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../traverse.yml", "/absolute.yml", ".hidden.yml", "child/fragment.yml", "fragment.yml # suffix", "glance.yml", "fragment.txt"} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, name}}); err == nil {
			t.Fatalf("unsafe name accepted: %q", name)
		}
	}
	if err := os.Symlink(root, filepath.Join(dir, "link.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(root, filepath.Join(dir, "hard.yml")); err != nil {
		t.Fatal(err)
	}
	selector.structure = configEditAttachInclude
	for _, name := range []string{"link.yml", "hard.yml", "cycle.yml", "different.yml"} {
		switch name {
		case "cycle.yml":
			writeEditSourceFixture(t, dir, name, "$include: glance.yml\n")
		case "different.yml":
			writeEditSourceFixture(t, dir, name, "- type: clock\n  title: Different behavior\n")
		}
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, name}}); err == nil {
			t.Fatalf("unsafe attachment accepted: %q", name)
		}
	}
	if err := os.Remove(filepath.Join(dir, "hard.yml")); err != nil {
		t.Fatal(err)
	}
	candidate := configEditIncludeFixtureCandidate(t, root, configEditExtractInclude, "link.yml")
	recovery := openTestConfigEditRecovery(t, journal, dir)
	if _, err := persistConfigEdit(recovery, "symlink-collision", candidate); !errors.Is(err, errConfigEditConflict) {
		t.Fatalf("link collision: %v", err)
	}
	if link, err := os.Readlink(filepath.Join(dir, "link.yml")); err != nil || link != root {
		t.Fatalf("link changed: %v", err)
	}
}

func TestConfigEditIncludeSharedReference(t *testing.T) {
	root, dir, journal := configEditDiskFixture(t)
	fixture := "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: shared.yml\n          $include: shared.yml\n"
	writeEditSourceFixture(t, dir, "glance.yml", fixture)
	fragment := writeEditSourceFixture(t, dir, "shared.yml", "- type: clock\n")
	original, err := os.Stat(fragment)
	if err != nil {
		t.Fatal(err)
	}
	candidate := configEditIncludeFixtureCandidate(t, root, configEditInlineInclude, true)
	recovery := openTestConfigEditRecovery(t, journal, dir)
	record, err := persistConfigEdit(recovery, "shared-reference", candidate)
	if err != nil || !candidate.sourcesPersisted() || recovery.finish(record, true) != nil {
		t.Fatalf("shared occurrence: %v", err)
	}
	after, err := os.ReadFile(root)
	info, statErr := os.Stat(fragment)
	if err != nil || statErr != nil || !os.SameFile(original, info) || strings.Count(string(after), "$include: shared.yml") != 1 {
		t.Fatal("another reference or the shared fragment changed")
	}
}

func TestConfigEditCreationStartupRecovery(t *testing.T) {
	for _, phase := range []string{"creation-partial", "creation-postimage"} {
		t.Run(phase, func(t *testing.T) {
			editor, root, original := configEditorHTTPFixtureWithContent(t, includeFixture)
			journal := editor.generation.runtime.app.Config.Server.ConfigInspector.Editor.Recovery
			crashConfigEdit(t, root, journal, phase)
			parsed, configuration, err := readStartupConfig(root)
			if err != nil || parsed == nil || configuration == nil || len(configuration.Pages[0].Columns[0].Widgets) != 2 {
				t.Fatalf("startup recovery did not restore a complete generation: %v", err)
			}
			want := original
			if phase == "creation-postimage" {
				want = strings.Replace(original, "          - type: clock # keep", "          $include: clock.yaml", 1)
			}
			data, err := os.ReadFile(root)
			if err != nil || string(data) != want {
				t.Fatalf("wrong startup image: %v", err)
			}
		})
	}
}

func TestConfigEditRestrictedTemplateCreation(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		t.Run(fmt.Sprint(allowed), func(t *testing.T) {
			_, root, _ := configEditorHTTPFixturePolicy(t, includeFixture, allowed)
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			selector := configEditSelector{region: "widgets", structure: configEditAppendWidget}
			for _, value := range [][]any{
				{"html", "source", "<p>A safe card</p>"},
				{"custom-api", "template", "<p>A safe card</p>", "expanded-template", "<strong>Expanded</strong>"},
			} {
				_, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}})
				if (err == nil) != allowed {
					t.Fatalf("policy=%t kind=%s: %v", allowed, value[0], err)
				}
			}
			for _, value := range [][]any{
				{"html", "source", "<script>fixture</script>"},
				{"custom-api", "template", `{{ .EditorValue "secret" }}`},
				{"custom-api", "template", "<p>Fixture</p>", "url", "https://fixture.invalid"},
			} {
				if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, value}}); err == nil {
					t.Fatalf("creation widened authority: %v", value)
				}
			}
		})
	}
}

func TestConfigEditBrandingAssetsRemainLocal(t *testing.T) {
	root, dir, _ := configEditDiskFixture(t)
	writeEditSourceFixture(t, dir, "glance.yml", "branding:\n  logo-text: Example\n"+includeFixture)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"logo-url", "favicon-url", "app-icon-url"} {
		selector := configEditSelector{scope: configEditorGlobalScope, parts: []configEditStep{{key: "branding"}}, property: name}
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "/assets/dashboards/icon.png"}}); err != nil {
			t.Fatalf("local asset %s: %v", name, err)
		}
		for _, path := range []string{"https://fixture.invalid/icon.png", "http://fixture.invalid/icon.png", "/assets/../secrets.png", "/assets/icon.png?query"} {
			if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, path}}); err == nil {
				t.Fatalf("invalid asset %s: %s", name, path)
			}
		}
	}
}

func TestConfigEditIncludeRejectsServedAssetTree(t *testing.T) {
	root, dir, _ := configEditIncludeFixture(t)
	for _, alias := range []bool{false, true} {
		asset := dir
		if alias {
			asset = filepath.Join(t.TempDir(), "alias")
			if err := os.Symlink(dir, asset); err != nil {
				t.Fatal(err)
			}
		}
		writeEditSourceFixture(t, dir, "glance.yml", fmt.Sprintf("server:\n  assets-path: %q\n", asset)+includeFixture)
		document, err := readConfigEditDocument(root)
		if err != nil {
			t.Fatal(err)
		}
		selector := configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditExtractInclude}
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "clock.yaml"}}); !errors.Is(err, errConfigEditSource) {
			t.Fatalf("asset path alias=%t: %v", alias, err)
		}
	}
}

func TestConfigEditIncludeTypedCreation(t *testing.T) {
	for _, test := range []struct {
		name     string
		selector configEditSelector
		value    any
		fragment string
	}{
		{"widget", configEditSelector{region: "widgets", structure: configEditAppendWidget}, []any{"clock", "title", "Included clock"}, "type:"},
		{"widget-after", configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditAdd}, []any{"clock"}, "type:"},
		{"page", configEditSelector{scope: configEditDefinition, structure: configEditCreatePage}, []any{"item", "name", "Included page"}, "name:"},
		{"template", configEditSelector{region: "widgets", widgets: []int{0}, structure: configEditTemplate, parts: []configEditStep{{key: "source"}}}, "<p>Fixture content</p>", "source:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, dir, journal := configEditIncludeFixture(t)
			if test.name == "template" {
				policy := "server:\n  config-inspector:\n    editor:\n      restricted-templates: true\n"
				writeEditSourceFixture(t, dir, "glance.yml", policy+strings.Replace(includeFixture, "type: clock", "type: html", 1))
			}
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			candidate, err := buildConfigEditCandidate(document, []configEditOperation{{test.selector, []any{"new-include", "created.yml", test.value}}})
			if err != nil {
				t.Fatal(err)
			}
			recovery := openTestConfigEditRecovery(t, journal, dir)
			record, err := persistConfigEdit(recovery, "typed-creation", candidate)
			if err != nil || !candidate.sourcesPersisted() || record.Version != 3 {
				t.Fatalf("creation did not persist: %v", err)
			}
			body, err := os.ReadFile(filepath.Join(dir, "created.yml"))
			parent, parentErr := os.ReadFile(root)
			if err != nil || parentErr != nil || !bytes.Contains(body, []byte(test.fragment)) ||
				!bytes.Contains(parent, []byte("$include: created.yml\n")) || !bytes.Contains(parent, []byte("# keep")) {
				t.Fatalf("unexpected source contents: %q %q (%v, %v)", body, parent, err, parentErr)
			}
			current, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			inputs, err := freezeConfigEditInputs(current)
			if err != nil {
				t.Fatal(err)
			}
			if outcome, err := recovery.reconcile(inputs); outcome != "postimage" || err != nil {
				t.Fatalf("reconcile typed creation: %q %v", outcome, err)
			}
		})
	}
}

func TestConfigEditIncludeExistingGraphRecovery(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprint(changed), func(t *testing.T) {
			root, dir, journal := configEditIncludeFixture(t)
			fragment := writeEditSourceFixture(t, dir, "clock.yml", "- type: clock # keep\n")
			recovery := openTestConfigEditRecovery(t, journal, dir)
			candidate := configEditIncludeFixtureCandidate(t, root, configEditAttachInclude, "clock.yml")
			record, err := persistConfigEdit(recovery, "existing-graph", candidate)
			if err != nil || record.Version != 4 || !candidate.sourcesPersisted() {
				t.Fatalf("write existing graph: %v", err)
			}
			if changed {
				if err := os.WriteFile(fragment, []byte("- type: clock # external\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			document, err := readConfigEditDocument(root)
			if err != nil {
				t.Fatal(err)
			}
			inputs, err := freezeConfigEditInputs(document)
			if err != nil {
				t.Fatal(err)
			}
			outcome, err := recovery.reconcile(inputs)
			if changed {
				if !errors.Is(err, errConfigEditUncertain) || candidate.sourcesPersisted() {
					t.Fatalf("changed dependency accepted: %q %v", outcome, err)
				}
				if pending, err := recovery.read(configEditPending); err != nil || pending == nil {
					t.Fatalf("lost recovery evidence: %v", err)
				}
			} else if outcome != "postimage" || err != nil {
				t.Fatalf("reconcile existing graph: %q %v", outcome, err)
			}
		})
	}
}

func TestConfigEditSearchFocusShortcut(t *testing.T) {
	root, dir, _ := configEditIncludeFixture(t)
	writeEditSourceFixture(t, dir, "glance.yml", strings.Replace(includeFixture, "type: clock # keep", "type: search # keep", 1))
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	selector := configEditSelector{region: "widgets", widgets: []int{0}, property: "focus-key"}
	candidate, err := buildConfigEditCandidate(document, []configEditOperation{{selector, "none"}})
	if err != nil || !bytes.Contains(candidate.post, []byte("focus-key: none")) ||
		!bytes.Contains(candidate.post, []byte("type: search # keep")) {
		t.Fatalf("could not stage the search shortcut: %v", err)
	}
	for _, invalid := range []string{"S", "Enter", "ab"} {
		if _, err := buildConfigEditCandidate(document, []configEditOperation{{selector, invalid}}); err == nil {
			t.Fatalf("accepted an invalid shortcut %q", invalid)
		}
	}
}

func TestConfigEditorRestrictedTemplateGroupRemoval(t *testing.T) {
	editor, root, original := configEditorHTTPFixturePolicy(t, includeFixture, true)
	handler := editor.server.handler
	writer := editorTestCookie(t, editor, "writer", time.Now())
	apply := func(capability configEditorCapability, field configEditorField, id, value string) {
		t.Helper()
		if field.Handle == "" {
			t.Fatalf("missing capability for %s", id)
		}
		body := fmt.Sprintf("{\"requestId\":%q,\"baseRevision\":%q,\"operations\":[{\"handle\":%q,\"value\":%s}]}",
			id, capability.Revision, field.Handle, value)
		response := configEditorTestRequest(handler, http.MethodPost, configEditorPath+"/transactions", writer, capability.CSRF, body)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "\"outcome\":\"activated\"") {
			t.Fatalf("%s failed: %d %s", id, response.Code, response.Body.String())
		}
	}

	capability := requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	var add configEditorField
	for _, field := range capability.Fields {
		if field.Region == "widgets" && field.Property == configEditAppendWidget && len(field.Widgets) == 0 {
			add = field
		}
	}
	apply(capability, add, "restricted-group-create", "[\"group\",\"widgets\",[[\"html\",\"source\",\"<p>Safe group content</p>\"]]]")

	capability = requestTestScopedCapability(t, handler, writer, "page:0:0", "")
	var remove configEditorField
	for _, field := range capability.Fields {
		if field.Region != "widgets" || field.Property != configEditRemove || len(field.Widgets) == 0 || field.Widgets[0] != 2 {
			continue
		}
		if len(field.Widgets) > 1 {
			t.Fatal("last-child removal was exposed")
		}
		remove = field
	}
	apply(capability, remove, "restricted-group-remove", "true")
	if got, err := os.ReadFile(root); err != nil || string(got) != original {
		t.Fatalf("removal did not restore the exact original source: %v", err)
	}
}

func TestConfigEditIncludeCreationPathBoundary(t *testing.T) {
	root, dir, _ := configEditIncludeFixture(t)
	document, err := readConfigEditDocument(root)
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := freezeConfigEditInputs(document)
	if err != nil {
		t.Fatal(err)
	}

	configuration := &config{}
	if err := os.MkdirAll(filepath.Join(dir, "pages"), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{
		"../escape.yml",
		"/absolute.yml",
		"pages/../../escape.yml",
		"pages/../fragment.yml",
		"child/fragment.yml",
		".hidden.yml",
		"fragment.txt",
		"",
	} {
		t.Run("reject-"+name, func(t *testing.T) {
			if _, err := configEditCreateIncludeFile(inputs, configuration, root, name, []byte("fixture")); err == nil {
				t.Fatalf("unsafe include destination accepted: %q", name)
			}
		})
	}

	for _, name := range []string{"fragment.yml", "fragment.yaml", "pages/new-page.yml"} {
		t.Run("accept-"+name, func(t *testing.T) {
			change, err := configEditCreateIncludeFile(inputs, configuration, root, name, []byte("fixture"))
			if err != nil {
				t.Fatal(err)
			}
			if change.source.path != filepath.Join(dir, name) {
				t.Fatalf("unexpected destination: %q", change.source.path)
			}
		})
	}
}

func TestConfigEditIncludeRootContainment(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "config")
	pages := filepath.Join(root, "pages")
	assets := filepath.Join(parent, "assets")
	for _, dir := range []string{pages, assets} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	c := &config{}
	target := filepath.Join(pages, "new.yml")

	for _, path := range []string{
		filepath.Join(parent, "outside.yml"),
		filepath.Join(root+"-other", "outside.yml"),
		root,
		"relative.yml",
		root + "/pages/../new.yml",
	} {
		if configEditIncludeCreationAllowed(c, root, path) {
			t.Fatalf("unsafe destination accepted: %q", path)
		}
	}

	if !configEditIncludeCreationAllowed(c, root, target) {
		t.Fatal("valid destination rejected without assets")
	}

	c.Server.AssetsPath = assets
	if !configEditIncludeCreationAllowed(c, root, target) {
		t.Fatal("valid destination rejected with separate assets")
	}

	alias := filepath.Join(assets, "alias")
	for _, served := range []string{pages, root, parent} {
		c.Server.AssetsPath = served
		if configEditIncludeCreationAllowed(c, root, target) {
			t.Fatalf("served destination accepted: %q", served)
		}
		if err := os.Symlink(served, alias); err != nil {
			t.Fatal(err)
		}
		c.Server.AssetsPath = alias
		if configEditIncludeCreationAllowed(c, root, target) {
			t.Fatalf("served ancestor alias accepted: %q", served)
		}
		if err := os.Remove(alias); err != nil {
			t.Fatal(err)
		}
	}

	c.Server.AssetsPath = assets
	link := filepath.Join(root, "escape")
	if err := os.Symlink(parent, link); err != nil {
		t.Fatal(err)
	}
	if configEditIncludeCreationAllowed(c, root, filepath.Join(link, "outside.yml")) {
		t.Fatal("escaping directory symlink accepted")
	}
}
