package glance

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseNotesDraftUsesAnnouncementRenderer(t *testing.T) {
	file := filepath.Join(t.TempDir(), "release notes.md")
	for _, tt := range []struct {
		source string
		valid  bool
	}{
		{"## Improvements\n\n- **Éditeur** and ![an image](https://example.invalid/p.png)", true},
		{"<!-- no visible content -->", false},
		{"\xff", false},
		{strings.Repeat("x", 125001), false},
	} {
		if err := os.WriteFile(file, []byte(tt.source), 0o600); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		err := printReleaseNotesDraft(file, &output)
		if !tt.valid {
			if err == nil || output.Len() != 0 {
				t.Fatal("invalid draft reached preview output")
			}
			continue
		}
		rendered, renderErr := renderReleaseNotesMarkdown([]byte(tt.source))
		if err != nil || renderErr != nil || !strings.Contains(output.String(), releaseNotesPreviewText(string(rendered))) ||
			strings.Contains(output.String(), "example.invalid") {
			t.Fatalf("unexpected draft preview: %v %v %q", err, renderErr, output.String())
		}
	}
}

func TestReleaseNotesDraftAndRuntimeSizeParity(t *testing.T) {
	file := filepath.Join(t.TempDir(), "reviewed.md")
	// HTML escapes each ampersand to five bytes, plus the paragraph wrapper.
	boundary := strings.Repeat("&", (forkReleaseNotesLimit-8)/5) +
		strings.Repeat("x", (forkReleaseNotesLimit-8)%5)
	for _, tc := range []struct {
		name, source string
		htmlBytes    int
		accepted     bool
	}{
		{"below rendered limit", boundary[:len(boundary)-1], forkReleaseNotesLimit - 1, true},
		{"at rendered limit", boundary, forkReleaseNotesLimit, true},
		{"above rendered limit", boundary + "x", forkReleaseNotesLimit + 1, false},
		{"at publisher source limit", "Visible\n\n<!--" + strings.Repeat("x", 125000-len("Visible\n\n<!---->")) + "-->", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			rendered, err := renderReleaseNotesMarkdown([]byte(tc.source))
			if err != nil || (tc.htmlBytes != 0 && len(rendered) != tc.htmlBytes) {
				t.Fatalf("fixture renders to %d bytes, want %d: %v", len(rendered), tc.htmlBytes, err)
			}
			body, err := json.Marshal(tc.source)
			if err != nil {
				t.Fatal(err)
			}
			const tag = "v0.8.8-samcro1967.r004"
			metadata, err := prepareInstalledForkReleaseMetadata(installedForkReleaseResponse{
				TagName: tag, PublishedAt: "2026-12-03T12:00:00Z", Body: body,
			}, tag, true)
			if err != nil || (metadata.NotesHTML != "") != tc.accepted || metadata.PublishedAt.IsZero() {
				t.Fatalf("runtime acceptance=%t timestamp=%v err=%v", metadata.NotesHTML != "", metadata.PublishedAt, err)
			}
			var output bytes.Buffer
			err = printReleaseNotesDraft(file, &output)
			if (err == nil) != tc.accepted || (output.Len() != 0) != tc.accepted {
				t.Fatalf("preview acceptance=%t output=%t err=%v", err == nil, output.Len() != 0, err)
			}
			original, err := os.ReadFile(file)
			if err != nil || string(original) != tc.source {
				t.Fatal("preview changed approved Markdown")
			}
		})
	}
}

