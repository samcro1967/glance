package glance

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	personalStateDocumentVersion        = 1
	personalStateMaxPayloadBytes        = 256 * 1024
	personalStateMaxIDLength            = 128
	personalStateMaxEntriesPerNamespace = 512
	personalStateMaxDocumentBytes       = 8 * 1024 * 1024
)

const (
	releaseAnnouncementNamespace       = "release-announcement"
	releaseAnnouncementStateID         = "installed"
	releaseAnnouncementMaxPayloadBytes = 128
	projectAnnouncementNamespace       = "project-announcement"
	projectAnnouncementStateID         = "read"
)

func parseProjectAcknowledgments(value json.RawMessage, limit int) ([]string, bool) {
	var ids []string
	if json.Unmarshal(value, &ids) != nil || len(ids) == 0 || len(ids) > limit {
		return nil, false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validProjectSlug(id) || seen[id] {
			return nil, false
		}
		seen[id] = true
	}
	return ids, true
}

func parseReleaseAnnouncementState(value []byte) (forkReleaseVersion, bool) {
	if len(value) == 0 || len(value) > releaseAnnouncementMaxPayloadBytes {
		return forkReleaseVersion{}, false
	}

	var version string
	if err := json.Unmarshal(value, &version); err != nil {
		return forkReleaseVersion{}, false
	}

	return parseForkReleaseVersion(version)
}

var errPersonalStateNotFound = errors.New("personal state not found")
var errPersonalStateCorrupt = errors.New("personal state file is corrupt")
var errPersonalStateCapacityExceeded = errors.New("personal state capacity exceeded")
var errPersonalStateConflict = errors.New("personal state changed")

type personalStateWriteCondition struct {
	revision   string
	createOnly bool
}

func personalStateETag(value json.RawMessage) string {
	var compact bytes.Buffer
	if json.Compact(&compact, value) == nil {
		value = compact.Bytes()
	}
	digest := sha256.Sum256(value)
	return fmt.Sprintf("%q", hex.EncodeToString(digest[:]))
}

type personalStateDocument struct {
	Version int                                              `json:"version"`
	Users   map[string]map[string]map[string]json.RawMessage `json:"users"`
}

type personalStateStore struct {
	mu   sync.RWMutex
	path string
	data personalStateDocument
}

func newPersonalStateStore(path string) (*personalStateStore, error) {
	store := &personalStateStore{
		path: path,
		data: personalStateDocument{
			Version: personalStateDocumentVersion,
			Users:   make(map[string]map[string]map[string]json.RawMessage),
		},
	}

	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading personal state file: %w", err)
	}
	if len(contents) == 0 {
		return nil, fmt.Errorf("%w: file is empty", errPersonalStateCorrupt)
	}
	if err := json.Unmarshal(contents, &store.data); err != nil {
		return nil, fmt.Errorf("%w: decoding personal state file: %v", errPersonalStateCorrupt, err)
	}
	if store.data.Version != personalStateDocumentVersion {
		return nil, fmt.Errorf("unsupported personal state version %d", store.data.Version)
	}
	if store.data.Users == nil {
		store.data.Users = make(map[string]map[string]map[string]json.RawMessage)
	}
	return store, nil
}

func loadPersonalStateStore(path string, recoverCorrupt bool) (*personalStateStore, error) {
	store, err := newPersonalStateStore(path)
	if recoverCorrupt && errors.Is(err, errPersonalStateCorrupt) {
		quarantinedPath, quarantineErr := quarantinePersonalStateFile(path)
		if quarantineErr != nil {
			return nil, fmt.Errorf("quarantining corrupt personal state store: %w", quarantineErr)
		}
		slog.Warn("Personal state file was corrupt; starting with empty state", "path", path, "quarantined_path", quarantinedPath, "error", err)
		store, err = newPersonalStateStore(path)
	}
	if err != nil {
		return nil, fmt.Errorf("initializing personal state store: %w", err)
	}
	return store, nil
}

