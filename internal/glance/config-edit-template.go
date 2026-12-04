package glance

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"
	"unicode/utf8"

	"golang.org/x/net/html"
	"gopkg.in/yaml.v3"
)

const (
	configEditTemplate      = "write-template"
	configEditTemplateLimit = 8192
)

var (
	errConfigEditTemplate      = errors.New("template does not meet the restricted authoring policy")
	configEditTemplateJSONPath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*){0,5}$`)
)

type configEditTemplateValue string

// Restrict authored content to inert markup and the explicitly granted
// scalar JSON projections. Operator-authored templates use the full runtime.
func validConfigEditTemplate(value string, customAPI bool, fields []string) bool {
	if len(value) == 0 || len(value) > configEditTemplateLimit || !utf8.ValidString(value) ||
		strings.TrimSpace(value) == "" || strings.Contains(value, "${") ||
		strings.ContainsAny(value, "\x00\r\u0085\u2028\u2029") {
		return false
	}
	markup := value
	if customAPI {
		tmpl, err := template.New("restricted").Parse(value)
		if err != nil || len(tmpl.Templates()) != 1 || tmpl.Tree == nil || tmpl.Root == nil {
			return false
		}
		var rendered strings.Builder
		for _, node := range tmpl.Root.Nodes {
			switch node := node.(type) {
			case *parse.TextNode:
				rendered.Write(node.Text)
			case *parse.ActionNode:
				if !validConfigEditTemplateAction(node, fields) {
					return false
				}
				rendered.WriteString("glanceFixtureValue")
			default:
				return false
			}
		}
		markup = rendered.String()
	}
	return validConfigEditMarkup(markup)
}

func validConfigEditTemplateAction(node *parse.ActionNode, fields []string) bool {
	if node.Pipe == nil || len(node.Pipe.Decl) != 0 || len(node.Pipe.Cmds) != 1 {
		return false
	}
	args := node.Pipe.Cmds[0].Args
	if len(args) != 2 {
		return false
	}
	method, methodOK := args[0].(*parse.FieldNode)
	path, pathOK := args[1].(*parse.StringNode)
	return methodOK && len(method.Ident) == 1 && method.Ident[0] == "EditorValue" &&
		pathOK && configEditTemplateJSONPath.MatchString(path.Text) && slices.Contains(fields, path.Text)
}

func validConfigEditMarkup(markup string) bool {
	tokens := html.NewTokenizer(strings.NewReader(markup))
	var stack []string
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return tokens.Err() == io.EOF && len(tokens.Raw()) == 0 && len(stack) == 0
		case html.TextToken:
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			if len(token.Attr) != 0 {
				return false
			}
			switch token.Data {
			case "br", "hr":
				if token.Type == html.EndTagToken {
					return false
				}
			case "p", "div", "span", "strong", "em", "b", "i", "small", "s", "code", "pre", "ul", "ol", "li", "h2", "h3", "h4", "blockquote":
				switch token.Type {
				case html.StartTagToken:
					stack = append(stack, token.Data)
				case html.EndTagToken:
					if len(stack) == 0 || stack[len(stack)-1] != token.Data {
						return false
					}
					stack = stack[:len(stack)-1]
				default:
					return false
				}
			default:
				return false
			}
		default:
			return false
		}
	}
}

type configEditTemplatePlan struct {
	token    configEditToken
	owner    *yaml.Node
	node     *yaml.Node
	field    string
	indent   string
	ending   string
	block    bool
	included bool
	custom   bool
	fields   []string
}

func describeConfigEditTemplate(document *configEditDocument, baseline *config, tree *yaml.Node, selector configEditSelector) (configEditTemplatePlan, error) {
	if !baseline.Server.ConfigInspector.Editor.RestrictedTemplates || len(selector.parts) != 1 {
		return configEditTemplatePlan{}, errConfigEditTemplate
	}
	path, item, _ := selector.widgetLocation(baseline)
	if item == nil {
		return configEditTemplatePlan{}, errConfigEditSource
	}
	path = configEditWidgetSourcePath(item, tree, path)
	if len(path) == 0 {
		return configEditTemplatePlan{}, errConfigEditSource
	}
	owner, expanded := configEditOwner(document.root, path), configEditOwner(tree, path)
	if !directConfigEditorMapping(owner) || !directConfigEditorMapping(expanded) ||
		owner.Style != 0 || expanded.Style != 0 {
		return configEditTemplatePlan{}, errConfigEditSource
	}
	plan := configEditTemplatePlan{owner: expanded, field: selector.parts[0].key}
	switch w := item.(type) {
	case *htmlWidget:
		if plan.field != "source" {
			return configEditTemplatePlan{}, errConfigEditTemplate
		}
	case *customAPIWidget:
		if w.statusBarCompactMode || plan.field != "template" && plan.field != "expanded-template" {
			return configEditTemplatePlan{}, errConfigEditTemplate
		}
		plan.custom = true
		// Only a literal declaration on the selected widget grants access
		// to response data. Options, headers and subrequests stay private.
		_, declared := configEditMappingValue(owner, "editor-template-json-fields")
		if declared != nil {
			if declared.Kind != yaml.SequenceNode || declared.Anchor != "" || len(declared.Content) > 32 {
				return configEditTemplatePlan{}, errConfigEditTemplate
			}
			for _, field := range declared.Content {
				if field.Kind != yaml.ScalarNode || field.ShortTag() != "!!str" ||
					field.Anchor != "" || field.Style&yaml.TaggedStyle != 0 || !configEditTemplateJSONPath.MatchString(field.Value) {
					return configEditTemplatePlan{}, errConfigEditTemplate
				}
				plan.fields = append(plan.fields, field.Value)
			}
		}
	default:
		return configEditTemplatePlan{}, errConfigEditTemplate
	}
	key, raw := configEditMappingValue(owner, plan.field)
	_, plan.node = configEditMappingValue(expanded, plan.field)
	if raw == nil && plan.node == nil {
		var ok bool
		plan.token, plan.indent, plan.ending, ok = document.mappingInsert(owner, expanded)
		if !ok {
			plan.token, plan.indent, plan.ending, ok = document.mappingInsertBefore(owner, expanded)
		}
		if ok {
			return plan, nil
		}
		return configEditTemplatePlan{}, errConfigEditSource
	}
	if raw == nil || !sameInspectorYAMLNode(raw, plan.node) || raw.Kind != yaml.ScalarNode || raw.ShortTag() != "!!str" {
		return configEditTemplatePlan{}, errConfigEditSource
	}
	if token, err := document.explicitScalar(owner, plan.field); err == nil {
		plan.token = token
		return plan, nil
	}
	token, ok := document.templateIncludeSpan(raw)
	if !ok || raw.Style != yaml.LiteralStyle {
		return configEditTemplatePlan{}, errConfigEditSource
	}
	header, err := document.token(key)
	if err != nil || !document.singlyOwned(token.occurrence) {
		return configEditTemplatePlan{}, errConfigEditSource
	}
	source := document.parsed.inspector.editFiles[token.occurrence]
	body := source.contents[token.start:token.end]
	plan.included = header.occurrence != token.occurrence
	if plan.included {
		include := document.parsed.inspector.occurrences[token.occurrence-1]
		if include.Parent != header.occurrence || token.start != 0 ||
			len(bytes.TrimSpace(source.contents[token.end:])) != 0 {
			return configEditTemplatePlan{}, errConfigEditSource
		}
	}
	var first []byte
	for _, line := range bytes.Split(body, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) != 0 {
			first = line
			break
		}
	}
	if len(first) == 0 {
		return configEditTemplatePlan{}, errConfigEditSource
	}
	plan.token, plan.block = token, true
	plan.indent = string(first[:len(first)-len(bytes.TrimLeft(first, " "))])
	plan.ending = "\n"
	if bytes.HasSuffix(body, []byte("\r\n")) {
		plan.ending = "\r\n"
	}
	return plan, nil
}

func (plan configEditTemplatePlan) canCreateInclude() bool {
	return plan.node == nil || plan.block && !plan.included
}

func buildConfigEditTemplateCandidate(document *configEditDocument, inputs *frozenConfigEditInputs, baseline *compiledConfigEdit, before *yaml.Node, operation configEditOperation) (*configEditCandidate, error) {
	if operation.selector.dashboardCount(baseline.config) > 1 && !operation.selector.allowShared {
		return nil, errConfigEditOperations
	}
	plan, err := describeConfigEditTemplate(document, baseline.config, before, operation.selector)
	if err != nil {
		return nil, err
	}
	filename, rawValue, err := configEditCreationIncludeValue(operation.value)
	if err != nil || filename != "" && !plan.canCreateInclude() {
		return nil, errConfigEditSource
	}
	value, ok := rawValue.(string)
	value = strings.TrimRight(value, "\n")
	if !ok || !validConfigEditTemplate(value, plan.custom, plan.fields) {
		return nil, errConfigEditTemplate
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, errConfigEditTemplate
	}
	post := string(encoded)
	mappings := make(configEditMappingChanges)
	edited := make(map[*yaml.Node]any)
	if plan.node == nil {
		mappings.add(plan.owner, plan.field, configEditTemplateValue(value))
		post = plan.indent + plan.field + ": " + post + plan.ending
	} else {
		edited[plan.node] = configEditTemplateValue(value)
	}
	if plan.block {
		lines := strings.Split(value, "\n")
		for i := range lines {
			lines[i] = plan.indent + lines[i]
		}
		post = strings.Join(lines, plan.ending) + plan.ending
	}
	var creation *configEditChange
	if filename != "" {
		var body strings.Builder
		for _, line := range strings.SplitAfter(post, "\n") {
			body.WriteString(strings.TrimPrefix(line, plan.indent))
		}
		source := document.parsed.inspector.editFiles[plan.token.occurrence]
		creation, err = configEditCreateIncludeFile(inputs, baseline.config, source.path, filename, []byte(body.String()))
		if err != nil {
			return nil, err
		}
		post = plan.indent + "$include: " + filename + plan.ending
	}
	changes, err := document.spliceChanges([]configEditSplice{{plan.token, post, true}})
	if err != nil {
		return nil, err
	}
	digest := configEditSemanticDigest(before)
	if len(changes) == 0 {
		return &configEditCandidate{inputs: inputs, baseline: digest}, nil
	}
	if creation != nil {
		changes = append([]configEditChange{*creation}, changes...)
	}
	compiled, err := inputs.compileSourceGraph(changes, true, creation != nil)
	if err != nil {
		return nil, err
	}
	tree, err := configEditSyntaxTree(compiled.expanded.Contents)
	if err != nil || !sameConfigEditSyntax(before, tree, edited, mappings) {
		return nil, errConfigEditTemplate
	}
	candidate := newConfigEditCandidate(inputs, compiled, changes, digest)
	candidate.graphEdit = creation != nil
	return candidate, nil
}
