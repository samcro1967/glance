package glance

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestParseConfigVariablesIgnoresComments(t *testing.T) {
	// Set up an environment variable that should be resolved
	t.Setenv("TEST_API_KEY", "my-secret-value")

	tests := []struct {
		name     string
		input    string
		expected string
		wantErr  bool
	}{
		{
			name:     "variable in comment is not expanded",
			input:    "api-key: ${TEST_API_KEY} # Use secrets with ${secret:my-token}",
			expected: "api-key: my-secret-value # Use secrets with ${secret:my-token}",
		},
		{
			name:     "variable before comment is expanded",
			input:    "key: ${TEST_API_KEY} # this is a comment",
			expected: "key: my-secret-value # this is a comment",
		},
		{
			name:     "no comment, variable is expanded",
			input:    "key: ${TEST_API_KEY}",
			expected: "key: my-secret-value",
		},
		{
			name:     "hash inside double quotes is not a comment",
			input:    `key: "${TEST_API_KEY} # not a comment ${TEST_API_KEY}"`,
			expected: `key: "my-secret-value # not a comment my-secret-value"`,
		},
		{
			name:     "hash inside single quotes is not a comment",
			input:    `key: '${TEST_API_KEY} # not a comment ${TEST_API_KEY}'`,
			expected: `key: 'my-secret-value # not a comment my-secret-value'`,
		},
		{
			name:     "comment-only line is not expanded",
			input:    "# ${secret:some-secret}",
			expected: "# ${secret:some-secret}",
		},
		{
			name:     "multiple lines with mixed comments",
			input:    "key1: ${TEST_API_KEY}\n# comment with ${secret:x}\nkey2: ${TEST_API_KEY} # ${secret:y}",
			expected: "key1: my-secret-value\n# comment with ${secret:x}\nkey2: my-secret-value # ${secret:y}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseConfigVariables([]byte(tt.input))
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseConfigVariables() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && string(result) != tt.expected {
				t.Errorf("parseConfigVariables()\ngot:  %q\nwant: %q", string(result), tt.expected)
			}
		})
	}
}

func TestParseConfigVariablesAdjacentExpansions(t *testing.T) {
	t.Setenv("GLANCE_TEST_FIRST", "first")
	t.Setenv("GLANCE_TEST_SECOND", "second")
	for _, test := range []struct{ input, want string }{
		{`logo-text: ${GLANCE_TEST_FIRST}${env:GLANCE_TEST_SECOND}`, "logo-text: firstsecond"},
		{`logo-text: \${GLANCE_TEST_FIRST}${GLANCE_TEST_SECOND}`, `logo-text: ${GLANCE_TEST_FIRST}second`},
		{`logo-text: ${GLANCE_TEST_FIRST}\${GLANCE_TEST_SECOND}`, `logo-text: first${GLANCE_TEST_SECOND}`},
		{`logo-text: "☀${GLANCE_TEST_FIRST}${GLANCE_TEST_SECOND}"`, `logo-text: "☀firstsecond"`},
	} {
		got, err := parseConfigVariables([]byte(test.input))
		if err != nil || string(got) != test.want {
			t.Errorf("input %q: got %q, error %v, want %q", test.input, got, err, test.want)
		}
	}
}

func TestParseConfigVariablesWithSourcesReportsSource(t *testing.T) {
	tests := []struct {
		name        string
		files       map[string]string
		wantFile    string
		wantLine    int
		wantMessage string
	}{
		{
			name: "root environment variable",
			files: map[string]string{
				"glance.yml": "server:\n  host: ${PR35_MISSING_ENV}\npages:\n  - name: Home\n    columns:\n      - size: full\n",
			},
			wantFile:    "glance.yml",
			wantLine:    2,
			wantMessage: "parsing variable: environment variable PR35_MISSING_ENV not found",
		},
		{
			name: "direct included environment variable",
			files: map[string]string{
				"glance.yml": "pages:\n  $include: pages.yml\n",
				"pages.yml":  "- name: ${PR35_MISSING_INCLUDED_ENV}\n  columns:\n    - size: full\n",
			},
			wantFile:    "pages.yml",
			wantLine:    1,
			wantMessage: "parsing variable: environment variable PR35_MISSING_INCLUDED_ENV not found",
		},
		{
			name: "nested included environment variable",
			files: map[string]string{
				"glance.yml":  "pages:\n  $include: pages.yml\n",
				"pages.yml":   "- name: Home\n  columns:\n    $include: columns.yml\n",
				"columns.yml": "- size: full\n  widgets:\n    - type: clock\n      title: ${PR35_MISSING_NESTED_ENV}\n",
			},
			wantFile:    "columns.yml",
			wantLine:    4,
			wantMessage: "parsing variable: environment variable PR35_MISSING_NESTED_ENV not found",
		},
		{
			name: "missing secret file",
			files: map[string]string{
				"glance.yml": "server:\n  host: ${secret:pr35-secret-that-does-not-exist}\npages:\n  - name: Home\n    columns:\n      - size: full\n",
			},
			wantFile:    "glance.yml",
			wantLine:    2,
			wantMessage: "parsing variable: reading secret file:",
		},
		{
			name: "readFileFromEnv missing environment variable",
			files: map[string]string{
				"glance.yml": "server:\n  host: ${readFileFromEnv:PR35_MISSING_FILE_ENV}\npages:\n  - name: Home\n    columns:\n      - size: full\n",
			},
			wantFile:    "glance.yml",
			wantLine:    2,
			wantMessage: "parsing variable: readFileFromEnv: environment variable PR35_MISSING_FILE_ENV not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tt.files {
				writeConfigTestFile(t, filepath.Join(dir, name), contents)
			}

			parsed, err := parseYAMLIncludesWithSources(filepath.Join(dir, "glance.yml"))
			if err != nil {
				t.Fatal(err)
			}

			_, err = newConfigFromParsedYAML(parsed)
			if err == nil {
				t.Fatal("expected variable configuration error")
			}

			var diagnostic *configDiagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("error type = %T, want *configDiagnostic: %v", err, err)
			}

			wantFile := absConfigTestPath(t, filepath.Join(dir, tt.wantFile))
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if !strings.HasPrefix(diagnostic.Message, tt.wantMessage) {
				t.Errorf("diagnostic message = %q, want prefix %q", diagnostic.Message, tt.wantMessage)
			}
			if diagnostic.cause == nil {
				t.Fatal("diagnostic cause is nil")
			}
			if !errors.Is(err, diagnostic.cause) {
				t.Error("diagnostic does not unwrap to its variable cause")
			}
		})
	}
}

func TestAnalyticsSemanticDiagnosticSource(t *testing.T) {
	tests := []struct {
		name        string
		analytics   string
		wantLine    int
		wantMessage string
	}{
		{
			name: "unsupported provider",
			analytics: `analytics:
  provider: unsupported
  endpoint: https://analytics.example.com
`,
			wantLine:    2,
			wantMessage: `unsupported analytics provider "unsupported"`,
		},
		{
			name: "invalid endpoint",
			analytics: `analytics:
  provider: goatcounter
  endpoint: https://analytics.example.com/private
`,
			wantLine:    3,
			wantMessage: "analytics endpoint must not contain a path",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			mainPath := filepath.Join(dir, "glance.yml")
			writeConfigTestFile(t, mainPath, tt.analytics+`pages:
  - name: Home
    columns:
      - size: full
`)

			parsed, err := parseYAMLIncludesWithSources(mainPath)
			if err != nil {
				t.Fatal(err)
			}

			config, err := newConfigFromParsedYAML(parsed)
			if err != nil {
				t.Fatalf("newConfigFromParsedYAML() error = %v", err)
			}
			if config.Analytics.configured() {
				t.Fatal("invalid analytics configuration remained enabled")
			}
			if len(config.recoverableErrors) != 1 {
				t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
			}

			issue := config.recoverableErrors[0]
			var diagnostic *configDiagnostic
			if !errors.As(issue, &diagnostic) {
				t.Fatalf("recoverable error type = %T, want *configDiagnostic: %v", issue, issue)
			}

			wantFile := absConfigTestPath(t, mainPath)
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if diagnostic.Message != tt.wantMessage {
				t.Errorf("diagnostic message = %q, want %q", diagnostic.Message, tt.wantMessage)
			}
			if diagnostic.cause == nil {
				t.Fatal("diagnostic cause is nil")
			}
			if !errors.Is(issue, diagnostic.cause) {
				t.Error("diagnostic does not unwrap to its analytics cause")
			}
		})
	}
}

func TestParseConfigVariablesCompatibilityErrorWithoutSources(t *testing.T) {
	const variableName = "PR35_MISSING_COMPAT_ENV"
	t.Setenv(variableName, "temporary")
	if err := os.Unsetenv(variableName); err != nil {
		t.Fatal(err)
	}

	_, err := parseConfigVariables([]byte("key: ${" + variableName + "}"))
	if err == nil {
		t.Fatal("expected variable parsing error")
	}

	var diagnostic *configDiagnostic
	if errors.As(err, &diagnostic) {
		t.Fatalf("compatibility parser unexpectedly returned configDiagnostic: %v", err)
	}

	want := "parsing variable: environment variable " + variableName + " not found"
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestFindYAMLCommentStart(t *testing.T) {
	tests := []struct {
		input    string
		expected int
	}{
		{"no comment here", -1},
		{"# full line comment", 0},
		{"key: value # comment", 11},
		{`key: "value # not comment"`, -1},
		{`key: 'value # not comment'`, -1},
		{`key: "quoted" # comment`, 14},
		{`key: "value \"quoted # text\""`, -1},
		{`key: "value \"quoted # text\"" # comment`, 31},
		{`key: 'value ''quoted # text'''`, -1},
		{`key: 'value ''quoted # text''' # comment`, 31},
		{"key: value#no-space-not-comment", -1},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := findYAMLCommentStart([]byte(tt.input))
			if got != tt.expected {
				t.Errorf("findYAMLCommentStart(%q) = %d, want %d", tt.input, got, tt.expected)
			}
		})
	}
}

func FuzzFindYAMLCommentStart(f *testing.F) {
	for _, seed := range []string{"", "no comment here", "# full line comment", "key: value # comment", "key: value#no-space-not-comment", `key: "value # not comment"`, `key: 'value # not comment'`, `key: "value \"quoted # text\""`, `key: 'value ''quoted # text''' # comment`, "key:\tvalue\t# comment", `key: "unterminated # quoted`, `key: 'unterminated # quoted`} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, input string) {
		line := []byte(input)
		index := findYAMLCommentStart(line)
		if index == -1 {
			return
		}
		if index < 0 || index >= len(line) {
			t.Fatalf("findYAMLCommentStart(%q) returned out-of-range index %d", input, index)
		}
		if line[index] != '#' {
			t.Fatalf("findYAMLCommentStart(%q) returned index %d containing %q, want #", input, index, line[index])
		}
		if index != 0 && line[index-1] != ' ' && line[index-1] != '\t' {
			t.Fatalf("findYAMLCommentStart(%q) returned index %d without preceding whitespace", input, index)
		}
	})
}

func writeConfigTestFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func absConfigTestPath(t *testing.T, path string) string {
	t.Helper()
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return absolute
}

func assertConfigSources(t *testing.T, got, want []configSourceLocation) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d source entries, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("source %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseYAMLIncludesWithSourcesRootFile(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")
	contents := "first: value\n\nthird: value\n"
	writeConfigTestFile(t, mainPath, contents)

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(parsed.Contents) != contents {
		t.Fatalf("contents mismatch\ngot:  %q\nwant: %q", parsed.Contents, contents)
	}

	mainAbs := absConfigTestPath(t, mainPath)
	assertConfigSources(t, parsed.Sources, []configSourceLocation{
		{File: mainAbs, Line: 1},
		{File: mainAbs, Line: 2},
		{File: mainAbs, Line: 3},
		{File: mainAbs, Line: 4},
	})
}

