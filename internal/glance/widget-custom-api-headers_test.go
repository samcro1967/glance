package glance

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCustomAPIRequestContentTypeOverride(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"default JSON", "body: {a: 1}", "application/json"},
		{"explicit JSON type", "body: {a: 1}\nheaders: {Content-Type: application/vnd.api+json}", "application/vnd.api+json"},
		{"lowercase header", "body: {a: 1}\nheaders: {content-type: application/vnd.api+json}", "application/vnd.api+json"},
		{"string body", "body: a=1\nbody-type: string\nheaders: {Content-Type: application/x-www-form-urlencoded}", "application/x-www-form-urlencoded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Values("Content-Type"); !slices.Equal(got, []string{tt.want}) {
					t.Errorf("Content-Type = %q, want a single %q", got, tt.want)
				}
				_, _ = io.WriteString(w, "{}")
			}))
			defer server.Close()
			req := &CustomAPIRequest{URL: server.URL}
			if err := yaml.Unmarshal([]byte(tt.yaml), req); err != nil {
				t.Fatal(err)
			}
			if err := req.initialize(); err != nil {
				t.Fatal(err)
			}
			if _, err := fetchCustomAPIResponse(t.Context(), req); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCustomAPIContentTypeNamedAndDynamicRequests(t *testing.T) {
	const want = "application/vnd.api+json"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Values("Content-Type"); !slices.Equal(got, []string{want}) {
			t.Errorf("Content-Type = %q, want a single %q", got, want)
		}
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()

	var widget customAPIWidget
	source := "template: '{{ .Subrequest \"named\" }}'\nsubrequests:\n  named:\n    url: " + server.URL + "\n    body: {a: 1}\n    headers: {Content-Type: " + want + "}\n"
	if err := yaml.Unmarshal([]byte(source), &widget); err != nil {
		t.Fatal(err)
	}
	if err := widget.initialize(); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchCustomAPIResponse(t.Context(), widget.Subrequests["named"]); err != nil {
		t.Fatal(err)
	}

	newRequest := customAPITemplateFuncs["newRequest"].(func(string) *CustomAPIRequest)
	withHeader := customAPITemplateFuncs["withHeader"].(func(string, string, *CustomAPIRequest) *CustomAPIRequest)
	dynamic := withHeader("content-type", want, newRequest(server.URL))
	dynamic.Body = map[string]int{"a": 1}
	if err := dynamic.initialize(); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchCustomAPIResponse(t.Context(), dynamic); err != nil {
		t.Fatal(err)
	}
}
