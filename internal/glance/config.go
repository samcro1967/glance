package glance

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"iter"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
	"gopkg.in/yaml.v3"
)

const CONFIG_INCLUDE_RECURSION_DEPTH_LIMIT = 20

const (
	configVarTypeEnv         = "env"
	configVarTypeSecret      = "secret"
	configVarTypeFileFromEnv = "readFileFromEnv"
)

type config struct {
	Server struct {
		Host                string   `yaml:"host"`
		Port                uint16   `yaml:"port"`
		HTTPS               bool     `yaml:"https"`
		Proxied             bool     `yaml:"proxied"`
		TrustedProxies      []string `yaml:"trusted-proxies"`
		AssetsPath          string   `yaml:"assets-path"`
		BaseURL             string   `yaml:"base-url"`
		FrontendDiagnostics bool     `yaml:"frontend-diagnostics"`
		ConfigInspector     struct {
			Enabled bool                 `yaml:"enabled"`
			Editor  configEditorSettings `yaml:"editor"`
		} `yaml:"config-inspector"`
		PersonalState struct {
			Enabled bool   `yaml:"enabled"`
			Path    string `yaml:"path"`
		} `yaml:"personal-state"`
		ResourceProxy struct {
			AllowedOrigins []string `yaml:"allowed-origins"`
		} `yaml:"resource-proxy"`
	} `yaml:"server"`

	Auth struct {
		SecretKey                  string                     `yaml:"secret-key"`
		Users                      map[string]*user           `yaml:"users"`
		OIDC                       oidcConfig                 `yaml:"oidc"`
		Groups                     map[string]authGroupConfig `yaml:"groups"`
		Access                     authAccessConfig           `yaml:"access"`
		Guest                      authGuestConfig            `yaml:"guest"`
		ConfigInspectorWriters     configInspectorGrants      `yaml:"config-inspector-writers"`
		ConfigInspector            configInspectorGrants      `yaml:"config-inspector"`
		ConfigEditorProfileWriters configInspectorGrants      `yaml:"config-editor-profile-writers"`
		ConfigEditorRouteWriters   configInspectorGrants      `yaml:"config-editor-route-writers"`
	} `yaml:"auth"`

	Analytics   analyticsConfig   `yaml:"analytics"`
	Decorations decorationsConfig `yaml:"decorations"`

	Document struct {
		Head template.HTML `yaml:"head"`
	} `yaml:"document"`

	Theme struct {
		themeProperties `yaml:",inline"`

		DisablePicker bool                                     `yaml:"disable-picker"`
		Presets       orderedYAMLMap[string, *themeProperties] `yaml:"presets" editor-semantic:"named-settings"`
	} `yaml:"theme"`

	Branding struct {
		ShowWhatsNew       bool          `yaml:"show-whats-new"`
		ShowAnnouncements  bool          `yaml:"show-announcements"`
		ShowGithubStar     bool          `yaml:"show-github-star"`
		HideFooter         bool          `yaml:"hide-footer"`
		CustomFooter       template.HTML `yaml:"custom-footer"`
		LogoText           string        `yaml:"logo-text"`
		LogoURL            string        `yaml:"logo-url" editor-semantic:"branding-asset-image"`
		FaviconURL         string        `yaml:"favicon-url" editor-semantic:"branding-asset-image"`
		FaviconType        string        `yaml:"-"`
		AppName            string        `yaml:"app-name"`
		AppIconURL         string        `yaml:"app-icon-url" editor-semantic:"branding-asset-image"`
		AppBackgroundColor string        `yaml:"app-background-color"`
	} `yaml:"branding"`

	FooterMicroWidgets footerMicroWidgets               `yaml:"footer-micro-widgets"`
	WidgetDefaults     widgetDefaultsConfig             `yaml:"widget-defaults"`
	Pages              []page                           `yaml:"pages"`
	Dashboards         orderedYAMLMap[string, []string] `yaml:"dashboards"`

	// recoverableErrors contains widget-local and micro-widget-local configuration
	// failures that do not prevent the rest of the application from being constructed. The
	// serve path logs them, while config:validate still treats them as invalid
	// configuration so administrators do not lose validation coverage.
	recoverableErrors   []error                    `yaml:"-"`
	propertyDiagnostics []configPropertyDiagnostic `yaml:"-"`
	editSemanticDigest  [sha256.Size]byte          `yaml:"-"`
}

type user struct {
	Password           string `yaml:"password"`
	PasswordHashString string `yaml:"password-hash"`
	PasswordHash       []byte `yaml:"-"`
}

type authGroupConfig struct {
	Users []string `yaml:"users"`
}

type authDashboardAccessConfig struct {
	Users  []string `yaml:"users"`
	Groups []string `yaml:"groups"`
	Pages  []string `yaml:"pages"`
}

type authAccessConfig struct {
	Dashboards map[string]authDashboardAccessConfig `yaml:"dashboards"`
}

// authGuestConfig is an explicit, opt-in grant set for anonymous guest sessions.
// An omitted pages list grants every page in the named dashboard.
type authGuestConfig struct {
	HideFooter bool                `yaml:"hide-footer"`
	Enabled    bool                `yaml:"enabled"`
	Dashboards map[string][]string `yaml:"dashboards"`
}

type oidcConfig struct {
	Issuer       string   `yaml:"issuer"`
	ClientID     string   `yaml:"client-id"`
	ClientSecret string   `yaml:"client-secret"`
	RedirectURL  string   `yaml:"redirect-url"`
	ProviderName string   `yaml:"provider-name"`
	AllowedUsers []string `yaml:"allowed-users"`
}

func (c oidcConfig) configured() bool {
	return c.Issuer != "" ||
		c.ClientID != "" ||
		c.ClientSecret != "" ||
		c.RedirectURL != "" ||
		len(c.AllowedUsers) > 0
}

func (c oidcConfig) providerDisplayName() string {
	if c.ProviderName != "" {
		return c.ProviderName
	}
	return "SSO"
}

type page struct {
	Title                   string          `yaml:"name"`
	Icon                    customIconField `yaml:"icon"`
	Slug                    string          `yaml:"slug"`
	Width                   string          `yaml:"width" config-choices:"default,slim,wide" config-choice-default:"default" editor-group:"Layout"`
	DesktopNavigationWidth  string          `yaml:"desktop-navigation-width" config-choices:"default,slim,wide" config-choice-default:"default" editor-group:"Navigation"`
	ShowMobileHeader        bool            `yaml:"show-mobile-header" editor-group:"Navigation"`
	HideDesktopNavigation   bool            `yaml:"hide-desktop-navigation" editor-group:"Navigation"`
	PropagateDegradedStatus bool            `yaml:"propagate-degraded-status" editor-group:"Navigation"`
	CenterVertically        bool            `yaml:"center-vertically" editor-group:"Layout" editor-help:"Center content within the page."`
	Theme                   themeProperties `yaml:"theme"`
	HeadWidgets             widgets         `yaml:"head-widgets"`
	BottomWidgets           widgets         `yaml:"bottom-widgets"`
	Columns                 []struct {
		Size    string  `yaml:"size"`
		Widgets widgets `yaml:"widgets"`
	} `yaml:"columns"`
	PrimaryColumnIndex int8       `yaml:"-"`
	mu                 sync.Mutex `yaml:"-"`
}

type configSourceLocation struct {
	File string
	Line int
}

type parsedYAMLConfig struct {
	Contents             []byte
	Includes             map[string]struct{}
	Sources              []configSourceLocation
	inspector            *configInspectorSources
	inspectorOccurrences []uint16
	inspectorSourceOnly  bool
	editLines            []configEditLine
}

type configDiagnostic struct {
	File    string
	Line    int
	Message string
	cause   error
}

// configWatcherReloadError marks a watcher callback failure that occurred
// while constructing a candidate configuration after a filesystem change.
// The currently active application remains valid, but runtime diagnostics
// should record the failed reload attempt rather than treating it as an
// unrelated watcher transport error.
type configWatcherReloadError struct {
	cause error
}

func (e *configWatcherReloadError) Error() string {
	if e == nil || e.cause == nil {
		return "configuration reload failed"
	}
	return fmt.Sprintf("parsing changed configuration: %v", e.cause)
}

func (e *configWatcherReloadError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

type configSemanticSources struct {
	analytics                  int
	analyticsProvider          int
	analyticsEndpoint          int
	root                       int
	server                     int
	serverConfigInspector      int
	personalState              int
	personalStatePath          int
	assetsPath                 int
	auth                       int
	authConfigInspector        int
	authConfigInspectorWriters int
	authSecret                 int
	authUsers                  int
	users                      map[string]int
	authGroups                 int
	authGroup                  map[string]int
	authAccess                 int
	authAccessDashboards       int
	authAccessDashboard        map[string]int
	authOIDC                   int
	authOIDCIssuer             int
	authOIDCClientID           int
	authOIDCSecret             int
	authOIDCRedirect           int
	dashboards                 int
	dashboard                  map[string]int
	widgetDefaults             int
	widgetDefaultsGlobal       int
	widgetDefaultType          map[string]int
	theme                      int
	themePresets               int
	themePreset                map[string]int
	footerMicroLeft            []int
	footerMicroRight           []int
	pages                      int
	page                       []configPageSemanticSources
}

type configPageSemanticSources struct {
	line                   int
	name                   int
	slug                   int
	width                  int
	desktopNavigationWidth int
	theme                  int
	headWidgets            []configWidgetSemanticSources
	bottomWidgets          []configWidgetSemanticSources
	columns                int
	column                 []configColumnSemanticSources
}

type configColumnSemanticSources struct {
	line    int
	size    int
	widgets []configWidgetSemanticSources
}

type configWidgetSemanticSources struct {
	line     int
	template int
	widgets  []configWidgetSemanticSources
}

type widgetInitError struct {
	message string
	widget  widget
	cause   error
}

func (e *widgetInitError) Error() string {
	if e == nil {
		return ""
	}
	return e.message
}

func (e *widgetInitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

func (d *configDiagnostic) Error() string {
	if d == nil {
		return ""
	}

	if d.File != "" && d.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message)
	}
	if d.File != "" {
		return fmt.Sprintf("%s: %s", d.File, d.Message)
	}
	return d.Message
}

func (d *configDiagnostic) Unwrap() error {
	if d == nil {
		return nil
	}
	return d.cause
}

func (parsed *parsedYAMLConfig) sourceLocation(generatedLine int) (configSourceLocation, bool) {
	if parsed == nil || generatedLine < 1 || generatedLine > len(parsed.Sources) {
		return configSourceLocation{}, false
	}

	return parsed.Sources[generatedLine-1], true
}

func parseYAMLLinePrefix(message string) (int, string, bool) {
	for _, prefix := range []string{"yaml: line ", "line "} {
		if !strings.HasPrefix(message, prefix) {
			continue
		}

		remainder := strings.TrimPrefix(message, prefix)
		colon := strings.IndexByte(remainder, ':')
		if colon <= 0 {
			return 0, message, false
		}

		line, err := strconv.Atoi(remainder[:colon])
		if err != nil || line < 1 {
			return 0, message, false
		}

		detail := strings.TrimSpace(remainder[colon+1:])
		if detail == "" {
			return 0, message, false
		}

		return line, detail, true
	}

	return 0, message, false
}

