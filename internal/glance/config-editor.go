package glance

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

var errConfigEditConflict = errors.New("configuration source changed")

const (
	configEditorPath            = configInspectorPath + "/editor"
	configEditorLifetime        = 10 * time.Minute
	configEditorAvailabilityTTL = 30 * time.Second
	configEditorMaxContexts     = 16
	// Retain all recent receipts without evicting an unexpired replay or
	// status result. Allow a normal dashboard construction session.
	configEditorMaxResults      = 512
	configEditorMaxActorResults = 64
)

// Drafts and writes are serialized by the generation coordinator. Transaction
// status also supports polling while a commit owns the coordinator.
type configEditor struct {
	generation      *runtimeGeneration
	server          *processServer
	path            string
	key             []byte
	watching        atomic.Bool
	initialized     bool
	blocked         bool
	holdObservation bool
	persistedDigest string
	published       func(*parsedYAMLConfig) bool
	publishedSource *parsedYAMLConfig
	availability    configEditorAvailability
	contexts        map[[32]byte]*configEditorContext
	resultsMu       sync.RWMutex
	results         map[configEditorRequestKey]configEditorResult
}

type configEditorReloadGuard interface {
	check(*config, *parsedYAMLConfig) error
	current() bool
	initialize(*application)
	close()
}

type configWatchConsumption uint8

const (
	configWatchUnconsumed configWatchConsumption = iota
	configWatchPublished
	configWatchHeld
)

type configEditorRequestKey struct {
	actor [32]byte
	id    string
}

type configEditorContext struct {
	session    [32]byte
	generation string
	revision   string
	files      map[int]os.FileInfo
	handles    map[string]configEditSelector
	groups     map[int]string
	scope      configEditorScope
	view       configEditorCapability
}

type configEditorCapability struct {
	Scope            string                  `json:"scope,omitempty"`
	Revision         string                  `json:"revision"`
	SnapshotRevision string                  `json:"snapshotRevision"`
	CSRF             string                  `json:"csrf"`
	Expires          time.Time               `json:"expires"`
	Fields           []configEditorField     `json:"fields"`
	Enumeration      configEditorEnumeration `json:"enumeration"`
	SourceProven     int                     `json:"sourceProven"`
	// Scoped explanatory metadata only, never a write handle or policy grant.
	DashboardRemovalBlockedByAccess bool                                   `json:"dashboardRemovalBlockedByAccess,omitempty"`
	Creation                        map[string][]configEditorCreationField `json:"creation,omitempty"`
}

type configEditorEnumeration struct {
	SelectorsChecked int  `json:"selectorsChecked"`
	SelectorLimit    bool `json:"selectorLimit"`
	FieldLimit       bool `json:"fieldLimit"`
}

type configEditorAvailability struct {
	revision string
	Writable int       `json:"writable"`
	Expires  time.Time `json:"expires"`
}

type configEditorField struct {
	Page                int                         `json:"page"`
	Dashboard           *int                        `json:"dashboard,omitempty"`
	Region              string                      `json:"region,omitempty"`
	Scope               string                      `json:"scope,omitempty"`
	Column              int                         `json:"column"`
	Widgets             []int                       `json:"widgets,omitempty"`
	Property            string                      `json:"property"`
	AccessRuleMigration bool                        `json:"accessRuleMigration,omitempty"`
	Kind                string                      `json:"kind"`
	Group               string                      `json:"group,omitempty"`
	Help                string                      `json:"help,omitempty"`
	State               string                      `json:"state"`
	CanReset            bool                        `json:"canReset,omitempty"`
	Shared              int                         `json:"sharedDashboards,omitempty"`
	AffectedDashboards  []string                    `json:"affectedDashboards,omitempty"`
	Value               any                         `json:"value"`
	Options             []string                    `json:"options,omitempty"`
	Catalog             string                      `json:"catalog,omitempty"`
	InitialPages        []string                    `json:"initialPages,omitempty"`
	InitialLayouts      []string                    `json:"initialLayouts,omitempty"`
	CreationFields      []configEditorCreationField `json:"creationFields,omitempty"`
	Handle              string                      `json:"handle"`
	File                string                      `json:"file"`
	CreateInclude       bool                        `json:"createInclude,omitempty"`
	PreservesIncludes   bool                        `json:"preservesIncludes,omitempty"`
	Reference           int                         `json:"includeReference,omitempty"`
	Sources             []int                       `json:"sources,omitempty"`
	OptionSources       map[string][]int            `json:"optionSources,omitempty"`
	OptionShared        map[string]int              `json:"optionSharedDashboards,omitempty"`
	OptionStart         map[string]bool             `json:"optionAtBeginning,omitempty"`
}