func TestParseYAMLIncludesWithSourcesIncludes(t *testing.T) {
	tests := []struct {
		name       string
		files      map[string]string
		want       string
		wantSource []struct {
			file string
			line int
		}
		wantIncludes []string
	}{
		{
			name: "direct",
			files: map[string]string{
				"glance.yml": "pages:\n  - $include: page.yml\nfooter: value",
				"page.yml":   "name: Home\nslug: home",
			},
			want: "pages:\n  name: Home\n  slug: home\nfooter: value",
			wantSource: []struct {
				file string
				line int
			}{
				{"glance.yml", 1},
				{"page.yml", 1},
				{"page.yml", 2},
				{"glance.yml", 3},
			},
			wantIncludes: []string{"page.yml"},
		},
		{
			name: "nested",
			files: map[string]string{
				"glance.yml": "pages:\n  - $include: page.yml",
				"page.yml":   "name: Home\nwidgets:\n  - $include: widget.yml",
				"widget.yml": "type: clock\ntitle: Clock",
			},
			want: "pages:\n  name: Home\n  widgets:\n    type: clock\n    title: Clock",
			wantSource: []struct {
				file string
				line int
			}{
				{"glance.yml", 1},
				{"page.yml", 1},
				{"page.yml", 2},
				{"widget.yml", 1},
				{"widget.yml", 2},
			},
			wantIncludes: []string{"page.yml", "widget.yml"},
		},
		{
			name: "multiple",
			files: map[string]string{
				"glance.yml": "$include: first.yml\nmiddle: true\n$include: second.yml",
				"first.yml":  "first: true",
				"second.yml": "second: true",
			},
			want: "first: true\nmiddle: true\nsecond: true",
			wantSource: []struct {
				file string
				line int
			}{
				{"first.yml", 1},
				{"glance.yml", 2},
				{"second.yml", 1},
			},
			wantIncludes: []string{"first.yml", "second.yml"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tt.files {
				writeConfigTestFile(t, filepath.Join(dir, name), contents)
			}

			parsed, err := parseYAMLIncludesWithSources(filepath.Join(dir, "glance.yml"))
			if err != nil {
				t.Fatal(err)
			}
			if string(parsed.Contents) != tt.want {
				t.Fatalf("expanded contents mismatch\ngot:\n%s\nwant:\n%s", parsed.Contents, tt.want)
			}

			wantSources := make([]configSourceLocation, len(tt.wantSource))
			for i, source := range tt.wantSource {
				wantSources[i] = configSourceLocation{
					File: absConfigTestPath(t, filepath.Join(dir, source.file)),
					Line: source.line,
				}
			}
			assertConfigSources(t, parsed.Sources, wantSources)

			for _, include := range tt.wantIncludes {
				path := absConfigTestPath(t, filepath.Join(dir, include))
				if _, ok := parsed.Includes[path]; !ok {
					t.Errorf("included file %q was not tracked", path)
				}
			}
		})
	}
}

func TestNestedIncludePathAndCompatibilitySpelling(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "glance.yml")
	pages := filepath.Join(dir, "nested", "pages.yml")
	page := filepath.Join(dir, "nested", "page.yml")
	writeConfigTestFile(t, entry, "$include: nested/pages.yml\n")
	writeConfigTestFile(t, pages, "pages:\n  !include: page.yml\n")
	writeConfigTestFile(t, page, "- name: Included page\n  columns:\n    - size: full\n")
	parsed, err := parseYAMLIncludesWithSources(entry)
	if err != nil {
		t.Fatal(err)
	}
	compiled, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if len(compiled.Pages) != 1 || compiled.Pages[0].Title != "Included page" {
		t.Fatal("nested include did not create the configured page")
	}
	for _, included := range []string{pages, page} {
		if _, ok := parsed.Includes[included]; !ok {
			t.Errorf("%s is missing from the watched include graph", included)
		}
	}
}

func TestParseYAMLIncludesWithSourcesPreservesBlankAndTrailingLines(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")
	includePath := filepath.Join(dir, "included.yml")
	writeConfigTestFile(t, mainPath, "before: true\n$include: included.yml\nafter: true\n")
	writeConfigTestFile(t, includePath, "first: true\n\nthird: true\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	want := "before: true\nfirst: true\n\nthird: true\n\nafter: true\n"
	if string(parsed.Contents) != want {
		t.Fatalf("expanded contents mismatch\ngot:  %q\nwant: %q", parsed.Contents, want)
	}

	mainAbs := absConfigTestPath(t, mainPath)
	includeAbs := absConfigTestPath(t, includePath)
	assertConfigSources(t, parsed.Sources, []configSourceLocation{
		{File: mainAbs, Line: 1},
		{File: includeAbs, Line: 1},
		{File: includeAbs, Line: 2},
		{File: includeAbs, Line: 3},
		{File: includeAbs, Line: 4},
		{File: mainAbs, Line: 3},
		{File: mainAbs, Line: 4},
	})
}

func TestParsedYAMLConfigSourceLocation(t *testing.T) {
	parsed := &parsedYAMLConfig{
		Sources: []configSourceLocation{
			{File: "/config/glance.yml", Line: 1},
			{File: "/config/page.yml", Line: 7},
		},
	}

	location, ok := parsed.sourceLocation(2)
	if !ok || location != (configSourceLocation{File: "/config/page.yml", Line: 7}) {
		t.Fatalf("sourceLocation(2) = %+v, %v", location, ok)
	}

	for _, line := range []int{-1, 0, 3, 100} {
		if _, ok := parsed.sourceLocation(line); ok {
			t.Errorf("sourceLocation(%d) returned ok=true", line)
		}
	}

	var nilParsed *parsedYAMLConfig
	if _, ok := nilParsed.sourceLocation(1); ok {
		t.Error("sourceLocation() returned ok=true for nil parsed config")
	}
}

func TestParseYAMLIncludesMissingNestedIncludeReportsParent(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")
	pagePath := filepath.Join(dir, "page.yml")
	writeConfigTestFile(t, mainPath, "pages:\n  - $include: page.yml")
	writeConfigTestFile(t, pagePath, "name: Home\nwidgets:\n  - $include: missing.yml")

	_, err := parseYAMLIncludesWithSources(mainPath)
	if err == nil {
		t.Fatal("expected include error")
	}

	expected := []string{
		"resolving include " + absConfigTestPath(t, mainPath) + ":2",
		"resolving include " + absConfigTestPath(t, pagePath) + ":3",
		"reading " + absConfigTestPath(t, filepath.Join(dir, "missing.yml")),
	}
	for _, part := range expected {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err, part)
		}
	}
}

func TestParseYAMLIncludesCompatibilityWrapper(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")
	includePath := filepath.Join(dir, "page.yml")
	writeConfigTestFile(t, mainPath, "pages:\n  - $include: page.yml")
	writeConfigTestFile(t, includePath, "name: Home\nslug: home")

	contents, includes, err := parseYAMLIncludes(mainPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := "pages:\n  name: Home\n  slug: home"; string(contents) != want {
		t.Fatalf("contents = %q, want %q", contents, want)
	}
	if path := absConfigTestPath(t, includePath); func() bool { _, ok := includes[path]; return ok }() == false {
		t.Errorf("included file was not tracked")
	}
}

func TestParseYAMLLinePrefix(t *testing.T) {
	tests := []struct {
		message     string
		wantLine    int
		wantMessage string
		wantOK      bool
	}{
		{"yaml: line 17: could not find expected ':'", 17, "could not find expected ':'", true},
		{"line 8: cannot unmarshal value", 8, "cannot unmarshal value", true},
		{"unknown widget type: example", 0, "unknown widget type: example", false},
		{"yaml: line nope: invalid", 0, "yaml: line nope: invalid", false},
		{"yaml: line 0: invalid", 0, "yaml: line 0: invalid", false},
		{"yaml: line 4:", 0, "yaml: line 4:", false},
	}

	for _, tt := range tests {
		line, message, ok := parseYAMLLinePrefix(tt.message)
		if line != tt.wantLine || message != tt.wantMessage || ok != tt.wantOK {
			t.Errorf("parseYAMLLinePrefix(%q) = (%d, %q, %v), want (%d, %q, %v)",
				tt.message, line, message, ok, tt.wantLine, tt.wantMessage, tt.wantOK)
		}
	}
}

func TestNewConfigFromParsedYAMLReportsSource(t *testing.T) {
	tests := []struct {
		name     string
		files    map[string]string
		wantFile string
		wantLine int
	}{
		{
			name: "root",
			files: map[string]string{
				"glance.yml": "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: clock\n    broken\n",
			},
			wantFile: "glance.yml",
			wantLine: 7,
		},
		{
			name: "direct include",
			files: map[string]string{
				"glance.yml": "server:\n  port: 8080\n\npages:\n  - $include: page.yml\n",
				"page.yml":   "name: Home\ncolumns:\n  - size: full\n    widgets:\n      - type: clock\nbroken\n",
			},
			wantFile: "page.yml",
			wantLine: 6,
		},
		{
			name: "nested include",
			files: map[string]string{
				"glance.yml": "server:\n  port: 8080\n\npages:\n  - $include: page.yml\n",
				"page.yml":   "name: Home\ncolumns:\n  - $include: column.yml\n",
				"column.yml": "size: full\nwidgets:\n  - type: clock\nbroken\n",
			},
			wantFile: "column.yml",
			wantLine: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tt.files {
				writeConfigTestFile(t, filepath.Join(dir, name), contents)
			}

			parsed, err := parseYAMLIncludesWithSources(filepath.Join(dir, "glance.yml"))
			if err != nil {
				t.Fatal(err)
			}
			_, err = newConfigFromParsedYAML(parsed)
			if err == nil {
				t.Fatal("expected configuration error")
			}

			var diagnostic *configDiagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("error type = %T, want *configDiagnostic: %v", err, err)
			}
			if want := absConfigTestPath(t, filepath.Join(dir, tt.wantFile)); diagnostic.File != want {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, want)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if diagnostic.Message == "" {
				t.Error("diagnostic message is empty")
			}
		})
	}
}

func TestConfigDiagnosticFromSingleYAMLTypeError(t *testing.T) {
	parsed := &parsedYAMLConfig{
		Sources: []configSourceLocation{
			{File: "/config/glance.yml", Line: 1},
			{File: "/config/widget.yml", Line: 9},
		},
	}
	original := &yaml.TypeError{
		Errors: []string{"line 2: cannot unmarshal !!str `invalid` into uint16"},
	}

	err := configDiagnosticFromYAMLError(parsed, original)
	var diagnostic *configDiagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("error type = %T, want *configDiagnostic", err)
	}
	if diagnostic.File != "/config/widget.yml" || diagnostic.Line != 9 {
		t.Errorf("diagnostic location = %s:%d", diagnostic.File, diagnostic.Line)
	}
	if diagnostic.Message != "cannot unmarshal !!str `invalid` into uint16" {
		t.Errorf("diagnostic message = %q", diagnostic.Message)
	}
	if !errors.Is(err, original) {
		t.Error("diagnostic does not unwrap to original yaml.TypeError")
	}
}

func TestConfigDiagnosticFallbacks(t *testing.T) {
	t.Run("unknown source line", func(t *testing.T) {
		parsed := &parsedYAMLConfig{
			Sources: []configSourceLocation{{File: "/config/glance.yml", Line: 1}},
		}
		original := errors.New("yaml: line 20: could not find expected ':'")
		if got := configDiagnosticFromYAMLError(parsed, original); got != original {
			t.Fatalf("error = %v, want original error", got)
		}
	})

	t.Run("multiple type errors", func(t *testing.T) {
		parsed := &parsedYAMLConfig{
			Sources: []configSourceLocation{
				{File: "/config/glance.yml", Line: 1},
				{File: "/config/glance.yml", Line: 2},
			},
		}
		original := &yaml.TypeError{
			Errors: []string{
				"line 1: cannot unmarshal one",
				"line 2: cannot unmarshal two",
			},
		}
		if got := configDiagnosticFromYAMLError(parsed, original); got != original {
			t.Fatalf("error = %v, want original multi-error", got)
		}
	})
}

