package glance

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	configInspectorMaxSourceBytes = 4 << 20
	configInspectorMaxYAMLBytes   = 8 << 20
	configInspectorMaxJSONBytes   = 4 << 20
	configInspectorMaxLines       = 256 << 10
	configInspectorMaxOccurrences = 256
	configInspectorMaxNodes       = 1600
	configInspectorMaxDepth       = 24
	configInspectorMaxDiagnostics = 64
	configInspectorMaxSyntaxNodes = 65536
	configInspectorMaxSyntaxDepth = 96
	configInspectorMaxMemberships = 3200
)

// Keep the comment-only optimization on a smaller budget: above this size
// reloading is preferable to parsing both full documents an extra time.
const configInspectorMaxCommentCompareBytes = 4 << 20

// Keep the capture and provenance indexes wide enough if the budgets change.
const (
	_ uint16 = configInspectorMaxOccurrences
	_ uint32 = configInspectorMaxLines
)

// Compare only changes provably outside scalar contents. Preserve all other
// bytes, including inline comments and blank lines in block scalars.
func inspectorOnlyStandaloneCommentsChanged(before, after []byte) bool {
	if len(before) > configInspectorMaxCommentCompareBytes || len(after) > configInspectorMaxCommentCompareBytes ||
		bytes.Contains(before, []byte("${")) || bytes.Contains(after, []byte("${")) {
		return false
	}
	withoutComments := func(contents []byte) []byte {
		var scanner yamlVariableScanState
		var out bytes.Buffer
		wroteLine := false
		for _, line := range bytes.Split(contents, []byte("\n")) {
			comment := scanner.commentStart(line)
			if comment >= 0 && len(bytes.TrimSpace(line[:comment])) == 0 {
				continue
			}
			if wroteLine {
				out.WriteByte('\n')
			}
			out.Write(line)
			wroteLine = true
		}
		return out.Bytes()
	}
	if !bytes.Equal(withoutComments(before), withoutComments(after)) {
		return false
	}
	var previous, candidate yaml.Node
	return yaml.Unmarshal(before, &previous) == nil && yaml.Unmarshal(after, &candidate) == nil &&
		sameInspectorYAMLNode(&previous, &candidate)
}

func sameInspectorYAMLNode(a, b *yaml.Node) bool {
	// Alias names and anchor declarations are compared in document order.
	// Following alias pointers is unnecessary and can revisit a subtree.
	return a.Kind == b.Kind && a.Style == b.Style && a.Tag == b.Tag &&
		a.Value == b.Value && a.Anchor == b.Anchor && slices.EqualFunc(a.Content, b.Content, sameInspectorYAMLNode)
}

type configInspectorSource struct {
	ID         int    `json:"id"`
	Name       string `json:"name,omitempty"`
	Definition int    `json:"definition,omitempty"`
	Parent     int    `json:"parent,omitempty"`
	Directive  int    `json:"directiveLine,omitempty"`
	Opaque     bool   `json:"opaque,omitempty"`
}

// The include loader fills this optional collector during its normal read.
// Absolute paths and the digest stay process-local. Only qualified
// relative names are copied into the file navigation projection.
type configInspectorSources struct {
	root        *os.File
	rootPath    string
	hash        hash.Hash
	failure     configInspectorFailure
	readBytes   int
	readCount   int
	files       map[string]int
	occurrences []configInspectorSource
	editFiles   map[int]configEditSource
}

// Use the canonical include walk even when a rooted proof is unavailable.
// Close the root before handing captured metadata to the runtime.
func readInspectorIncludes(path string) (*parsedYAMLConfig, error) {
	return readConfigIncludesCaptured(path, nil)
}

func readConfigIncludesCaptured(path string, editFiles map[int]configEditSource) (*parsedYAMLConfig, error) {
	return readConfigIncludesWithProvenance(path, nil, editFiles)
}

func readConfigIncludesWithProvenance(path string, includes map[string]struct{}, editFiles map[int]configEditSource) (*parsedYAMLConfig, error) {
	sources := &configInspectorSources{hash: sha256.New(), files: make(map[string]int), editFiles: editFiles}
	if absolute, err := filepath.Abs(path); err == nil && !inspectorHasParentTraversal(path) {
		sources.rootPath = filepath.Dir(absolute)
		sources.root = openInspectorRoot(sources.rootPath)
	}
	if sources.root != nil {
		defer func() {
			_ = sources.root.Close()
			sources.root = nil
		}()
	}
	return readConfigIncludes(path, includes, 0, sources, 0, 0)
}

