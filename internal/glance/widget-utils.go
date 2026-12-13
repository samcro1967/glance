package glance

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	errNoContent      = errors.New("failed to retrieve any content")
	errPartialContent = errors.New("failed to retrieve some of the content")
)

const (
	defaultClientTimeout               = 5 * time.Second
	defaultHTTPResponseBodyLimit int64 = 32 * 1024 * 1024
)

var defaultHTTPTransport = &http.Transport{
	MaxIdleConnsPerHost: 10,
	IdleConnTimeout:     90 * time.Second,
	Proxy:               editorProviderProxy,
}

var defaultInsecureHTTPTransport = func() *http.Transport {
	transport := defaultHTTPTransport.Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	return transport
}()

var defaultHTTPClient = &http.Client{
	Transport: observeHTTPTransport(defaultHTTPTransport),
	Timeout:   defaultClientTimeout,
}

var defaultInsecureHTTPClient = &http.Client{
	Transport: observeHTTPTransport(defaultInsecureHTTPTransport),
	Timeout:   defaultClientTimeout,
}

func newHTTPClient(timeout durationField, allowInsecure bool) *http.Client {
	baseClient := ternary(allowInsecure, defaultInsecureHTTPClient, defaultHTTPClient)
	client := *baseClient

	client.Timeout = resolveHTTPRequestTimeout(timeout)
	client.CheckRedirect = checkHTTPRequestRedirect

	return &client
}

// Keep the original response available without issuing a new request or
// allowing a redirect to change its destination or method.
func stopHTTPRequestRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

type requestDoer interface {
	Do(*http.Request) (*http.Response, error)
}

var glanceUserAgentString = "Glance/" + buildVersion + " +https://github.com/samcro1967/glance"
var userAgentPersistentVersion atomic.Int32

func getBrowserUserAgentHeader() string {
	if rand.IntN(2000) == 0 {
		userAgentPersistentVersion.Store(rand.Int32N(5))
	}

	version := strconv.Itoa(148 + int(userAgentPersistentVersion.Load()))
	return "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:" + version + ".0) Gecko/20100101 Firefox/" + version + ".0"
}

func setBrowserUserAgentHeader(request *http.Request) {
	request.Header.Set("User-Agent", getBrowserUserAgentHeader())
}

type httpResponseTooLargeError struct {
	Limit int64
}

func (err *httpResponseTooLargeError) Error() string {
	return fmt.Sprintf("HTTP response body exceeds %d byte limit", err.Limit)
}

type providerAuthenticationError struct {
	Message string
}

func (err *providerAuthenticationError) Error() string { return err.Message }

type httpStatusError struct {
	StatusCode int
	Status     string
}

func (err *httpStatusError) Error() string {
	if err.Status != "" {
		return fmt.Sprintf("unexpected HTTP status %s", err.Status)
	}

	return fmt.Sprintf("unexpected HTTP status %d", err.StatusCode)
}

func unexpectedHTTPStatusError(response *http.Response) error {
	if response == nil {
		return errors.New("unexpected HTTP response")
	}

	return &httpStatusError{
		StatusCode: response.StatusCode,
		Status:     response.Status,
	}
}

type refreshFailureClass string

const (
	refreshFailureUnknown        refreshFailureClass = "unknown"
	refreshFailureCancelled      refreshFailureClass = "cancelled"
	refreshFailureTransient      refreshFailureClass = "transient"
	refreshFailureRateLimited    refreshFailureClass = "rate-limit"
	refreshFailureAuthentication refreshFailureClass = "authentication"
	refreshFailureAuthorization  refreshFailureClass = "authorization"
	refreshFailureRequest        refreshFailureClass = "request"
	refreshFailureMalformed      refreshFailureClass = "malformed"
)

func classifyRefreshFailure(err error) refreshFailureClass {
	if err == nil {
		return refreshFailureUnknown
	}

	if errors.Is(err, context.Canceled) {
		return refreshFailureCancelled
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return refreshFailureTransient
	}

	var authErr *providerAuthenticationError
	if errors.As(err, &authErr) {
		return refreshFailureAuthentication
	}

	var statusErr *httpStatusError
	if errors.As(err, &statusErr) {
		switch statusErr.StatusCode {
		case http.StatusRequestTimeout:
			return refreshFailureTransient
		case http.StatusTooManyRequests:
			return refreshFailureRateLimited
		case http.StatusUnauthorized:
			return refreshFailureAuthentication
		case http.StatusForbidden:
			return refreshFailureAuthorization
		}

		if statusErr.StatusCode >= 500 && statusErr.StatusCode <= 599 {
			return refreshFailureTransient
		}

		if statusErr.StatusCode >= 400 && statusErr.StatusCode <= 499 {
			return refreshFailureRequest
		}
	}

	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return refreshFailureTransient
	}

	var netErr net.Error
	if errors.As(err, &netErr) {
		return refreshFailureTransient
	}

	var jsonSyntaxErr *json.SyntaxError
	if errors.As(err, &jsonSyntaxErr) {
		return refreshFailureMalformed
	}

	var xmlSyntaxErr *xml.SyntaxError
	if errors.As(err, &xmlSyntaxErr) {
		return refreshFailureMalformed
	}

	var responseTooLargeErr *httpResponseTooLargeError
	if errors.As(err, &responseTooLargeErr) {
		return refreshFailureMalformed
	}

	return refreshFailureUnknown
}

