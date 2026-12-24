package glance

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"golang.org/x/net/html"

	"gopkg.in/yaml.v3"
)

var customAPIWidgetTemplate = mustParseTemplate("custom-api.html", "widget-base.html")

type customAPITemplateParseError struct {
	line  int
	cause error
}

func (e *customAPITemplateParseError) Error() string {
	if e == nil || e.cause == nil {
		return "parsing template"
	}

	return fmt.Sprintf("parsing template: %v", e.cause)
}

func (e *customAPITemplateParseError) Unwrap() error {
	if e == nil {
		return nil
	}

	return e.cause
}

func parseCustomAPITemplateErrorLine(message string) int {
	const prefix = "template: :"

	if !strings.HasPrefix(message, prefix) {
		return 0
	}

	remainder := strings.TrimPrefix(message, prefix)
	colon := strings.IndexByte(remainder, ':')
	if colon <= 0 {
		return 0
	}

	line, err := strconv.Atoi(remainder[:colon])
	if err != nil || line < 1 {
		return 0
	}

	if strings.TrimSpace(remainder[colon+1:]) == "" {
		return 0
	}

	return line
}

// Needs to be exported for the YAML unmarshaler to work
type CustomAPIRequest struct {
	URL                string               `yaml:"url"`
	AllowInsecure      bool                 `yaml:"allow-insecure"`
	FollowRedirects    *bool                `yaml:"follow-redirects"`
	Headers            map[string]string    `yaml:"headers"`
	Parameters         queryParametersField `yaml:"parameters"`
	Method             string               `yaml:"method"`
	BodyType           string               `yaml:"body-type"`
	Body               any                  `yaml:"body"`
	SkipJSONValidation bool                 `yaml:"skip-json-validation"`
	BasicAuth          struct {
		Username string `yaml:"username"`
		Password string `yaml:"password"`
	} `yaml:"basic-auth"`
	bodyReader       io.ReadSeeker        `yaml:"-"`
	httpRequest      *http.Request        `yaml:"-"`
	Timeout          durationField        `yaml:"timeout"`
	configuredFields yamlConfiguredFields `yaml:"-"`
}

type customAPISubrequests map[string]*CustomAPIRequest

func (requests *customAPISubrequests) UnmarshalYAML(node *yaml.Node) error {
	if node == nil || node.Kind != yaml.MappingNode {
		return node.Decode((*map[string]*CustomAPIRequest)(requests))
	}

	decoded := make(customAPISubrequests, len(node.Content)/2)

	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i].Value
		valueNode := node.Content[i+1]

		request := &CustomAPIRequest{}
		if err := valueNode.Decode(request); err != nil {
			return err
		}

		request.configuredFields = yamlMappingFields(valueNode)
		decoded[key] = request
	}

	*requests = decoded
	return nil
}

// statusBarCustomAPIItem is the locked compact item contract accepted when a
// Custom API widget is embedded directly in a Status Bar. Keeping this
// contract separate from the general Custom API template model prevents
// presentation-specific arbitrary JSON handling from leaking into Status Bar.
type statusBarCustomAPIItem struct {
	Icon1 string `json:"icon1,omitempty"`
	URL   string `json:"url,omitempty"`
	Line1 string `json:"line1"`
	Line2 string `json:"line2,omitempty"`
	Icon2 string `json:"icon2,omitempty"`
}

type customAPIWidget struct {
	widgetBase               `yaml:",inline"`
	*CustomAPIRequest        `yaml:",inline"`                      // the primary request
	Subrequests              customAPISubrequests                  `yaml:"subrequests" editor-semantic:"named-settings-leaves"`
	Options                  customAPIOptions                      `yaml:"options"`
	Template                 string                                `yaml:"template" editor-required:"true"`
	EditorTemplateJSONFields []string                              `yaml:"editor-template-json-fields" editor:"protected"`
	ExpandedTemplate         string                                `yaml:"expanded-template"`
	Frameless                bool                                  `yaml:"frameless"`
	Tables                   map[string]customAPIPresentationTable `yaml:"tables" editor-semantic:"named-settings"`
	Charts                   map[string]customAPIPresentationChart `yaml:"charts" editor-semantic:"named-settings"`
	PresentationJSON         template.JS                           `yaml:"-"`
	compiledTemplate         *template.Template                    `yaml:"-"`
	compiledExpandedTemplate *template.Template                    `yaml:"-"`
	CompiledHTML             template.HTML                         `yaml:"-"`
	CompiledExpandedHTML     template.HTML                         `yaml:"-"`
	Stale                    bool                                  `yaml:"-"`
	LastSuccessfulUpdate     time.Time                             `yaml:"-"`

	statusBarCompactMode  bool                     `yaml:"-"`
	StatusBarCompactItems []statusBarCustomAPIItem `yaml:"-"`
}