func TestNewConfigFromParsedYAMLSemanticDiagnostics(t *testing.T) {
	tests := []struct {
		name        string
		files       map[string]string
		wantFile    string
		wantLine    int
		wantMessage string
	}{
		{
			name: "root no pages",
			files: map[string]string{
				"glance.yml": "server:\n  port: 8080\n",
			},
			wantFile:    "glance.yml",
			wantLine:    1,
			wantMessage: "no pages configured",
		},
		{
			name: "direct included page full width requirement",
			files: map[string]string{
				"glance.yml": "pages:\n  $include: pages.yml\n",
				"pages.yml":  "- name: News\n  columns:\n    - size: small\n",
			},
			wantFile:    "pages.yml",
			wantLine:    2,
			wantMessage: `page "News" must have either 1 or 2 full width columns`,
		},
		{
			name: "nested included column size",
			files: map[string]string{
				"glance.yml":  "pages:\n  $include: pages.yml\n",
				"pages.yml":   "- name: News\n  columns:\n    $include: columns.yml\n",
				"columns.yml": "- size: enormous\n",
			},
			wantFile:    "columns.yml",
			wantLine:    1,
			wantMessage: `column 1 of page "News": size can only be either small, medium or full`,
		},
		{
			name: "page width property",
			files: map[string]string{
				"glance.yml": "pages:\n  $include: pages.yml\n",
				"pages.yml":  "- name: News\n  width: enormous\n  columns:\n    - size: full\n",
			},
			wantFile:    "pages.yml",
			wantLine:    2,
			wantMessage: `page "News": width can only be either wide, slim or default`,
		},
		{
			name: "desktop navigation width property",
			files: map[string]string{
				"glance.yml": "pages:\n  $include: pages.yml\n",
				"pages.yml":  "- name: News\n  desktop-navigation-width: enormous\n  columns:\n    - size: full\n",
			},
			wantFile:    "pages.yml",
			wantLine:    2,
			wantMessage: `page "News": desktop-navigation-width can only be either wide, slim or default`,
		},
		{
			name: "dashboard",
			files: map[string]string{
				"glance.yml": "dashboards:\n  Secondary: [home]\npages:\n  - name: Home\n    slug: home\n    columns:\n      - size: full\n",
			},
			wantFile:    "glance.yml",
			wantLine:    1,
			wantMessage: "dashboards configuration requires a Default dashboard",
		},
		{
			name: "included user",
			files: map[string]string{
				"glance.yml": "auth:\n  secret-key: configured\n  users:\n    $include: users.yml\npages:\n  - name: Home\n    columns:\n      - size: full\n",
				"users.yml":  "ab:\n  password: example-password\n",
			},
			wantFile:    "users.yml",
			wantLine:    1,
			wantMessage: "usernames must be at least 3 characters",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tt.files {
				writeConfigTestFile(t, filepath.Join(dir, name), contents)
			}

			parsed, err := parseYAMLIncludesWithSources(filepath.Join(dir, "glance.yml"))
			if err != nil {
				t.Fatal(err)
			}

			_, err = newConfigFromParsedYAML(parsed)
			if err == nil {
				t.Fatal("expected semantic configuration error")
			}

			var diagnostic *configDiagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("error type = %T, want *configDiagnostic: %v", err, err)
			}

			wantFile := absConfigTestPath(t, filepath.Join(dir, tt.wantFile))
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if diagnostic.Message != tt.wantMessage {
				t.Errorf("diagnostic message = %q, want %q", diagnostic.Message, tt.wantMessage)
			}
			if diagnostic.cause == nil {
				t.Fatal("diagnostic cause is nil")
			}
			if !errors.Is(err, diagnostic.cause) {
				t.Error("diagnostic does not unwrap to its semantic cause")
			}
		})
	}
}

func TestWidgetCacheCronDiagnosticSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "glance.yml")
	writeConfigTestFile(t, path, `pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: rss
            cache-cron: "not a cron expression"
            feeds:
              - url: https://example.com/feed.xml
`)

	parsed, err := parseYAMLIncludesWithSources(path)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v", err)
	}
	if len(config.recoverableErrors) != 1 {
		t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
	}

	configured := config.Pages[0].Columns[0].Widgets
	if len(configured) != 1 {
		t.Fatalf("widget count = %d, want 1", len(configured))
	}
	if _, ok := configured[0].(*invalidConfiguredWidget); !ok {
		t.Fatalf("widget type = %T, want *invalidConfiguredWidget", configured[0])
	}

	issue := config.recoverableErrors[0]
	var diagnostic *configDiagnostic
	if !errors.As(issue, &diagnostic) {
		t.Fatalf("recoverable error type = %T, want *configDiagnostic: %v", issue, issue)
	}

	if want := absConfigTestPath(t, path); diagnostic.File != want {
		t.Errorf("diagnostic file = %q, want %q", diagnostic.File, want)
	}
	if diagnostic.Line != 6 {
		t.Errorf("diagnostic line = %d, want 6", diagnostic.Line)
	}
	if !strings.Contains(diagnostic.Message, "invalid cache-cron") {
		t.Errorf("diagnostic message = %q, want invalid cache-cron", diagnostic.Message)
	}
	if diagnostic.cause == nil {
		t.Fatal("diagnostic cause is nil")
	}
	if !errors.Is(issue, diagnostic.cause) {
		t.Error("diagnostic does not unwrap to its cache-cron cause")
	}
}