func personalStateIdentityKey(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])
}

func clonePersonalStateDocument(source personalStateDocument) (personalStateDocument, error) {
	encoded, err := json.Marshal(source)
	if err != nil {
		return personalStateDocument{}, err
	}
	var cloned personalStateDocument
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		return personalStateDocument{}, err
	}
	return cloned, nil
}

func (s *personalStateStore) get(identity, namespace, id string) (json.RawMessage, error) {
	if s == nil {
		return nil, errPersonalStateNotFound
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	userState := s.data.Users[personalStateIdentityKey(identity)]
	if userState == nil || userState[namespace] == nil {
		return nil, errPersonalStateNotFound
	}
	value, exists := userState[namespace][id]
	if !exists {
		return nil, errPersonalStateNotFound
	}
	return append(json.RawMessage(nil), value...), nil
}

func (s *personalStateStore) put(identity, namespace, id string, value json.RawMessage) error {
	return s.putConditional(identity, namespace, id, value, nil)
}

func (s *personalStateStore) putConditional(identity, namespace, id string, value json.RawMessage, condition *personalStateWriteCondition) error {
	if s == nil {
		return errors.New("personal state store is unavailable")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if condition != nil {
		current, exists := s.data.Users[personalStateIdentityKey(identity)][namespace][id]
		if condition.createOnly {
			if exists {
				return errPersonalStateConflict
			}
		} else if !exists || personalStateETag(current) != condition.revision {
			return errPersonalStateConflict
		}
	}

	next, err := clonePersonalStateDocument(s.data)
	if err != nil {
		return fmt.Errorf("cloning personal state: %w", err)
	}
	identityKey := personalStateIdentityKey(identity)
	if next.Users[identityKey] == nil {
		next.Users[identityKey] = make(map[string]map[string]json.RawMessage)
	}
	if next.Users[identityKey][namespace] == nil {
		next.Users[identityKey][namespace] = make(map[string]json.RawMessage)
	}
	entries := next.Users[identityKey][namespace]
	if _, exists := entries[id]; !exists && len(entries) >= personalStateMaxEntriesPerNamespace {
		return fmt.Errorf("%w: namespace entry limit reached", errPersonalStateCapacityExceeded)
	}
	// Release acknowledgments are a high-water mark. A stale tab or
	// rolled-back installation must not overwrite a newer acknowledgment.
	if namespace == releaseAnnouncementNamespace {
		if id != releaseAnnouncementStateID {
			return errors.New("invalid release announcement state id")
		}
		incoming, valid := parseReleaseAnnouncementState(value)
		if !valid {
			return errors.New("invalid release announcement state")
		}
		if previous, valid := parseReleaseAnnouncementState(entries[id]); valid {
			if compareForkReleaseVersions(incoming, previous) <= 0 {
				return nil
			}
		}
	}

	if namespace == projectAnnouncementNamespace {
		ids, valid := parseProjectAcknowledgments(value, projectDisplayMax)
		if !valid || id != projectAnnouncementStateID {
			return errors.New("invalid project announcement state")
		}
		previous, valid := parseProjectAcknowledgments(entries[id], personalStateMaxEntriesPerNamespace)
		if entries[id] != nil && !valid {
			return errors.New("stored project announcement state is invalid")
		}
		seen := make(map[string]bool, len(previous))
		for _, item := range previous {
			seen[item] = true
		}
		for _, item := range ids {
			if !seen[item] {
				previous = append(previous, item)
			}
		}
		if len(previous) > personalStateMaxEntriesPerNamespace {
			return fmt.Errorf("%w: project announcement limit reached", errPersonalStateCapacityExceeded)
		}
		if len(previous) == len(seen) {
			return nil
		}
		value, err = json.Marshal(previous)
		if err != nil {
			return err
		}
	}

	entries[id] = append(json.RawMessage(nil), value...)

	encoded, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("encoding personal state for capacity check: %w", err)
	}
	if len(encoded) > personalStateMaxDocumentBytes {
		return fmt.Errorf("%w: document size limit reached", errPersonalStateCapacityExceeded)
	}

	if err := writePersonalStateDocumentAtomic(s.path, next); err != nil {
		return err
	}
	s.data = next
	return nil
}

func writePersonalStateDocumentAtomic(path string, document personalStateDocument) error {
	contents, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding personal state: %w", err)
	}
	contents = append(contents, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating personal state directory: %w", err)
	}

	temporary, err := os.CreateTemp(dir, ".personal-state-*")
	if err != nil {
		return fmt.Errorf("creating personal state temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	cleanup := func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}

	if err := temporary.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("setting personal state permissions: %w", err)
	}
	if _, err := temporary.Write(contents); err != nil {
		cleanup()
		return fmt.Errorf("writing personal state temporary file: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("syncing personal state temporary file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(temporaryPath)
		return fmt.Errorf("closing personal state temporary file: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		_ = os.Remove(temporaryPath)
		return fmt.Errorf("replacing personal state file: %w", err)
	}

	directory, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("opening personal state directory for sync: %w", err)
	}
	if err := directory.Sync(); err != nil {
		_ = directory.Close()
		return fmt.Errorf("syncing personal state directory: %w", err)
	}
	if err := directory.Close(); err != nil {
		return fmt.Errorf("closing personal state directory: %w", err)
	}
	return nil
}

func quarantinePersonalStateFile(path string) (string, error) {
	quarantinedPath := path + ".corrupt-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	if err := os.Rename(path, quarantinedPath); err != nil {
		return "", err
	}
	return quarantinedPath, nil
}

func validatePersonalStateKey(namespace, id string) error {
	if namespace == projectAnnouncementNamespace {
		if id != projectAnnouncementStateID {
			return errors.New("invalid project announcement state id")
		}
		return nil
	}
	if namespace == releaseAnnouncementNamespace {
		if id != releaseAnnouncementStateID {
			return errors.New("invalid release announcement state id")
		}
		return nil
	}
	if namespace != "todo" && namespace != "timer" && namespace != "search" {
		return errors.New("unsupported personal state namespace")
	}
	if id == "" || len(id) > personalStateMaxIDLength {
		return errors.New("invalid personal state id")
	}
	if strings.ContainsAny(id, "/\\") {
		return errors.New("invalid personal state id")
	}
	return nil
}

func (a *application) acceptsProjectState(r *http.Request, session authenticatedSession) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return a.projectAnnouncementsAllowed(session) &&
		(site == "" || site == "same-origin" || site == "none") &&
		http.NewCrossOriginProtection().Check(r) == nil &&
		r.Header.Get("X-Glance-Personal-Scope") == personalStateIdentityKey(session.AuthorizationIdentity)
}