func (widget *customAPIWidget) initialize() error {
	widget.withTitle("Custom API").withCacheDuration(1 * time.Hour)
	widget.ExpandedView = false

	if err := widget.CustomAPIRequest.initialize(); err != nil {
		return fmt.Errorf("initializing primary request: %w", err)
	}

	if widget.statusBarCompactMode {
		if len(widget.Subrequests) != 0 {
			return errors.New("subrequests are not supported inside a status-bar")
		}
		if len(widget.Tables) != 0 {
			return errors.New("tables are not supported inside a status-bar")
		}
		if len(widget.Charts) != 0 {
			return errors.New("charts are not supported inside a status-bar")
		}
		if len(widget.Options) != 0 {
			return errors.New("options are not supported inside a status-bar")
		}
		if widget.Template != "" {
			return errors.New("template is not supported inside a status-bar")
		}
		if widget.ExpandedTemplate != "" {
			return errors.New("expanded-template is not supported inside a status-bar")
		}
		if widget.CustomAPIRequest != nil && widget.SkipJSONValidation {
			return errors.New("skip-json-validation is not supported inside a status-bar")
		}
		// An ordinary template may render without a primary request. Compact
		// mode must fetch its locked JSON envelope, so an omitted request is a
		// configuration error rather than a nil dereference or refresh failure.
		if widget.CustomAPIRequest == nil || widget.CustomAPIRequest.URL == "" {
			return errors.New("url is required for compact custom-api")
		}

		return nil
	}

	for key := range widget.Subrequests {
		if err := widget.Subrequests[key].initialize(); err != nil {
			return fmt.Errorf("initializing subrequest %q: %w", key, err)
		}
	}

	if err := normalizeCustomAPIPresentationTables(widget.Tables); err != nil {
		return fmt.Errorf("invalid table presentation configuration: %w", err)
	}

	if err := normalizeCustomAPIPresentationCharts(widget.Charts); err != nil {
		return fmt.Errorf("invalid chart presentation configuration: %w", err)
	}

	presentationJSON, err := customAPIPresentationJSON(widget.Tables, widget.Charts)
	if err != nil {
		return err
	}
	widget.PresentationJSON = presentationJSON

	if widget.Template == "" {
		return errors.New("template is required")
	}

	compiledTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(widget.Template)
	if err != nil {
		return &customAPITemplateParseError{
			line:  parseCustomAPITemplateErrorLine(err.Error()),
			cause: err,
		}
	}

	widget.compiledTemplate = compiledTemplate

	widget.ExpandedView = widget.ExpandedTemplate != ""
	if widget.ExpandedView {
		compiledExpandedTemplate, err := template.New("").Funcs(customAPITemplateFuncs).Parse(widget.ExpandedTemplate)
		if err != nil {
			return &customAPITemplateParseError{
				line:  parseCustomAPITemplateErrorLine(err.Error()),
				cause: err,
			}
		}
		widget.compiledExpandedTemplate = compiledExpandedTemplate
	}

	return nil
}

// fetchStatusBarCustomAPIItems fetches and strictly validates the locked
// Status Bar Custom API contract. Unknown fields, malformed types, missing
// items, and blank line1 values are rejected so producers cannot silently
// expand the presentation contract.
func fetchStatusBarCustomAPIItems(
	ctx context.Context,
	request *CustomAPIRequest,
) ([]statusBarCustomAPIItem, error) {
	response, err := fetchCustomAPIResponse(ctx, request)
	if err != nil {
		return nil, err
	}

	var rawEnvelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(response.Body), &rawEnvelope); err != nil {
		return nil, fmt.Errorf("decoding status-bar custom API response: %w", err)
	}

	if len(rawEnvelope) != 1 {
		return nil, errors.New("status-bar custom API response must contain only the items field")
	}

	rawItems, ok := rawEnvelope["items"]
	if !ok {
		return nil, errors.New("status-bar custom API response is missing items")
	}

	var rawItemList []json.RawMessage
	if err := json.Unmarshal(rawItems, &rawItemList); err != nil {
		return nil, errors.New("status-bar custom API items must be an array")
	}

	items := make([]statusBarCustomAPIItem, 0, len(rawItemList))

	for index, rawItem := range rawItemList {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rawItem, &fields); err != nil {
			return nil, fmt.Errorf(
				"status-bar custom API item %d must be an object",
				index,
			)
		}

		for field := range fields {
			switch field {
			case "icon1", "url", "line1", "line2", "icon2":
			default:
				return nil, fmt.Errorf(
					"status-bar custom API item %d contains unsupported field %q",
					index,
					field,
				)
			}
		}

		rawLine1, ok := fields["line1"]
		if !ok {
			return nil, fmt.Errorf(
				"status-bar custom API item %d is missing required field line1",
				index,
			)
		}

		decodeString := func(field string, raw json.RawMessage) (string, error) {
			if len(raw) == 0 || string(raw) == "null" {
				return "", fmt.Errorf(
					"status-bar custom API item %d field %s must be a string",
					index,
					field,
				)
			}

			var value string
			if err := json.Unmarshal(raw, &value); err != nil {
				return "", fmt.Errorf(
					"status-bar custom API item %d field %s must be a string",
					index,
					field,
				)
			}

			return value, nil
		}

		line1, err := decodeString("line1", rawLine1)
		if err != nil {
			return nil, err
		}

		if strings.TrimSpace(line1) == "" {
			return nil, fmt.Errorf(
				"status-bar custom API item %d field line1 must not be empty",
				index,
			)
		}

		item := statusBarCustomAPIItem{
			Line1: line1,
		}

		for field, target := range map[string]*string{
			"icon1": &item.Icon1,
			"url":   &item.URL,
			"line2": &item.Line2,
			"icon2": &item.Icon2,
		} {
			raw, exists := fields[field]
			if !exists {
				continue
			}

			value, err := decodeString(field, raw)
			if err != nil {
				return nil, err
			}

			*target = value
		}

		items = append(items, item)
	}

	return items, nil
}

