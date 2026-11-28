package glance

import (
	"html/template"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func TestConfigEditTemplatePolicy(t *testing.T) {
	fields := []string{"public.name", "public.compound"}
	for _, specimen := range []struct {
		input string
		good  bool
	}{
		{`<p>Hello <strong>{{ .EditorValue "public.name" }}</strong><br></p>`, true},
		{`<p>{{ .EditorValue "secret" }}</p>`, false},
		{`<p>{{ .EditorValue "public.*" }}</p>`, false},
		{`<p>{{ .Options }}</p>`, false},
		{`<p>{{ .Response.Header }}</p>`, false},
		{`<p>{{ .Subrequest "secret" }}</p>`, false},
		{`<p>{{ getResponse "https://fixture.invalid" }}</p>`, false},
		{`<p>{{ .EditorValue "public.name" | html }}</p>`, false},
		{`<p>{{ if .JSON }}test{{ end }}</p>`, false},
		{`<p>{{ define "bypass" }}test{{ end }}</p>`, false},
		{`<p title="{{ .EditorValue "public.name" }}">content</p>`, false},
		{`<img src="/secret">`, false},
		{`<script>fixture-control</script>`, false},
		{`<svg><a></a></svg>`, false},
		{`<p onclick="fixture-control">content</p>`, false},
		{`<p>${TOKEN}</p>`, false},
		{`<p>content</p><img`, false},
	} {
		if got := validConfigEditTemplate(specimen.input, true, fields); got != specimen.good {
			t.Errorf("policy mismatch for %q: %t", specimen.input, got)
		}
	}
	parsed := template.Must(template.New("fixture").Parse(`<p>{{ .EditorValue "public.name" }}|{{ .EditorValue "public.compound" }}|{{ .EditorValue "secret" }}</p>`))
	data := &customAPITemplateData{
		customAPIResponseData: &customAPIResponseData{JSON: decoratedGJSONResult{gjson.Parse(`{"public":{"name":"<fixture>","compound":{"secret":42}},"secret":"hidden"}`)}},
		editorTemplateFields:  fields,
	}
	var result strings.Builder
	if err := parsed.Execute(&result, data); err != nil || result.String() != "<p>&lt;fixture&gt;||</p>" {
		t.Fatalf("controlled fixture render: %q %v", result.String(), err)
	}
}