func sessionSupportsPersonalState(session authenticatedSession) bool {
	return session.AuthorizationIdentity != "" && session.Method != authMethodGuest
}

func (a *application) personalStateSession(w http.ResponseWriter, r *http.Request) (authenticatedSession, bool) {
	if a.personalState == nil || !a.Config.Server.PersonalState.Enabled {
		w.WriteHeader(http.StatusNotFound)
		return authenticatedSession{}, false
	}

	session, authorized := a.authorizeSession(w, r)
	if !authorized || !sessionSupportsPersonalState(session) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"Unauthorized"}`))
		return authenticatedSession{}, false
	}
	return session, true
}

func (a *application) handlePersonalStateGetRequest(w http.ResponseWriter, r *http.Request) {
	session, ok := a.personalStateSession(w, r)
	if !ok {
		return
	}

	namespace := r.PathValue("namespace")
	id := r.PathValue("id")
	if namespace == "todo" {
		scope := r.Header.Get("X-Glance-Personal-Scope")
		if scope != "" && scope != personalStateIdentityKey(session.AuthorizationIdentity) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
	}
	if namespace == projectAnnouncementNamespace && !a.acceptsProjectState(r, session) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err := validatePersonalStateKey(namespace, id); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	value, err := a.personalState.get(session.AuthorizationIdentity, namespace, id)
	if errors.Is(err, errPersonalStateNotFound) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		writeInternalServerError(w, "Failed to read personal state", err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if namespace == "todo" {
		w.Header().Set("ETag", personalStateETag(value))
	}
	_, _ = w.Write(value)
}

func (a *application) handlePersonalStatePostRequest(w http.ResponseWriter, r *http.Request) {
	session, ok := a.personalStateSession(w, r)
	if !ok {
		return
	}

	namespace := r.PathValue("namespace")
	id := r.PathValue("id")
	if namespace == "todo" {
		scope := r.Header.Get("X-Glance-Personal-Scope")
		if scope != "" && scope != personalStateIdentityKey(session.AuthorizationIdentity) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
	}
	if namespace == projectAnnouncementNamespace && !a.acceptsProjectState(r, session) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err := validatePersonalStateKey(namespace, id); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	maxPayloadBytes := int64(personalStateMaxPayloadBytes)
	if namespace == releaseAnnouncementNamespace {
		maxPayloadBytes = releaseAnnouncementMaxPayloadBytes
	}
	if namespace == projectAnnouncementNamespace {
		maxPayloadBytes = 2 * 1024
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPayloadBytes))
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			http.Error(w, "personal state payload is too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "could not read personal state payload", http.StatusBadRequest)
		}
		return
	}
	if len(body) == 0 || !json.Valid(body) {
		http.Error(w, "personal state payload must be valid JSON", http.StatusBadRequest)
		return
	}
	if namespace == releaseAnnouncementNamespace {
		incoming, valid := parseReleaseAnnouncementState(body)
		installed, formal := parseForkReleaseVersion(a.Version)
		if !valid || !formal || incoming != installed {
			http.Error(w, "invalid release announcement payload", http.StatusBadRequest)
			return
		}
	}

	if namespace == "search" && !validSearchHistoryPayload(body) {
		http.Error(w, "invalid search history payload", http.StatusBadRequest)
		return
	}
	if namespace == projectAnnouncementNamespace {
		if _, valid := parseProjectAcknowledgments(body, projectDisplayMax); !valid {
			http.Error(w, "invalid project announcement payload", http.StatusBadRequest)
			return
		}
	}

	var condition *personalStateWriteCondition
	if namespace == "todo" {
		match := r.Header.Get("If-Match")
		noneMatch := r.Header.Get("If-None-Match")
		switch {
		case match == "" && noneMatch == "":
			http.Error(w, "todo state writes require a revision", http.StatusPreconditionRequired)
			return
		case match != "" && noneMatch != "":
			http.Error(w, "conflicting todo state preconditions", http.StatusBadRequest)
			return
		case noneMatch == "*":
			condition = &personalStateWriteCondition{createOnly: true}
		case match != "" && match != "*":
			condition = &personalStateWriteCondition{revision: match}
		default:
			http.Error(w, "invalid todo state precondition", http.StatusBadRequest)
			return
		}
	}

	if err := a.personalState.putConditional(session.AuthorizationIdentity, namespace, id, json.RawMessage(body), condition); err != nil {
		if errors.Is(err, errPersonalStateConflict) {
			http.Error(w, "personal state changed", http.StatusPreconditionFailed)
			return
		}
		if errors.Is(err, errPersonalStateCapacityExceeded) {
			http.Error(w, "personal state capacity exceeded", http.StatusRequestEntityTooLarge)
			return
		}
		slog.Error("Personal state write failed", "namespace", namespace, "id", id, "error", err)
		writeInternalServerError(w, "Failed to persist personal state", err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