func (widget *customAPIWidget) update(ctx context.Context) {
	if widget.statusBarCompactMode {
		items, err := fetchStatusBarCustomAPIItems(
			ctx,
			widget.CustomAPIRequest,
		)

		if err != nil {
			if !widget.LastSuccessfulUpdate.IsZero() {
				widget.Stale = true
			}

			widget.canContinueUpdateAfterHandlingErr(err)
			return
		}

		if !widget.canContinueUpdateAfterHandlingErr(nil) {
			return
		}

		widget.StatusBarCompactItems = items
		widget.LastSuccessfulUpdate = time.Now()
		widget.Stale = false
		return
	}

	data, err := fetchCustomAPITemplateData(
		ctx,
		widget.CustomAPIRequest,
		widget.Subrequests,
		widget.Options,
	)
	if err != nil {
		if !widget.LastSuccessfulUpdate.IsZero() {
			widget.Stale = true
		}

		widget.canContinueUpdateAfterHandlingErr(err)
		return
	}

	data.editorTemplateFields = widget.EditorTemplateJSONFields
	compiledHTML, err := renderCustomAPITemplate(
		ctx,
		data,
		widget.compiledTemplate,
		widget.Providers,
	)
	if err != nil {
		if !widget.LastSuccessfulUpdate.IsZero() {
			widget.Stale = true
		}

		widget.canContinueUpdateAfterHandlingErr(err)
		return
	}

	var compiledExpandedHTML template.HTML
	if widget.compiledExpandedTemplate != nil {
		compiledExpandedHTML, err = renderCustomAPITemplate(
			ctx,
			data,
			widget.compiledExpandedTemplate,
			widget.Providers,
		)
		if err != nil {
			if !widget.LastSuccessfulUpdate.IsZero() {
				widget.Stale = true
			}

			widget.canContinueUpdateAfterHandlingErr(err)
			return
		}
	}

	if !widget.canContinueUpdateAfterHandlingErr(nil) {
		return
	}

	widget.CompiledHTML = compiledHTML
	widget.CompiledExpandedHTML = compiledExpandedHTML
	widget.LastSuccessfulUpdate = time.Now()
	widget.Stale = false
}

func (widget *customAPIWidget) Render() template.HTML {
	return widget.renderTemplate(widget, customAPIWidgetTemplate)
}

func (widget *customAPIWidget) RenderExpanded() template.HTML {
	if widget.PresentationJSON == "" {
		return widget.CompiledExpandedHTML
	}

	return template.HTML(
		`<script type="application/json" data-glance-presentation-config>`+
			string(widget.PresentationJSON)+
			`</script>`,
	) + widget.CompiledExpandedHTML
}

type customAPIOptions map[string]any

func (o *customAPIOptions) StringOr(key, defaultValue string) string {
	return customAPIGetOptionOrDefault(*o, key, defaultValue)
}

func (o *customAPIOptions) IntOr(key string, defaultValue int) int {
	return customAPIGetOptionOrDefault(*o, key, defaultValue)
}

func (o *customAPIOptions) FloatOr(key string, defaultValue float64) float64 {
	if value, ok := (*o)[key].(int); ok {
		return float64(value)
	}
	return customAPIGetOptionOrDefault(*o, key, defaultValue)
}

func (o *customAPIOptions) BoolOr(key string, defaultValue bool) bool {
	return customAPIGetOptionOrDefault(*o, key, defaultValue)
}

func (o *customAPIOptions) JSON(key string) string {
	value, exists := (*o)[key]
	if !exists {
		panic(fmt.Sprintf("key %q does not exist in options", key))
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("marshaling %s: %v", key, err))
	}

	return string(encoded)
}

func customAPIGetOptionOrDefault[T any](o customAPIOptions, key string, defaultValue T) T {
	if value, exists := o[key]; exists {
		if typedValue, ok := value.(T); ok {
			return typedValue
		}
	}
	return defaultValue
}