func refreshFailureRetryable(err error) bool {
	switch classifyRefreshFailure(err) {
	case refreshFailureCancelled,
		refreshFailureRateLimited,
		refreshFailureAuthentication,
		refreshFailureAuthorization,
		refreshFailureRequest:
		return false
	default:
		return true
	}
}

// Keep classification/unwrap behavior while removing URL-bearing client errors
// from every public error string, including joined partial-provider failures.
type safeHTTPError struct {
	cause   error
	message string
}

func (e *safeHTTPError) Error() string { return e.message }
func (e *safeHTTPError) Unwrap() error { return e.cause }

func safeHTTPTransportError(err error) error {
	if err == nil {
		return nil
	}
	if _, safe := err.(*safeHTTPError); safe {
		return err
	}
	message := err.Error()
	var redact func(error)
	redact = func(current error) {
		if current == nil {
			return
		}
		if clientError, ok := current.(*url.Error); ok && clientError.Err != nil {
			message = strings.ReplaceAll(message, clientError.Error(), safeHTTPTransportError(clientError.Err).Error())
			return
		}
		if joined, ok := current.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				redact(child)
			}
		} else if wrapped, ok := current.(interface{ Unwrap() error }); ok {
			redact(wrapped.Unwrap())
		}
	}
	redact(err)
	if message == err.Error() {
		return err
	}
	return &safeHTTPError{cause: err, message: message}
}

func contentFetchError(
	classification error,
	failed int,
	total int,
	resource string,
	cause error,
) error {
	if cause == nil {
		return fmt.Errorf(
			"%w: failed %d of %d %s",
			classification,
			failed,
			total,
			resource,
		)
	}

	return fmt.Errorf(
		"%w: failed %d of %d %s; first failure: %w",
		classification,
		failed,
		total,
		resource,
		cause,
	)
}

func readHTTPResponseBody(body io.Reader, limit int64) ([]byte, error) {
	limited := io.LimitReader(body, limit+1)

	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}

	if int64(len(data)) > limit {
		return nil, &httpResponseTooLargeError{Limit: limit}
	}

	return data, nil
}

func readDefaultHTTPResponseBody(body io.Reader) ([]byte, error) {
	return readHTTPResponseBody(body, defaultHTTPResponseBodyLimit)
}