func configDiagnosticFromYAMLError(parsed *parsedYAMLConfig, err error) error {
	if err == nil {
		return nil
	}

	if typeErr, ok := err.(*yaml.TypeError); ok && len(typeErr.Errors) == 1 {
		if generatedLine, message, ok := parseYAMLLinePrefix(typeErr.Errors[0]); ok {
			if source, found := parsed.sourceLocation(generatedLine); found {
				return &configDiagnostic{
					File:    source.File,
					Line:    source.Line,
					Message: message,
					cause:   err,
				}
			}
		}
	}

	if generatedLine, message, ok := parseYAMLLinePrefix(err.Error()); ok {
		if source, found := parsed.sourceLocation(generatedLine); found {
			return &configDiagnostic{
				File:    source.File,
				Line:    source.Line,
				Message: message,
				cause:   err,
			}
		}
	}

	return err
}

func newConfigFromYAML(contents []byte) (*config, error) {
	config, err := newConfigFromParsedYAML(&parsedYAMLConfig{Contents: contents})
	if err != nil {
		return nil, err
	}

	// Keep this test/helper entrypoint strict. Runtime loading uses
	// newConfigFromParsedYAML directly so it can preserve valid widgets while
	// surfacing widget-local failures as recoverable configuration issues.
	if len(config.recoverableErrors) > 0 {
		return nil, config.recoverableErrors[0]
	}

	return config, nil
}

func normalizeAndValidateCompiledConfigWithSources(
	config *config,
	parsed *parsedYAMLConfig,
	sources *configSemanticSources,
) error {
	diagnostic := func(line int, err error) error {
		return semanticConfigDiagnostic(parsed, line, err)
	}

	rootLine := 0
	if sources != nil {
		rootLine = sources.root
	}
	if len(config.Auth.Users) > 0 || config.Auth.OIDC.configured() || config.Auth.Guest.Enabled {
		secretLine := rootLine
		if sources != nil {
			secretLine = semanticSourceLine(sources.authSecret, sources.auth, rootLine)
		}

		secretBytes, err := base64.StdEncoding.DecodeString(config.Auth.SecretKey)
		if err != nil {
			return diagnostic(secretLine, fmt.Errorf("decoding secret-key: %w", err))
		}

		if len(secretBytes) != AUTH_SECRET_KEY_LENGTH {
			return diagnostic(secretLine, fmt.Errorf("secret-key must be exactly %d bytes", AUTH_SECRET_KEY_LENGTH))
		}
	}

	pageSlugs := make(map[string]struct{}, len(config.Pages))

	for p := range config.Pages {
		page := &config.Pages[p]

		if page.Slug == "" {
			page.Slug = titleToSlug(page.Title)
		}

		if slices.Contains(reservedPageSlugs, page.Slug) {
			line := rootLine
			if sources != nil && p < len(sources.page) {
				line = semanticSourceLine(sources.page[p].slug, sources.page[p].line, sources.pages, rootLine)
			}
			return diagnostic(line, fmt.Errorf("page slug %q is reserved", page.Slug))
		}

		line := rootLine
		if sources != nil && p < len(sources.page) {
			line = semanticSourceLine(sources.page[p].slug, sources.page[p].line, sources.pages, rootLine)
		}

		if strings.TrimSpace(page.Slug) == "" {
			return diagnostic(line, fmt.Errorf("%s has an invalid slug", configPageDescription(page, p)))
		}

		if _, exists := pageSlugs[page.Slug]; exists {
			return diagnostic(line, fmt.Errorf("page slug %q is duplicated", page.Slug))
		}

		pageSlugs[page.Slug] = struct{}{}

		if page.Width == "default" {
			page.Width = ""
		}

		if page.DesktopNavigationWidth == "" || page.DesktopNavigationWidth == "default" {
			page.DesktopNavigationWidth = page.Width
		}
	}

	if len(config.Dashboards.keys) == 0 {
		return nil
	}

	acceptedDashboardSlugs := make(map[string]struct{})

	for dashboardName, referencedPageSlugs := range config.Dashboards.Items() {
		dashboardSlug := titleToSlug(dashboardName)
		dashboardLine := rootLine
		if sources != nil {
			dashboardLine = semanticSourceLine(sources.dashboard[dashboardName], sources.dashboards, rootLine)
		}

		if dashboardSlug == "" {
			return diagnostic(dashboardLine, fmt.Errorf("dashboard %q has an invalid slug", dashboardName))
		}

		if dashboardName != "Default" && slices.Contains(reservedDashboardSlugs, dashboardSlug) {
			return diagnostic(dashboardLine, fmt.Errorf("dashboard slug %q is reserved", dashboardSlug))
		}

		if dashboardName != "Default" {
			if _, exists := acceptedDashboardSlugs[dashboardSlug]; exists {
				return diagnostic(dashboardLine, fmt.Errorf("dashboard slug %q is duplicated", dashboardSlug))
			}

			// Preserve the existing runtime behavior: a dashboard whose slug
			// conflicts with a page is ignored rather than rejected, and
			// therefore does not participate in duplicate-dashboard checks.
			if _, exists := pageSlugs[dashboardSlug]; exists {
				continue
			}

			acceptedDashboardSlugs[dashboardSlug] = struct{}{}
		}

		for _, pageSlug := range referencedPageSlugs {
			if _, exists := pageSlugs[pageSlug]; !exists {
				return diagnostic(
					dashboardLine,
					fmt.Errorf(
						"dashboard %q references unknown page slug %q",
						dashboardName,
						pageSlug,
					),
				)
			}
		}
	}

	return nil
}

func newConfigFromParsedYAML(parsed *parsedYAMLConfig) (*config, error) {
	expanded, err := expandConfigVariables(parsed, configVariableReads{lookupEnv: os.LookupEnv, readFile: os.ReadFile})
	if err != nil {
		return nil, err
	}
	return compileExpandedConfig(expanded, true)
}

func expandConfigVariables(parsed *parsedYAMLConfig, reads configVariableReads) (*parsedYAMLConfig, error) {
	// Expansion can add lines. Keep the watcher's original include/source map
	// unchanged and give this compilation its own expanded source mapping.
	compiled := *parsed
	contents, err := reads.expand(parsed.Contents, &compiled)
	if err != nil {
		return nil, err
	}
	compiled.Contents = contents
	return &compiled, nil
}

func compileExpandedConfig(parsed *parsedYAMLConfig, logDefaults bool) (*config, error) {
	contents := parsed.Contents
	config := &config{}
	config.Server.Port = 8080
	config.Branding.ShowWhatsNew = true
	config.Branding.ShowAnnouncements = true
	config.Branding.ShowGithubStar = true

	err := yaml.Unmarshal(contents, config)
	if err != nil {
		return nil, configDiagnosticFromYAMLError(parsed, err)
	}
	if config.Server.ConfigInspector.Enabled {
		config.propertyDiagnostics, err = inspectConfigProperties(contents, parsed, func(root *yaml.Node) {
			config.editSemanticDigest = configEditSemanticDigest(root)
		})
	} else {
		config.propertyDiagnostics, err = inspectConfigProperties(contents, parsed)
	}
	if err != nil {
		return nil, err
	}

	if err = captureThemeConfiguredFields(config, contents); err != nil {
		return nil, configDiagnosticFromYAMLError(parsed, err)
	}

	semanticSources, err := parseConfigSemanticSources(contents)
	if err != nil {
		return nil, configDiagnosticFromYAMLError(parsed, err)
	}
	if err := config.Decorations.validate(parsed); err != nil {
		return nil, err
	}

	recoverConfiguredThemeErrors(config, parsed, semanticSources)
	recoverWidgetDefaultErrors(config, parsed, semanticSources)
	recoverAnalyticsError(config, parsed, semanticSources)
	recoverAssetsPathError(config, parsed, semanticSources)

	if err = isConfigStateValidWithSources(config, parsed, semanticSources); err != nil {
		return nil, err
	}
	if err = validateConfigInspector(config, parsed, semanticSources); err != nil {
		return nil, err
	}

	defaultsLogSummary := widgetDefaultsLogSummary{}

	config.FooterMicroWidgets.Left = initializeConfiguredMicroWidgets(
		config.FooterMicroWidgets.Left,
		semanticSources.footerMicroLeft,
		config.WidgetDefaults,
	)
	config.FooterMicroWidgets.Right = initializeConfiguredMicroWidgets(
		config.FooterMicroWidgets.Right,
		semanticSources.footerMicroRight,
		config.WidgetDefaults,
	)
	resolveInvalidMicroWidgetDiagnostics(
		parsed,
		config.FooterMicroWidgets.Left,
		&config.recoverableErrors,
	)
	resolveInvalidMicroWidgetDiagnostics(
		parsed,
		config.FooterMicroWidgets.Right,
		&config.recoverableErrors,
	)

	for p := range config.Pages {
		for w := range config.Pages[p].HeadWidgets {
			candidate := config.Pages[p].HeadWidgets[w]
			defaultsSummary, initialized := initializeConfiguredWidget(candidate, config.WidgetDefaults)
			config.Pages[p].HeadWidgets[w] = initialized
			defaultsLogSummary.add(defaultsSummary)
		}

		for w := range config.Pages[p].BottomWidgets {
			candidate := config.Pages[p].BottomWidgets[w]
			defaultsSummary, initialized := initializeConfiguredWidget(candidate, config.WidgetDefaults)
			config.Pages[p].BottomWidgets[w] = initialized
			defaultsLogSummary.add(defaultsSummary)
		}

		for c := range config.Pages[p].Columns {
			for w := range config.Pages[p].Columns[c].Widgets {
				candidate := config.Pages[p].Columns[c].Widgets[w]
				defaultsSummary, initialized := initializeConfiguredWidget(candidate, config.WidgetDefaults)
				config.Pages[p].Columns[c].Widgets[w] = initialized
				defaultsLogSummary.add(defaultsSummary)
			}
		}
	}

	for p := range config.Pages {
		var pageSource configPageSemanticSources
		if p < len(semanticSources.page) {
			pageSource = semanticSources.page[p]
		}

		resolveInvalidWidgetDiagnostics(
			parsed,
			config.Pages[p].HeadWidgets,
			pageSource.headWidgets,
			&config.recoverableErrors,
		)
		resolveInvalidWidgetDiagnostics(
			parsed,
			config.Pages[p].BottomWidgets,
			pageSource.bottomWidgets,
			&config.recoverableErrors,
		)
		for c := range config.Pages[p].Columns {
			var columnSource configColumnSemanticSources
			if c < len(pageSource.column) {
				columnSource = pageSource.column[c]
			}
			resolveInvalidWidgetDiagnostics(
				parsed,
				config.Pages[p].Columns[c].Widgets,
				columnSource.widgets,
				&config.recoverableErrors,
			)
		}
	}

	if logDefaults {
		logWidgetDefaultsConfigured(config.WidgetDefaults, defaultsLogSummary)
	}

	if err := validateConfiguredFileProfiles(config); err != nil {
		return nil, semanticConfigDiagnostic(parsed, semanticSources.pages, err)
	}
	if err := normalizeAndValidateCompiledConfigWithSources(config, parsed, semanticSources); err != nil {
		return nil, err
	}

	return config, nil
}

var envVariableNamePattern = regexp.MustCompile(`^[A-Z0-9_]+$`)
var configVariablePattern = regexp.MustCompile(`(\\)?\$\{(?:([a-zA-Z]+):)?([a-zA-Z0-9_-]+)\}`)