func (req *CustomAPIRequest) initialize() error {
	if req == nil || req.URL == "" {
		return nil
	}

	if req.Body != nil {
		if req.Method == "" {
			req.Method = http.MethodPost
		}

		if req.BodyType == "" {
			req.BodyType = "json"
		}

		if req.BodyType != "json" && req.BodyType != "string" {
			return errors.New("invalid body type, must be either 'json' or 'string'")
		}

		switch req.BodyType {
		case "json":
			encoded, err := json.Marshal(req.Body)
			if err != nil {
				return fmt.Errorf("marshaling body: %w", err)
			}

			req.bodyReader = bytes.NewReader(encoded)
		case "string":
			bodyAsString, ok := req.Body.(string)
			if !ok {
				return errors.New("body must be a string when body-type is 'string'")
			}

			req.bodyReader = strings.NewReader(bodyAsString)
		}

	} else if req.Method == "" {
		req.Method = http.MethodGet
	}

	httpReq, err := http.NewRequest(strings.ToUpper(req.Method), req.URL, req.bodyReader)
	if err != nil {
		return err
	}

	if len(req.Parameters) > 0 {
		httpReq.URL.RawQuery = req.Parameters.toQueryString()
	}

	if req.BodyType == "json" {
		httpReq.Header.Set("Content-Type", "application/json")
	}

	for key, value := range req.Headers {
		httpReq.Header.Add(key, value)
	}

	if req.BasicAuth.Username != "" || req.BasicAuth.Password != "" {
		httpReq.SetBasicAuth(req.BasicAuth.Username, req.BasicAuth.Password)
	}

	req.httpRequest = httpReq

	return nil
}

type customAPIResponseData struct {
	JSON     decoratedGJSONResult
	Response *http.Response
	Body     string
}

type customAPITemplateData struct {
	*customAPIResponseData
	subrequests          map[string]*customAPIResponseData
	Options              customAPIOptions
	editorTemplateFields []string
}

// EditorValue returns scalar response text. The editor permits this method
// only for exact operator-declared paths, and html/template escapes results.
func (data *customAPITemplateData) EditorValue(path string) string {
	if data.customAPIResponseData == nil || !configEditTemplateJSONPath.MatchString(path) || !slices.Contains(data.editorTemplateFields, path) {
		return ""
	}
	value := data.JSON.Result.Get(path)
	switch value.Type {
	case gjson.String, gjson.Number, gjson.True, gjson.False:
		text := value.String()
		if len(text) <= 4096 {
			return text
		}
	}
	return ""
}

func (data *customAPITemplateData) JSONLines() []decoratedGJSONResult {
	result := make([]decoratedGJSONResult, 0, 5)

	gjson.ForEachLine(data.JSON.Raw, func(line gjson.Result) bool {
		result = append(result, decoratedGJSONResult{line})
		return true
	})

	return result
}

func (data *customAPITemplateData) Subrequest(key string) *customAPIResponseData {
	req, exists := data.subrequests[key]
	if !exists {
		// We have to panic here since there's nothing sensible we can return and the
		// lack of an error would cause requested data to return zero values which
		// would be confusing from the user's perspective. Go's template module
		// handles recovering from panics and will return the panic message as an
		// error during template execution.
		panic(fmt.Sprintf("subrequest with key %q has not been defined", key))
	}

	return req
}

func fetchCustomAPIResponse(ctx context.Context, req *CustomAPIRequest) (*customAPIResponseData, error) {
	if req == nil || req.URL == "" {
		return &customAPIResponseData{
			JSON:     decoratedGJSONResult{gjson.Result{}},
			Response: &http.Response{},
		}, nil
	}

	if req.bodyReader != nil {
		if _, err := req.bodyReader.Seek(0, io.SeekStart); err != nil {
			return nil, fmt.Errorf("resetting custom API request body: %w", err)
		}
	}

	client := newHTTPClient(req.Timeout, req.AllowInsecure)
	if req.FollowRedirects != nil && !*req.FollowRedirects {
		client.CheckRedirect = stopHTTPRequestRedirect
	}

	resp, err := client.Do(req.httpRequest.WithContext(ctx))
	if err != nil {
		return nil, safeHTTPTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := readDefaultHTTPResponseBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading custom API response: %w", err)
	}

	body := strings.TrimSpace(string(bodyBytes))

	// Preserve the documented ability for custom API templates to inspect and
	// render non-2xx responses. However, a non-2xx response with no body has
	// nothing useful for the template to consume and should be treated as a
	// failed refresh.
	if (resp.StatusCode < 200 || resp.StatusCode >= 300) && body == "" {
		return nil, unexpectedHTTPStatusError(resp)
	}

	if !req.SkipJSONValidation && body != "" && !gjson.Valid(body) {
		if 200 <= resp.StatusCode && resp.StatusCode < 300 {
			return nil, errors.New("invalid response JSON")
		}

		return nil, unexpectedHTTPStatusError(resp)
	}

	return &customAPIResponseData{
		JSON:     decoratedGJSONResult{gjson.Parse(body)},
		Response: resp,
		Body:     body,
	}, nil
}

