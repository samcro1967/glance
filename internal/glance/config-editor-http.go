package glance

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"time"
)

const configEditorMaxRequest = 32 * 1024

var configEditorRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

type configEditorSubmission struct {
	RequestID     string `json:"requestId"`
	BaseRevision  string `json:"baseRevision"`
	ConfirmShared bool   `json:"confirmShared,omitempty"`
	Operations    []struct {
		Handle string `json:"handle"`
		Value  any    `json:"value"`
		Reset  bool   `json:"reset,omitempty"`
	} `json:"operations"`
}

func (editor *configEditor) handle(w http.ResponseWriter, request *http.Request) {
	if id := request.PathValue("transaction"); id != "" {
		active := editor.server.activeApplication.Load()
		_, _, actor, _, denied := editor.accessApplication(active, request, false)
		if denied != 0 {
			writeConfigEditorResponse(w, denied, configEditorStatus{Outcome: "unavailable"})
			return
		}
		code, result := editor.lookup(actor, id)
		if editor.server.activeApplication.Load() != active {
			writeConfigEditorResponse(w, http.StatusConflict, configEditorStatus{Outcome: "conflict"})
			return
		}
		writeConfigEditorResponse(w, code, result)
		return
	}
	mutation := request.Method == http.MethodPost
	code, response := http.StatusBadRequest, any(configEditorStatus{Outcome: "rejected"})
	// Authorize before reading the network body. Repeat authorization under
	// the generation coordinator after decoding and before committing.
	editor.generation.coordinate(func() {
		_, _, _, _, code = editor.access(request, mutation)
	})
	if code != 0 {
		writeConfigEditorResponse(w, code, configEditorStatus{Outcome: "unavailable"})
		return
	}
	var submission configEditorSubmission
	var fingerprint [32]byte
	if mutation {
		var ok bool
		submission, fingerprint, ok = readConfigEditorSubmission(w, request)
		if !ok {
			writeConfigEditorResponse(w, http.StatusBadRequest, response)
			return
		}
	}
	editor.generation.coordinate(func() {
		active, session, actor, binding, denied := editor.access(request, mutation)
		if denied != 0 {
			code, response = denied, configEditorStatus{Outcome: "unavailable"}
			return
		}
		now := time.Now()
		if request.Pattern == "GET "+configEditorPath+"/availability" {
			code, response = editor.menuAvailability(active, now)
			return
		}
		editor.prune(now)
		switch {
		case mutation:
			code, response = editor.submit(active, request, submission, fingerprint, session, actor, binding, now)
		default:
			scope, base, retain, valid := parseConfigEditorScope(active, request)
			if !valid {
				code, response = http.StatusBadRequest, configEditorStatus{Outcome: "rejected"}
				return
			}
			scope.profiles = active.canUseConfigEditorPrivilege(session, configEditorProfilePrivilege)
			scope.accessRoute = active.canUseConfigEditorPrivilege(session, configEditorAccessRoutePrivilege)
			code, response = editor.capability(active, actor, binding, now, scope, base, retain)
		}
	})
	writeConfigEditorResponse(w, code, response)
}

func writeConfigEditorResponse(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func readConfigEditorSubmission(w http.ResponseWriter, request *http.Request) (configEditorSubmission, [32]byte, bool) {
	var submission configEditorSubmission
	var empty [32]byte
	contentTypes := request.Header.Values("Content-Type")
	if len(contentTypes) != 1 {
		return submission, empty, false
	}
	media, _, err := mime.ParseMediaType(contentTypes[0])
	if err != nil || media != "application/json" {
		return submission, empty, false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, request.Body, configEditorMaxRequest))
	if err != nil || !uniqueConfigEditorJSON(body) {
		return submission, empty, false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&submission); err != nil || !configEditorRequestID.MatchString(submission.RequestID) ||
		!configEditorRequestID.MatchString(submission.BaseRevision) || len(submission.Operations) == 0 || len(submission.Operations) > configEditMaxOperations {
		return submission, empty, false
	}
	seen := make(map[string]bool, len(submission.Operations))
	for _, operation := range submission.Operations {
		switch operation.Value.(type) {
		case bool, string, json.Number:
			if operation.Reset {
				return submission, empty, false
			}
		case []any:
			if operation.Reset || !validConfigEditCreationValue(operation.Value) {
				return submission, empty, false
			}
		case nil:
			if !operation.Reset {
				return submission, empty, false
			}
		default:
			return submission, empty, false
		}
		if !configEditorRequestID.MatchString(operation.Handle) || seen[operation.Handle] {
			return submission, empty, false
		}
		seen[operation.Handle] = true
	}
	return submission, sha256.Sum256(body), true
}

func uniqueConfigEditorJSON(body []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(body))
	var scan func(int) bool
	scan = func(depth int) bool {
		if depth > 2*configEditCreationDepth+6 {
			return false
		}
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		switch token {
		case json.Delim('{'):
			keys := make(map[string]bool)
			for decoder.More() {
				token, err := decoder.Token()
				key, ok := token.(string)
				// Recognize the exact protocol spelling. This also prevents
				// encoding/json's case-insensitive aliases from bypassing
				// duplicate member detection.
				if err != nil || !ok || keys[key] {
					return false
				}
				switch key {
				case "requestId", "baseRevision", "operations", "handle", "value", "reset", "confirmShared":
				default:
					return false
				}
				keys[key] = true
				if !scan(depth + 1) {
					return false
				}
			}
		case json.Delim('['):
			for decoder.More() {
				if !scan(depth + 1) {
					return false
				}
			}
		default:
			return true
		}
		_, err = decoder.Token()
		return err == nil
	}
	if !scan(0) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