// Parses variables defined in the config such as:
// ${API_KEY}                                      - gets replaced with the value of the API_KEY environment variable
// \${API_KEY}                                                 - escaped, gets used as is without the \ in the config
// ${secret:api_key}                           - value gets loaded from /run/secrets/api_key
// ${readFileFromEnv:PATH_TO_SECRET}    - value gets loaded from the file path specified in the environment variable PATH_TO_SECRET
//
// A block scalar header may include anchors/tags and either ordering of the
// indentation and chomping indicators. Match only a complete scalar header,
// never a pipe or greater-than character embedded in ordinary text.
var yamlVariableBlockHeader = regexp.MustCompile(`(?:^|:[ \t]+|-[ \t]+)(?:[&!][^ \t]+[ \t]+)*[|>]([1-9][-+]?|[-+][1-9]?)?[ \t]*$`)

// Variable expansion precedes YAML decoding. Keep source-line context here so
// hashes inside multiline scalars remain content without changing source maps.
type yamlVariableScanState struct {
	quote              byte
	flowDepth          int
	blockParentIndent  int
	blockContentIndent int
	inBlock            bool
}

// commentStart returns -1 for scalar content and the start of real comments.
// Block indentation is explicit or inferred from the first nonblank content
// line; a dedent returns to ordinary YAML scanning on that same line.
func (state *yamlVariableScanState) commentStart(line []byte) int {
	indent := len(line) - len(bytes.TrimLeft(line, " "))
	if state.inBlock {
		if len(bytes.TrimSpace(line)) == 0 {
			return -1
		}
		if state.blockContentIndent == 0 && indent > state.blockParentIndent {
			state.blockContentIndent = indent
		}
		if state.blockContentIndent > 0 && indent >= state.blockContentIndent {
			return -1
		}
		state.inBlock = false
	}

	comment := -1
	scalarStart := true
	for i := 0; i < len(line); i++ {
		c := line[i]
		if state.quote != 0 {
			if state.quote == '"' && c == '\\' {
				i++
			} else if c == state.quote {
				if c == '\'' && i+1 < len(line) && line[i+1] == '\'' {
					i++
				} else {
					state.quote = 0
				}
			}
			scalarStart = false
			continue
		}
		if c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
			comment = i
			break
		}
		switch {
		case c == ' ' || c == '\t' || c == '\r':
		case scalarStart && (c == '&' || c == '!'):
			// Node properties precede scalars; quotes within property names do
			// not begin a quoted scalar. The YAML decoder validates the syntax.
			for i+1 < len(line) && line[i+1] != ' ' && line[i+1] != '\t' {
				i++
			}
		case scalarStart && (c == '\'' || c == '"'):
			state.quote = c
		case scalarStart && (c == '[' || c == '{'):
			state.flowDepth++
			scalarStart = true
		case state.flowDepth > 0 && (c == ']' || c == '}'):
			state.flowDepth--
			scalarStart = false
		case state.flowDepth > 0 && c == ',':
			scalarStart = true
		case c == ':' && (i+1 == len(line) || bytes.ContainsAny(line[i+1:i+2], " \t\"'[{")):
			scalarStart = true
		case scalarStart && (c == '-' || c == '?') && i+1 < len(line) && (line[i+1] == ' ' || line[i+1] == '\t'):
		default:
			scalarStart = false
		}
	}

	content := line
	if comment >= 0 {
		content = line[:comment]
	}
	content = bytes.TrimSuffix(content, []byte("\r"))
	if state.quote == 0 && state.flowDepth == 0 {
		if match := yamlVariableBlockHeader.FindSubmatch(content); match != nil {
			// In "- head: |", the key belongs to the mapping after the dash.
			// In "- |", the block belongs to the sequence at the dash itself.
			parent := indent
			rest := content[indent:]
			for len(rest) > 1 && rest[0] == '-' && (rest[1] == ' ' || rest[1] == '\t') {
				trimmed := bytes.TrimLeft(rest[1:], " \t")
				if header := yamlVariableBlockHeader.FindIndex(trimmed); header != nil && header[0] == 0 {
					break
				}
				parent += len(rest) - len(trimmed)
				rest = trimmed
			}
			state.inBlock = true
			state.blockParentIndent = parent
			state.blockContentIndent = 0
			for _, c := range match[1] {
				if c >= '1' && c <= '9' {
					state.blockContentIndent = parent + int(c-'0')
				}
			}
		}
	}
	return comment
}

// findYAMLCommentStart retains the single-line contract used by diagnostics and
// tests. Full-document variable expansion shares one scanner across all lines.
func findYAMLCommentStart(line []byte) int {
	var state yamlVariableScanState
	return state.commentStart(line)
}

func parseConfigVariables(contents []byte) ([]byte, error) {
	return parseConfigVariablesWithSources(contents, nil)
}

func parseConfigVariablesWithSources(contents []byte, parsed *parsedYAMLConfig) ([]byte, error) {
	return configVariableReads{lookupEnv: os.LookupEnv, readFile: os.ReadFile}.expand(contents, parsed)
}

type configVariableReads struct {
	lookupEnv        func(string) (string, bool)
	readFile         func(string) ([]byte, error)
	maxExpandedBytes int
}

func (reads configVariableReads) expand(contents []byte, parsed *parsedYAMLConfig) ([]byte, error) {
	var err error
	generatedLine := 0
	errorLine := 0
	expandedBytes := len(contents)
	if reads.maxExpandedBytes > 0 && expandedBytes > reads.maxExpandedBytes {
		return nil, errors.New("configuration expansion exceeds its size limit")
	}

	replaceFunc := func(match []byte) []byte {
		if err != nil {
			return nil
		}

		groups := configVariablePattern.FindSubmatch(match)
		if len(groups) != 4 {
			// we can't handle this match, this shouldn't happen unless the number of groups
			// in the regex has been changed without updating the below code
			return match
		}

		if len(groups[1]) != 0 {
			expandedBytes--
			return match[1:]
		}

		typeAsString, variableName := string(groups[2]), string(groups[3])
		variableType := ternary(typeAsString == "", configVarTypeEnv, typeAsString)

		parsedValue, returnOriginal, localErr := reads.resolve(variableType, variableName)
		if localErr != nil {
			err = fmt.Errorf("parsing variable: %w", localErr)
			errorLine = generatedLine
			return nil
		}

		if returnOriginal {
			return match
		}

		if reads.maxExpandedBytes > 0 {
			expandedBytes += len(parsedValue) - len(match)
			if expandedBytes > reads.maxExpandedBytes {
				err = errors.New("configuration expansion exceeds its size limit")
				errorLine = generatedLine
				return nil
			}
		}
		return []byte(parsedValue)
	}

	// Scan original source lines before substitution. Multiline scalar context
	// must survive line boundaries, while generated line numbers remain stable.
	var scan yamlVariableScanState
	lines := bytes.Split(contents, []byte("\n"))
	var expandedSources []configSourceLocation
	retiredSpans := retiredConfigVariableSpans(contents)
	var skipped []retiredConfigSpan
	sourceOffset, expandedOffset := 0, 0
	for i, line := range lines {
		generatedLine = i + 1
		commentIdx := scan.commentStart(line)
		part := line
		if commentIdx >= 0 {
			part = line[:commentIdx]
		}
		var expanded []byte
		if len(retiredSpans) == 0 {
			expanded = configVariablePattern.ReplaceAllFunc(part, replaceFunc)
		} else {
			cursor := 0
			for _, match := range configVariablePattern.FindAllIndex(part, -1) {
				expanded = append(expanded, part[cursor:match[0]]...)
				if retiredConfigSpanContains(retiredSpans, sourceOffset+match[0], sourceOffset+match[1]) {
					start := expandedOffset + len(expanded)
					expanded = append(expanded, part[match[0]:match[1]]...)
					skipped = append(skipped, retiredConfigSpan{start, expandedOffset + len(expanded)})
				} else {
					expanded = append(expanded, replaceFunc(part[match[0]:match[1]])...)
				}
				cursor = match[1]
			}
			expanded = append(expanded, part[cursor:]...)
		}
		if commentIdx >= 0 {
			expanded = append(expanded, line[commentIdx:]...)
		}
		lines[i] = expanded
		sourceOffset += len(line) + 1
		expandedOffset += len(expanded) + 1
		if parsed != nil && i < len(parsed.Sources) {
			for range bytes.Count(lines[i], []byte("\n")) + 1 {
				expandedSources = append(expandedSources, parsed.Sources[i])
			}
		}
	}

	if err != nil {
		return nil, semanticConfigDiagnostic(parsed, errorLine, err)
	}
	if parsed != nil && len(expandedSources) > 0 {
		parsed.Sources = expandedSources
	}

	result := bytes.Join(lines, []byte("\n"))
	if len(skipped) != 0 {
		// A different variable can introduce YAML structure. Re-prove every
		// skipped token against the final expanded tree before accepting it.
		verified := retiredConfigVariableSpans(result)
		for _, span := range skipped {
			if !retiredConfigSpanContains(verified, span.start, span.end) {
				return nil, errors.New("retired configuration variable context changed during expansion")
			}
		}
	}
	return result, nil
}

func parseConfigVariableOfType(variableType, variableName string) (string, bool, error) {
	return configVariableReads{lookupEnv: os.LookupEnv, readFile: os.ReadFile}.resolve(variableType, variableName)
}

// A true bool return tells the caller to retain the original expression.
func (reads configVariableReads) resolve(variableType, variableName string) (string, bool, error) {
	switch variableType {
	case configVarTypeEnv:
		if !envVariableNamePattern.MatchString(variableName) {
			return "", true, nil
		}

		v, found := reads.lookupEnv(variableName)
		if !found {
			return "", false, fmt.Errorf("environment variable %s not found", variableName)
		}

		return v, false, nil
	case configVarTypeSecret:
		secretPath := filepath.Join("/run/secrets", variableName)
		secret, err := reads.readFile(secretPath)
		if err != nil {
			return "", false, fmt.Errorf("reading secret file: %w", err)
		}

		return strings.TrimSpace(string(secret)), false, nil
	case configVarTypeFileFromEnv:
		if !envVariableNamePattern.MatchString(variableName) {
			return "", true, nil
		}

		filePath, found := reads.lookupEnv(variableName)
		if !found {
			return "", false, fmt.Errorf("readFileFromEnv: environment variable %s not found", variableName)
		}

		if !filepath.IsAbs(filePath) {
			return "", false, fmt.Errorf("readFileFromEnv: file path %s is not absolute", filePath)
		}

		fileContents, err := reads.readFile(filePath)
		if err != nil {
			return "", false, fmt.Errorf("readFileFromEnv: reading file from %s: %w", variableName, err)
		}

		return strings.TrimSpace(string(fileContents)), false, nil
	default:
		return "", true, nil
	}
}

func formatWidgetInitError(err error, w widget) error {
	failedWidget := w
	var nested *widgetInitError
	if errors.As(err, &nested) && nested.widget != nil {
		failedWidget = nested.widget
	}

	return &widgetInitError{
		message: fmt.Sprintf("%s widget: %v", w.GetType(), err),
		widget:  failedWidget,
		cause:   err,
	}
}

func formatMicroWidgetInitError(err error, w widget) error {
	failedWidget := w
	var nested *widgetInitError
	if errors.As(err, &nested) && nested.widget != nil {
		failedWidget = nested.widget
	}

	return &widgetInitError{
		message: fmt.Sprintf("%s micro-widget: %v", w.GetType(), err),
		widget:  failedWidget,
		cause:   err,
	}
}

func widgetSourceAt(sources []configWidgetSemanticSources, index int) configWidgetSemanticSources {
	if index < 0 || index >= len(sources) {
		return configWidgetSemanticSources{}
	}
	return sources[index]
}