func fetchCustomAPITemplateData(
	ctx context.Context,
	primaryReq *CustomAPIRequest,
	subReqs map[string]*CustomAPIRequest,
	options customAPIOptions,
) (*customAPITemplateData, error) {
	var primaryData *customAPIResponseData
	subData := make(map[string]*customAPIResponseData, len(subReqs))
	var err error

	if len(subReqs) == 0 {
		// If there are no subrequests, we can fetch the primary request in a much simpler way.
		primaryData, err = fetchCustomAPIResponse(ctx, primaryReq)
	} else {
		// If there are subrequests, fetch them concurrently and cancel the
		// remaining requests if any request fails. Deriving this context from
		// the widget refresh context also allows shutdown and config reload to
		// cancel the entire refresh.
		requestCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		type requestTask struct {
			key     string
			request *CustomAPIRequest
			primary bool
		}

		tasks := make([]requestTask, 0, len(subReqs)+1)
		tasks = append(tasks, requestTask{request: primaryReq, primary: true})
		for key, req := range subReqs {
			tasks = append(tasks, requestTask{key: key, request: req})
		}

		task := func(item requestTask) (*customAPIResponseData, error) {
			data, fetchErr := fetchCustomAPIResponse(requestCtx, item.request)
			if fetchErr != nil {
				cancel()
			}
			return data, fetchErr
		}

		results, errs, poolErr := workerPoolDo(
			newJob(task, tasks).withWorkers(widgetNestedConcurrency).withContext(requestCtx),
		)
		for i := range tasks {
			if errs[i] != nil && err == nil {
				err = errs[i]
			}
			if errs[i] != nil || results[i] == nil {
				continue
			}
			if tasks[i].primary {
				primaryData = results[i]
			} else {
				subData[tasks[i].key] = results[i]
			}
		}
		if err == nil && poolErr != nil {
			err = poolErr
		}
	}

	if err != nil {
		return nil, err
	}

	return &customAPITemplateData{
		customAPIResponseData: primaryData,
		subrequests:           subData,
		Options:               options,
	}, nil
}

func renderCustomAPITemplate(
	ctx context.Context,
	data *customAPITemplateData,
	tmpl *template.Template,
	providers ...*widgetProviders,
) (template.HTML, error) {
	emptyBody := template.HTML("")

	runtimeTemplate, err := tmpl.Clone()
	if err != nil {
		return emptyBody, fmt.Errorf("cloning custom API template: %w", err)
	}

	var providersForRefresh *widgetProviders
	if len(providers) > 0 {
		providersForRefresh = providers[0]
	}
	runtimeTemplate = runtimeTemplate.Funcs(customAPIRuntimeTemplateFuncs(ctx, providersForRefresh))

	var templateBuffer bytes.Buffer
	if err := runtimeTemplate.Execute(&templateBuffer, data); err != nil {
		return emptyBody, err
	}

	rendered := templateBuffer.String()

	primaryData := data.customAPIResponseData
	if primaryData != nil &&
		primaryData.Response != nil &&
		(primaryData.Response.StatusCode < http.StatusOK ||
			primaryData.Response.StatusCode >= http.StatusMultipleChoices) &&
		!customAPIHTMLHasVisibleText(rendered) {
		return emptyBody, &httpStatusError{
			StatusCode: primaryData.Response.StatusCode,
			Status:     primaryData.Response.Status,
		}
	}

	return template.HTML(rendered), nil
}

func fetchAndRenderCustomAPIRequest(
	ctx context.Context,
	primaryReq *CustomAPIRequest,
	subReqs map[string]*CustomAPIRequest,
	options customAPIOptions,
	tmpl *template.Template,
	providers ...*widgetProviders,
) (template.HTML, error) {
	data, err := fetchCustomAPITemplateData(ctx, primaryReq, subReqs, options)
	if err != nil {
		return template.HTML(""), err
	}

	return renderCustomAPITemplate(ctx, data, tmpl, providers...)
}

func customAPIRuntimeTemplateFuncs(ctx context.Context, providers *widgetProviders) template.FuncMap {
	proxyURL := func(rawURL string) (string, error) {
		if providers == nil || providers.resourceProxyURL == nil {
			return rawURL, nil
		}

		return providers.resourceProxyURL(rawURL)
	}

	return template.FuncMap{
		"proxyURL": proxyURL,
		"getResponse": func(req *CustomAPIRequest) (*customAPIResponseData, error) {
			if err := req.initialize(); err != nil {
				return nil, fmt.Errorf("initializing custom API template request: %w", err)
			}

			data, err := fetchCustomAPIResponse(ctx, req)
			if err != nil {
				return nil, fmt.Errorf("fetching response within custom API template: %w", err)
			}

			return data, nil
		},
	}
}

func customAPIHTMLHasVisibleText(value string) bool {
	document, err := html.Parse(strings.NewReader(value))
	if err != nil {
		return strings.TrimSpace(value) != ""
	}

	var hasVisibleText func(*html.Node) bool
	hasVisibleText = func(node *html.Node) bool {
		if node.Type == html.TextNode && strings.TrimSpace(node.Data) != "" {
			return true
		}

		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if hasVisibleText(child) {
				return true
			}
		}

		return false
	}

	return hasVisibleText(document)
}

type decoratedGJSONResult struct {
	gjson.Result
}