func TestReleaseNotesPreviewActualRelease(t *testing.T) {
	const tag = "v0.8.8-samcro1967.r003"
	source, err := os.ReadFile("../../testdata/release-notes/" + tag + ".md")
	if err != nil {
		t.Fatal(err)
	}
	want := "## Changelog\n" +
		"* Update Go dependencies and address security advisories\n" +
		"* Add optional tag monitoring to Releases widget\n" +
		"* build: add parked commits summary target\n" +
		"* docs: warn about unavailable Reddit integrations\n" +
		"* docs: attribute upstream RSS HTML comment fix\n"
	if got := string(normalizeReleaseNotes(source)); got != want {
		t.Fatalf("normalized notes = %q, want %q", got, want)
	}
	body, err := json.Marshal(string(source))
	if err != nil {
		t.Fatal(err)
	}
	response := installedForkReleaseResponse{TagName: tag, PublishedAt: "2026-11-22T17:49:55Z", Body: body}
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := prepareInstalledForkReleaseMetadata(response, tag, true)
	if err != nil {
		t.Fatal(err)
	}
	rendered := string(metadata.NotesHTML)
	if strings.Count(rendered, "<li>") != 5 || strings.Contains(rendered, "Merge pull request") || generatedReleaseCommit.MatchString(rendered) {
		t.Fatalf("unexpected rendered notes: %s", rendered)
	}
	var output bytes.Buffer
	if err := printReleaseNotesPreview(bytes.NewReader(data), &output); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{tag, "November 22, 2026", releaseNotesPreviewText(rendered), "https://github.com/samcro1967/glance/releases/tag/" + tag} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("preview missing %q: %s", expected, output.String())
		}
	}
	if strings.Contains(output.String(), "5caa441") || strings.Contains(output.String(), "Merge pull request") {
		t.Fatal("preview contains internal changelog noise")
	}
	t.Log(output.String())
}

func TestReleaseNotesNormalizationPreservesAuthoredContent(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, source := range []string{
		"## Changelog\n* Merge configuration files safely\n",
		"## Changelog\n* " + sha + " Fix a bug\n\n## Upgrade instructions\nRead the guide.",
		"    ## Changelog\n    * " + sha + " Example code\n",
		"# Release\n```\n## Changelog\n* " + sha + " Example code\n```",
		"## Changelog\n* abc123 Fix a bug\n",
	} {
		if got := string(normalizeReleaseNotes([]byte(source))); got != source {
			t.Errorf("authored notes changed: %q -> %q", source, got)
		}
	}
	source := "## Changelog\r\n* " + sha + " Merge user preferences\r\n* " + sha + " Merge pull request #12 from another-owner/dev\r\n"
	want := "## Changelog\n* Merge user preferences\n* Merge pull request #12 from another-owner/dev\n"
	if got := string(normalizeReleaseNotes([]byte(source))); got != want {
		t.Fatalf("substantive merge subjects changed: %q", got)
	}
}

func TestReleaseNotesUnavailableContent(t *testing.T) {
	for _, source := range []string{"", "   ", "<!-- hidden -->", "<script>alert(1)</script>", "![](https://example.invalid/image.png)", "## Changelog\n* " + strings.Repeat("a", 40) + " Merge pull request #1 from samcro1967/dev\n"} {
		rendered, err := renderReleaseNotesMarkdown([]byte(source))
		if err != nil || rendered != "" {
			t.Errorf("unusable notes %q rendered as %q, err=%v", source, rendered, err)
		}
	}
}

func TestReleaseNotesPreviewRejectsInvalidMetadata(t *testing.T) {
	for _, source := range []string{
		`{"tag_name":"dev","published_at":"2026-11-22T17:49:55Z","body":"Notes"}`,
		`{"tag_name":"v0.8.8-samcro1967.r003","published_at":"invalid","body":"Notes"}`,
		`{"tag_name":"v0.8.8-samcro1967.r003","published_at":"2026-11-22T17:49:55Z","draft":true,"body":"Notes"}`,
		`{"tag_name":"v0.8.8-samcro1967.r003","published_at":"2026-11-22T17:49:55Z","prerelease":true,"body":"Notes"}`,
		`{`,
	} {
		var output bytes.Buffer
		if err := printReleaseNotesPreview(strings.NewReader(source), &output); err == nil || output.Len() != 0 {
			t.Errorf("invalid release accepted: %q", source)
		}
	}
	if got := releaseNotesPreviewText("<p>Hello &#27;[31m world</p>"); strings.ContainsRune(got, 27) {
		t.Fatalf("terminal escape retained: %q", got)
	}
}