func findWidgetSemanticSource(
	candidate widget,
	source configWidgetSemanticSources,
	target widget,
) (configWidgetSemanticSources, bool) {
	if candidate == nil || target == nil {
		return configWidgetSemanticSources{}, false
	}
	if candidate == target {
		return source, true
	}

	container, ok := candidate.(widgetContainer)
	if !ok {
		return configWidgetSemanticSources{}, false
	}

	children := container.childWidgets()
	for i := range children {
		if found, ok := findWidgetSemanticSource(
			children[i],
			widgetSourceAt(source.widgets, i),
			target,
		); ok {
			return found, true
		}
	}

	return configWidgetSemanticSources{}, false
}

func appendRecoverableConfigError(config *config, parsed *parsedYAMLConfig, generatedLine int, err error) {
	if err == nil {
		return
	}
	config.recoverableErrors = append(
		config.recoverableErrors,
		semanticConfigDiagnostic(parsed, generatedLine, err),
	)
}

func recoverConfiguredThemeErrors(config *config, parsed *parsedYAMLConfig, sources *configSemanticSources) {
	rootLine := 0
	if sources != nil {
		rootLine = sources.root
	}

	if err := config.Theme.themeProperties.validate("theme"); err != nil {
		line := rootLine
		if sources != nil {
			line = semanticSourceLine(sources.theme, rootLine)
		}
		appendRecoverableConfigError(config, parsed, line, err)
		config.Theme.themeProperties = themeProperties{}
	}

	validKeys := make([]string, 0, len(config.Theme.Presets.keys))
	for _, key := range config.Theme.Presets.keys {
		properties, exists := config.Theme.Presets.data[key]
		if !exists || properties == nil {
			continue
		}
		if err := properties.validate("theme.presets." + key); err != nil {
			line := rootLine
			if sources != nil {
				line = semanticSourceLine(sources.themePreset[key], sources.themePresets, sources.theme, rootLine)
			}
			appendRecoverableConfigError(config, parsed, line, err)
			delete(config.Theme.Presets.data, key)
			continue
		}
		validKeys = append(validKeys, key)
	}
	config.Theme.Presets.keys = validKeys

	for i := range config.Pages {
		if err := config.Pages[i].Theme.validate(fmt.Sprintf("pages[%d].theme", i)); err != nil {
			line := rootLine
			if sources != nil && i < len(sources.page) {
				line = semanticSourceLine(sources.page[i].theme, sources.page[i].line, sources.pages, rootLine)
			}
			appendRecoverableConfigError(config, parsed, line, err)
			config.Pages[i].Theme = themeProperties{}
		}
	}
}

func recoverWidgetDefaultErrors(config *config, parsed *parsedYAMLConfig, sources *configSemanticSources) {
	rootLine := 0
	if sources != nil {
		rootLine = sources.root
	}

	globalOnly := widgetDefaultsConfig{Global: config.WidgetDefaults.Global}
	if err := validateWidgetDefaults(globalOnly); err != nil {
		line := rootLine
		if sources != nil {
			line = semanticSourceLine(sources.widgetDefaultsGlobal, sources.widgetDefaults, rootLine)
		}
		appendRecoverableConfigError(config, parsed, line, err)
		config.WidgetDefaults.Global = widgetDefaultValues{}
	}

	for widgetType, values := range config.WidgetDefaults.Types {
		typeOnly := widgetDefaultsConfig{Types: map[string]widgetDefaultValues{widgetType: values}}
		if err := validateWidgetDefaults(typeOnly); err != nil {
			line := rootLine
			if sources != nil {
				line = semanticSourceLine(sources.widgetDefaultType[widgetType], sources.widgetDefaults, rootLine)
			}
			appendRecoverableConfigError(config, parsed, line, err)
			delete(config.WidgetDefaults.Types, widgetType)
		}
	}
}

func recoverAnalyticsError(config *config, parsed *parsedYAMLConfig, sources *configSemanticSources) {
	if !config.Analytics.configured() {
		return
	}

	rootLine := 0
	analyticsLine := 0
	providerLine := 0
	endpointLine := 0
	if sources != nil {
		rootLine = sources.root
		analyticsLine = semanticSourceLine(sources.analytics, rootLine)
		providerLine = semanticSourceLine(sources.analyticsProvider, analyticsLine, rootLine)
		endpointLine = semanticSourceLine(sources.analyticsEndpoint, analyticsLine, rootLine)
	}

	provider := strings.ToLower(strings.TrimSpace(config.Analytics.Provider))
	var line int
	var err error
	switch {
	case provider == "":
		line = providerLine
		err = errors.New("analytics provider must be set")
	case provider != analyticsProviderGoatCounter:
		line = providerLine
		err = fmt.Errorf("unsupported analytics provider %q", config.Analytics.Provider)
	case strings.TrimSpace(config.Analytics.Endpoint) == "":
		line = endpointLine
		err = errors.New("analytics endpoint must be set")
	default:
		var normalized string
		normalized, err = normalizeAnalyticsEndpoint(config.Analytics.Endpoint)
		if err == nil {
			config.Analytics.Provider = provider
			config.Analytics.Endpoint = normalized
			return
		}
		line = endpointLine
		err = fmt.Errorf("analytics endpoint %w", err)
	}

	appendRecoverableConfigError(config, parsed, line, err)
	config.Analytics = analyticsConfig{}
}

func recoverAssetsPathError(config *config, parsed *parsedYAMLConfig, sources *configSemanticSources) {
	if config.Server.AssetsPath == "" {
		return
	}

	info, err := os.Stat(config.Server.AssetsPath)
	if err == nil && info.IsDir() {
		return
	}

	line := 0
	if sources != nil {
		line = semanticSourceLine(sources.assetsPath, sources.server, sources.root)
	}

	if err != nil {
		appendRecoverableConfigError(
			config,
			parsed,
			line,
			fmt.Errorf("assets directory is unavailable: %s: %w", config.Server.AssetsPath, err),
		)
	} else {
		appendRecoverableConfigError(
			config,
			parsed,
			line,
			fmt.Errorf("assets path is not a directory: %s", config.Server.AssetsPath),
		)
	}
	config.Server.AssetsPath = ""
}

func initializeConfiguredMicroWidgets(items microWidgets, sourceLines []int, defaults widgetDefaultsConfig) microWidgets {
	for i, candidate := range items {
		if _, invalid := candidate.(*invalidConfiguredMicroWidget); invalid {
			continue
		}
		micro := candidate.(microWidget)
		descriptor := microWidgetRegistry[candidate.GetType()]
		if descriptor.applyWidgetDefaults {
			if _, err := applyWidgetDefaultsTree(candidate, defaults); err != nil {
				line := 0
				if i < len(sourceLines) {
					line = sourceLines[i]
				}
				items[i] = newInvalidMicroWidget(candidate, candidate.GetType(), micro.GetPosition(), line, err)
				continue
			}
		}
		if err := candidate.initialize(); err != nil {
			line := 0
			if i < len(sourceLines) {
				line = sourceLines[i]
			}
			items[i] = newInvalidMicroWidget(candidate, candidate.GetType(), micro.GetPosition(), line, formatMicroWidgetInitError(err, candidate))
		}
	}
	return items
}

func resolveInvalidMicroWidgetDiagnostics(
	parsed *parsedYAMLConfig,
	items microWidgets,
	issues *[]error,
) {
	for _, candidate := range items {
		invalid, ok := candidate.(*invalidConfiguredMicroWidget)
		if ok {
			resolveInvalidMicroWidgetDiagnostic(parsed, invalid, issues)
		}
	}
}

// Footer and nested micro-widgets use the same source-aware diagnostics.
// Their captured line follows the item even if the micro list was sorted.
func resolveInvalidMicroWidgetDiagnostic(parsed *parsedYAMLConfig, invalid *invalidConfiguredMicroWidget, issues *[]error) {
	if invalid.ConfigError == nil {
		return
	}
	diagnostic := semanticConfigDiagnostic(parsed, invalid.configLine, invalid.ConfigError)
	invalid.configError = diagnostic
	invalid.ConfigError = diagnostic
	invalid.Error = diagnostic
	*issues = append(*issues, diagnostic)
}

func initializeConfiguredWidget(
	candidate widget,
	defaults widgetDefaultsConfig,
) (widgetDefaultsLogSummary, widget) {
	if _, invalid := candidate.(*invalidConfiguredWidget); invalid {
		return widgetDefaultsLogSummary{}, candidate
	}

	defaultsSummary, err := applyWidgetDefaultsTree(candidate, defaults)
	if err != nil {
		generatedLine := 0
		if base, ok := widgetBaseOf(candidate); ok {
			generatedLine = base.configLine
		}
		return widgetDefaultsLogSummary{}, newInvalidConfiguredWidget(
			candidate,
			candidate.GetType(),
			generatedLine,
			err,
		)
	}

	if err := candidate.initialize(); err != nil {
		formatted := formatWidgetInitError(err, candidate)
		generatedLine := 0
		if base, ok := widgetBaseOf(candidate); ok {
			generatedLine = base.configLine
		}
		return widgetDefaultsLogSummary{}, newInvalidConfiguredWidget(
			candidate,
			candidate.GetType(),
			generatedLine,
			formatted,
		)
	}

	return defaultsSummary, candidate
}

func resolveInvalidWidgetDiagnostics(
	parsed *parsedYAMLConfig,
	widgetList widgets,
	sources []configWidgetSemanticSources,
	issues *[]error,
) {
	for i := range widgetList {
		candidate := widgetList[i]
		source := widgetSourceAt(sources, i)

		// An embedded *invalidConfiguredWidget does not make a micro-widget
		// satisfy the concrete ordinary-widget assertion below. Collect its
		// diagnostic explicitly so strict candidate validation rejects it.
		if invalid, ok := candidate.(*invalidConfiguredMicroWidget); ok {
			resolveInvalidMicroWidgetDiagnostic(parsed, invalid, issues)
			continue
		}
		if invalid, ok := candidate.(*invalidConfiguredWidget); ok {
			generatedLine := source.line
			if generatedLine == 0 {
				generatedLine = invalid.configLine
			}

			var templateErr *customAPITemplateParseError
			if errors.As(invalid.configError, &templateErr) &&
				templateErr.line > 0 &&
				source.template > 0 {
				generatedLine = source.template + templateErr.line
			}

			diagnostic := semanticConfigDiagnostic(parsed, generatedLine, invalid.configError)
			invalid.Error = diagnostic
			if !errors.Is(invalid.configError, errRetiredRedditWidget) {
				*issues = append(*issues, diagnostic)
			}
			continue
		}

		container, ok := candidate.(widgetContainer)
		if !ok {
			continue
		}

		resolveInvalidWidgetDiagnostics(
			parsed,
			container.childWidgets(),
			source.widgets,
			issues,
		)
	}
}

func widgetInitializationDiagnostic(
	parsed *parsedYAMLConfig,
	err error,
	root widget,
	source configWidgetSemanticSources,
) error {
	if err == nil {
		return nil
	}

	target := root
	var initErr *widgetInitError
	if errors.As(err, &initErr) && initErr.widget != nil {
		target = initErr.widget
	}

	targetSource, found := findWidgetSemanticSource(root, source, target)
	if !found {
		return err
	}

	generatedLine := targetSource.line

	var templateErr *customAPITemplateParseError
	if errors.As(err, &templateErr) &&
		templateErr.line > 0 &&
		targetSource.template > 0 {
		generatedLine = targetSource.template + templateErr.line
	}

	return semanticConfigDiagnostic(parsed, generatedLine, err)
}