func gJsonResultArrayToDecoratedResultArray(results []gjson.Result) []decoratedGJSONResult {
	decoratedResults := make([]decoratedGJSONResult, len(results))

	for i, result := range results {
		decoratedResults[i] = decoratedGJSONResult{result}
	}

	return decoratedResults
}

func (r decoratedGJSONResult) Exists(key string) bool {
	return r.Result.Get(key).Exists()
}

func (r decoratedGJSONResult) Array(key string) []decoratedGJSONResult {
	if key == "" {
		return gJsonResultArrayToDecoratedResultArray(r.Result.Array())
	}

	return gJsonResultArrayToDecoratedResultArray(r.Result.Get(key).Array())
}

func (r decoratedGJSONResult) String(key string) string {
	if key == "" {
		return r.Result.String()
	}

	return r.Result.Get(key).String()
}

func (r decoratedGJSONResult) Int(key string) int {
	result := r.Result
	if key != "" {
		result = result.Get(key)
	}
	return customAPIToInt(result)
}

func (r decoratedGJSONResult) Float(key string) float64 {
	result := r.Result
	if key != "" {
		result = result.Get(key)
	}
	return customAPIToFloat(result)
}

func (r decoratedGJSONResult) Bool(key string) bool {
	if key == "" {
		return r.Result.Bool()
	}

	return r.Result.Get(key).Bool()
}

func (r decoratedGJSONResult) Get(key string) *decoratedGJSONResult {
	return &decoratedGJSONResult{r.Result.Get(key)}
}

func customAPIToFloat(value any) float64 {
	switch v := value.(type) {
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case uint:
		return float64(v)
	case uint64:
		return float64(v)
	case float32:
		return float64(v)
	case float64:
		return v
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "%")), 64)
		if err == nil {
			return parsed
		}
	case gjson.Result:
		if v.Type == gjson.String {
			return customAPIToFloat(v.String())
		}
		return v.Float()
	case decoratedGJSONResult:
		return customAPIToFloat(v.Result)
	case *decoratedGJSONResult:
		if v != nil {
			return customAPIToFloat(v.Result)
		}
	}
	return 0
}

func customAPIToInt(value any) int { return int(customAPIToFloat(value)) }

func customAPIDoMathOp[T int | float64](a, b T, op string) T {
	switch op {
	case "add":
		return a + b
	case "sub":
		return a - b
	case "mul":
		return a * b
	case "div":
		if b == 0 {
			return 0
		}
		return a / b
	}
	return 0
}

const customAPIRegexpCacheCapacity = 256

type customAPIRegexpCacheEntry struct {
	pattern string
	regex   *regexp.Regexp
}

type customAPIRegexpCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List
}

func newCustomAPIRegexpCache() *customAPIRegexpCache {
	return &customAPIRegexpCache{
		entries: make(map[string]*list.Element),
		order:   list.New(),
	}
}

func (c *customAPIRegexpCache) get(pattern string) *regexp.Regexp {
	c.mu.Lock()
	defer c.mu.Unlock()

	if element := c.entries[pattern]; element != nil {
		c.order.MoveToFront(element)
		return element.Value.(*customAPIRegexpCacheEntry).regex
	}

	regex := regexp.MustCompile(pattern)
	element := c.order.PushFront(&customAPIRegexpCacheEntry{
		pattern: pattern,
		regex:   regex,
	})
	c.entries[pattern] = element

	if c.order.Len() > customAPIRegexpCacheCapacity {
		oldest := c.order.Back()
		entry := oldest.Value.(*customAPIRegexpCacheEntry)
		delete(c.entries, entry.pattern)
		c.order.Remove(oldest)
	}

	return regex
}