func TestOIDCConfigValidation(t *testing.T) {
	validSecret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatalf("generating auth secret: %v", err)
	}

	tests := []struct {
		name    string
		oidc    oidcConfig
		secret  string
		wantErr string
	}{
		{
			name:   "complete configuration",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
			},
		},
		{
			name:   "complete configuration with redirect URL",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
				RedirectURL:  "https://glance.example.test/auth/oidc/callback",
			},
		},
		{
			name:   "complete configuration with allowed users",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
				AllowedUsers: []string{"user@example.test", "other@example.test"},
			},
		},
		{
			name:   "allowed users alone configures OIDC",
			secret: validSecret,
			oidc: oidcConfig{
				AllowedUsers: []string{"user@example.test"},
			},
			wantErr: "OIDC issuer must be set",
		},
		{
			name:   "rejects blank allowed user",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
				AllowedUsers: []string{" "},
			},
			wantErr: "OIDC allowed-users entries must not be empty",
		},
		{
			name:   "rejects case insensitive duplicate allowed user",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
				AllowedUsers: []string{"User@example.test", " user@EXAMPLE.test "},
			},
			wantErr: "OIDC allowed-users contains duplicate user \" user@EXAMPLE.test \"",
		},
		{
			name: "requires auth secret",
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
			},
			wantErr: "secret-key must be set when authentication is configured",
		},
		{
			name:   "requires issuer",
			secret: validSecret,
			oidc: oidcConfig{
				ClientID:     "glance",
				ClientSecret: "client-secret",
			},
			wantErr: "OIDC issuer must be set",
		},
		{
			name:   "requires client ID",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientSecret: "client-secret",
			},
			wantErr: "OIDC client-id must be set",
		},
		{
			name:   "requires client secret",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:   "https://accounts.example.test",
				ClientID: "glance",
			},
			wantErr: "OIDC client-secret must be set",
		},
		{
			name:   "rejects HTTP issuer",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "http://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
			},
			wantErr: "OIDC issuer must be an absolute HTTPS URL",
		},
		{
			name:   "rejects relative issuer",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "/oidc",
				ClientID:     "glance",
				ClientSecret: "client-secret",
			},
			wantErr: "OIDC issuer must be an absolute HTTPS URL",
		},
		{
			name:   "rejects HTTP redirect URL",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
				RedirectURL:  "http://glance.example.test/auth/oidc/callback",
			},
			wantErr: "OIDC redirect-url must be an absolute HTTPS URL",
		},
		{
			name:   "rejects relative redirect URL",
			secret: validSecret,
			oidc: oidcConfig{
				Issuer:       "https://accounts.example.test",
				ClientID:     "glance",
				ClientSecret: "client-secret",
				RedirectURL:  "/auth/oidc/callback",
			},
			wantErr: "OIDC redirect-url must be an absolute HTTPS URL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config{}
			cfg.Pages = make([]page, 1)
			cfg.Pages[0].Title = "Home"
			cfg.Pages[0].Columns = make([]struct {
				Size    string  `yaml:"size"`
				Widgets widgets `yaml:"widgets"`
			}, 1)
			cfg.Pages[0].Columns[0].Size = "full"
			cfg.Auth.SecretKey = tt.secret
			cfg.Auth.OIDC = tt.oidc

			err := isConfigStateValid(cfg)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("isConfigStateValid() error = %v, want nil", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("isConfigStateValid() error = nil, want %q", tt.wantErr)
			}
			if err.Error() != tt.wantErr {
				t.Fatalf("isConfigStateValid() error = %q, want %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestAuthorizationConfigValidation(t *testing.T) {
	validSecret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatalf("generating auth secret: %v", err)
	}

	validOIDC := oidcConfig{
		Issuer:       "https://accounts.example.test",
		ClientID:     "glance",
		ClientSecret: "client-secret",
	}

	tests := []struct {
		name      string
		configure func(*config)
		wantErr   string
	}{
		{
			name: "groups alone do not enable authorization",
			configure: func(cfg *config) {
				cfg.Auth.Groups = map[string]authGroupConfig{
					"family": {Users: []string{"kellie"}},
				}
			},
		},
		{
			name: "direct local user grant",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Users: []string{"mark"}},
				}
			},
		},
		{
			name: "group grant",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Groups = map[string]authGroupConfig{
					"family": {Users: []string{"mark", "kellie"}},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Groups: []string{"family"}},
				}
			},
		},
		{
			name: "OIDC identity need not be local user",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.OIDC = validOIDC
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Users: []string{"user@example.test"}},
				}
			},
		},
		{
			name: "access requires authentication",
			configure: func(cfg *config) {
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Users: []string{"mark"}},
				}
			},
			wantErr: "auth access requires local users or OIDC authentication to be configured",
		},
		{
			name: "access requires dashboards",
			configure: func(cfg *config) {
				cfg.Dashboards = orderedYAMLMap[string, []string]{}
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Users: []string{"mark"}},
				}
			},
			wantErr: "auth access dashboards requires dashboards configuration",
		},
		{
			name: "group requires users",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Groups = map[string]authGroupConfig{
					"family": {},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Groups: []string{"family"}},
				}
			},
			wantErr: `auth group "family" has no users`,
		},
		{
			name: "group rejects empty user",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Groups = map[string]authGroupConfig{
					"family": {Users: []string{"mark", " "}},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Groups: []string{"family"}},
				}
			},
			wantErr: `auth group "family" contains an empty user`,
		},
		{
			name: "group rejects exact duplicate user",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Groups = map[string]authGroupConfig{
					"family": {Users: []string{"mark", "mark"}},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Groups: []string{"family"}},
				}
			},
			wantErr: `auth group "family" contains duplicate user "mark"`,
		},
		{
			name: "access rejects unknown dashboard",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Missing": {Users: []string{"mark"}},
				}
			},
			wantErr: `auth access references unknown dashboard "Missing"`,
		},
		{
			name: "dashboard rule requires grant",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {},
				}
			},
			wantErr: `auth access dashboard "Default" has no users or groups`,
		},
		{
			name: "dashboard rejects empty direct user",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Users: []string{" "}},
				}
			},
			wantErr: `auth access dashboard "Default" contains an empty user`,
		},
		{
			name: "dashboard rejects duplicate direct user",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Users: []string{"mark", "mark"}},
				}
			},
			wantErr: `auth access dashboard "Default" contains duplicate user "mark"`,
		},
		{
			name: "dashboard rejects empty group",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Groups: []string{" "}},
				}
			},
			wantErr: `auth access dashboard "Default" contains an empty group`,
		},
		{
			name: "dashboard rejects duplicate group",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Groups = map[string]authGroupConfig{
					"family": {Users: []string{"mark"}},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Groups: []string{"family", "family"}},
				}
			},
			wantErr: `auth access dashboard "Default" contains duplicate group "family"`,
		},
		{
			name: "dashboard rejects unknown group",
			configure: func(cfg *config) {
				cfg.Auth.SecretKey = validSecret
				cfg.Auth.Users = map[string]*user{
					"mark": {Password: "password"},
				}
				cfg.Auth.Access.Dashboards = map[string]authDashboardAccessConfig{
					"Default": {Groups: []string{"missing"}},
				}
			},
			wantErr: `auth access dashboard "Default" references unknown group "missing"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config{}
			cfg.Pages = make([]page, 1)
			cfg.Pages[0].Title = "Home"
			cfg.Pages[0].Slug = "home"
			cfg.Pages[0].Columns = make([]struct {
				Size    string  `yaml:"size"`
				Widgets widgets `yaml:"widgets"`
			}, 1)
			cfg.Pages[0].Columns[0].Size = "full"

			dashboards, err := newOrderedYAMLMap(
				[]string{"Default"},
				[][]string{{"home"}},
			)
			if err != nil {
				t.Fatalf("creating dashboard test configuration: %v", err)
			}
			cfg.Dashboards = *dashboards

			tt.configure(cfg)

			err = isConfigStateValid(cfg)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("isConfigStateValid() error = %v, want nil", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("isConfigStateValid() error = nil, want %q", tt.wantErr)
			}
			if err.Error() != tt.wantErr {
				t.Fatalf("isConfigStateValid() error = %q, want %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func TestAuthorizationConfigDiagnosticsReportSemanticSource(t *testing.T) {
	validSecret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatalf("generating auth secret: %v", err)
	}

	tests := []struct {
		name        string
		auth        string
		wantLine    int
		wantMessage string
	}{
		{
			name: "group error reports group key",
			auth: "  secret-key: " + validSecret + "\n" +
				"  users:\n" +
				"    mark:\n" +
				"      password: password\n" +
				"  groups:\n" +
				"    family:\n" +
				"      users: []\n" +
				"  access:\n" +
				"    dashboards:\n" +
				"      Default:\n" +
				"        groups:\n" +
				"          - family\n",
			wantLine:    7,
			wantMessage: `auth group "family" has no users`,
		},
		{
			name: "unknown group reports dashboard access key",
			auth: "  secret-key: " + validSecret + "\n" +
				"  users:\n" +
				"    mark:\n" +
				"      password: password\n" +
				"  access:\n" +
				"    dashboards:\n" +
				"      Default:\n" +
				"        groups:\n" +
				"          - missing\n",
			wantLine:    8,
			wantMessage: `auth access dashboard "Default" references unknown group "missing"`,
		},
		{
			name: "unknown dashboard reports dashboard access key",
			auth: "  secret-key: " + validSecret + "\n" +
				"  users:\n" +
				"    mark:\n" +
				"      password: password\n" +
				"  access:\n" +
				"    dashboards:\n" +
				"      Missing:\n" +
				"        users:\n" +
				"          - mark\n",
			wantLine:    8,
			wantMessage: `auth access references unknown dashboard "Missing"`,
		},
		{
			name: "missing authentication reports access key",
			auth: "  access:\n" +
				"    dashboards:\n" +
				"      Default:\n" +
				"        users:\n" +
				"          - mark\n",
			wantLine:    2,
			wantMessage: "auth access requires local users or OIDC authentication to be configured",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "glance.yml")
			contents := "auth:\n" + tt.auth +
				"dashboards:\n" +
				"  Default:\n" +
				"    - home\n" +
				"pages:\n" +
				"  - name: Home\n" +
				"    slug: home\n" +
				"    columns:\n" +
				"      - size: full\n"

			writeConfigTestFile(t, path, contents)

			parsed, err := parseYAMLIncludesWithSources(path)
			if err != nil {
				t.Fatal(err)
			}

			_, err = newConfigFromParsedYAML(parsed)
			if err == nil {
				t.Fatal("expected authorization configuration error")
			}

			var diagnostic *configDiagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("error type = %T, want *configDiagnostic: %v", err, err)
			}

			wantFile := absConfigTestPath(t, path)
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if diagnostic.Message != tt.wantMessage {
				t.Errorf("diagnostic message = %q, want %q", diagnostic.Message, tt.wantMessage)
			}
			if diagnostic.cause == nil {
				t.Fatal("diagnostic cause is nil")
			}
			if !errors.Is(err, diagnostic.cause) {
				t.Error("diagnostic does not unwrap to its semantic cause")
			}
		})
	}
}

func TestOIDCConfigDiagnosticsReportSemanticSource(t *testing.T) {
	tests := []struct {
		name        string
		oidc        string
		wantLine    int
		wantMessage string
	}{
		{
			name:        "missing issuer reports OIDC block",
			oidc:        "    client-id: glance\n    client-secret: secret\n",
			wantLine:    3,
			wantMessage: "OIDC issuer must be set",
		},
		{
			name:        "missing client ID reports OIDC block",
			oidc:        "    issuer: https://accounts.example.test\n    client-secret: secret\n",
			wantLine:    3,
			wantMessage: "OIDC client-id must be set",
		},
		{
			name:        "missing client secret reports OIDC block",
			oidc:        "    issuer: https://accounts.example.test\n    client-id: glance\n",
			wantLine:    3,
			wantMessage: "OIDC client-secret must be set",
		},
		{
			name:        "invalid issuer reports issuer field",
			oidc:        "    issuer: http://accounts.example.test\n    client-id: glance\n    client-secret: secret\n",
			wantLine:    4,
			wantMessage: "OIDC issuer must be an absolute HTTPS URL",
		},
		{
			name:        "invalid redirect reports redirect field",
			oidc:        "    issuer: https://accounts.example.test\n    client-id: glance\n    client-secret: secret\n    redirect-url: /auth/oidc/callback\n",
			wantLine:    7,
			wantMessage: "OIDC redirect-url must be an absolute HTTPS URL",
		},
	}

	validSecret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatalf("generating auth secret: %v", err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "glance.yml")
			contents := "auth:\n  secret-key: " + validSecret + "\n  oidc:\n" +
				tt.oidc +
				"pages:\n  - name: Home\n    columns:\n      - size: full\n"

			writeConfigTestFile(t, path, contents)

			parsed, err := parseYAMLIncludesWithSources(path)
			if err != nil {
				t.Fatal(err)
			}

			_, err = newConfigFromParsedYAML(parsed)
			if err == nil {
				t.Fatal("expected OIDC configuration error")
			}

			var diagnostic *configDiagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("error type = %T, want *configDiagnostic: %v", err, err)
			}

			wantFile := absConfigTestPath(t, path)
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if diagnostic.Message != tt.wantMessage {
				t.Errorf("diagnostic message = %q, want %q", diagnostic.Message, tt.wantMessage)
			}
			if diagnostic.cause == nil {
				t.Fatal("diagnostic cause is nil")
			}
			if !errors.Is(err, diagnostic.cause) {
				t.Error("diagnostic does not unwrap to its semantic cause")
			}
		})
	}
}

func TestConfigCompilationRejectsApplicationConfigurationErrors(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "malformed auth secret",
			yaml: `
auth:
  secret-key: not-valid-base64!!!
  users:
    admin:
      password: example-password
pages:
  - name: Home
    columns:
      - size: full
`,
			wantErr: "decoding secret-key",
		},
		{
			name: "wrong length auth secret",
			yaml: `
auth:
  secret-key: c2hvcnQ=
  users:
    admin:
      password: example-password
pages:
  - name: Home
    columns:
      - size: full
`,
			wantErr: "secret-key must be exactly",
		},
		{
			name: "generated reserved page slug",
			yaml: `
pages:
  - name: Login
    columns:
      - size: full
`,
			wantErr: "page slug \"login\" is reserved",
		},
		{
			name: "explicit reserved page slug",
			yaml: `
pages:
  - name: Home
    slug: login
    columns:
      - size: full
`,
			wantErr: "page slug \"login\" is reserved",
		},
		{
			name: "unknown dashboard page",
			yaml: `
dashboards:
  Default:
    - home
    - missing
pages:
  - name: Home
    slug: home
    columns:
      - size: full
`,
			wantErr: "references unknown page slug",
		},
		{
			name: "duplicate generated dashboard slug",
			yaml: `
dashboards:
  Default:
    - home
  Page Two:
    - page2
  Page-Two:
    - page3
pages:
  - name: Home
    slug: home
    columns:
      - size: full
  - name: Page 2
    slug: page2
    columns:
      - size: full
  - name: Page 3
    slug: page3
    columns:
      - size: full
`,
			wantErr: "dashboard slug \"page-two\" is duplicated",
		},
		{
			name: "reserved dashboard slug",
			yaml: `
dashboards:
  Default:
    - home
  API:
    - page2
pages:
  - name: Home
    slug: home
    columns:
      - size: full
  - name: Page 2
    slug: page2
    columns:
      - size: full
`,
			wantErr: "dashboard slug \"api\" is reserved",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newConfigFromYAML([]byte(tt.yaml))
			if err == nil {
				t.Fatal("newConfigFromYAML() succeeded, want configuration error")
			}

			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestConfigCompilationSlugNormalization(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		want    []string
		wantErr string
	}{
		{
			name: "generated separators",
			yaml: `pages: [{name: "RSS / Feeds", columns: [{size: full}]}, {name: "Week #2", columns: [{size: full}]}]`,
			want: []string{"rss-feeds", "week-2"},
		},
		{
			name: "explicit slug preserved",
			yaml: `pages: [{name: "RSS / Feeds", slug: custom-route, columns: [{size: full}]}]`,
			want: []string{"custom-route"},
		},
		{
			name:    "generated collision",
			yaml:    `pages: [{name: "RSS / Feeds", columns: [{size: full}]}, {name: RSS Feeds, columns: [{size: full}]}]`,
			wantErr: `page slug "rss-feeds" is duplicated`,
		},
		{
			name:    "explicit collision",
			yaml:    `pages: [{name: "RSS / Feeds", columns: [{size: full}]}, {name: Other, slug: rss-feeds, columns: [{size: full}]}]`,
			wantErr: `page slug "rss-feeds" is duplicated`,
		},
		{
			name:    "empty generated slug",
			yaml:    `pages: [{name: "/ ? # %", columns: [{size: full}]}]`,
			wantErr: "has an invalid slug",
		},
		{
			name:    "normalized reserved slug",
			yaml:    `pages: [{name: "/ Login /", columns: [{size: full}]}]`,
			wantErr: `page slug "login" is reserved`,
		},
		{
			name: "normalized dashboard membership",
			yaml: `pages: [{name: "RSS / Feeds", columns: [{size: full}]}]
dashboards: {Default: [rss-feeds]}`,
			want: []string{"rss-feeds"},
		},
		{
			name: "stale dashboard membership",
			yaml: `pages: [{name: "RSS / Feeds", columns: [{size: full}]}]
dashboards: {Default: [rss-/-feeds]}`,
			wantErr: "references unknown page slug",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := newConfigFromYAML([]byte(tt.yaml))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(cfg.Pages) != len(tt.want) {
				t.Fatalf("page count = %d, want %d", len(cfg.Pages), len(tt.want))
			}
			for i, want := range tt.want {
				if cfg.Pages[i].Slug != want {
					t.Errorf("page %d slug = %q, want %q", i, cfg.Pages[i].Slug, want)
				}
			}
		})
	}
}

func TestConfigCompilationNormalizesPageRoutingProperties(t *testing.T) {
	c, err := newConfigFromYAML([]byte(`
pages:
  - name: Home Page
    width: default
    desktop-navigation-width: default
    columns:
      - size: full
`))
	if err != nil {
		t.Fatalf("newConfigFromYAML() error = %v", err)
	}

	page := &c.Pages[0]

	if page.Slug != "home-page" {
		t.Fatalf("page slug = %q, want %q", page.Slug, "home-page")
	}

	if page.Width != "" {
		t.Fatalf("page width = %q, want empty normalized default", page.Width)
	}

	if page.DesktopNavigationWidth != "" {
		t.Fatalf(
			"desktop navigation width = %q, want empty normalized page width",
			page.DesktopNavigationWidth,
		)
	}
}

func TestNewConfigFromParsedYAMLSemanticServerAssetsPathDiagnostic(t *testing.T) {
	dir := t.TempDir()
	missingAssetsPath := filepath.Join(dir, "missing-assets")
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath,
		"server:\n"+
			"  assets-path: "+missingAssetsPath+"\n"+
			"pages:\n"+
			"  - name: Home\n"+
			"    columns:\n"+
			"      - size: full\n",
	)

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v", err)
	}
	if config.Server.AssetsPath != "" {
		t.Fatalf("assets path = %q, want disabled", config.Server.AssetsPath)
	}
	if len(config.recoverableErrors) != 1 {
		t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
	}

	issue := config.recoverableErrors[0]
	var diagnostic *configDiagnostic
	if !errors.As(issue, &diagnostic) {
		t.Fatalf("recoverable error type = %T, want *configDiagnostic: %v", issue, issue)
	}
	if diagnostic.File != absConfigTestPath(t, mainPath) {
		t.Errorf("diagnostic file = %q", diagnostic.File)
	}
	if diagnostic.Line != 2 {
		t.Errorf("diagnostic line = %d, want 2", diagnostic.Line)
	}
	if !strings.Contains(diagnostic.Message, "assets directory is unavailable") {
		t.Errorf("diagnostic message = %q, want unavailable assets directory", diagnostic.Message)
	}
}

func TestRecoverableThemeConfigurationKeepsApplicationConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "glance.yml")
	writeConfigTestFile(t, path, `theme:
  density: impossible
  presets:
    valid:
      density: compact
    broken:
      density: impossible
pages:
  - name: Home
    theme:
      density: impossible
    columns:
      - size: full
`)

	parsed, err := parseYAMLIncludesWithSources(path)
	if err != nil {
		t.Fatal(err)
	}
	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v", err)
	}
	if len(config.recoverableErrors) != 3 {
		t.Fatalf("recoverable errors = %d, want 3", len(config.recoverableErrors))
	}
	if config.Theme.Density != "" {
		t.Fatalf("global theme density = %q, want fallback", config.Theme.Density)
	}
	if _, exists := config.Theme.Presets.Get("broken"); exists {
		t.Fatal("invalid theme preset was retained")
	}
	if _, exists := config.Theme.Presets.Get("valid"); !exists {
		t.Fatal("valid theme preset was removed")
	}
	if config.Pages[0].Theme.Density != "" {
		t.Fatalf("page theme density = %q, want fallback", config.Pages[0].Theme.Density)
	}
}

func TestRecoverableWidgetDefaultsKeepValidDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "glance.yml")
	writeConfigTestFile(t, path, `widget-defaults:
  global:
    limit: 5
  types:
    rss:
      cache: 20m
    unknown:
      cache: 10m
pages:
  - name: Home
    columns:
      - size: full
        widgets:
          - type: rss
            feeds:
              - url: https://example.com/feed.xml
`)

	parsed, err := parseYAMLIncludesWithSources(path)
	if err != nil {
		t.Fatal(err)
	}
	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v", err)
	}
	if len(config.recoverableErrors) != 2 {
		t.Fatalf("recoverable errors = %d, want 2", len(config.recoverableErrors))
	}
	if config.WidgetDefaults.Global.Limit != nil {
		t.Fatal("invalid global widget defaults were retained")
	}
	if _, exists := config.WidgetDefaults.Types["unknown"]; exists {
		t.Fatal("invalid type widget defaults were retained")
	}
	if _, exists := config.WidgetDefaults.Types["rss"]; !exists {
		t.Fatal("valid RSS widget defaults were removed")
	}
}

func TestAuthPasswordTooLongReportsSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "glance.yml")
	secret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}
	writeConfigTestFile(t, path, "auth:\n  secret-key: "+secret+"\n  users:\n    admin:\n      password: "+strings.Repeat("x", 73)+"\npages:\n  - name: Home\n    columns:\n      - size: full\n")

	parsed, err := parseYAMLIncludesWithSources(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = newConfigFromParsedYAML(parsed)
	if err == nil {
		t.Fatal("expected password length configuration error")
	}
	var diagnostic *configDiagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("error type = %T, want *configDiagnostic: %v", err, err)
	}
	if diagnostic.Line != 4 {
		t.Fatalf("diagnostic line = %d, want user line 4", diagnostic.Line)
	}
	if !strings.Contains(diagnostic.Message, "must be at most 72 bytes") {
		t.Fatalf("diagnostic message = %q", diagnostic.Message)
	}
}

func TestIsConfigStateValidResourceProxyAllowedOrigins(t *testing.T) {
	tests := []struct {
		name           string
		allowedOrigins []string
		wantError      string
	}{
		{
			name:           "accepts hostname with port",
			allowedOrigins: []string{"http://osu.plex:32400"},
		},
		{
			name:           "accepts IPv4 with port",
			allowedOrigins: []string{"http://192.0.2.10:8080"},
		},
		{
			name:           "accepts bracketed IPv6 with port",
			allowedOrigins: []string{"http://[2001:db8::10]:8080"},
		},
		{
			name:           "accepts default HTTP port",
			allowedOrigins: []string{"http://example.test"},
		},
		{
			name:           "accepts root path",
			allowedOrigins: []string{"http://example.test/"},
		},
		{
			name:           "rejects empty origin",
			allowedOrigins: []string{" "},
			wantError:      "server resource-proxy allowed-origins contains an empty origin",
		},
		{
			name:           "rejects HTTPS",
			allowedOrigins: []string{"https://example.test"},
			wantError:      "must be an absolute HTTP origin without userinfo, path, query, or fragment",
		},
		{
			name:           "rejects relative URL",
			allowedOrigins: []string{"example.test:8080"},
			wantError:      "must be an absolute HTTP origin without userinfo, path, query, or fragment",
		},
		{
			name:           "rejects userinfo",
			allowedOrigins: []string{"http://user:password@example.test"},
			wantError:      "must be an absolute HTTP origin without userinfo, path, query, or fragment",
		},
		{
			name:           "rejects path",
			allowedOrigins: []string{"http://example.test/images"},
			wantError:      "must be an absolute HTTP origin without userinfo, path, query, or fragment",
		},
		{
			name:           "rejects query",
			allowedOrigins: []string{"http://example.test?token=secret"},
			wantError:      "must be an absolute HTTP origin without userinfo, path, query, or fragment",
		},
		{
			name:           "rejects fragment",
			allowedOrigins: []string{"http://example.test#fragment"},
			wantError:      "must be an absolute HTTP origin without userinfo, path, query, or fragment",
		},
		{
			name:           "rejects malformed port",
			allowedOrigins: []string{"http://example.test:not-a-port"},
			wantError:      "must be an absolute HTTP origin without userinfo, path, query, or fragment",
		},
		{
			name:           "rejects duplicate exact origin",
			allowedOrigins: []string{"http://example.test:8080", "http://example.test:8080"},
			wantError:      "server resource-proxy allowed-origins contains duplicate origin",
		},
		{
			name:           "rejects duplicate normalized hostname",
			allowedOrigins: []string{"http://EXAMPLE.test", "http://example.test:80/"},
			wantError:      "server resource-proxy allowed-origins contains duplicate origin",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config{}
			cfg.Pages = make([]page, 1)
			cfg.Pages[0].Title = "Home"
			cfg.Pages[0].Columns = make([]struct {
				Size    string  `yaml:"size"`
				Widgets widgets `yaml:"widgets"`
			}, 1)
			cfg.Pages[0].Columns[0].Size = "full"
			cfg.Server.ResourceProxy.AllowedOrigins = tt.allowedOrigins

			err := isConfigStateValid(cfg)
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("isConfigStateValid() error = %v, want nil", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("isConfigStateValid() error = nil, want error containing %q", tt.wantError)
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("isConfigStateValid() error = %q, want error containing %q", err.Error(), tt.wantError)
			}
			if strings.Contains(err.Error(), "token=secret") {
				t.Fatalf("isConfigStateValid() error exposed credential-bearing configuration: %q", err.Error())
			}
		})
	}
}

func TestIsConfigStateValidTrustedProxies(t *testing.T) {
	tests := []struct {
		name           string
		proxied        bool
		trustedProxies []string
		wantError      string
	}{
		{
			name:           "requires proxied mode",
			trustedProxies: []string{"192.0.2.10"},
			wantError:      "server trusted-proxies requires proxied to be enabled",
		},
		{
			name:           "accepts IPv4 address",
			proxied:        true,
			trustedProxies: []string{"192.0.2.10"},
		},
		{
			name:           "accepts IPv6 address",
			proxied:        true,
			trustedProxies: []string{"2001:db8::10"},
		},
		{
			name:           "accepts CIDR",
			proxied:        true,
			trustedProxies: []string{"192.0.2.0/24", "2001:db8::/32"},
		},
		{
			name:           "rejects empty address",
			proxied:        true,
			trustedProxies: []string{" "},
			wantError:      "server trusted-proxies contains an empty address",
		},
		{
			name:           "rejects malformed address",
			proxied:        true,
			trustedProxies: []string{"not..an-address"},
			wantError:      `invalid trusted proxy hostname "not..an-address"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config{}
			cfg.Pages = make([]page, 1)
			cfg.Pages[0].Title = "Home"
			cfg.Pages[0].Columns = make([]struct {
				Size    string  `yaml:"size"`
				Widgets widgets `yaml:"widgets"`
			}, 1)
			cfg.Pages[0].Columns[0].Size = "full"
			cfg.Server.Proxied = tt.proxied
			cfg.Server.TrustedProxies = tt.trustedProxies

			err := isConfigStateValid(cfg)
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("isConfigStateValid() error = %v, want nil", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("isConfigStateValid() error = nil, want %q", tt.wantError)
			}
			if err.Error() != tt.wantError {
				t.Fatalf("isConfigStateValid() error = %q, want %q", err.Error(), tt.wantError)
			}
		})
	}
}