func (s *configInspectorSources) read(path string, parent int) ([]byte, bool, os.FileInfo, error) {
	if s.editFiles != nil {
		// Editor capture needs complete rooted proof and a bounded read.
		// A source outside that profile is still available to ordinary loading.
		if s.root == nil || s.failure.Code != "" {
			return nil, false, nil, errConfigEditSource
		}
		edit, info := openConfigEditSource(s.root, path, nil)
		if edit == nil {
			return nil, false, nil, errConfigEditSource
		}
		defer func() { _ = edit.Close() }()
		remaining := configInspectorMaxSourceBytes - s.readBytes
		if info.Size() > int64(remaining) {
			return nil, false, nil, errConfigEditSource
		}
		contents, err := io.ReadAll(io.LimitReader(edit, int64(remaining)+1))
		if err != nil || len(contents) > remaining {
			return nil, false, nil, errConfigEditSource
		}
		return contents, true, info, nil
	}
	if s.root == nil || s.failure.Code != "" || (parent != 0 && s.occurrences[parent-1].Opaque) {
		contents, err := os.ReadFile(path)
		return contents, false, nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false, nil, err
	}
	defer func() { _ = file.Close() }()
	if rooted := inspectorRootedFile(s.root, path, file); rooted != nil {
		defer func() { _ = rooted.Close() }()
		contents, err := io.ReadAll(rooted)
		return contents, true, nil, err
	}
	contents, err := io.ReadAll(file)
	return contents, false, nil, err
}

func inspectorHasParentTraversal(path string) bool {
	return slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..")
}