func (c *customAPIRegexpCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

var customAPITemplateFuncs = func() template.FuncMap {
	regexpCache := newCustomAPIRegexpCache()

	getCachedRegexp := func(pattern string) *regexp.Regexp {
		return regexpCache.get(pattern)
	}

	doMathOpWithAny := func(a, b any, op string) any {
		switch at := a.(type) {
		case int:
			switch bt := b.(type) {
			case int:
				return customAPIDoMathOp(at, bt, op)
			case float64:
				return customAPIDoMathOp(float64(at), bt, op)
			default:
				return math.NaN()
			}
		case float64:
			switch bt := b.(type) {
			case int:
				return customAPIDoMathOp(at, float64(bt), op)
			case float64:
				return customAPIDoMathOp(at, bt, op)
			default:
				return math.NaN()
			}
		default:
			return math.NaN()
		}
	}

	funcs := template.FuncMap{
		"toFloat": customAPIToFloat,
		"toInt":   customAPIToInt,
		"add": func(a, b any) any {
			return doMathOpWithAny(a, b, "add")
		},
		"sub": func(a, b any) any {
			return doMathOpWithAny(a, b, "sub")
		},
		"mul": func(a, b any) any {
			return doMathOpWithAny(a, b, "mul")
		},
		"div": func(a, b any) any {
			return doMathOpWithAny(a, b, "div")
		},
		"mod": func(a, b int) int {
			if b == 0 {
				return 0
			}
			return a % b
		},
		"now": func() time.Time {
			return time.Now()
		},
		"offsetNow": func(offset string) time.Time {
			d, err := time.ParseDuration(offset)
			if err != nil {
				return time.Now()
			}
			return time.Now().Add(d)
		},
		"duration": func(str string) time.Duration {
			d, err := time.ParseDuration(str)
			if err != nil {
				return 0
			}

			return d
		},
		"parseTime": func(layout, value string) time.Time {
			return customAPIFuncParseTimeInLocation(layout, value, time.UTC)
		},
		"formatTime": customAPIFuncFormatTime,
		"parseLocalTime": func(layout, value string) time.Time {
			return customAPIFuncParseTimeInLocation(layout, value, time.Local)
		},
		"toRelativeTime": dynamicRelativeTimeAttrs,
		"parseRelativeTime": func(layout, value string) template.HTMLAttr {
			// Shorthand to do both of the above with a single function call
			return dynamicRelativeTimeAttrs(customAPIFuncParseTimeInLocation(layout, value, time.UTC))
		},
		"startOfDay": func(t time.Time) time.Time {
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
		},
		"endOfDay": func(t time.Time) time.Time {
			return time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, t.Location())
		},
		// The reason we flip the parameter order is so that you can chain multiple calls together like this:
		// {{ .JSON.String "foo" | trimPrefix "bar" | doSomethingElse }}
		// instead of doing this:
		// {{ trimPrefix (.JSON.String "foo") "bar" | doSomethingElse }}
		// since the piped value gets passed as the last argument to the function.
		"trimPrefix": func(prefix, s string) string {
			return strings.TrimPrefix(s, prefix)
		},
		"trimSuffix": func(suffix, s string) string {
			return strings.TrimSuffix(s, suffix)
		},
		"trimSpace": strings.TrimSpace,
		"toLower":   strings.ToLower,
		"toUpper":   strings.ToUpper,
		"equalFold": strings.EqualFold,
		"contains": func(substr, s string) bool {
			return strings.Contains(s, substr)
		},
		"hasPrefix": func(prefix, s string) bool {
			return strings.HasPrefix(s, prefix)
		},
		"hasSuffix": func(suffix, s string) bool {
			return strings.HasSuffix(s, suffix)
		},
		"split": func(sep, s string) []string {
			return strings.Split(s, sep)
		},
		"join": func(sep string, items []string) string {
			return strings.Join(items, sep)
		},
		"replaceAll": func(old, new, s string) string {
			return strings.ReplaceAll(s, old, new)
		},
		"replaceMatches": func(pattern, replacement, s string) string {
			if s == "" {
				return ""
			}

			return getCachedRegexp(pattern).ReplaceAllString(s, replacement)
		},
		"findMatch": func(pattern, s string) string {
			if s == "" {
				return ""
			}

			return getCachedRegexp(pattern).FindString(s)
		},
		"findSubmatch": func(pattern, s string) string {
			if s == "" {
				return ""
			}

			regex := getCachedRegexp(pattern)
			return itemAtIndexOrDefault(regex.FindStringSubmatch(s), 1, "")
		},
		"percentChange": percentChange,
		"sortByString": func(key, order string, results []decoratedGJSONResult) []decoratedGJSONResult {
			sort.Slice(results, func(a, b int) bool {
				if order == "asc" {
					return results[a].String(key) < results[b].String(key)
				}

				return results[a].String(key) > results[b].String(key)
			})

			return results
		},
		"sortByInt": func(key, order string, results []decoratedGJSONResult) []decoratedGJSONResult {
			sort.Slice(results, func(a, b int) bool {
				if order == "asc" {
					return results[a].Int(key) < results[b].Int(key)
				}

				return results[a].Int(key) > results[b].Int(key)
			})

			return results
		},
		"sortByFloat": func(key, order string, results []decoratedGJSONResult) []decoratedGJSONResult {
			sort.Slice(results, func(a, b int) bool {
				if order == "asc" {
					return results[a].Float(key) < results[b].Float(key)
				}

				return results[a].Float(key) > results[b].Float(key)
			})

			return results
		},
		"sortByTime": func(key, layout, order string, results []decoratedGJSONResult) []decoratedGJSONResult {
			sort.Slice(results, func(a, b int) bool {
				timeA := customAPIFuncParseTimeInLocation(layout, results[a].String(key), time.UTC)
				timeB := customAPIFuncParseTimeInLocation(layout, results[b].String(key), time.UTC)

				if order == "asc" {
					return timeA.Before(timeB)
				}

				return timeA.After(timeB)
			})

			return results
		},
		"concat": func(items ...string) string {
			return strings.Join(items, "")
		},
		"unique": func(key string, results []decoratedGJSONResult) []decoratedGJSONResult {
			seen := make(map[string]struct{})
			out := make([]decoratedGJSONResult, 0, len(results))
			for _, result := range results {
				val := result.String(key)
				if _, ok := seen[val]; !ok {
					seen[val] = struct{}{}
					out = append(out, result)
				}
			}
			return out
		},
		"newRequest": func(url string) *CustomAPIRequest {
			return &CustomAPIRequest{
				URL: url,
			}
		},
		"withMethod": func(method string, req *CustomAPIRequest) *CustomAPIRequest {
			req.Method = method
			return req
		},
		"withHeader": func(key, value string, req *CustomAPIRequest) *CustomAPIRequest {
			if req.Headers == nil {
				req.Headers = make(map[string]string)
			}
			req.Headers[key] = value
			return req
		},
		"withParameter": func(key, value string, req *CustomAPIRequest) *CustomAPIRequest {
			if req.Parameters == nil {
				req.Parameters = make(queryParametersField)
			}
			req.Parameters[key] = append(req.Parameters[key], value)
			return req
		},
		"withStringBody": func(body string, req *CustomAPIRequest) *CustomAPIRequest {
			req.Body = body
			req.BodyType = "string"
			return req
		},
		"withAllowInsecure": func(val any, req *CustomAPIRequest) *CustomAPIRequest {
			switch v := val.(type) {
			case bool:
				req.AllowInsecure = v
			case string:
				if strings.ToLower(v) == "true" {
					req.AllowInsecure = true
				}
			default:
				slog.Warn("withAllowInsecure called with non-boolean value, must be string or bool", "value", v)
			}

			return req
		},
		"withBasicAuth": func(username, password string, req *CustomAPIRequest) *CustomAPIRequest {
			req.BasicAuth.Username = username
			req.BasicAuth.Password = password
			return req
		},
		"getResponse": func(req *CustomAPIRequest) (*customAPIResponseData, error) {
			return nil, errors.New("getResponse requires an active custom API refresh context")
		},
		"proxyURL": func(rawURL string) (string, error) {
			return rawURL, nil
		},
	}

	for key, value := range globalTemplateFunctions {
		if _, exists := funcs[key]; !exists {
			funcs[key] = value
		}
	}

	for key, value := range customAPISproutTemplateFuncs() {
		if _, exists := funcs[key]; exists {
			panic("duplicate Custom API template function: " + key)
		}
		funcs[key] = value
	}

	return funcs
}()