func TestIsConfigStateValidCompatibilityWithoutSources(t *testing.T) {
	cfg := &config{}
	err := isConfigStateValid(cfg)
	if err == nil {
		t.Fatal("expected configuration error")
	}

	var diagnostic *configDiagnostic
	if errors.As(err, &diagnostic) {
		t.Fatalf("compatibility validation unexpectedly returned configDiagnostic: %v", err)
	}
	if err.Error() != "no pages configured" {
		t.Errorf("error = %q, want %q", err.Error(), "no pages configured")
	}
}

func TestSemanticConfigDiagnosticFallbackWithoutSource(t *testing.T) {
	original := errors.New("semantic failure")

	tests := []struct {
		name   string
		parsed *parsedYAMLConfig
		line   int
	}{
		{name: "nil parsed", parsed: nil, line: 1},
		{
			name: "unknown generated line",
			parsed: &parsedYAMLConfig{
				Sources: []configSourceLocation{{File: "/config/glance.yml", Line: 1}},
			},
			line: 20,
		},
		{
			name: "zero generated line",
			parsed: &parsedYAMLConfig{
				Sources: []configSourceLocation{{File: "/config/glance.yml", Line: 1}},
			},
			line: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := semanticConfigDiagnostic(tt.parsed, tt.line, original)
			if got != original {
				t.Fatalf("error = %v, want original error", got)
			}
		})
	}
}

func TestNewConfigFromParsedYAMLWidgetInitializationDiagnostics(t *testing.T) {
	tests := []struct {
		name        string
		files       map[string]string
		wantFile    string
		wantLine    int
		wantMessage string
	}{
		{
			name: "included head widget",
			files: map[string]string{
				"glance.yml":  "pages:\n  - name: Home\n    head-widgets:\n      $include: widgets.yml\n    columns:\n      - size: full\n",
				"widgets.yml": "- type: weather\n",
			},
			wantFile:    "widgets.yml",
			wantLine:    1,
			wantMessage: "weather widget: location is required",
		},
		{
			name: "included bottom widget",
			files: map[string]string{
				"glance.yml":  "pages:\n  - name: Home\n    columns:\n      - size: full\n    bottom-widgets:\n      $include: widgets.yml\n",
				"widgets.yml": "- type: weather\n",
			},
			wantFile:    "widgets.yml",
			wantLine:    1,
			wantMessage: "weather widget: location is required",
		},
		{
			name: "included column widget",
			files: map[string]string{
				"glance.yml":  "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n",
				"widgets.yml": "- type: weather\n",
			},
			wantFile:    "widgets.yml",
			wantLine:    1,
			wantMessage: "weather widget: location is required",
		},
		{
			name: "nested container child",
			files: map[string]string{
				"glance.yml": "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: group\n            widgets:\n              - type: weather\n",
			},
			wantFile:    "glance.yml",
			wantLine:    8,
			wantMessage: "weather widget: location is required",
		},
		{
			name: "nested included container child",
			files: map[string]string{
				"glance.yml":   "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: group.yml\n",
				"group.yml":    "- type: group\n  widgets:\n    $include: children.yml\n",
				"children.yml": "- type: weather\n",
			},
			wantFile:    "children.yml",
			wantLine:    1,
			wantMessage: "weather widget: location is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tt.files {
				writeConfigTestFile(t, filepath.Join(dir, name), contents)
			}

			parsed, err := parseYAMLIncludesWithSources(filepath.Join(dir, "glance.yml"))
			if err != nil {
				t.Fatal(err)
			}

			config, err := newConfigFromParsedYAML(parsed)
			if err != nil {
				t.Fatalf("newConfigFromParsedYAML() error = %v, want recoverable widget issue", err)
			}
			if len(config.recoverableErrors) != 1 {
				t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
			}
			issue := config.recoverableErrors[0]

			var diagnostic *configDiagnostic
			if !errors.As(issue, &diagnostic) {
				t.Fatalf("error type = %T, want *configDiagnostic: %v", issue, issue)
			}

			wantFile := absConfigTestPath(t, filepath.Join(dir, tt.wantFile))
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if diagnostic.Message != tt.wantMessage {
				t.Errorf("diagnostic message = %q, want %q", diagnostic.Message, tt.wantMessage)
			}

			var initErr *widgetInitError
			if !errors.As(issue, &initErr) {
				t.Fatalf("diagnostic does not unwrap to *widgetInitError: %v", issue)
			}
			if initErr.widget == nil {
				t.Fatal("widget initialization error has no failing widget")
			}
			if initErr.widget.GetType() != "weather" {
				t.Errorf("failing widget type = %q, want %q", initErr.widget.GetType(), "weather")
			}
		})
	}
}