var configIncludePattern = regexp.MustCompile(`(?m)^([ \t]*)(?:-[ \t]*)?(?:!|\$)include:[ \t]*(.+)$`)

func parseYAMLIncludes(mainFilePath string) ([]byte, map[string]struct{}, error) {
	parsed, err := parseYAMLIncludesWithSources(mainFilePath)
	if err != nil {
		return nil, nil, err
	}

	return parsed.Contents, parsed.Includes, nil
}

func parseYAMLIncludesWithSources(mainFilePath string) (*parsedYAMLConfig, error) {
	return recursiveParseYAMLIncludesWithSources(mainFilePath, nil, 0)
}

func recursiveParseYAMLIncludes(mainFilePath string, includes map[string]struct{}, depth int) ([]byte, map[string]struct{}, error) {
	parsed, err := recursiveParseYAMLIncludesWithSources(mainFilePath, includes, depth)
	if err != nil {
		return nil, nil, err
	}

	return parsed.Contents, parsed.Includes, nil
}

func recursiveParseYAMLIncludesWithSources(mainFilePath string, includes map[string]struct{}, depth int) (*parsedYAMLConfig, error) {
	return readConfigIncludes(mainFilePath, includes, depth, nil, 0, 0)
}

type configIncludeReader func(string, int) ([]byte, bool, os.FileInfo, error)

func readConfigIncludes(mainFilePath string, includes map[string]struct{}, depth int, inspection *configInspectorSources, parent, directiveLine int) (*parsedYAMLConfig, error) {
	var read configIncludeReader = func(path string, _ int) ([]byte, bool, os.FileInfo, error) {
		contents, err := os.ReadFile(path)
		return contents, false, nil, err
	}
	if inspection != nil {
		read = inspection.read
	}
	return expandConfigIncludes(mainFilePath, includes, depth, inspection, parent, directiveLine, read)
}

func expandConfigIncludes(mainFilePath string, includes map[string]struct{}, depth int, inspection *configInspectorSources, parent, directiveLine int, read configIncludeReader) (*parsedYAMLConfig, error) {
	if configEditInternalFile(mainFilePath) {
		return nil, errors.New("configuration cannot include internal editor recovery state")
	}
	if depth > CONFIG_INCLUDE_RECURSION_DEPTH_LIMIT {
		return nil, fmt.Errorf("recursion depth limit of %d reached", CONFIG_INCLUDE_RECURSION_DEPTH_LIMIT)
	}

	mainFileContents, contained, editInfo, err := read(mainFilePath, parent)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", mainFilePath, err)
	}

	mainFileAbsPath, err := filepath.Abs(mainFilePath)
	if err != nil {
		return nil, fmt.Errorf("getting absolute path of %s: %w", mainFilePath, err)
	}
	mainFileDir := filepath.Dir(mainFileAbsPath)
	occurrence := 0
	if inspection != nil {
		occurrence = inspection.add(mainFileAbsPath, mainFileContents, parent, directiveLine, contained)
		if occurrence != 0 && editInfo != nil {
			inspection.editFiles[occurrence] = configEditSource{mainFileAbsPath, mainFileContents, editInfo}
		}
	}

	if includes == nil {
		includes = make(map[string]struct{})
	}

	lines := bytes.Split(mainFileContents, []byte("\n"))
	expandedLines := make([][]byte, 0, len(lines))
	sources := make([]configSourceLocation, 0, len(lines))
	var occurrences []uint16
	var editLines []configEditLine
	captureEditLines := inspection != nil && inspection.editFiles != nil
	nextOffset := 0

	for lineIndex, line := range lines {
		offset := nextOffset
		nextOffset += len(line) + 1 // The split removes one LF between physical lines.
		matches := configIncludePattern.FindSubmatch(line)
		if len(matches) == 0 {
			expandedLines = append(expandedLines, line)
			sources = append(sources, configSourceLocation{
				File: mainFileAbsPath,
				Line: lineIndex + 1,
			})
			if inspection != nil && inspection.failure.Code == "" && len(occurrences) < configInspectorMaxLines {
				// The inspector caps occurrence IDs well below uint16 capacity.
				occurrences = append(occurrences, uint16(occurrence))
				if captureEditLines {
					editLines = append(editLines, configEditLine{offset: offset})
				}
			}
			continue
		}

		if len(matches) != 3 || !bytes.Equal(matches[0], line) {
			return nil, fmt.Errorf("invalid include match in %s at line %d", mainFileAbsPath, lineIndex+1)
		}

		indent := string(matches[1])
		includeFilePath := strings.TrimSpace(string(matches[2]))
		if !filepath.IsAbs(includeFilePath) {
			includeFilePath = filepath.Join(mainFileDir, includeFilePath)
		}

		includeFileAbsPath, err := filepath.Abs(includeFilePath)
		if err != nil {
			return nil, fmt.Errorf(
				"resolving include %s:%d: getting absolute path of %s: %w",
				mainFileAbsPath, lineIndex+1, includeFilePath, err,
			)
		}

		includes[includeFileAbsPath] = struct{}{}

		included, err := expandConfigIncludes(includeFileAbsPath, includes, depth+1, inspection, occurrence, lineIndex+1, read)
		if err != nil {
			return nil, fmt.Errorf(
				"resolving include %s:%d: %w",
				mainFileAbsPath, lineIndex+1, err,
			)
		}

		includedLines := bytes.Split(included.Contents, []byte("\n"))
		if len(includedLines) != len(included.Sources) {
			return nil, fmt.Errorf(
				"resolving include %s:%d: source map contains %d entries for %d generated lines",
				mainFileAbsPath, lineIndex+1, len(included.Sources), len(includedLines),
			)
		}

		for i := range includedLines {
			expandedLines = append(expandedLines, []byte(indent+string(includedLines[i])))
			sources = append(sources, included.Sources[i])
		}
		if inspection != nil && inspection.failure.Code == "" && len(occurrences)+len(included.inspectorOccurrences) <= configInspectorMaxLines {
			occurrences = append(occurrences, included.inspectorOccurrences...)
			if captureEditLines {
				for _, line := range included.editLines {
					line.indent += len(indent)
					editLines = append(editLines, line)
				}
			}
		}
	}

	if inspection != nil && len(sources) > configInspectorMaxLines {
		// A nested expansion may stop collection first. Report the root's
		// complete line count for this failure once normal loading finishes.
		if inspection.failure.Code == "" || (depth == 0 && inspection.failure.Code == "expanded-lines") {
			inspection.failure = configInspectorFailure{"expanded-lines", len(sources), configInspectorMaxLines}
		}
		occurrences = nil
		editLines = nil
	}

	return &parsedYAMLConfig{
		Contents:             bytes.Join(expandedLines, []byte("\n")),
		Includes:             includes,
		Sources:              sources,
		inspector:            inspection,
		inspectorOccurrences: occurrences,
		editLines:            editLines,
	}, nil
}

type configWatchOptions struct {
	inspect     func() bool
	coordinate  func(func())
	watchStatus func(bool)
	consume     func(*parsedYAMLConfig) (configWatchConsumption, *parsedYAMLConfig)
	guard       func(func() error) error
}

func configFilesWatcherWithSources(
	mainFilePath string,
	lastParsed *parsedYAMLConfig,
	onChange func(newParsed *parsedYAMLConfig),
	onErr func(error),
	observe ...func() bool,
) (func() error, error) {
	options := configWatchOptions{}
	if len(observe) != 0 {
		options.inspect = observe[0]
	}
	return watchConfigFiles(mainFilePath, lastParsed, func(parsed *parsedYAMLConfig) error {
		onChange(parsed)
		return nil
	}, onErr, options)
}

func watchConfigFiles(
	mainFilePath string,
	lastParsed *parsedYAMLConfig,
	onChange func(newParsed *parsedYAMLConfig) error,
	onErr func(error),
	options configWatchOptions,
) (func() error, error) {
	mainFileAbsPath, err := filepath.Abs(mainFilePath)
	if err != nil {
		return nil, fmt.Errorf("getting absolute path of main file: %w", err)
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("creating watcher: %w", err)
	}

	var targets map[string]struct{}
	setWatchStatus := func(healthy bool) {
		if options.watchStatus != nil {
			options.watchStatus(healthy)
		}
	}
	updateWatches := func(includes map[string]struct{}) bool {
		files := make(map[string]struct{}, len(includes)+1)
		for name := range includes {
			files[name] = struct{}{}
		}
		files[mainFileAbsPath] = struct{}{}
		registrations := maps.Clone(files)
		for name := range files {
			// A file watch follows the original inode, including symlink
			// targets. Its directory also signals replacement and recreation.
			for dir := filepath.Dir(name); ; dir = filepath.Dir(dir) {
				registrations[dir] = struct{}{}
				if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) || dir == filepath.Dir(dir) {
					break
				}
			}
		}
		targets = registrations

		registered := make(map[string]struct{})
		for _, name := range watcher.WatchList() {
			if _, wanted := registrations[name]; !wanted {
				if err := watcher.Remove(name); err != nil && !errors.Is(err, fsnotify.ErrNonExistentWatch) {
					slog.Warn("Could not remove configuration watcher registration", "path", name, "error", err)
				}
			} else {
				registered[name] = struct{}{}
			}
		}
		healthy := true
		for name := range registrations {
			if _, exists := registered[name]; exists {
				continue
			}
			if err := watcher.Add(name); err != nil {
				healthy = false
				if !errors.Is(err, os.ErrNotExist) {
					slog.Warn("Could not add configuration watcher registration", "path", name, "error", err)
				}
			}
		}
		return healthy
	}
	setWatchStatus(updateWatches(lastParsed.Includes))

	const debounceDuration = 500 * time.Millisecond
	const maxRetry = 4 * time.Second
	stopRequested := make(chan struct{})
	observe := func() error {
		observed := make(map[string]struct{})
		var current *parsedYAMLConfig
		var err error
		if options.inspect != nil && options.inspect() {
			current, err = readConfigIncludesWithProvenance(mainFilePath, observed, nil)
		} else {
			current, err = recursiveParseYAMLIncludesWithSources(mainFilePath, observed, 0)
		}
		if err != nil {
			// The walk records an include edge before opening its target.
			// Watch newly referenced files even if they do not exist yet.
			maps.Copy(observed, lastParsed.Includes)
			updateWatches(observed)
			setWatchStatus(false)
			onErr(&configWatcherReloadError{cause: err})
			return nil
		}

		setWatchStatus(updateWatches(current.Includes))
		consumed := configWatchUnconsumed
		if options.consume != nil {
			var published *parsedYAMLConfig
			consumed, published = options.consume(current)
			if published != nil {
				// An external writer may restore the old bytes before the
				// watcher observes an Apply. Compare with the runtime image.
				lastParsed = &parsedYAMLConfig{Contents: published.Contents, Includes: published.Includes}
			}
		}
		if consumed == configWatchHeld {
			return nil
		}
		sameContents := bytes.Equal(lastParsed.Contents, current.Contents)
		if !sameContents && current.inspector != nil && current.inspector.failure.Code == "" {
			sameContents = inspectorOnlyStandaloneCommentsChanged(lastParsed.Contents, current.Contents)
		}
		if consumed == configWatchUnconsumed && (!sameContents || current.inspector != nil) {
			current.inspectorSourceOnly = sameContents
			if err := onChange(current); err != nil {
				watched := maps.Clone(current.Includes)
				maps.Copy(watched, lastParsed.Includes)
				setWatchStatus(updateWatches(watched))
				return err
			}
		}
		lastParsed = &parsedYAMLConfig{Contents: current.Contents, Includes: current.Includes}
		return nil
	}
	observeCoordinated := func() (result error) {
		// Lock ordering is generation coordinator, then filesystem lock(s).
		// No filesystem lock is held while scheduling or waiting for a retry.
		run := func() {
			select {
			case <-stopRequested:
				return
			default:
			}
			if options.guard != nil {
				result = options.guard(observe)
			} else {
				result = observe()
			}
		}
		if options.coordinate != nil {
			options.coordinate(run)
		} else {
			run()
		}
		return result
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer setWatchStatus(false)
		timer := time.NewTimer(debounceDuration)
		timer.Stop()
		defer timer.Stop()
		var ready <-chan time.Time
		schedule := func(delay time.Duration) { timer.Reset(delay); ready = timer.C }
		retry := debounceDuration
		for {
			select {
			case <-stopRequested:
				return
			case <-ready:
				ready = nil
				if err := observeCoordinated(); errors.Is(err, errConfigEditConflict) {
					schedule(retry)
					retry = min(2*retry, maxRetry)
				} else {
					retry = debounceDuration
				}
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if !event.Has(fsnotify.Write | fsnotify.Create | fsnotify.Rename | fsnotify.Remove) {
					continue
				}
				_, relevant := targets[event.Name]
				if relevant && retry == debounceDuration {
					schedule(debounceDuration)
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				// Linux can invalidate an inode watch before fsnotify handles
				// the move notification. The parent directory still reports
				// the replacement. Recheck registrations without marking a
				// successful editor exchange unavailable in that window.
				if !errors.Is(err, syscall.EINVAL) || !slices.Contains(watcher.WatchList(), filepath.Dir(mainFileAbsPath)) {
					onErr(fmt.Errorf("watcher error: %w", err))
					setWatchStatus(false)
				}
				if ready == nil {
					schedule(debounceDuration)
				}
			}
		}
	}()

	var stopOnce sync.Once
	var stopErr error
	return func() error {
		stopOnce.Do(func() {
			close(stopRequested)
			stopErr = watcher.Close()
			<-done
		})
		return stopErr
	}, nil
}