func customAPIFuncFormatTime(layout string, t time.Time) string {
	switch strings.ToLower(layout) {
	case "unix":
		return strconv.FormatInt(t.Unix(), 10)
	case "rfc3339":
		layout = time.RFC3339
	case "rfc3339nano":
		layout = time.RFC3339Nano
	case "datetime":
		layout = time.DateTime
	case "dateonly":
		layout = time.DateOnly
	case "timeonly":
		layout = time.TimeOnly
	}

	return t.Format(layout)
}

func customAPIFuncParseTimeInLocation(layout, value string, loc *time.Location) time.Time {
	switch strings.ToLower(layout) {
	case "unix":
		asInt, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return time.Unix(0, 0).In(loc)
		}

		return time.Unix(asInt, 0).In(loc)
	case "rfc3339":
		layout = time.RFC3339
	case "rfc3339nano":
		layout = time.RFC3339Nano
	case "datetime":
		layout = time.DateTime
	case "dateonly":
		layout = time.DateOnly
	case "timeonly":
		layout = time.TimeOnly
	}

	parsed, err := time.ParseInLocation(layout, value, loc)
	if err != nil {
		return time.Unix(0, 0)
	}

	return parsed
}

func (widget *customAPIWidget) setDefaultTimeout(value durationField) {
	// A template-only widget has no primary HTTP request to inherit into.
	// Subrequests still inherit their own timeout below.
	if widget.CustomAPIRequest != nil && !widget.widgetBase.configuredFields["timeout"] {
		widget.Timeout = value
	}
	for _, request := range widget.Subrequests {
		if request != nil && !request.configuredFields["timeout"] {
			request.Timeout = value
		}
	}
}

func (widget *customAPIWidget) setDefaultAllowInsecure(value bool) {
	if widget.CustomAPIRequest == nil || widget.widgetBase.configuredFields["allow-insecure"] {
		return
	}
	widget.AllowInsecure = value
}

func (widget *customAPIWidget) setDefaultHeaders(value map[string]string) {
	if widget.CustomAPIRequest != nil {
		widget.Headers = mergeStringMaps(value, widget.Headers)
	}
}

func setCustomAPIRequestDefaultBasicAuth(request *CustomAPIRequest, value basicAuthDefaults) {
	if request == nil || request.configuredFields["basic-auth"] {
		return
	}

	request.BasicAuth.Username = value.Username
	request.BasicAuth.Password = value.Password
}

func (widget *customAPIWidget) setDefaultBasicAuth(value basicAuthDefaults) {
	if widget.CustomAPIRequest != nil {
		if !widget.widgetBase.configuredFields["basic-auth"] {
			widget.CustomAPIRequest.BasicAuth.Username = value.Username
			widget.CustomAPIRequest.BasicAuth.Password = value.Password
		}
	}

	for _, request := range widget.Subrequests {
		setCustomAPIRequestDefaultBasicAuth(request, value)
	}
}

func (widget *customAPIWidget) MicroItems(open bool) []statusBarCompactItem {
	return customAPIStatusBarCompactItems(widget, open)
}
