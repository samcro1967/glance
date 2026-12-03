package glance

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"

	"github.com/yuin/goldmark"
	goldmarkextension "github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	goldmarkhtml "github.com/yuin/goldmark/renderer/html"
)

// newMarkdownRenderer returns the shared Markdown renderer used by Glance.
//
// GitHub-Flavored Markdown is enabled so all consumers use the same Markdown
// dialect. Goldmark's default safe rendering behavior is intentionally kept:
// raw HTML is not rendered and dangerous link destinations are not emitted.
func newMarkdownRenderer() goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(goldmarkextension.GFM),
	)
}

// newDocumentationMarkdownRenderer keeps the shared Markdown dialect and
// safety defaults while adding stable heading IDs for documentation anchors.
func newDocumentationMarkdownRenderer() goldmark.Markdown {
	return goldmark.New(
		goldmark.WithExtensions(goldmarkextension.GFM),
		goldmark.WithParserOptions(parser.WithAutoHeadingID()),
	)
}

// newTrustedDocumentationMarkdownRenderer renders trusted documentation that

// is compiled into the Glance binary. Raw HTML is allowed here because this

// renderer is used only for the compile-time embedded repository README.

func newTrustedDocumentationMarkdownRenderer() goldmark.Markdown {

	return goldmark.New(

		goldmark.WithExtensions(goldmarkextension.GFM),

		goldmark.WithParserOptions(parser.WithAutoHeadingID()),

		goldmark.WithRendererOptions(goldmarkhtml.WithUnsafe()),
	)

}

// renderMarkdown converts Markdown source into HTML using the supplied
// renderer.
//
// The returned value is template.HTML because Goldmark, rather than Go's
// template package, owns Markdown-to-HTML escaping and safety decisions.
// Conversion failures are returned to the caller so each consumer can apply
// its own lifecycle and error-handling policy.
func renderMarkdown(markdown goldmark.Markdown, source []byte) (template.HTML, error) {
	var output bytes.Buffer

	if err := markdown.Convert(source, &output); err != nil {
		return "", fmt.Errorf("rendering markdown: %w", err)
	}

	return template.HTML(output.String()), nil
}

// GoReleaser's generated changelog is a heading followed by full-SHA
// commit subjects. Only normalize the complete recognized format; arbitrary
// Markdown (including manually written lists and code blocks) is untouched.
var generatedReleaseCommit = regexp.MustCompile(`^\* [0-9a-f]{40} (\S.*)$`)
var generatedReleaseMerge = regexp.MustCompile(`^Merge pull request #[0-9]+ from samcro1967/(dev|main|ship/[0-9a-f]+)$`)

func normalizeReleaseNotes(source []byte) []byte {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(source), "\r\n", "\n"), " \t\n"), "\n")
	if len(lines) < 2 || lines[0] != "## Changelog" {
		return source
	}
	var subjects []string
	for _, line := range lines[1:] {
		match := generatedReleaseCommit.FindStringSubmatch(line)
		if match == nil {
			return source
		}
		if !generatedReleaseMerge.MatchString(match[1]) {
			subjects = append(subjects, "* "+match[1])
		}
	}
	if len(subjects) == 0 {
		return nil
	}
	return []byte("## Changelog\n" + strings.Join(subjects, "\n") + "\n")
}

// Release announcements use the shared safe Markdown dialect, but must not
// automatically load remote resources embedded in release descriptions.
func renderReleaseNotesMarkdown(source []byte) (template.HTML, error) {
	rendered, err := renderMarkdown(newMarkdownRenderer(), normalizeReleaseNotes(source))
	if err != nil {
		return "", err
	}

	tokenizer := html.NewTokenizer(strings.NewReader(string(rendered)))
	var output bytes.Buffer
	visible := false

	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			if err := tokenizer.Err(); err != io.EOF {
				return "", fmt.Errorf("filtering release notes: %w", err)
			}
			if !visible {
				return "", nil
			}
			return template.HTML(output.String()), nil

		case html.StartTagToken, html.SelfClosingTagToken:
			raw := append([]byte(nil), tokenizer.Raw()...)
			token := tokenizer.Token()
			if token.Data == "img" {
				for _, attribute := range token.Attr {
					if attribute.Key == "alt" {
						output.WriteString(template.HTMLEscapeString(attribute.Val))
						visible = visible || strings.TrimSpace(attribute.Val) != ""
						break
					}
				}
				continue
			}
			output.Write(raw)

		case html.TextToken:
			raw := append([]byte(nil), tokenizer.Raw()...)
			visible = visible || strings.TrimSpace(string(tokenizer.Text())) != ""
			output.Write(raw)
		default:
			output.Write(tokenizer.Raw())
		}
	}
}