func configFilesWatcher(
	mainFilePath string,
	lastContents []byte,
	lastIncludes map[string]struct{},
	onChange func(newContents []byte),
	onErr func(error),
) (func() error, error) {
	return configFilesWatcherWithSources(
		mainFilePath,
		&parsedYAMLConfig{
			Contents: lastContents,
			Includes: lastIncludes,
		},
		func(newParsed *parsedYAMLConfig) {
			onChange(newParsed.Contents)
		},
		onErr,
	)
}

func yamlMappingValue(node *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, nil
	}

	for i := 0; i+1 < len(node.Content); i += 2 {
		keyNode := node.Content[i]
		if keyNode.Value == key {
			return keyNode, node.Content[i+1]
		}
	}

	return nil, nil
}

func parseWidgetSemanticSources(node *yaml.Node) []configWidgetSemanticSources {
	if node == nil || node.Kind != yaml.SequenceNode {
		return nil
	}

	sources := make([]configWidgetSemanticSources, 0, len(node.Content))
	for _, widgetNode := range node.Content {
		source := configWidgetSemanticSources{line: widgetNode.Line}

		if _, templateNode := yamlMappingValue(widgetNode, "template"); templateNode != nil &&
			templateNode.Kind == yaml.ScalarNode &&
			templateNode.Style == yaml.LiteralStyle {
			source.template = templateNode.Line
		}

		if _, children := yamlMappingValue(widgetNode, "widgets"); children != nil {
			source.widgets = parseWidgetSemanticSources(children)
		}

		sources = append(sources, source)
	}

	return sources
}

func parseConfigSemanticSources(contents []byte) (*configSemanticSources, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(contents, &document); err != nil {
		return nil, err
	}

	sources := &configSemanticSources{
		users:               make(map[string]int),
		authGroup:           make(map[string]int),
		widgetDefaultType:   make(map[string]int),
		themePreset:         make(map[string]int),
		authAccessDashboard: make(map[string]int),
		dashboard:           make(map[string]int),
	}

	if len(document.Content) == 0 {
		return sources, nil
	}

	root := document.Content[0]
	sources.root = root.Line

	if key, server := yamlMappingValue(root, "server"); server != nil {
		sources.server = key.Line
		if key, _ := yamlMappingValue(server, "config-inspector"); key != nil {
			sources.serverConfigInspector = key.Line
		}
		if key, value := yamlMappingValue(server, "assets-path"); value != nil {
			sources.assetsPath = key.Line
		}
		if key, personalState := yamlMappingValue(server, "personal-state"); personalState != nil {
			sources.personalState = key.Line
			if key, value := yamlMappingValue(personalState, "path"); value != nil {
				sources.personalStatePath = key.Line
			}
		}
	}

	if key, analytics := yamlMappingValue(root, "analytics"); analytics != nil {
		sources.analytics = key.Line
		if key, value := yamlMappingValue(analytics, "provider"); value != nil {
			sources.analyticsProvider = key.Line
		}
		if key, value := yamlMappingValue(analytics, "endpoint"); value != nil {
			sources.analyticsEndpoint = key.Line
		}
	}

	if key, auth := yamlMappingValue(root, "auth"); auth != nil {
		sources.auth = key.Line
		if key, _ := yamlMappingValue(auth, "config-inspector"); key != nil {
			sources.authConfigInspector = key.Line
		}
		if key, _ := yamlMappingValue(auth, "config-inspector-writers"); key != nil {
			sources.authConfigInspectorWriters = key.Line
		}
		if key, value := yamlMappingValue(auth, "secret-key"); value != nil {
			sources.authSecret = key.Line
		}
		if usersKey, users := yamlMappingValue(auth, "users"); users != nil {
			sources.authUsers = usersKey.Line
			if users.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(users.Content); i += 2 {
					keyNode := users.Content[i]
					sources.users[keyNode.Value] = keyNode.Line
				}
			}
		}
		if groupsKey, groups := yamlMappingValue(auth, "groups"); groups != nil {
			sources.authGroups = groupsKey.Line
			if groups.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(groups.Content); i += 2 {
					keyNode := groups.Content[i]
					sources.authGroup[keyNode.Value] = keyNode.Line
				}
			}
		}
		if accessKey, access := yamlMappingValue(auth, "access"); access != nil {
			sources.authAccess = accessKey.Line
			if dashboardsKey, dashboards := yamlMappingValue(access, "dashboards"); dashboards != nil {
				sources.authAccessDashboards = dashboardsKey.Line
				if dashboards.Kind == yaml.MappingNode {
					for i := 0; i+1 < len(dashboards.Content); i += 2 {
						keyNode := dashboards.Content[i]
						sources.authAccessDashboard[keyNode.Value] = keyNode.Line
					}
				}
			}
		}
		if oidcKey, oidc := yamlMappingValue(auth, "oidc"); oidc != nil {
			sources.authOIDC = oidcKey.Line
			if key, value := yamlMappingValue(oidc, "issuer"); value != nil {
				sources.authOIDCIssuer = key.Line
			}
			if key, value := yamlMappingValue(oidc, "client-id"); value != nil {
				sources.authOIDCClientID = key.Line
			}
			if key, value := yamlMappingValue(oidc, "client-secret"); value != nil {
				sources.authOIDCSecret = key.Line
			}
			if key, value := yamlMappingValue(oidc, "redirect-url"); value != nil {
				sources.authOIDCRedirect = key.Line
			}
		}
	}

	if key, widgetDefaults := yamlMappingValue(root, "widget-defaults"); widgetDefaults != nil {
		sources.widgetDefaults = key.Line
		if globalKey, global := yamlMappingValue(widgetDefaults, "global"); global != nil {
			sources.widgetDefaultsGlobal = globalKey.Line
		}
		if _, types := yamlMappingValue(widgetDefaults, "types"); types != nil && types.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(types.Content); i += 2 {
				keyNode := types.Content[i]
				sources.widgetDefaultType[keyNode.Value] = keyNode.Line
			}
		}
	}

	if key, theme := yamlMappingValue(root, "theme"); theme != nil {
		sources.theme = key.Line
		if presetsKey, presets := yamlMappingValue(theme, "presets"); presets != nil {
			sources.themePresets = presetsKey.Line
			if presets.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(presets.Content); i += 2 {
					keyNode := presets.Content[i]
					sources.themePreset[keyNode.Value] = keyNode.Line
				}
			}
		}
	}

	if _, footer := yamlMappingValue(root, "footer-micro-widgets"); footer != nil {
		if _, left := yamlMappingValue(footer, "left"); left != nil && left.Kind == yaml.SequenceNode {
			sources.footerMicroLeft = make([]int, 0, len(left.Content))
			for _, item := range left.Content {
				sources.footerMicroLeft = append(sources.footerMicroLeft, item.Line)
			}
		}
		if _, right := yamlMappingValue(footer, "right"); right != nil && right.Kind == yaml.SequenceNode {
			sources.footerMicroRight = make([]int, 0, len(right.Content))
			for _, item := range right.Content {
				sources.footerMicroRight = append(sources.footerMicroRight, item.Line)
			}
		}
	}

	if key, dashboards := yamlMappingValue(root, "dashboards"); dashboards != nil {
		sources.dashboards = key.Line
		if dashboards.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(dashboards.Content); i += 2 {
				keyNode := dashboards.Content[i]
				sources.dashboard[keyNode.Value] = keyNode.Line
			}
		}
	}

	if key, pages := yamlMappingValue(root, "pages"); pages != nil {
		sources.pages = key.Line
		if pages.Kind == yaml.SequenceNode {
			sources.page = make([]configPageSemanticSources, 0, len(pages.Content))
			for _, pageNode := range pages.Content {
				pageSource := configPageSemanticSources{line: pageNode.Line}

				if key, value := yamlMappingValue(pageNode, "name"); value != nil {
					pageSource.name = key.Line
				}
				if key, value := yamlMappingValue(pageNode, "slug"); value != nil {
					pageSource.slug = key.Line
				}
				if key, value := yamlMappingValue(pageNode, "width"); value != nil {
					pageSource.width = key.Line
				}
				if key, value := yamlMappingValue(pageNode, "desktop-navigation-width"); value != nil {
					pageSource.desktopNavigationWidth = key.Line
				}
				if key, pageTheme := yamlMappingValue(pageNode, "theme"); pageTheme != nil {
					pageSource.theme = key.Line
				}
				if _, headWidgets := yamlMappingValue(pageNode, "head-widgets"); headWidgets != nil {
					pageSource.headWidgets = parseWidgetSemanticSources(headWidgets)
				}
				if _, bottomWidgets := yamlMappingValue(pageNode, "bottom-widgets"); bottomWidgets != nil {
					pageSource.bottomWidgets = parseWidgetSemanticSources(bottomWidgets)
				}
				if columnsKey, columns := yamlMappingValue(pageNode, "columns"); columns != nil {
					pageSource.columns = columnsKey.Line
					if columns.Kind == yaml.SequenceNode {
						pageSource.column = make([]configColumnSemanticSources, 0, len(columns.Content))
						for _, columnNode := range columns.Content {
							columnSource := configColumnSemanticSources{line: columnNode.Line}
							if key, value := yamlMappingValue(columnNode, "size"); value != nil {
								columnSource.size = key.Line
							}
							if _, widgets := yamlMappingValue(columnNode, "widgets"); widgets != nil {
								columnSource.widgets = parseWidgetSemanticSources(widgets)
							}
							pageSource.column = append(pageSource.column, columnSource)
						}
					}
				}

				sources.page = append(sources.page, pageSource)
			}
		}
	}

	return sources, nil
}