func (editor *configEditor) lookup(actor [32]byte, id string) (int, any) {
	editor.resultsMu.RLock()
	defer editor.resultsMu.RUnlock()
	now := time.Now()
	for key, result := range editor.results {
		if key.actor == actor && now.Before(result.expiry) && (result.status.ID == id || key.id == id) {
			if result.status.Outcome == "in-progress" {
				return http.StatusAccepted, result.status
			}
			return http.StatusOK, result.status
		}
	}
	return http.StatusNotFound, configEditorStatus{Outcome: "unavailable"}
}

func (editor *configEditor) submit(active *application, request *http.Request, submission configEditorSubmission,
	fingerprint [32]byte, session authenticatedSession, actor, binding [32]byte, now time.Time) (int, any) {
	tokens := request.Header.Values("X-Glance-Config-CSRF")
	if len(tokens) != 1 {
		return http.StatusForbidden, configEditorStatus{Outcome: "unavailable"}
	}
	key := configEditorRequestKey{actor: actor, id: submission.RequestID}
	editor.resultsMu.RLock()
	result, exists := editor.results[key]
	resultCount := len(editor.results)
	actorResultCount := 0
	for recorded := range editor.results {
		if recorded.actor == actor {
			actorResultCount++
		}
	}
	editor.resultsMu.RUnlock()
	if exists {
		if result.session == binding &&
			subtle.ConstantTimeCompare([]byte(result.csrf), []byte(tokens[0])) == 1 && result.requestHash == fingerprint {
			return result.code, result.status
		}
		return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
	}
	context := editor.contexts[actor]
	if context == nil || context.session != binding || context.view.Revision != submission.BaseRevision {
		return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
	}
	if subtle.ConstantTimeCompare([]byte(context.view.CSRF), []byte(tokens[0])) != 1 {
		return http.StatusForbidden, configEditorStatus{Outcome: "unavailable"}
	}
	if !editor.ready(active) {
		return http.StatusServiceUnavailable, configEditorStatus{Outcome: "unavailable"}
	}
	state := active.configInspector.Load()
	if state.Revision != context.revision || state.RuntimeGeneration != context.generation {
		return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
	}
	if resultCount >= configEditorMaxResults || actorResultCount >= configEditorMaxActorResults {
		return http.StatusTooManyRequests, configEditorStatus{Outcome: "busy"}
	}
	operations := make([]configEditOperation, 0, len(submission.Operations))
	var privilege configEditorPrivilege
	for _, requested := range submission.Operations {
		selector, ok := context.handles[requested.Handle]
		if !ok {
			return http.StatusUnprocessableEntity, configEditorStatus{Outcome: "rejected"}
		}
		privilege |= selector.privilege
		selector.allowShared = submission.ConfirmShared
		value := requested.Value
		if requested.Reset {
			value = configEditReset{}
		}
		operations = append(operations, configEditOperation{selector, value})
	}
	if !active.canUseConfigEditorPrivilege(session, privilege) {
		return http.StatusForbidden, configEditorStatus{Outcome: "unavailable"}
	}
	document, err := readConfigEditDocument(editor.path)
	if err != nil || !configEditorDocumentMatches(context, document) || state.digest != configEditorSourceDigest(document.parsed) {
		return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
	}
	candidate, err := buildConfigEditCandidate(document, operations)
	if err != nil {
		status := configEditorStatus{Outcome: "rejected"}
		if len(operations) == 1 {
			switch action := operations[0].selector.structure; {
			case action == configEditTemplate:
				status.Reason = "restricted-template"
			case configEditIncludeAction(action) || operations[0].selector.scope == configEditRootFileScope:
				status.Reason = "include-source"
			}
		}
		if errors.Is(err, errConfigEditConflict) {
			status.Outcome = "conflict"
			return http.StatusConflict, status
		}
		return http.StatusUnprocessableEntity, status
	}
	candidate.privilege = privilege
	if !candidate.matchesAccepted(active, context.revision) {
		return http.StatusConflict, configEditorStatus{Outcome: "conflict"}
	}
	id := rand.Text()
	delete(editor.contexts, actor)
	result = configEditorResult{
		session: binding, requestHash: fingerprint, csrf: tokens[0],
		expiry: now.Add(configEditorLifetime), code: http.StatusAccepted,
		status: configEditorStatus{ID: id, Outcome: "in-progress"},
	}
	editor.resultsMu.Lock()
	editor.results[key] = result
	editor.resultsMu.Unlock()
	code, status := editor.commit(active, request, candidate, context.revision, id)
	result.code, result.status, result.expiry = code, status, time.Now().Add(configEditorLifetime)
	editor.resultsMu.Lock()
	editor.results[key] = result
	editor.resultsMu.Unlock()
	slog.Info("Configuration editor transaction", "actor_method", session.Method, "actor", hex.EncodeToString(actor[:12]),
		"transaction", id, "revision", context.revision, "operations", len(operations), "outcome", status.Outcome)
	return code, status
}