type configEditorStatus struct {
	Reason   string `json:"reason,omitempty"`
	ID       string `json:"id,omitempty"`
	Outcome  string `json:"outcome"`
	Revision string `json:"revision,omitempty"`
}

type configEditorResult struct {
	session     [32]byte
	requestHash [32]byte
	csrf        string
	expiry      time.Time
	code        int
	status      configEditorStatus
}

func newConfigEditor(path string, generation *runtimeGeneration) *configEditor {
	return &configEditor{
		generation: generation, path: path, key: []byte(rand.Text()),
		contexts: make(map[[32]byte]*configEditorContext), results: make(map[configEditorRequestKey]configEditorResult),
	}
}

func (editor *configEditor) fingerprint(domain, value string) [32]byte {
	hash := hmac.New(sha256.New, editor.key)
	_, _ = hash.Write([]byte(domain + "\x00" + value))
	return [32]byte(hash.Sum(nil))
}

// Namespace drafts and transaction receipts by the verified destination.
func (editor *configEditor) actorFingerprint(session authenticatedSession, origin string) [32]byte {
	return editor.fingerprint("actor:"+string([]byte{byte(session.Method)})+":"+origin, session.Principal)
}

func (editor *configEditor) access(request *http.Request, mutation bool) (*application, authenticatedSession, [32]byte, [32]byte, int) {
	return editor.accessApplication(editor.generation.runtime.app, request, mutation)
}

func (editor *configEditor) accessApplication(active *application, request *http.Request, mutation bool) (*application, authenticatedSession, [32]byte, [32]byte, int) {
	var empty [32]byte
	if !active.Config.Server.ConfigInspector.Editor.Enabled {
		return active, authenticatedSession{}, empty, empty, http.StatusNotFound
	}
	now := time.Now()
	session, ok := active.resolveAuthenticatedSession(request, now)
	if !ok || active.authorization.Enabled() && session.Method == authMethodOIDC && session.AuthorizationIdentity == "" {
		return active, session, empty, empty, http.StatusUnauthorized
	}
	origin, ok := active.configEditorRequestOrigin(request, mutation)
	if !active.canWriteConfig(session) || !ok {
		return active, session, empty, empty, http.StatusForbidden
	}
	// Bind the draft to the presented, verified cookie. Ordinary Phase 1
	// navigation may rotate the cookie, which invalidates an older draft.
	cookie, err := request.Cookie(AUTH_SESSION_COOKIE_NAME)
	if err != nil {
		return active, session, empty, empty, http.StatusUnauthorized
	}
	actor := editor.actorFingerprint(session, origin)
	return active, session, actor, editor.fingerprint("session", cookie.Value), 0
}

func (editor *configEditor) prune(now time.Time) {
	for actor, context := range editor.contexts {
		if !now.Before(context.view.Expires) {
			delete(editor.contexts, actor)
		}
	}
	editor.resultsMu.Lock()
	defer editor.resultsMu.Unlock()
	for id, result := range editor.results {
		if !now.Before(result.expiry) {
			delete(editor.results, id)
		}
	}
}

func (editor *configEditor) ready(active *application) bool {
	state := active.configInspector.Load()
	return editor.initialized && !editor.blocked && editor.watching.Load() && state != nil &&
		state.Revision != "" && !state.Rejected && !state.Unavailable
}

func (editor *configEditor) observe(parsed *parsedYAMLConfig) (configWatchConsumption, *parsedYAMLConfig) {
	accepted := editor.publishedSource
	editor.publishedSource = nil
	if editor.published != nil {
		verify := editor.published
		editor.published = nil
		if verify(parsed) {
			return configWatchPublished, accepted
		}
	}
	if editor.holdObservation && (editor.persistedDigest == "" || editor.persistedDigest == configEditorSourceDigest(parsed)) {
		return configWatchHeld, accepted
	}
	return configWatchUnconsumed, accepted
}

func configEditorSourceDigest(parsed *parsedYAMLConfig) string {
	if parsed == nil || parsed.inspector == nil || parsed.inspector.failure.Code != "" {
		return ""
	}
	return hex.EncodeToString(parsed.inspector.hash.Sum(nil))
}

func configEditorDocumentMatches(context *configEditorContext, document *configEditDocument) bool {
	files := document.parsed.inspector.editFiles
	if len(context.files) != len(files) {
		return false
	}
	for id, file := range files {
		expected, ok := context.files[id]
		if !ok || !os.SameFile(expected, file.info) {
			return false
		}
	}
	return true
}