func decodeDefaultHTTPJSON(body io.Reader, target any) error {
	data, err := readDefaultHTTPResponseBody(body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func fetchHTTPResponseBody(client requestDoer, request *http.Request) ([]byte, error) {
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf(
			"sending HTTP request: %w",
			safeHTTPTransportError(err),
		)
	}
	defer func() { _ = response.Body.Close() }()

	body, err := readDefaultHTTPResponseBody(response.Body)
	if err != nil {
		return nil, fmt.Errorf("reading HTTP response: %w", err)
	}

	if response.StatusCode != http.StatusOK {
		return nil, unexpectedHTTPStatusError(response)
	}

	return body, nil
}

func decodeJsonFromRequest[T any](client requestDoer, request *http.Request) (T, error) {
	var result T

	body, err := fetchHTTPResponseBody(client, request)
	if err != nil {
		return result, err
	}

	if err := json.Unmarshal(body, &result); err != nil {
		return result, fmt.Errorf("decoding JSON response: %w", err)
	}

	return result, nil
}

func decodeJsonFromRequestTask[T any](client requestDoer) func(*http.Request) (T, error) {
	return func(request *http.Request) (T, error) {
		return decodeJsonFromRequest[T](client, request)
	}
}

func decodeXmlFromRequest[T any](client requestDoer, request *http.Request) (T, error) {
	var result T

	body, err := fetchHTTPResponseBody(client, request)
	if err != nil {
		return result, err
	}

	if err := xml.Unmarshal(body, &result); err != nil {
		return result, fmt.Errorf("decoding XML response: %w", err)
	}

	return result, nil
}

type cachedEntry[T any] struct {
	value     T
	timestamp time.Time
}

type workerPoolTask[I any, O any] struct {
	index  int
	input  I
	output O
	err    error
}

type workerPoolJob[I any, O any] struct {
	data    []I
	workers int
	task    func(I) (O, error)
	ctx     context.Context
}

const defaultNumWorkers = 10

func (job *workerPoolJob[I, O]) withWorkers(workers int) *workerPoolJob[I, O] {
	if workers == 0 {
		job.workers = defaultNumWorkers
	} else {
		job.workers = min(workers, len(job.data))
	}

	return job
}

func (job *workerPoolJob[I, O]) withContext(ctx context.Context) *workerPoolJob[I, O] {
	if ctx != nil {
		job.ctx = ctx
	}

	return job
}

func newJob[I any, O any](task func(I) (O, error), data []I) *workerPoolJob[I, O] {
	return &workerPoolJob[I, O]{
		workers: defaultNumWorkers,
		task:    task,
		data:    data,
		ctx:     context.Background(),
	}
}

func workerPoolDo[I any, O any](job *workerPoolJob[I, O]) ([]O, []error, error) {
	results := make([]O, len(job.data))
	errs := make([]error, len(job.data))

	if len(job.data) == 0 {
		return results, errs, job.ctx.Err()
	}

	if err := job.ctx.Err(); err != nil {
		return results, errs, err
	}

	if len(job.data) == 1 {
		select {
		case <-job.ctx.Done():
			return results, errs, job.ctx.Err()
		default:
		}

		results[0], errs[0] = job.task(job.data[0])
		return results, errs, job.ctx.Err()
	}

	tasksQueue := make(chan *workerPoolTask[I, O])
	resultsQueue := make(chan *workerPoolTask[I, O])

	var workersWG sync.WaitGroup

	for range job.workers {
		workersWG.Add(1)

		go func() {
			defer workersWG.Done()

			for {
				select {
				case <-job.ctx.Done():
					return

				case task, ok := <-tasksQueue:
					if !ok {
						return
					}

					if job.ctx.Err() != nil {
						return
					}

					task.output, task.err = job.task(task.input)

					select {
					case resultsQueue <- task:
					case <-job.ctx.Done():
						return
					}
				}
			}
		}()
	}

	go func() {
		defer close(tasksQueue)

		for i := range job.data {
			task := &workerPoolTask[I, O]{
				index: i,
				input: job.data[i],
			}

			select {
			case tasksQueue <- task:
			case <-job.ctx.Done():
				return
			}
		}
	}()

	go func() {
		workersWG.Wait()
		close(resultsQueue)
	}()

	for task := range resultsQueue {
		errs[task.index] = task.err
		results[task.index] = task.output
	}

	return results, errs, job.ctx.Err()
}

// resolveHTTPRequestTimeout returns the configured positive request budget.
// Zero (including explicit 0s) uses the bounded shared default, never infinity.
func resolveHTTPRequestTimeout(timeout durationField) time.Duration {
	if timeout > 0 {
		return time.Duration(timeout)
	}
	return defaultClientTimeout
}

// newProviderHTTPClient keeps the existing provider helper calls valid while
// allowing widget-owned requests to pass their resolved timeout explicitly.
// Provider helpers accept at most one timeout; omission uses the shared default.
func newProviderHTTPClient(timeouts ...durationField) *http.Client {
	var timeout durationField
	if len(timeouts) > 0 {
		timeout = timeouts[0]
	}
	return newHTTPClient(timeout, false)
}

// Identify an HTTP representation before adding cached response validators.
func httpResourceRequestKey(request *http.Request, timeout durationField, allowInsecure bool, additionalIdentity ...string) [32]byte {
	var builder strings.Builder
	if editorProviderNetworkFor(request.Context()) != nil {
		builder.WriteByte(0)
	}
	for _, part := range []string{request.Method, request.URL.String(), strconv.FormatInt(int64(resolveHTTPRequestTimeout(timeout)), 10), strconv.FormatBool(allowInsecure)} {
		builder.WriteString(part)
		builder.WriteByte(0)
	}
	for _, part := range additionalIdentity {
		builder.WriteString(part)
		builder.WriteByte(0)
	}
	keys := make([]string, 0, len(request.Header))
	for key := range request.Header {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteByte(0)
		values := append([]string(nil), request.Header.Values(key)...)
		sort.Strings(values)
		for _, value := range values {
			builder.WriteString(value)
			builder.WriteByte(0)
		}
	}
	return sha256.Sum256([]byte(builder.String()))
}

// resourceTimeoutPolicy normalizes explicit default/zero budgets to one cache
// identity. Different effective budgets must not share an in-flight request.
func resourceTimeoutPolicy(timeouts ...durationField) durationField {
	var timeout durationField
	if len(timeouts) > 0 {
		timeout = timeouts[0]
	}
	resolved := resolveHTTPRequestTimeout(timeout)
	if resolved == defaultClientTimeout {
		return 0
	}
	return durationField(resolved)
}

// resourceTimeoutKey includes the effective budget in string resource keys.
// Length-prefixing prevents delimiter-containing resource names from colliding.
func resourceTimeoutKey(resource string, timeouts ...durationField) string {
	return fmt.Sprintf("%d:%s:%d", len(resource), resource, resourceTimeoutPolicy(timeouts...))
}