func TestNewConfigFromParsedYAMLCustomAPITemplateDiagnostics(t *testing.T) {
	tests := []struct {
		name        string
		files       map[string]string
		wantFile    string
		wantLine    int
		wantMessage string
	}{
		{
			name: "inline multiline template",
			files: map[string]string{
				"glance.yml": "pages:\n" +
					"  - name: Home\n" +
					"    columns:\n" +
					"      - size: full\n" +
					"        widgets:\n" +
					"          - type: custom-api\n" +
					"            template: |\n" +
					"              first line\n" +
					"              second line\n" +
					"              {{ doesNotExist }}\n",
			},
			wantFile:    "glance.yml",
			wantLine:    10,
			wantMessage: `custom-api widget: parsing template: template: :3: function "doesNotExist" not defined`,
		},
		{
			name: "included template",
			files: map[string]string{
				"glance.yml": "pages:\n" +
					"  - name: Home\n" +
					"    columns:\n" +
					"      - size: full\n" +
					"        widgets:\n" +
					"          - type: custom-api\n" +
					"            template: |\n" +
					"              $include: template.yml\n",
				"template.yml": "first line\n" +
					"second line\n" +
					"{{ doesNotExist }}\n",
			},
			wantFile:    "template.yml",
			wantLine:    3,
			wantMessage: `custom-api widget: parsing template: template: :3: function "doesNotExist" not defined`,
		},
		{
			name: "nested included container template",
			files: map[string]string{
				"glance.yml": "pages:\n" +
					"  - name: Home\n" +
					"    columns:\n" +
					"      - size: full\n" +
					"        widgets:\n" +
					"          $include: group.yml\n",
				"group.yml": "- type: group\n" +
					"  widgets:\n" +
					"    - type: custom-api\n" +
					"      template: |\n" +
					"        $include: template.yml\n",
				"template.yml": "first line\n" +
					"{{ doesNotExist }}\n",
			},
			wantFile:    "template.yml",
			wantLine:    2,
			wantMessage: `custom-api widget: parsing template: template: :2: function "doesNotExist" not defined`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, contents := range tt.files {
				writeConfigTestFile(t, filepath.Join(dir, name), contents)
			}

			parsed, err := parseYAMLIncludesWithSources(filepath.Join(dir, "glance.yml"))
			if err != nil {
				t.Fatal(err)
			}

			config, err := newConfigFromParsedYAML(parsed)
			if err != nil {
				t.Fatalf("newConfigFromParsedYAML() error = %v, want recoverable widget issue", err)
			}
			if len(config.recoverableErrors) != 1 {
				t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
			}
			issue := config.recoverableErrors[0]

			var diagnostic *configDiagnostic
			if !errors.As(issue, &diagnostic) {
				t.Fatalf("error type = %T, want *configDiagnostic: %v", issue, issue)
			}

			wantFile := absConfigTestPath(t, filepath.Join(dir, tt.wantFile))
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d, want %d", diagnostic.Line, tt.wantLine)
			}
			if diagnostic.Message != tt.wantMessage {
				t.Errorf("diagnostic message = %q, want %q", diagnostic.Message, tt.wantMessage)
			}

			var initErr *widgetInitError
			if !errors.As(issue, &initErr) {
				t.Fatalf("diagnostic does not unwrap to *widgetInitError: %v", issue)
			}
			if initErr.widget == nil {
				t.Fatal("widget initialization error has no failing widget")
			}
			if initErr.widget.GetType() != "custom-api" {
				t.Errorf(
					"failing widget type = %q, want %q",
					initErr.widget.GetType(),
					"custom-api",
				)
			}

			var templateErr *customAPITemplateParseError
			if !errors.As(issue, &templateErr) {
				t.Fatalf("diagnostic does not unwrap to *customAPITemplateParseError: %v", issue)
			}
			if templateErr.line < 1 {
				t.Errorf("template parse error line = %d, want positive line", templateErr.line)
			}
			if templateErr.Unwrap() == nil {
				t.Fatal("template parse error does not preserve underlying cause")
			}
		})
	}
}

func TestNewConfigFromParsedYAMLCustomAPITemplateNonLiteralFallback(t *testing.T) {
	tests := []struct {
		name     string
		template string
	}{
		{
			name:     "single quoted scalar",
			template: `'{{ doesNotExist }}'`,
		},
		{
			name:     "double quoted scalar",
			template: `"{{ doesNotExist }}"`,
		},
		{
			name: "folded scalar",
			template: ">\n" +
				"              first line\n" +
				"              {{ doesNotExist }}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			mainPath := filepath.Join(dir, "glance.yml")
			writeConfigTestFile(
				t,
				mainPath,
				"pages:\n"+
					"  - name: Home\n"+
					"    columns:\n"+
					"      - size: full\n"+
					"        widgets:\n"+
					"          - type: custom-api\n"+
					"            template: "+tt.template+"\n",
			)

			parsed, err := parseYAMLIncludesWithSources(mainPath)
			if err != nil {
				t.Fatal(err)
			}

			config, err := newConfigFromParsedYAML(parsed)
			if err != nil {
				t.Fatalf("newConfigFromParsedYAML() error = %v", err)
			}
			if len(config.recoverableErrors) != 1 {
				t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
			}

			configured := config.Pages[0].Columns[0].Widgets
			if len(configured) != 1 {
				t.Fatalf("widget count = %d, want 1", len(configured))
			}
			if _, ok := configured[0].(*invalidConfiguredWidget); !ok {
				t.Fatalf("widget type = %T, want *invalidConfiguredWidget", configured[0])
			}

			issue := config.recoverableErrors[0]
			var diagnostic *configDiagnostic
			if !errors.As(issue, &diagnostic) {
				t.Fatalf("recoverable error type = %T, want *configDiagnostic: %v", issue, issue)
			}

			wantFile := absConfigTestPath(t, mainPath)
			if diagnostic.File != wantFile {
				t.Errorf("diagnostic file = %q, want %q", diagnostic.File, wantFile)
			}
			if diagnostic.Line != 6 {
				t.Errorf("diagnostic line = %d, want widget line 6", diagnostic.Line)
			}

			var templateErr *customAPITemplateParseError
			if !errors.As(issue, &templateErr) {
				t.Fatalf("diagnostic does not unwrap to *customAPITemplateParseError: %v", issue)
			}
			if templateErr.line < 1 {
				t.Errorf("template parse error line = %d, want positive line", templateErr.line)
			}
		})
	}
}

func TestWidgetInitializationDiagnosticCustomAPITemplateFallback(t *testing.T) {
	w := &customAPIWidget{}
	w.Type = "custom-api"

	original := errors.New("template parser failure")
	templateErr := &customAPITemplateParseError{
		line:  0,
		cause: original,
	}
	formatted := formatWidgetInitError(templateErr, w)

	parsed := &parsedYAMLConfig{
		Sources: []configSourceLocation{
			{File: "/config/glance.yml", Line: 1},
			{File: "/config/widgets.yml", Line: 7},
		},
	}

	got := widgetInitializationDiagnostic(
		parsed,
		formatted,
		w,
		configWidgetSemanticSources{
			line:     2,
			template: 2,
		},
	)

	var diagnostic *configDiagnostic
	if !errors.As(got, &diagnostic) {
		t.Fatalf("error type = %T, want *configDiagnostic: %v", got, got)
	}
	if diagnostic.File != "/config/widgets.yml" || diagnostic.Line != 7 {
		t.Errorf(
			"diagnostic location = %s:%d, want %s:%d",
			diagnostic.File,
			diagnostic.Line,
			"/config/widgets.yml",
			7,
		)
	}
	if !errors.Is(got, original) {
		t.Error("template diagnostic does not unwrap to original cause")
	}
}

func TestWidgetInitializationDiagnosticFallbackWithoutSource(t *testing.T) {
	w := &weatherWidget{}
	w.Type = "weather"

	original := errors.New("location is required")
	formatted := formatWidgetInitError(original, w)

	got := widgetInitializationDiagnostic(
		nil,
		formatted,
		w,
		configWidgetSemanticSources{},
	)

	if got != formatted {
		t.Fatalf("error = %v, want original formatted widget error", got)
	}
	if got.Error() != "weather widget: location is required" {
		t.Errorf("error = %q, want %q", got.Error(), "weather widget: location is required")
	}
	if !errors.Is(got, original) {
		t.Error("formatted widget error does not unwrap to original cause")
	}
}

func TestNewConfigFromParsedYAMLUnknownWidgetTypeDiagnostic(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")
	widgetPath := filepath.Join(dir, "widgets.yml")

	writeConfigTestFile(t, mainPath,
		"pages:\n"+
			"  - name: Home\n"+
			"    columns:\n"+
			"      - size: full\n"+
			"        widgets:\n"+
			"          $include: widgets.yml\n",
	)
	writeConfigTestFile(t, widgetPath, "- type: does-not-exist\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v, want recoverable widget issue", err)
	}
	if len(config.recoverableErrors) != 1 {
		t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
	}
	issue := config.recoverableErrors[0]

	var diagnostic *configDiagnostic
	if !errors.As(issue, &diagnostic) {
		t.Fatalf("error type = %T, want *configDiagnostic: %v", issue, issue)
	}
	if want := absConfigTestPath(t, widgetPath); diagnostic.File != want {
		t.Errorf("diagnostic file = %q, want %q", diagnostic.File, want)
	}
	if diagnostic.Line != 1 {
		t.Errorf("diagnostic line = %d, want 1", diagnostic.Line)
	}
	if diagnostic.Message != "unknown widget type: does-not-exist" {
		t.Errorf(
			"diagnostic message = %q, want %q",
			diagnostic.Message,
			"unknown widget type: does-not-exist",
		)
	}
}

func TestIsConfigStateValidColumnLayouts(t *testing.T) {
	tests := []struct {
		name      string
		width     string
		sizes     []string
		wantError string
	}{
		// Existing valid layouts.
		{
			name:  "single full",
			sizes: []string{"full"},
		},
		{
			name:  "two full",
			sizes: []string{"full", "full"},
		},
		{
			name:  "full then small",
			sizes: []string{"full", "small"},
		},
		{
			name:  "small then full",
			sizes: []string{"small", "full"},
		},
		{
			name:  "small full small",
			sizes: []string{"small", "full", "small"},
		},

		// New valid medium layouts.
		{
			name:  "three medium",
			sizes: []string{"medium", "medium", "medium"},
		},
		{
			name:  "medium then full",
			sizes: []string{"medium", "full"},
		},
		{
			name:  "full then medium",
			sizes: []string{"full", "medium"},
		},

		// Medium + full remains valid on slim pages because it contains
		// only two columns. Three medium columns remain subject to the
		// existing slim two-column limit.
		{
			name:  "slim medium then full",
			width: "slim",
			sizes: []string{"medium", "full"},
		},
		{
			name:  "slim full then medium",
			width: "slim",
			sizes: []string{"full", "medium"},
		},

		// Invalid standalone/incomplete medium layouts.
		{
			name:      "single medium",
			sizes:     []string{"medium"},
			wantError: `page "Home" has an invalid column layout`,
		},
		{
			name:      "two medium",
			sizes:     []string{"medium", "medium"},
			wantError: `page "Home" has an invalid column layout`,
		},

		// Invalid medium/small combinations.
		{
			name:      "medium then small",
			sizes:     []string{"medium", "small"},
			wantError: `page "Home" has an invalid column layout`,
		},
		{
			name:      "small then medium",
			sizes:     []string{"small", "medium"},
			wantError: `page "Home" has an invalid column layout`,
		},
		{
			name:      "small medium small",
			sizes:     []string{"small", "medium", "small"},
			wantError: `page "Home" has an invalid column layout`,
		},

		// Mixed three-column medium/full layouts are intentionally not
		// supported in the first implementation.
		{
			name:      "medium full medium",
			sizes:     []string{"medium", "full", "medium"},
			wantError: `page "Home" has an invalid column layout`,
		},
		{
			name:      "medium medium full",
			sizes:     []string{"medium", "medium", "full"},
			wantError: `page "Home" has an invalid column layout`,
		},
		{
			name:      "full medium medium",
			sizes:     []string{"full", "medium", "medium"},
			wantError: `page "Home" has an invalid column layout`,
		},

		// Existing page-width column limits still apply.
		{
			name:      "slim three medium",
			width:     "slim",
			sizes:     []string{"medium", "medium", "medium"},
			wantError: `page "Home" is slim and cannot have more than 2 columns`,
		},

		// Unknown sizes should continue to receive the more specific
		// column-size diagnostic rather than a generic layout error.
		{
			name:      "unknown size",
			sizes:     []string{"enormous"},
			wantError: `column 1 of page "Home": size can only be either small, medium or full`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config{}
			cfg.Pages = make([]page, 1)
			cfg.Pages[0].Title = "Home"
			cfg.Pages[0].Width = tt.width
			cfg.Pages[0].Columns = make([]struct {
				Size    string  `yaml:"size"`
				Widgets widgets `yaml:"widgets"`
			}, len(tt.sizes))

			for i, size := range tt.sizes {
				cfg.Pages[0].Columns[i].Size = size
			}

			err := isConfigStateValid(cfg)

			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("isConfigStateValid() error = %v, want nil", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("isConfigStateValid() error = nil, want %q", tt.wantError)
			}

			if err.Error() != tt.wantError {
				t.Errorf(
					"isConfigStateValid() error = %q, want %q",
					err.Error(),
					tt.wantError,
				)
			}
		})
	}
}

