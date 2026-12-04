package glance

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

func printReleaseNotesDraft(path string, output io.Writer) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("release notes must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	const maxReleaseBodyBytes = 125_000 // GoReleaser's GitHub publisher limit.
	source, err := io.ReadAll(io.LimitReader(file, maxReleaseBodyBytes+1))
	if err != nil {
		return err
	}
	if len(source) > maxReleaseBodyBytes || !utf8.Valid(source) {
		return fmt.Errorf("release notes must be valid UTF-8 and at most %d bytes", maxReleaseBodyBytes)
	}
	rendered, err := acceptedReleaseNotesHTML(source)
	if err != nil {
		return err
	}
	text := releaseNotesPreviewText(string(rendered))
	if text == "" {
		return fmt.Errorf("release notes must have visible announcement text and render within %d bytes", forkReleaseNotesLimit)
	}
	_, err = fmt.Fprintf(output, "What's new (draft)\n\n%s\n", text)
	return err
}

// Print only text from the actual rendered HTML, never raw terminal escapes.
func releaseNotesPreviewText(rendered string) string {
	tokens := html.NewTokenizer(strings.NewReader(rendered))
	var output strings.Builder
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return strings.TrimSpace(output.String())
		case html.TextToken:
			output.WriteString(strings.Map(func(r rune) rune {
				if unicode.IsControl(r) && r != '\n' && r != '\t' {
					return -1
				}
				return r
			}, string(tokens.Text())))
		case html.StartTagToken:
			if tokens.Token().Data == "li" {
				output.WriteString("- ")
			}
		case html.EndTagToken:
			switch tokens.Token().Data {
			case "h1", "h2", "h3", "h4", "h5", "h6", "p", "pre", "tr":
				output.WriteString("\n")
			}
		}
	}
}

func printReleaseNotesPreview(input io.Reader, output io.Writer) error {
	var response installedForkReleaseResponse
	if err := decodeDefaultHTTPJSON(input, &response); err != nil {
		return fmt.Errorf("reading release preview: %w", err)
	}
	metadata, err := prepareInstalledForkReleaseMetadata(response, response.TagName, true)
	if err != nil {
		return err
	}
	text := releaseNotesPreviewText(string(metadata.NotesHTML))
	if text == "" {
		text = "Release notes for the installed version are currently unavailable."
	}
	_, err = fmt.Fprintf(output, "What's new\n%s\nReleased %s\n\n%s\n\nFull release: https://github.com/%s/releases/tag/%s\n", response.TagName, metadata.PublishedAt.Format("January 2, 2006"), text, forkReleaseRepository, response.TagName)
	return err
}