func semanticConfigDiagnostic(
	parsed *parsedYAMLConfig,
	generatedLine int,
	err error,
) error {
	if err == nil || generatedLine < 1 {
		return err
	}

	source, found := parsed.sourceLocation(generatedLine)
	if !found {
		return err
	}

	return &configDiagnostic{
		File:    source.File,
		Line:    source.Line,
		Message: err.Error(),
		cause:   err,
	}
}

func semanticSourceLine(lines ...int) int {
	for _, line := range lines {
		if line > 0 {
			return line
		}
	}
	return 0
}

func validateStatusBarPlacement(widgetList widgets, widgetSources []configWidgetSemanticSources, allowDirect bool) (int, error) {
	for i := range widgetList {
		candidate := widgetList[i]
		source := widgetSourceAt(widgetSources, i)

		if candidate.GetType() == "status-bar" && !allowDirect {
			return source.line, errors.New("status-bar widget can only be used directly in head-widgets or bottom-widgets")
		}

		container, ok := candidate.(widgetContainer)
		if !ok {
			continue
		}

		if line, err := validateStatusBarPlacement(container.childWidgets(), source.widgets, false); err != nil {
			return semanticSourceLine(line, source.line), err
		}
	}

	return 0, nil
}

func configPageDescription(page *page, index int) string {
	if page != nil && strings.TrimSpace(page.Title) != "" {
		return fmt.Sprintf("page %q", page.Title)
	}
	return fmt.Sprintf("page %d", index+1)
}

func validateAuthorizationConfig(
	config *config,
	parsed *parsedYAMLConfig,
	sources *configSemanticSources,
) error {
	if len(config.Auth.Access.Dashboards) == 0 {
		return nil
	}

	diagnostic := func(line int, err error) error {
		return semanticConfigDiagnostic(parsed, line, err)
	}

	rootLine := 0
	authLine := 0
	accessLine := 0
	accessDashboardsLine := 0
	if sources != nil {
		rootLine = sources.root
		authLine = semanticSourceLine(sources.auth, rootLine)
		accessLine = semanticSourceLine(sources.authAccess, authLine)
		accessDashboardsLine = semanticSourceLine(sources.authAccessDashboards, accessLine)
	}

	authConfigured := len(config.Auth.Users) > 0 || config.Auth.OIDC.configured() || config.Auth.Guest.Enabled
	if !authConfigured {
		return diagnostic(
			accessLine,
			errors.New("auth access requires local users or OIDC authentication to be configured"),
		)
	}

	if len(config.Dashboards.keys) == 0 {
		return diagnostic(
			accessDashboardsLine,
			errors.New("auth access dashboards requires dashboards configuration"),
		)
	}

	for groupName, group := range config.Auth.Groups {
		line := authLine
		if sources != nil {
			line = semanticSourceLine(sources.authGroup[groupName], sources.authGroups, authLine)
		}

		if strings.TrimSpace(groupName) == "" {
			return diagnostic(line, errors.New("auth group has no name"))
		}
		if len(group.Users) == 0 {
			return diagnostic(line, fmt.Errorf("auth group %q has no users", groupName))
		}

		seenUsers := make(map[string]struct{}, len(group.Users))
		for _, identity := range group.Users {
			if strings.TrimSpace(identity) == "" {
				return diagnostic(line, fmt.Errorf("auth group %q contains an empty user", groupName))
			}
			if _, exists := seenUsers[identity]; exists {
				return diagnostic(
					line,
					fmt.Errorf("auth group %q contains duplicate user %q", groupName, identity),
				)
			}
			seenUsers[identity] = struct{}{}
		}
	}

	for dashboardName, rule := range config.Auth.Access.Dashboards {
		line := accessDashboardsLine
		if sources != nil {
			line = semanticSourceLine(
				sources.authAccessDashboard[dashboardName],
				sources.authAccessDashboards,
				sources.authAccess,
				sources.auth,
				rootLine,
			)
		}

		if _, exists := config.Dashboards.Get(dashboardName); !exists {
			return diagnostic(
				line,
				fmt.Errorf("auth access references unknown dashboard %q", dashboardName),
			)
		}

		if len(rule.Users) == 0 && len(rule.Groups) == 0 {
			return diagnostic(
				line,
				fmt.Errorf("auth access dashboard %q has no users or groups", dashboardName),
			)
		}

		if len(rule.Pages) > 0 {
			configuredPages := make(map[string]struct{})
			for _, pageName := range config.Dashboards.data[dashboardName] {
				configuredPages[pageName] = struct{}{}
			}
			seenPages := make(map[string]struct{}, len(rule.Pages))
			for _, pageName := range rule.Pages {
				if _, exists := configuredPages[pageName]; !exists {
					return diagnostic(line, fmt.Errorf("auth access dashboard %q references page %q outside that dashboard", dashboardName, pageName))
				}
				if _, duplicate := seenPages[pageName]; duplicate {
					return diagnostic(line, fmt.Errorf("auth access dashboard %q contains duplicate page %q", dashboardName, pageName))
				}
				seenPages[pageName] = struct{}{}
			}
		}

		seenUsers := make(map[string]struct{}, len(rule.Users))
		for _, identity := range rule.Users {
			if strings.TrimSpace(identity) == "" {
				return diagnostic(
					line,
					fmt.Errorf("auth access dashboard %q contains an empty user", dashboardName),
				)
			}
			if _, exists := seenUsers[identity]; exists {
				return diagnostic(
					line,
					fmt.Errorf(
						"auth access dashboard %q contains duplicate user %q",
						dashboardName,
						identity,
					),
				)
			}
			seenUsers[identity] = struct{}{}
		}

		seenGroups := make(map[string]struct{}, len(rule.Groups))
		for _, groupName := range rule.Groups {
			if strings.TrimSpace(groupName) == "" {
				return diagnostic(
					line,
					fmt.Errorf("auth access dashboard %q contains an empty group", dashboardName),
				)
			}
			if _, exists := seenGroups[groupName]; exists {
				return diagnostic(
					line,
					fmt.Errorf(
						"auth access dashboard %q contains duplicate group %q",
						dashboardName,
						groupName,
					),
				)
			}
			if _, exists := config.Auth.Groups[groupName]; !exists {
				return diagnostic(
					line,
					fmt.Errorf(
						"auth access dashboard %q references unknown group %q",
						dashboardName,
						groupName,
					),
				)
			}
			seenGroups[groupName] = struct{}{}
		}
	}

	return nil
}

// validateGuestConfig rejects incomplete grants before any guest session can be issued.
func validateGuestConfig(config *config) error {
	guest := config.Auth.Guest
	if !guest.Enabled {
		if len(guest.Dashboards) > 0 {
			return errors.New("auth guest dashboards requires enabled: true")
		}
		return nil
	}
	if len(guest.Dashboards) == 0 {
		return errors.New("auth guest requires at least one dashboard grant")
	}
	if len(config.Dashboards.keys) == 0 {
		return errors.New("auth guest requires dashboards configuration")
	}
	for name, pages := range guest.Dashboards {
		configured, exists := config.Dashboards.Get(name)
		if !exists {
			return fmt.Errorf("auth guest references unknown dashboard %q", name)
		}
		allowed := make(map[string]struct{}, len(configured))
		for _, page := range configured {
			allowed[page] = struct{}{}
		}
		seen := make(map[string]struct{}, len(pages))
		for _, page := range pages {
			if _, exists := allowed[page]; !exists {
				return fmt.Errorf("auth guest dashboard %q references page %q outside that dashboard", name, page)
			}
			if _, duplicate := seen[page]; duplicate {
				return fmt.Errorf("auth guest dashboard %q contains duplicate page %q", name, page)
			}
			seen[page] = struct{}{}
		}
	}
	return nil
}

func isConfigStateValid(config *config) error {
	return isConfigStateValidWithSources(config, nil, nil)
}