func TestConfigFilesWatcherDoesNotNotifyInitialBaseline(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath, "page:\\n  name: Home\\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	changed := make(chan struct{}, 1)
	watcherErr := make(chan error, 1)

	stop, err := configFilesWatcherWithSources(
		mainPath,
		parsed,
		func(newParsed *parsedYAMLConfig) { changed <- struct{}{} },
		func(err error) { watcherErr <- err },
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stop(); err != nil {
			t.Errorf("stopping watcher: %v", err)
		}
	}()

	select {
	case <-changed:
		t.Fatal("watcher notified change for already-loaded initial baseline")
	case err := <-watcherErr:
		t.Fatalf("watcher error before configuration change: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	writeConfigTestFile(t, mainPath, "page:\\n  name: Updated\\n")

	select {
	case <-changed:
	case err := <-watcherErr:
		t.Fatalf("watcher error after configuration change: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for real configuration change")
	}
}

func TestConfigFilesWatcherCleanupWithPendingDebounce(t *testing.T) {
	const iterations = 20

	for i := 0; i < iterations; i++ {
		dir := t.TempDir()
		mainPath := filepath.Join(dir, "glance.yml")

		initialContents := "page:\n  name: Home\n"
		writeConfigTestFile(t, mainPath, initialContents)

		parsed, err := parseYAMLIncludesWithSources(mainPath)
		if err != nil {
			t.Fatal(err)
		}

		watcherErr := make(chan error, 1)

		stop, err := configFilesWatcherWithSources(
			mainPath,
			parsed,
			func(newParsed *parsedYAMLConfig) {},
			func(err error) {
				select {
				case watcherErr <- err:
				default:
				}
			},
		)
		if err != nil {
			t.Fatal(err)
		}

		writeConfigTestFile(t, mainPath, "page:\n  name: Updated\n")

		// The watcher debounces writes for 500 ms. Stopping shortly after
		// the write exercises cleanup while the debounce timer may be
		// created or pending.
		time.Sleep(25 * time.Millisecond)

		if err := stop(); err != nil {
			t.Fatalf("stopping watcher: %v", err)
		}
	}
}

func TestConfigFilesWatcherStopDuringActiveCallback(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath, "page:\n  name: Home\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	activeChange := make(chan struct{})
	releaseActiveChange := make(chan struct{})
	activeChangeFinished := make(chan struct{})
	watcherErr := make(chan error, 1)

	var callbackCount int
	var callbackMu sync.Mutex

	stop, err := configFilesWatcherWithSources(
		mainPath,
		parsed,
		func(newParsed *parsedYAMLConfig) {
			callbackMu.Lock()
			callbackCount++
			currentCount := callbackCount
			callbackMu.Unlock()

			if currentCount == 1 {
				close(activeChange)
				<-releaseActiveChange
				close(activeChangeFinished)
			}
		},
		func(err error) {
			select {
			case watcherErr <- err:
			default:
			}
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	writeConfigTestFile(t, mainPath, "page:\n  name: Updated\n")

	select {
	case <-activeChange:
	case err := <-watcherErr:
		_ = stop()
		t.Fatalf("watcher error before active callback: %v", err)
	case <-time.After(2 * time.Second):
		_ = stop()
		t.Fatal("timed out waiting for active callback")
	}

	stopDone := make(chan error, 1)
	go func() {
		stopDone <- stop()
	}()

	select {
	case err := <-stopDone:
		close(releaseActiveChange)

		if err != nil {
			t.Fatalf("stopping watcher: %v", err)
		}

		t.Fatal("stop returned while configuration callback was still active")

	case <-time.After(100 * time.Millisecond):
		// Expected lifecycle behavior: stop should wait for an already active
		// configuration callback to finish.
	}

	close(releaseActiveChange)

	select {
	case <-activeChangeFinished:
	case <-time.After(time.Second):
		t.Fatal("active configuration callback did not finish")
	}

	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("stopping watcher: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stop did not return after active callback finished")
	}
}

func TestStatusBarPlacement(t *testing.T) {
	tests := []struct {
		name      string
		yaml      string
		wantError string
	}{
		{
			name: "head widgets allowed",
			yaml: "pages:\n  - name: Home\n    head-widgets:\n      - type: status-bar\n        widgets:\n          - type: rss\n            feeds:\n              - url: https://example.com/feed.xml\n    columns:\n      - size: full\n",
		},
		{
			name: "bottom widgets allowed",
			yaml: "pages:\n  - name: Home\n    columns:\n      - size: full\n    bottom-widgets:\n      - type: status-bar\n        widgets:\n          - type: rss\n            feeds:\n              - url: https://example.com/feed.xml\n",
		},
		{
			name:      "column rejected",
			yaml:      "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: status-bar\n            widgets:\n              - type: rss\n                feeds:\n                  - url: https://example.com/feed.xml\n",
			wantError: "status-bar widget can only be used directly in head-widgets or bottom-widgets",
		},
		{
			name:      "nested head rejected",
			yaml:      "pages:\n  - name: Home\n    head-widgets:\n      - type: group\n        widgets:\n          - type: status-bar\n            widgets:\n              - type: rss\n                feeds:\n                  - url: https://example.com/feed.xml\n    columns:\n      - size: full\n",
			wantError: "status-bar widget can only be used directly in head-widgets or bottom-widgets",
		},
		{
			name:      "nested bottom rejected",
			yaml:      "pages:\n  - name: Home\n    columns:\n      - size: full\n    bottom-widgets:\n      - type: group\n        widgets:\n          - type: status-bar\n            widgets:\n              - type: rss\n                feeds:\n                  - url: https://example.com/feed.xml\n",
			wantError: "status-bar widget can only be used directly in head-widgets or bottom-widgets",
		},
		{
			name:      "nested column rejected",
			yaml:      "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: group\n            widgets:\n              - type: status-bar\n                widgets:\n                  - type: rss\n                    feeds:\n                      - url: https://example.com/feed.xml\n",
			wantError: "status-bar widget can only be used directly in head-widgets or bottom-widgets",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newConfigFromYAML([]byte(tt.yaml))
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("newConfigFromYAML() error = %v, want nil", err)
				}
				return
			}

			if err == nil {
				t.Fatalf("newConfigFromYAML() error = nil, want %q", tt.wantError)
			}
			if err.Error() != tt.wantError {
				t.Errorf("newConfigFromYAML() error = %q, want %q", err.Error(), tt.wantError)
			}
		})
	}
}

func TestFrontendDiagnosticsConfigDefaultDisabled(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath,
		"pages:\n"+
			"  - name: Home\n"+
			"    columns:\n"+
			"      - size: full\n",
	)

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatal(err)
	}

	if config.Server.FrontendDiagnostics {
		t.Fatal("frontend diagnostics enabled by default, want disabled")
	}
}

func TestFrontendDiagnosticsConfigEnabled(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath,
		"server:\n"+
			"  frontend-diagnostics: true\n"+
			"pages:\n"+
			"  - name: Home\n"+
			"    columns:\n"+
			"      - size: full\n",
	)

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatal(err)
	}

	if !config.Server.FrontendDiagnostics {
		t.Fatal("frontend diagnostics disabled, want enabled")
	}
}

func TestNewConfigFromParsedYAMLKeepsValidWidgetSiblings(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath, "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: clock\n          - type: weather\n          - type: clock\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v", err)
	}
	if len(config.recoverableErrors) != 1 {
		t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
	}

	configured := config.Pages[0].Columns[0].Widgets
	if len(configured) != 3 {
		t.Fatalf("widget count = %d, want 3", len(configured))
	}
	if _, invalid := configured[0].(*invalidConfiguredWidget); invalid {
		t.Fatal("first valid widget was replaced")
	}
	invalid, ok := configured[1].(*invalidConfiguredWidget)
	if !ok {
		t.Fatalf("second widget type = %T, want *invalidConfiguredWidget", configured[1])
	}
	if _, invalidThird := configured[2].(*invalidConfiguredWidget); invalidThird {
		t.Fatal("third valid widget was replaced")
	}

	var diagnostic *configDiagnostic
	if !errors.As(config.recoverableErrors[0], &diagnostic) {
		t.Fatalf("recoverable error type = %T, want *configDiagnostic", config.recoverableErrors[0])
	}
	if diagnostic.Line != 7 {
		t.Fatalf("diagnostic line = %d, want 7", diagnostic.Line)
	}
	if !strings.Contains(string(invalid.Render()), "weather widget: location is required") {
		t.Fatalf("invalid widget render does not contain configuration error: %s", invalid.Render())
	}
}

func TestNewConfigFromParsedYAMLKeepsNestedWidgetSiblings(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath, "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          - type: group\n            widgets:\n              - type: clock\n              - type: weather\n              - type: clock\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v", err)
	}
	if len(config.recoverableErrors) != 1 {
		t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
	}

	group, ok := config.Pages[0].Columns[0].Widgets[0].(*groupWidget)
	if !ok {
		t.Fatalf("top-level widget type = %T, want *groupWidget", config.Pages[0].Columns[0].Widgets[0])
	}
	if len(group.Widgets) != 3 {
		t.Fatalf("group child count = %d, want 3", len(group.Widgets))
	}
	if _, invalid := group.Widgets[1].(*invalidConfiguredWidget); !invalid {
		t.Fatalf("middle child type = %T, want *invalidConfiguredWidget", group.Widgets[1])
	}
	if _, invalid := group.Widgets[0].(*invalidConfiguredWidget); invalid {
		t.Fatal("first nested valid widget was replaced")
	}
	if _, invalid := group.Widgets[2].(*invalidConfiguredWidget); invalid {
		t.Fatal("third nested valid widget was replaced")
	}
}

func TestConfigFilesWatcherReportsCandidateParseFailureAsReloadError(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")
	widgetsPath := filepath.Join(dir, "widgets.yml")

	writeConfigTestFile(t, mainPath, "pages:\n  - name: Home\n    columns:\n      - size: full\n        widgets:\n          $include: widgets.yml\n")
	writeConfigTestFile(t, widgetsPath, "- type: clock\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	changed := make(chan struct{}, 1)
	watcherErr := make(chan error, 1)
	stop, err := configFilesWatcherWithSources(
		mainPath,
		parsed,
		func(newParsed *parsedYAMLConfig) { changed <- struct{}{} },
		func(err error) { watcherErr <- err },
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stop(); err != nil {
			t.Errorf("stopping watcher: %v", err)
		}
	}()

	if err := os.Remove(widgetsPath); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-watcherErr:
		var reloadErr *configWatcherReloadError
		if !errors.As(err, &reloadErr) {
			t.Fatalf("watcher error type = %T, want *configWatcherReloadError: %v", err, err)
		}
	case <-changed:
		t.Fatal("watcher delivered unresolved include as a configuration change")
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for unresolved include reload error")
	}
}