// Select the descriptor that proves a no-symlink lookup and will supply the
// bytes. A replacement between the two opens must not change what Glance loads.
func inspectorRootedFile(root *os.File, path string, file *os.File) *os.File {
	if inspectorHasParentTraversal(path) {
		return nil
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	relative, err := filepath.Rel(root.Name(), absolute)
	if err != nil || !filepath.IsLocal(relative) {
		return nil
	}
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() {
		return nil
	}
	rooted := openInspectorSource(root, relative)
	if rooted == nil {
		return nil
	}
	if info, err := rooted.Stat(); err == nil && os.SameFile(actual, info) {
		return rooted
	}
	_ = rooted.Close()
	return nil
}

func (s *configInspectorSources) add(path string, contents []byte, parent, directive int, contained bool) int {
	s.readBytes += len(contents)
	s.readCount++
	if s.failure.Code != "" {
		return 0
	}
	if s.readCount > configInspectorMaxOccurrences {
		s.failure = configInspectorFailure{"source-occurrences", s.readCount, configInspectorMaxOccurrences}
		return 0
	}
	if s.readBytes > configInspectorMaxSourceBytes {
		s.failure = configInspectorFailure{"source-bytes", s.readBytes, configInspectorMaxSourceBytes}
		return 0
	}
	_, _ = fmt.Fprintf(s.hash, "%d:%s:%d:%d:%t:%d:", len(path), path, parent, directive, contained, len(contents))
	_, _ = s.hash.Write(contents)

	id := len(s.occurrences) + 1
	source := configInspectorSource{ID: id, Parent: parent, Directive: directive, Opaque: !contained}
	if contained {
		if s.files[path] == 0 {
			s.files[path] = len(s.files) + 1
		}
		source.Definition = s.files[path]
	}
	s.occurrences = append(s.occurrences, source)
	return id
}

func (s *configInspectorSources) projectedSources() []configInspectorSource {
	sources := slices.Clone(s.occurrences)
	if s.rootPath == "" {
		return sources
	}
	names := make(map[int]string)
	for path, definition := range s.files {
		relative, err := filepath.Rel(s.rootPath, path)
		if err == nil && filepath.IsLocal(relative) && len(relative) <= 160 &&
			!strings.ContainsAny(relative, "\\$") && !strings.ContainsFunc(relative, func(r rune) bool { return r < 32 || r == 127 }) {
			names[definition] = filepath.ToSlash(relative)
		}
	}
	for i := range sources {
		if !sources[i].Opaque {
			sources[i].Name = names[sources[i].Definition]
		}
	}
	return sources
}

type configInspectorLocation struct {
	Occurrence int `json:"occurrence"`
	Line       int `json:"line"`
}

type configInspectorState struct {
	digest, observedDigest string
	candidateRejected      bool
	RuntimeGeneration      string                             `json:"runtimeGeneration"`
	Revision               string                             `json:"revision,omitempty"`
	ObservedRevision       string                             `json:"observedRevision"`
	Rejected               bool                               `json:"rejected"`
	Unavailable            bool                               `json:"unavailable,omitempty"`
	Snapshot               json.RawMessage                    `json:"snapshot,omitempty"`
	Diagnostic             *configInspectorSnapshotDiagnostic `json:"snapshotDiagnostic,omitempty"`
	response               []byte
}

func (a *application) publishInspectorState(state configInspectorState) {
	response, err := json.Marshal(state)
	if err != nil {
		state.Snapshot, state.Revision, state.Unavailable = nil, "", true
		state.Diagnostic = &configInspectorSnapshotDiagnostic{Code: "serialization"}
		response, _ = json.Marshal(state) // Without the raw snapshot, all remaining fields are JSON-safe.
	}
	state.response = response
	a.configInspector.Store(&state)
}

func (a *application) acceptInspectorSource(parsed *parsedYAMLConfig, previous *configInspectorState) {
	if !a.Config.Server.ConfigInspector.Enabled {
		return
	}
	generation := rand.Text()
	if parsed.inspectorSourceOnly && previous != nil {
		generation = previous.RuntimeGeneration
	}
	if parsed.inspector == nil {
		a.publishInspectorState(configInspectorState{RuntimeGeneration: generation, ObservedRevision: rand.Text(), Unavailable: true,
			Diagnostic: &configInspectorSnapshotDiagnostic{Code: "source-unavailable"}})
		return
	}
	revision := rand.Text()
	digest := hex.EncodeToString(parsed.inspector.hash.Sum(nil))
	if parsed.inspectorSourceOnly && previous != nil && parsed.inspector.failure.Code == "" && previous.digest == digest {
		state := *previous
		state.ObservedRevision, state.observedDigest, state.Rejected = state.Revision, digest, false
		state.candidateRejected = false
		a.publishInspectorState(state)
		return
	}

	state := configInspectorState{RuntimeGeneration: generation, Revision: revision, ObservedRevision: revision, digest: digest, observedDigest: digest}
	diagnostic := configInspectorSnapshotDiagnostic{
		SourceBytes: parsed.inspector.readBytes, SourceOccurrences: parsed.inspector.readCount,
		ExpandedBytes: len(parsed.Contents), ExpandedLines: len(parsed.Sources), MappedLines: len(parsed.inspectorOccurrences),
	}
	start := time.Now()
	state.Snapshot = a.buildInspectorProjection(parsed, &diagnostic)
	diagnostic.BuildMicros = time.Since(start).Microseconds()
	state.Unavailable = state.Snapshot == nil
	if state.Unavailable {
		state.Revision = ""
		state.digest = ""
		state.Diagnostic = &diagnostic
	}
	a.publishInspectorState(state)
}

func (a *application) rejectInspectorSource(parsed *parsedYAMLConfig) {
	previous := a.configInspector.Load()
	if previous == nil {
		return
	}
	state := *previous
	if parsed != nil {
		state.candidateRejected = true
	}
	if parsed != nil && parsed.inspector != nil && parsed.inspector.failure.Code == "" {
		state.observedDigest = hex.EncodeToString(parsed.inspector.hash.Sum(nil))
	} else {
		state.observedDigest = ""
	}
	if !state.Rejected || state.observedDigest == "" || state.observedDigest != previous.observedDigest {
		state.ObservedRevision = rand.Text()
	}
	state.Rejected = true
	a.publishInspectorState(state)
}

type configInspectorNode struct {
	Label            string                   `json:"label"`
	Kind             string                   `json:"kind"`
	Type             string                   `json:"type,omitempty"`
	Scope            string                   `json:"scope,omitempty"`
	SettingPrefix    string                   `json:"settingPrefix,omitempty"`
	TemplateIncludes []int                    `json:"templateIncludes,omitempty"`
	Source           *configInspectorLocation `json:"source,omitempty"`
	Reason           string                   `json:"reason,omitempty"`
	Fields           []configInspectorField   `json:"fields,omitempty"`
	Children         []*configInspectorNode   `json:"children,omitempty"`
}

type configInspectorDashboard struct {
	Label string `json:"label"`
	Pages []int  `json:"pages"`
}

type configInspectorProjection struct {
	Dashboards  []configInspectorDashboard `json:"dashboards"`
	Pages       []*configInspectorNode     `json:"pages"`
	Global      []*configInspectorNode     `json:"global"`
	Sources     []configInspectorSource    `json:"sources"`
	Schema      []configInspectorType      `json:"schema"`
	Diagnostics []string                   `json:"diagnostics,omitempty"`
}

type configInspectorBuilder struct {
	input          *parsedYAMLConfig
	scalarEnds     map[*yaml.Node]int
	scalarSpans    map[*yaml.Node]yaml.ScalarSpan
	occurrenceEnds []uint32
	defaults       *yaml.Node
	config         *config
	remaining      int
	failure        configInspectorFailure
}

type configInspectorFailure struct {
	Code     string `json:"code"`
	Observed int    `json:"observed,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

// Only fixed failure codes and aggregate measurements cross the HTTP boundary.
type configInspectorSnapshotDiagnostic struct {
	configInspectorFailure
	SourceBytes       int   `json:"sourceBytes"`
	SourceOccurrences int   `json:"sourceOccurrences"`
	ExpandedBytes     int   `json:"expandedBytes"`
	ExpandedLines     int   `json:"expandedLines"`
	MappedLines       int   `json:"mappedLines"`
	SyntaxNodes       int   `json:"syntaxNodes"`
	SyntaxDepth       int   `json:"syntaxDepth"`
	Pages             int   `json:"pages"`
	Dashboards        int   `json:"dashboards"`
	Memberships       int   `json:"memberships"`
	ProjectionEntries int   `json:"projectionEntries"`
	JSONBytes         int   `json:"jsonBytes"`
	BuildMicros       int64 `json:"buildMicros"`
}

func (a *application) buildInspectorProjection(input *parsedYAMLConfig, diagnostic *configInspectorSnapshotDiagnostic) json.RawMessage {
	fail := func(code string, observed, limit int) json.RawMessage {
		diagnostic.configInspectorFailure = configInspectorFailure{code, observed, limit}
		return nil
	}
	if input.inspector.failure.Code != "" {
		diagnostic.configInspectorFailure = input.inspector.failure
		return nil
	}
	if len(input.Contents) > configInspectorMaxYAMLBytes {
		return fail("expanded-bytes", len(input.Contents), configInspectorMaxYAMLBytes)
	}
	if len(input.Sources) > configInspectorMaxLines {
		return fail("expanded-lines", len(input.Sources), configInspectorMaxLines)
	}
	if len(input.Sources) != len(input.inspectorOccurrences) {
		return fail("source-map", 0, 0)
	}
	for _, occurrence := range input.inspectorOccurrences {
		if occurrence < 1 || int(occurrence) > len(input.inspector.occurrences) {
			return fail("source-map", 0, 0)
		}
	}
	// The unexpanded tree supplies literal fields and ownership. A variable
	// that supplies structure can make this view ambiguous. In that case the
	// projection stays opaque instead of falling back to expanded values.
	document := &yaml.Node{}
	var spans map[*yaml.Node]yaml.ScalarSpan
	var err error
	if a.Config.Server.ConfigInspector.Editor.Enabled {
		document, spans, err = yaml.ParseScalarSpans(input.Contents)
	} else {
		err = yaml.Unmarshal(input.Contents, document)
	}
	if err != nil || document == nil || len(document.Content) != 1 {
		return fail("yaml-syntax", 0, 0)
	}
	root := document.Content[0]
	scalarEnds := inspectorScalarEnds(root, len(input.Sources), diagnostic)
	if diagnostic.Code != "" {
		return nil
	}
	// Scanner line positions agree with the include map only for the mapped
	// line separators. Keep the existing conservative rule for other inputs.
	if !utf8.Valid(input.Contents) || bytes.ContainsAny(input.Contents, "\u0085\u2028\u2029") ||
		bytes.Count(input.Contents, []byte{'\r'}) != bytes.Count(input.Contents, []byte("\r\n")) {
		spans = nil
	}
	b := configInspectorBuilder{input: input, defaults: inspectorValue(root, "widget-defaults"),
		scalarEnds: scalarEnds, scalarSpans: spans, occurrenceEnds: inspectorOccurrenceEnds(input.inspectorOccurrences),
		config: &a.Config, remaining: configInspectorMaxNodes}
	view := configInspectorProjection{Sources: input.inspector.projectedSources(), Schema: configInspectorSchema()}
	pageNodes := inspectorValue(root, "pages")
	pageIDs := make(map[*page]int)
	diagnostic.Pages, diagnostic.Dashboards = len(a.Config.Pages), len(a.dashboards)
	if diagnostic.Pages > configInspectorMaxNodes {
		return fail("projection-pages", diagnostic.Pages, configInspectorMaxNodes)
	}
	if diagnostic.Dashboards > configInspectorMaxNodes {
		return fail("projection-dashboards", diagnostic.Dashboards, configInspectorMaxNodes)
	}
	for i := range a.Config.Pages {
		page := &a.Config.Pages[i]
		pageIDs[page] = i
		node := inspectorSequenceItem(pageNodes, len(a.Config.Pages), i)
		view.Pages = append(view.Pages, b.page(node, page, i))
	}
	if len(a.dashboards) == 0 {
		entry := configInspectorDashboard{Label: "Default"}
		for i := range view.Pages {
			entry.Pages = append(entry.Pages, i)
		}
		view.Dashboards = append(view.Dashboards, entry)
	}
	for i, dashboard := range a.dashboards {
		entry := configInspectorDashboard{Label: fmt.Sprintf("Dashboard %d", i+1)}
		if dashboard == a.defaultDashboard {
			entry.Label = "Default"
		} else if key, _ := inspectorKeyValue(inspectorValue(root, "dashboards"), dashboard.Name); b.safeScalar(key) {
			entry.Label = inspectorLabel(key, entry.Label)
		}
		for _, page := range dashboard.Pages {
			diagnostic.Memberships++
			if diagnostic.Memberships > configInspectorMaxMemberships {
				return fail("projection-memberships", diagnostic.Memberships, configInspectorMaxMemberships)
			}
			if id, ok := pageIDs[page]; ok {
				entry.Pages = append(entry.Pages, id)
			}
		}
		view.Dashboards = append(view.Dashboards, entry)
	}
	footer := inspectorValue(root, "footer-micro-widgets")
	presets := inspectorValue(inspectorValue(root, "theme"), "presets")
	presetSection := b.section("Theme presets", presets)
	if presets != nil && presets.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(presets.Content); i += 2 {
			key := presets.Content[i]
			if b.remaining == 0 {
				b.failure = configInspectorFailure{"projection-entries", configInspectorMaxNodes + 1, configInspectorMaxNodes}
				break
			}
			if !b.safeScalar(key) || !configEditorNamedKey(key.Value) {
				continue
			}
			b.remaining--
			child := b.section(key.Value, presets.Content[i+1])
			child.SettingPrefix = "theme.presets." + key.Value + "."
			presetSection.Children = append(presetSection.Children, child)
		}
	}
	view.Global = []*configInspectorNode{
		b.section("Global theme", inspectorValue(root, "theme")),
		presetSection,
		b.defaultSections(),
		b.widgetRegion("Footer left", inspectorValue(footer, "left"), a.Config.FooterMicroWidgets.Left.asWidgets(), "micro", 0),
		b.widgetRegion("Footer right", inspectorValue(footer, "right"), a.Config.FooterMicroWidgets.Right.asWidgets(), "micro", 0),
		b.section("Branding", inspectorValue(root, "branding")),
		b.section("Decorations", inspectorValue(root, "decorations")),
		b.section("Footer settings", footer),
	}
	view.Global[0].Scope = "theme"
	view.Global[1].Scope = "theme-presets"
	view.Global[2].Scope = "widget-defaults"
	view.Global[3].Scope = "footer-left"
	view.Global[4].Scope = "footer-right"
	view.Global[5].Scope = "branding"
	branding := view.Global[5]
	branding.Fields = b.configuredFields(inspectorValue(root, "branding"), map[string]string{"show-announcements": "boolean"})
	if len(branding.Fields) == 0 {
		value := strconv.FormatBool(a.Config.Branding.ShowAnnouncements)
		branding.Fields = append(branding.Fields, configInspectorField{
			Name: "show-announcements", State: "inherited", Value: &value, Origin: "Built-in default",
		})
	}
	view.Global[6].Scope = "decorations"
	view.Global[7].Scope = "footer-micro-widgets"
	server := inspectorValue(root, "server")
	serverInfo := b.section("Server", server)
	serverInfo.Fields = b.configuredFields(server, map[string]string{"proxied": "boolean"})
	serverInfo.Scope = "server-summary"
	view.Global = append(view.Global, serverInfo)
	view.Diagnostics = b.diagnostics()
	diagnostic.ProjectionEntries = configInspectorMaxNodes - b.remaining
	if b.failure.Code != "" {
		diagnostic.configInspectorFailure = b.failure
		return nil
	}
	data, err := json.Marshal(view)
	if err != nil {
		return fail("serialization", 0, 0)
	}
	diagnostic.JSONBytes = len(data)
	if len(data) > configInspectorMaxJSONBytes {
		return fail("json-bytes", len(data), configInspectorMaxJSONBytes)
	}
	return data
}

func (b *configInspectorBuilder) diagnosticLabel(message string, diagnostic *configDiagnostic) string {
	if diagnostic == nil || b.input.inspectorSourceOnly || diagnostic.Line < 1 {
		return message
	}
	if definition := b.input.inspector.files[diagnostic.File]; definition != 0 {
		return fmt.Sprintf("%s (definition %d, line %d)", message, definition, diagnostic.Line)
	}
	return message
}

func (b *configInspectorBuilder) diagnostics() []string {
	var labels []string
	for _, diagnostic := range b.config.recoverableErrors {
		if len(labels) >= configInspectorMaxDiagnostics {
			break
		}
		var source *configDiagnostic
		errors.As(diagnostic, &source)
		labels = append(labels, b.diagnosticLabel("Recoverable configuration issue", source))
	}
	for _, diagnostic := range b.config.propertyDiagnostics {
		if len(labels) >= configInspectorMaxDiagnostics {
			break
		}
		label := "Unknown configuration property"
		if diagnostic.Retired {
			label = "Retired configuration entry"
		} else if diagnostic.deprecated() {
			label = "Deprecated configuration property"
		}
		labels = append(labels, b.diagnosticLabel(label, &diagnostic.configDiagnostic))
	}
	if len(b.config.recoverableErrors)+len(b.config.propertyDiagnostics) > len(labels) {
		labels = append(labels, "Additional diagnostics omitted. See the Glance logs.")
	}
	return labels
}

func inspectorValue(node *yaml.Node, name string) *yaml.Node {
	_, value := inspectorKeyValue(node, name)
	return value
}

func inspectorKeyValue(node *yaml.Node, name string) (*yaml.Node, *yaml.Node) {
	key, value := yamlMappingValue(node, name)
	// An alias's Value is the anchor name, which need not be the actual
	// mapping key. Treat alias and custom-tagged keys as unresolved.
	if key == nil || key.Kind != yaml.ScalarNode || key.Style&yaml.TaggedStyle != 0 ||
		(key.Tag != "!!str" && !(name == "<<" && key.Tag == "!!merge")) {
		return nil, nil
	}
	return key, value
}

func (b *configInspectorBuilder) scalarValue(node *yaml.Node, name string) *yaml.Node {
	key, value := inspectorKeyValue(node, name)
	if !b.safeScalar(key) || !b.safeScalar(value) {
		return nil
	}
	return value
}

func inspectorSequenceItem(node *yaml.Node, count, index int) *yaml.Node {
	if node == nil || node.Kind != yaml.SequenceNode || len(node.Content) != count || index < 0 || index >= count {
		return nil
	}
	return node.Content[index]
}

func (b *configInspectorBuilder) location(node *yaml.Node) *configInspectorLocation {
	if node == nil || node.Line < 1 || node.Line > len(b.input.Sources) {
		return nil
	}
	index := node.Line - 1
	occurrence := int(b.input.inspectorOccurrences[index])
	if occurrence < 1 || b.input.inspector.occurrences[occurrence-1].Opaque {
		return nil
	}
	return &configInspectorLocation{Occurrence: occurrence, Line: b.input.Sources[index].Line}
}

func inspectorScalarCandidate(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.ScalarNode && node.Style&(yaml.LiteralStyle|yaml.FoldedStyle|yaml.TaggedStyle) == 0 &&
		len(node.Value) <= 160 && !strings.Contains(node.Value, "${")
}

func (b *configInspectorBuilder) safeScalar(node *yaml.Node) bool {
	if !inspectorScalarCandidate(node) || b.location(node) == nil {
		return false
	}
	end := b.scalarEnds[node]
	if end >= node.Line && end <= int(b.occurrenceEnds[node.Line-1]) {
		return true
	}
	// A final scalar in a leaf include can be followed by a token in its
	// parent source. Trust the exact, undecorated single-line scanner span.
	span, ok := b.scalarSpans[node]
	return ok && !span.Decorated && span.Start.Line == node.Line && span.Start.Column == node.Column &&
		span.End.Line == node.Line && span.End.Column > span.Start.Column
}

// yaml.Node reports the start of a scalar but has no end mark. The next
// syntax node bounds its end. Include that line conservatively because a
// multiline scalar may close on the same line as the following token.
// Content is syntax order. Alias targets are intentionally never followed.
func inspectorScalarEnds(root *yaml.Node, lines int, diagnostic *configInspectorSnapshotDiagnostic) map[*yaml.Node]int {
	ends := make(map[*yaml.Node]int)
	nextLine, nextColumn := lines, 0
	var walk func(*yaml.Node, int) bool
	walk = func(node *yaml.Node, depth int) bool {
		diagnostic.SyntaxNodes++
		diagnostic.SyntaxDepth = max(diagnostic.SyntaxDepth, depth)
		if diagnostic.SyntaxNodes > configInspectorMaxSyntaxNodes {
			diagnostic.configInspectorFailure = configInspectorFailure{"syntax-nodes", diagnostic.SyntaxNodes, configInspectorMaxSyntaxNodes}
			return false
		}
		if depth > configInspectorMaxSyntaxDepth {
			diagnostic.configInspectorFailure = configInspectorFailure{"syntax-depth", depth, configInspectorMaxSyntaxDepth}
			return false
		}
		for i := len(node.Content) - 1; i >= 0; i-- {
			if !walk(node.Content[i], depth+1) {
				return false
			}
		}
		if node.Line < 1 || node.Line > nextLine ||
			(node.Line == nextLine && nextColumn != 0 && node.Column > nextColumn) {
			diagnostic.Code = "syntax-position"
			return false
		}
		// Opaque scalars still bound neighboring spans, but cannot be exposed.
		// Avoid retaining a span or scanning the contents of large templates.
		if inspectorScalarCandidate(node) && node.Column > 0 &&
			(node.Line < nextLine || nextColumn == 0 || node.Column < nextColumn) {
			ends[node] = nextLine
		}
		nextLine, nextColumn = node.Line, node.Column
		return true
	}
	walk(root, 0)
	return ends
}

func inspectorOccurrenceEnds(occurrences []uint16) []uint32 {
	ends := make([]uint32, len(occurrences))
	for i := len(occurrences) - 1; i >= 0; i-- {
		ends[i] = uint32(i + 1)
		if i+1 < len(occurrences) && occurrences[i] == occurrences[i+1] {
			ends[i] = ends[i+1]
		}
	}
	return ends
}

func inspectorLabel(node *yaml.Node, fallback string) string {
	if node == nil || node.Value == "" || strings.ContainsAny(node.Value, "/\\@=:\r\n\t<>") {
		return fallback
	}
	return node.Value
}

func (b *configInspectorBuilder) section(label string, node *yaml.Node) *configInspectorNode {
	section := &configInspectorNode{Label: label, Kind: "section", Source: b.location(node)}
	switch {
	case node == nil:
		section.Reason = "No direct source definition"
	case section.Source == nil || node.Kind == yaml.AliasNode:
		section.Reason = "Source ownership is protected or ambiguous"
	}
	return section
}

func (b *configInspectorBuilder) page(node *yaml.Node, page *page, index int) *configInspectorNode {
	entry := b.section(fmt.Sprintf("Page %d", index+1), node)
	entry.Kind = "page"
	name := b.scalarValue(node, "name")
	if name == nil || name.Value != page.Title {
		entry.Reason = "Page source could not be matched to the active configuration"
		node = nil
		entry.Source = nil
	} else {
		entry.Label = inspectorLabel(name, entry.Label)
		entry.Fields = b.configuredFields(node, configInspectorPageFields)
	}
	entry.Children = append(entry.Children, b.widgetRegion("Head widgets", inspectorValue(node, "head-widgets"), page.HeadWidgets, "widget", 0))
	for i, column := range page.Columns {
		rawColumn := inspectorSequenceItem(inspectorValue(node, "columns"), len(page.Columns), i)
		label := fmt.Sprintf("Column %d", i+1)
		if size := b.scalarValue(rawColumn, "size"); size != nil && size.Value == column.Size {
			label += " · " + column.Size
		}
		entry.Children = append(entry.Children, b.widgetRegion(label, inspectorValue(rawColumn, "widgets"), column.Widgets, "widget", 0))
	}
	entry.Children = append(entry.Children, b.widgetRegion("Bottom widgets", inspectorValue(node, "bottom-widgets"), page.BottomWidgets, "widget", 0))
	theme := b.section("Page theme override", inspectorValue(node, "theme"))
	theme.Scope = "page-theme"
	entry.Children = append(entry.Children, theme)
	return entry
}

// Associate a directive directly below a block header without projecting
// template text or guessing ownership for includes elsewhere in the scalar.
func (b *configInspectorBuilder) leadingBlockInclude(node *yaml.Node) int {
	if node == nil || node.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0 {
		return 0
	}
	owner := b.location(node)
	if owner == nil || node.Line >= len(b.input.inspectorOccurrences) {
		return 0
	}
	id := int(b.input.inspectorOccurrences[node.Line])
	if id <= 1 || id > len(b.input.inspector.occurrences) {
		return 0
	}
	occurrence := b.input.inspector.occurrences[id-1]
	if occurrence.Opaque || occurrence.Parent != owner.Occurrence || occurrence.Directive != owner.Line+1 {
		return 0
	}
	return id
}

func (b *configInspectorBuilder) widgetRegion(label string, node *yaml.Node, items widgets, kind string, depth int) *configInspectorNode {
	region := b.section(label, node)
	if b.failure.Code != "" {
		return region
	}
	if depth >= configInspectorMaxDepth {
		b.failure = configInspectorFailure{"projection-depth", depth + 1, configInspectorMaxDepth}
		return region
	}
	if len(items) > b.remaining {
		b.failure = configInspectorFailure{"projection-entries", configInspectorMaxNodes - b.remaining + len(items), configInspectorMaxNodes}
		return region
	}
	for i, item := range items {
		if b.failure.Code != "" {
			break
		}
		if b.remaining == 0 {
			b.failure = configInspectorFailure{"projection-entries", configInspectorMaxNodes + 1, configInspectorMaxNodes}
			break
		}
		b.remaining--
		raw := inspectorSequenceItem(node, len(items), i)
		if kind == "micro" {
			raw = inspectorSequenceItem(node, len(items), configEditWidgetSourceIndex(item, node))
		}
		entry := b.section(fmt.Sprintf("Widget %d", i+1), raw)
		entry.Kind = kind
		widgetType := item.GetType()
		if kind == "widget" {
			if _, ok := widgetRegistry[widgetType]; ok {
				entry.Type = widgetType
			}
		} else if _, ok := microWidgetRegistry[widgetType]; ok {
			entry.Type = widgetType
		}
		typeNode := b.scalarValue(raw, "type")
		if entry.Type == "" || typeNode == nil || typeNode.Value != entry.Type || entry.Source == nil {
			entry.Type = ""
			entry.Source = nil
			entry.Reason = "Widget source or type is protected, unsupported, or ambiguous"
			raw = nil
		} else {
			entry.Label = entry.Type
			if title := b.scalarValue(raw, "title"); title != nil {
				entry.Label = inspectorLabel(title, entry.Label)
			}
			entry.Fields = b.widgetFields(raw, item, entry.Type, kind)
			for _, key := range []string{"source", "template", "expanded-template"} {
				if id := b.leadingBlockInclude(inspectorValue(raw, key)); id != 0 {
					entry.TemplateIncludes = append(entry.TemplateIncludes, id)
				}
			}
		}
		if container, ok := item.(widgetContainer); ok {
			childKind := "widget"
			if _, ok := item.(*statusBarWidget); ok {
				childKind = "micro"
			}
			entry.Children = append(entry.Children,
				b.widgetRegion("Child widgets", inspectorValue(raw, "widgets"), container.childWidgets(), childKind, depth+1))
		}
		region.Children = append(region.Children, entry)
	}
	return region
}