func isConfigStateValidWithSources(
	config *config,
	parsed *parsedYAMLConfig,
	sources *configSemanticSources,
) error {
	diagnostic := func(line int, err error) error {
		return semanticConfigDiagnostic(parsed, line, err)
	}

	rootLine := 0
	if sources != nil {
		rootLine = sources.root
	}

	if len(config.Pages) == 0 {
		line := rootLine
		if sources != nil {
			line = semanticSourceLine(sources.pages, rootLine)
		}
		return diagnostic(line, fmt.Errorf("no pages configured"))
	}

	if len(config.Dashboards.keys) > 0 {
		if _, exists := config.Dashboards.Get("Default"); !exists {
			line := rootLine
			if sources != nil {
				line = semanticSourceLine(sources.dashboards, rootLine)
			}
			return diagnostic(line, fmt.Errorf("dashboards configuration requires a Default dashboard"))
		}

		for dashboardName, pageSlugs := range config.Dashboards.Items() {
			line := rootLine
			if sources != nil {
				line = semanticSourceLine(sources.dashboard[dashboardName], sources.dashboards, rootLine)
			}

			if strings.TrimSpace(dashboardName) == "" {
				return diagnostic(line, fmt.Errorf("dashboard has no name"))
			}

			if len(pageSlugs) == 0 {
				return diagnostic(line, fmt.Errorf("dashboard %q has no pages", dashboardName))
			}

			seenPageSlugs := make(map[string]struct{}, len(pageSlugs))
			for _, pageSlug := range pageSlugs {
				if strings.TrimSpace(pageSlug) == "" {
					return diagnostic(line, fmt.Errorf("dashboard %q contains an empty page slug", dashboardName))
				}

				if _, exists := seenPageSlugs[pageSlug]; exists {
					return diagnostic(line, fmt.Errorf("dashboard %q contains duplicate page slug %q", dashboardName, pageSlug))
				}

				seenPageSlugs[pageSlug] = struct{}{}
			}
		}
	}

	if len(config.Server.ResourceProxy.AllowedOrigins) > 0 {
		seenOrigins := make(map[string]struct{}, len(config.Server.ResourceProxy.AllowedOrigins))
		for _, configuredOrigin := range config.Server.ResourceProxy.AllowedOrigins {
			normalized, err := normalizeResourceProxyOrigin(configuredOrigin)
			if err != nil {
				if strings.TrimSpace(configuredOrigin) == "" {
					return diagnostic(rootLine, fmt.Errorf("server resource-proxy allowed-origins contains an empty origin"))
				}
				return diagnostic(rootLine, fmt.Errorf("server resource-proxy origin %w", err))
			}
			if _, exists := seenOrigins[normalized]; exists {
				return diagnostic(rootLine, fmt.Errorf("server resource-proxy allowed-origins contains duplicate origin %q", configuredOrigin))
			}
			seenOrigins[normalized] = struct{}{}
		}
	}

	if len(config.Server.TrustedProxies) > 0 {
		if !config.Server.Proxied {
			return diagnostic(rootLine, fmt.Errorf("server trusted-proxies requires proxied to be enabled"))
		}

		for _, trustedProxy := range config.Server.TrustedProxies {
			if _, _, err := parseTrustedProxy(trustedProxy); err != nil {
				return diagnostic(rootLine, err)
			}
		}
	}

	authConfigured := len(config.Auth.Users) > 0 || config.Auth.OIDC.configured() || config.Auth.Guest.Enabled
	if authConfigured && config.Auth.SecretKey == "" {
		line := rootLine
		if sources != nil {
			line = semanticSourceLine(sources.auth, rootLine)
		}
		return diagnostic(line, fmt.Errorf("secret-key must be set when authentication is configured"))
	}

	if config.Auth.OIDC.configured() {
		oidcLine := rootLine
		if sources != nil {
			oidcLine = semanticSourceLine(sources.authOIDC, sources.auth, rootLine)
		}

		if config.Auth.OIDC.Issuer == "" {
			return diagnostic(oidcLine, fmt.Errorf("OIDC issuer must be set"))
		}
		if config.Auth.OIDC.ClientID == "" {
			line := oidcLine
			if sources != nil {
				line = semanticSourceLine(sources.authOIDCClientID, sources.authOIDC, sources.auth, rootLine)
			}
			return diagnostic(line, fmt.Errorf("OIDC client-id must be set"))
		}
		if config.Auth.OIDC.ClientSecret == "" {
			line := oidcLine
			if sources != nil {
				line = semanticSourceLine(sources.authOIDCSecret, sources.authOIDC, sources.auth, rootLine)
			}
			return diagnostic(line, fmt.Errorf("OIDC client-secret must be set"))
		}

		issuerURL, err := url.Parse(config.Auth.OIDC.Issuer)
		if err != nil || issuerURL.Scheme != "https" || issuerURL.Host == "" {
			line := oidcLine
			if sources != nil {
				line = semanticSourceLine(sources.authOIDCIssuer, sources.authOIDC, sources.auth, rootLine)
			}
			return diagnostic(line, fmt.Errorf("OIDC issuer must be an absolute HTTPS URL"))
		}

		if config.Auth.OIDC.RedirectURL != "" {
			redirectURL, err := url.Parse(config.Auth.OIDC.RedirectURL)
			if err != nil || redirectURL.Scheme != "https" || redirectURL.Host == "" {
				line := oidcLine
				if sources != nil {
					line = semanticSourceLine(sources.authOIDCRedirect, sources.authOIDC, sources.auth, rootLine)
				}
				return diagnostic(line, fmt.Errorf("OIDC redirect-url must be an absolute HTTPS URL"))
			}
		}

		allowedUsers := make(map[string]struct{}, len(config.Auth.OIDC.AllowedUsers))
		for _, allowedUser := range config.Auth.OIDC.AllowedUsers {
			normalized := normalizeOIDCEmail(allowedUser)
			if normalized == "" {
				return diagnostic(oidcLine, fmt.Errorf("OIDC allowed-users entries must not be empty"))
			}
			if _, exists := allowedUsers[normalized]; exists {
				return diagnostic(oidcLine, fmt.Errorf("OIDC allowed-users contains duplicate user %q", allowedUser))
			}
			allowedUsers[normalized] = struct{}{}
		}
	}

	for username := range config.Auth.Users {
		line := rootLine
		if sources != nil {
			line = semanticSourceLine(sources.users[username], sources.authUsers, sources.auth, rootLine)
		}

		if username == "" {
			return diagnostic(line, fmt.Errorf("user has no name"))
		}

		if len(username) < 3 {
			return diagnostic(line, errors.New("usernames must be at least 3 characters"))
		}

		user := config.Auth.Users[username]

		if user == nil {
			return diagnostic(line, fmt.Errorf("user %s must have a password or a password-hash set", username))
		}
		if user.Password == "" {
			if user.PasswordHashString == "" {
				return diagnostic(line, fmt.Errorf("user %s must have a password or a password-hash set", username))
			}
		} else if len(user.Password) < 6 {
			return diagnostic(line, fmt.Errorf("the password for %s must be at least 6 characters", username))
		} else if len([]byte(user.Password)) > 72 {
			return diagnostic(line, fmt.Errorf("the password for %s must be at most 72 bytes", username))
		}
	}

	if err := validateGuestConfig(config); err != nil {
		return diagnostic(rootLine, err)
	}

	if err := validateAuthorizationConfig(config, parsed, sources); err != nil {
		return err
	}

	if config.Server.PersonalState.Enabled {
		line := rootLine
		pathLine := rootLine
		if sources != nil {
			line = semanticSourceLine(sources.personalState, sources.server, rootLine)
			pathLine = semanticSourceLine(sources.personalStatePath, line)
		}
		if len(config.Auth.Users) == 0 && !config.Auth.OIDC.configured() {
			return diagnostic(line, errors.New("server personal-state requires authentication"))
		}
		if strings.TrimSpace(config.Server.PersonalState.Path) == "" {
			return diagnostic(pathLine, errors.New("server personal-state path is required when enabled"))
		}
		if !filepath.IsAbs(config.Server.PersonalState.Path) {
			return diagnostic(pathLine, errors.New("server personal-state path must be absolute"))
		}
	}

	for i := range config.Pages {
		page := &config.Pages[i]
		pageDescription := configPageDescription(page, i)

		var pageSource configPageSemanticSources
		if sources != nil && i < len(sources.page) {
			pageSource = sources.page[i]
		}
		pagesLine := rootLine
		if sources != nil {
			pagesLine = semanticSourceLine(sources.pages, rootLine)
		}
		pageLine := semanticSourceLine(pageSource.line, pagesLine)

		if line, err := validateStatusBarPlacement(page.HeadWidgets, pageSource.headWidgets, true); err != nil {
			return diagnostic(semanticSourceLine(line, pageLine), err)
		}

		if line, err := validateStatusBarPlacement(page.BottomWidgets, pageSource.bottomWidgets, true); err != nil {
			return diagnostic(semanticSourceLine(line, pageLine), err)
		}

		if page.Title == "" {
			return diagnostic(
				semanticSourceLine(pageSource.name, pageLine),
				fmt.Errorf("page %d has no name", i+1),
			)
		}

		if page.Width != "" && !configChoiceAllowed(page, "width", page.Width) {
			return diagnostic(
				semanticSourceLine(pageSource.width, pageLine),
				fmt.Errorf("%s: width can only be either wide, slim or default", pageDescription),
			)
		}

		if page.DesktopNavigationWidth != "" {
			if !configChoiceAllowed(page, "desktop-navigation-width", page.DesktopNavigationWidth) {
				return diagnostic(
					semanticSourceLine(pageSource.desktopNavigationWidth, pageLine),
					fmt.Errorf("%s: desktop-navigation-width can only be either wide, slim or default", pageDescription),
				)
			}
		}

		if len(page.Columns) == 0 {
			return diagnostic(
				semanticSourceLine(pageSource.columns, pageLine),
				fmt.Errorf("%s has no columns", pageDescription),
			)
		}

		if page.Width == "slim" {
			if len(page.Columns) > 2 {
				return diagnostic(
					semanticSourceLine(pageSource.columns, pageLine),
					fmt.Errorf("%s is slim and cannot have more than 2 columns", pageDescription),
				)
			}
		} else {
			if len(page.Columns) > 3 {
				return diagnostic(
					semanticSourceLine(pageSource.columns, pageLine),
					fmt.Errorf("%s has more than 3 columns", pageDescription),
				)
			}
		}

		columnSizesCount := make(map[string]int)

		for j := range page.Columns {
			column := &page.Columns[j]

			var columnSource configColumnSemanticSources
			if j < len(pageSource.column) {
				columnSource = pageSource.column[j]
			}
			columnLine := semanticSourceLine(columnSource.line, pageSource.columns, pageLine)

			if line, err := validateStatusBarPlacement(column.Widgets, columnSource.widgets, false); err != nil {
				return diagnostic(semanticSourceLine(line, columnLine), err)
			}

			if column.Size != "small" && column.Size != "medium" && column.Size != "full" {
				return diagnostic(
					semanticSourceLine(columnSource.size, columnLine),
					fmt.Errorf("column %d of %s: size can only be either small, medium or full", j+1, pageDescription),
				)
			}

			columnSizesCount[column.Size]++
		}

		full := columnSizesCount["full"]
		medium := columnSizesCount["medium"]

		if medium == 0 {
			if full > 2 || full == 0 {
				return diagnostic(
					semanticSourceLine(pageSource.columns, pageLine),
					fmt.Errorf("%s must have either 1 or 2 full width columns", pageDescription),
				)
			}
			continue
		}

		if !validColumnMix(len(page.Columns), full, medium) {
			return diagnostic(
				semanticSourceLine(pageSource.columns, pageLine),
				fmt.Errorf("%s has an invalid column layout", pageDescription),
			)
		}

	}

	return nil
}

func validColumnMix(count, full, medium int) bool {
	return medium == 0 && full >= 1 && full <= 2 ||
		count == 3 && medium == 3 || count == 2 && medium == 1 && full == 1
}

// Read-only way to store ordered maps from a YAML structure
type orderedYAMLMap[K comparable, V any] struct {
	keys []K
	data map[K]V
}

func newOrderedYAMLMap[K comparable, V any](keys []K, values []V) (*orderedYAMLMap[K, V], error) {
	if len(keys) != len(values) {
		return nil, fmt.Errorf("keys and values must have the same length")
	}

	om := &orderedYAMLMap[K, V]{
		keys: make([]K, len(keys)),
		data: make(map[K]V, len(keys)),
	}

	copy(om.keys, keys)

	for i := range keys {
		om.data[keys[i]] = values[i]
	}

	return om, nil
}

func (om *orderedYAMLMap[K, V]) Items() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for _, key := range om.keys {
			value, ok := om.data[key]
			if !ok {
				continue
			}
			if !yield(key, value) {
				return
			}
		}
	}
}

func (om *orderedYAMLMap[K, V]) Get(key K) (V, bool) {
	value, ok := om.data[key]
	return value, ok
}

func (self *orderedYAMLMap[K, V]) Merge(other *orderedYAMLMap[K, V]) *orderedYAMLMap[K, V] {
	merged := &orderedYAMLMap[K, V]{
		keys: make([]K, 0, len(self.keys)+len(other.keys)),
		data: make(map[K]V, len(self.data)+len(other.data)),
	}

	merged.keys = append(merged.keys, self.keys...)
	maps.Copy(merged.data, self.data)

	for _, key := range other.keys {
		if _, exists := self.data[key]; !exists {
			merged.keys = append(merged.keys, key)
		}
	}
	maps.Copy(merged.data, other.data)

	return merged
}

func (om *orderedYAMLMap[K, V]) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("orderedMap: expected mapping node, got %d", node.Kind)
	}

	if len(node.Content)%2 != 0 {
		return fmt.Errorf("orderedMap: expected even number of content items, got %d", len(node.Content))
	}

	om.keys = make([]K, len(node.Content)/2)
	om.data = make(map[K]V, len(node.Content)/2)

	for i := 0; i < len(node.Content); i += 2 {
		keyNode := node.Content[i]
		valueNode := node.Content[i+1]

		var key K
		if err := keyNode.Decode(&key); err != nil {
			return fmt.Errorf("orderedMap: decoding key: %w", err)
		}

		if _, ok := om.data[key]; ok {
			return fmt.Errorf("orderedMap: duplicate key %v", key)
		}

		var value V
		if err := valueNode.Decode(&value); err != nil {
			return fmt.Errorf("orderedMap: decoding value: %w", err)
		}

		(*om).keys[i/2] = key
		(*om).data[key] = value
	}

	return nil
}