func TestNewConfigFromParsedYAMLKeepsValidFooterMicroWidgetSiblings(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath, "footer-micro-widgets:\n  left:\n    - type: bookmark\n      position: 1\n      title: Valid\n      url: https://example.com\n    - type: weather\n      position: 2\n    - type: clock\n      position: 3\npages:\n  - name: Home\n    columns:\n      - size: full\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	config, err := newConfigFromParsedYAML(parsed)
	if err != nil {
		t.Fatalf("newConfigFromParsedYAML() error = %v", err)
	}
	if len(config.recoverableErrors) != 1 {
		t.Fatalf("recoverable errors = %d, want 1", len(config.recoverableErrors))
	}
	if len(config.FooterMicroWidgets.Left) != 3 {
		t.Fatalf("left micro-widget count = %d, want 3", len(config.FooterMicroWidgets.Left))
	}
	if _, ok := config.FooterMicroWidgets.Left[0].(*microBookmark); !ok {
		t.Fatalf("left[0] type = %T, want *microBookmark", config.FooterMicroWidgets.Left[0])
	}
	invalid, ok := config.FooterMicroWidgets.Left[1].(*invalidConfiguredMicroWidget)
	if !ok {
		t.Fatalf("left[1] type = %T, want *invalidConfiguredMicroWidget", config.FooterMicroWidgets.Left[1])
	}
	if invalid.ConfigError == nil || !strings.Contains(invalid.ConfigError.Error(), "weather micro-widget: location is required") {
		t.Fatalf("invalid micro-widget error = %v", invalid.ConfigError)
	}
	if _, ok := config.FooterMicroWidgets.Left[2].(*microClock); !ok {
		t.Fatalf("left[2] type = %T, want *microClock", config.FooterMicroWidgets.Left[2])
	}

	var diagnostic *configDiagnostic
	if !errors.As(config.recoverableErrors[0], &diagnostic) {
		t.Fatalf("recoverable error type = %T, want *configDiagnostic", config.recoverableErrors[0])
	}
	if diagnostic.Line != 7 {
		t.Fatalf("diagnostic line = %d, want 7", diagnostic.Line)
	}
}

func TestNewConfigFromParsedYAMLReportsAuthSecretSource(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath, "auth:\n  secret-key: not-base64!\n  users:\n    admin:\n      password: example\npages:\n  - name: Home\n    columns:\n      - size: full\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	_, err = newConfigFromParsedYAML(parsed)
	if err == nil {
		t.Fatal("newConfigFromParsedYAML() error = nil, want auth secret error")
	}

	var diagnostic *configDiagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("error type = %T, want *configDiagnostic", err)
	}
	if diagnostic.File != mainPath || diagnostic.Line != 2 {
		t.Fatalf("diagnostic location = %s:%d, want %s:2", diagnostic.File, diagnostic.Line, mainPath)
	}
	if !strings.Contains(diagnostic.Message, "decoding secret-key") {
		t.Fatalf("diagnostic message = %q, want decoding secret-key", diagnostic.Message)
	}

	var decodeErr base64.CorruptInputError
	if !errors.As(err, &decodeErr) {
		t.Fatalf("error chain does not preserve base64 decode error: %T %v", err, err)
	}
}

func TestNewConfigFromParsedYAMLReportsReservedPageSlugSource(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "glance.yml")

	writeConfigTestFile(t, mainPath, "pages:\n  - name: Home\n    slug: login\n    columns:\n      - size: full\n")

	parsed, err := parseYAMLIncludesWithSources(mainPath)
	if err != nil {
		t.Fatal(err)
	}

	_, err = newConfigFromParsedYAML(parsed)
	if err == nil {
		t.Fatal("newConfigFromParsedYAML() error = nil, want reserved page slug error")
	}

	var diagnostic *configDiagnostic
	if !errors.As(err, &diagnostic) {
		t.Fatalf("error type = %T, want *configDiagnostic", err)
	}
	if diagnostic.File != mainPath || diagnostic.Line != 3 {
		t.Fatalf("diagnostic location = %s:%d, want %s:3", diagnostic.File, diagnostic.Line, mainPath)
	}
}

func TestParseConfigVariablesScalarContext(t *testing.T) {
	t.Setenv("TEST_SCALAR_VALUE", "expanded")
	t.Setenv("MISSING_SCALAR_COMMENT", "")
	// Missing variables must remain untouched only in actual YAML comments.
	if err := os.Unsetenv("MISSING_SCALAR_COMMENT"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, input, want string }{
		{"literal", "head: |\n  # ${TEST_SCALAR_VALUE}\n", "head: |\n  # expanded\n"},
		{"folded", "head: >\n  # ${TEST_SCALAR_VALUE}\n", "head: >\n  # expanded\n"},
		{"anchored tagged", "head: &shared !!str |\n  # ${TEST_SCALAR_VALUE}\n", "head: &shared !!str |\n  # expanded\n"},
		{"explicit indentation", "head: |2-\n  # ${TEST_SCALAR_VALUE}\n", "head: |2-\n  # expanded\n"},
		{"reverse indicators", "head: >-2\n  # ${TEST_SCALAR_VALUE}\n", "head: >-2\n  # expanded\n"},
		{"sequence scalar", "items:\n- |\n  # ${TEST_SCALAR_VALUE}\n", "items:\n- |\n  # expanded\n"},
		{"sequence mapping", "- head: |\n    # ${TEST_SCALAR_VALUE}\n  sibling: value # ${MISSING_SCALAR_COMMENT}\n", "- head: |\n    # expanded\n  sibling: value # ${MISSING_SCALAR_COMMENT}\n"},
		{"nested sequence", "- - head: |\n      # ${TEST_SCALAR_VALUE}\n    sibling: value # ${MISSING_SCALAR_COMMENT}\n", "- - head: |\n      # expanded\n    sibling: value # ${MISSING_SCALAR_COMMENT}\n"},
		{"inferred indentation", "head: |\n    # ${TEST_SCALAR_VALUE}\n  # ${MISSING_SCALAR_COMMENT}\nnext: value\n", "head: |\n    # expanded\n  # ${MISSING_SCALAR_COMMENT}\nnext: value\n"},
		{"blank line", "head: |\n\n  # ${TEST_SCALAR_VALUE}\nnext: value # ${MISSING_SCALAR_COMMENT}\n", "head: |\n\n  # expanded\nnext: value # ${MISSING_SCALAR_COMMENT}\n"},
		{"block header comment", "head: | # ${MISSING_SCALAR_COMMENT}\n  # ${TEST_SCALAR_VALUE}\n", "head: | # ${MISSING_SCALAR_COMMENT}\n  # expanded\n"},
		{"double quoted multiline", "head: \"first\n  # ${TEST_SCALAR_VALUE}\n  last\" # ${MISSING_SCALAR_COMMENT}\n", "head: \"first\n  # expanded\n  last\" # ${MISSING_SCALAR_COMMENT}\n"},
		{"single quoted multiline", "head: 'first\n  # ${TEST_SCALAR_VALUE}\n  last' # ${MISSING_SCALAR_COMMENT}\n", "head: 'first\n  # expanded\n  last' # ${MISSING_SCALAR_COMMENT}\n"},
		{"escaped double quote", "head: \"say \\\" # ${TEST_SCALAR_VALUE}\" # ${MISSING_SCALAR_COMMENT}\n", "head: \"say \\\" # expanded\" # ${MISSING_SCALAR_COMMENT}\n"},
		{"doubled single quote", "head: 'say '' # ${TEST_SCALAR_VALUE}' # ${MISSING_SCALAR_COMMENT}\n", "head: 'say '' # expanded' # ${MISSING_SCALAR_COMMENT}\n"},
		{"plain apostrophe", "head: don't expand # ${MISSING_SCALAR_COMMENT}\nnext: ${TEST_SCALAR_VALUE}\n", "head: don't expand # ${MISSING_SCALAR_COMMENT}\nnext: expanded\n"},
		{"plain embedded quote", "head: say \"hello # ${MISSING_SCALAR_COMMENT}\nnext: ${TEST_SCALAR_VALUE}\n", "head: say \"hello # ${MISSING_SCALAR_COMMENT}\nnext: expanded\n"},
		{"flow quoted scalars", "head: {\"key\":\"# ${TEST_SCALAR_VALUE}\"} # ${MISSING_SCALAR_COMMENT}\n", "head: {\"key\":\"# expanded\"} # ${MISSING_SCALAR_COMMENT}\n"},
		{"escaped variable in block", "head: |\n  # \\${TEST_SCALAR_VALUE}\n", "head: |\n  # ${TEST_SCALAR_VALUE}\n"},
		{"no final newline", "head: |\n  # ${TEST_SCALAR_VALUE}", "head: |\n  # expanded"},
		{"CRLF block", "head: |\r\n  # ${TEST_SCALAR_VALUE}\r\nnext: value # ${MISSING_SCALAR_COMMENT}\r\n", "head: |\r\n  # expanded\r\nnext: value # ${MISSING_SCALAR_COMMENT}\r\n"},
		{"sequence explicit indentation", "- head: |2\n    # ${TEST_SCALAR_VALUE}\n  sibling: value # ${MISSING_SCALAR_COMMENT}\n", "- head: |2\n    # expanded\n  sibling: value # ${MISSING_SCALAR_COMMENT}\n"},
		{"sequence scalar explicit indentation", "- |2\n  # ${TEST_SCALAR_VALUE}\n", "- |2\n  # expanded\n"},
		{"comment after folded block", "head: >\n  value ${TEST_SCALAR_VALUE}\n# ${MISSING_SCALAR_COMMENT}\nnext: value\n", "head: >\n  value expanded\n# ${MISSING_SCALAR_COMMENT}\nnext: value\n"},
		{"plain comma quote", "head: say, \"hello # ${MISSING_SCALAR_COMMENT}\nnext: ${TEST_SCALAR_VALUE}\n", "head: say, \"hello # ${MISSING_SCALAR_COMMENT}\nnext: expanded\n"},
		{"flow sequence", "head: [\"# ${TEST_SCALAR_VALUE}\", '# ${TEST_SCALAR_VALUE}'] # ${MISSING_SCALAR_COMMENT}\n", "head: [\"# expanded\", '# expanded'] # ${MISSING_SCALAR_COMMENT}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseConfigVariables([]byte(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("got %q; want %q", got, tc.want)
			}
			// Except for the deliberately escaped variable, the result must
			// remain valid YAML with the same scalar/comment boundaries.
			var decoded any
			if err := yaml.Unmarshal(got, &decoded); err != nil {
				t.Fatalf("expanded YAML: %v", err)
			}
		})
	}
}

func TestParseConfigVariablesScalarSourceDiagnostic(t *testing.T) {
	t.Setenv("MISSING_SCALAR_CONTENT", "")
	if err := os.Unsetenv("MISSING_SCALAR_CONTENT"); err != nil {
		t.Fatal(err)
	}
	for _, header := range []string{"head: |", "head: &shared >-", "head: \"first"} {
		input := header + "\n  # ${MISSING_SCALAR_CONTENT}\n"
		parsed := &parsedYAMLConfig{Sources: []configSourceLocation{{File: "included.yml", Line: 20}, {File: "included.yml", Line: 21}}}
		_, err := parseConfigVariablesWithSources([]byte(input), parsed)
		if err == nil || !strings.Contains(err.Error(), "included.yml:21:") || !strings.Contains(err.Error(), "MISSING_SCALAR_CONTENT") {
			t.Fatalf("header %q: missing scalar source diagnostic: %v", header, err)
		}
	}
}

func TestGuestOnlyAuthenticationSecretValidation(t *testing.T) {
	validSecret, err := makeAuthSecretKey(AUTH_SECRET_KEY_LENGTH)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		secret    string
		wantError string
	}{
		{"valid", validSecret, ""},
		{"malformed", "not-valid-base64!!!", "decoding secret-key"},
		{"wrong-length", "c2hvcnQ=", "secret-key must be exactly"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "glance.yml")
			writeConfigTestFile(t, path, "auth:\n  secret-key: "+tc.secret+`
  guest:
    enabled: true
    dashboards:
      Default: [home]
pages:
  - name: Home
    columns:
      - size: full
dashboards:
  Default: [home]
`)
			parsed, err := parseYAMLIncludesWithSources(path)
			if err != nil {
				t.Fatal(err)
			}

			cfg, err := newConfigFromParsedYAML(parsed)
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				if issues := configValidationIssues(cfg); len(issues) != 0 {
					t.Fatalf("unexpected validation issues: %v", issues)
				}
				return
			}

			if err == nil {
				t.Fatal("guest-only invalid secret accepted")
			}

			var diagnostic *configDiagnostic
			if !errors.As(err, &diagnostic) {
				t.Fatalf("expected source-aware diagnostic, got %v", err)
			}
			if diagnostic.File != path || diagnostic.Line != 2 {
				t.Fatalf("unexpected diagnostic location: %s:%d", diagnostic.File, diagnostic.Line)
			}
			if !strings.Contains(diagnostic.Message, tc.wantError) {
				t.Fatalf("unexpected diagnostic: %v", diagnostic)
			}
		})
	}
}
