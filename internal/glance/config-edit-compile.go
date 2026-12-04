package glance

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

var (
	errConfigEditInputs     = errors.New("configuration edit inputs changed or are unavailable")
	errConfigEditValidation = errors.New("configuration does not pass strict validation")
)

// Frozen inputs are transaction-local. Keep raw bytes and variable values out
// of the inspector projection, logs, and HTTP error messages.
type frozenConfigEditInputs struct {
	root         configEditSource
	original     *parsedYAMLConfig
	files        map[string]configEditSource
	dependencies map[string]configEditSource
	env          map[string]string
	variables    map[string][]byte
}

type compiledConfigEdit struct {
	source   *parsedYAMLConfig
	expanded *parsedYAMLConfig
	config   *config
}

func freezeConfigEditInputs(document *configEditDocument) (*frozenConfigEditInputs, error) {
	parsed := document.parsed
	sources := parsed.inspector.editFiles
	if len(sources) == 0 || len(sources) != len(parsed.inspector.occurrences) {
		return nil, errConfigEditInputs
	}
	inputs := &frozenConfigEditInputs{
		root: sources[1], original: parsed, files: make(map[string]configEditSource),
		env: make(map[string]string), variables: make(map[string][]byte),
	}
	for _, source := range sources {
		if previous, exists := inputs.files[source.path]; exists &&
			(!os.SameFile(previous.info, source.info) || !bytes.Equal(previous.contents, source.contents)) {
			return nil, errConfigEditInputs
		}
		inputs.files[source.path] = source
	}
	// Resolve each dependency at most once, even when the same file or
	// environment value is referenced using more than one variable expression.
	var variableBytes int
	_, err := expandConfigVariables(parsed, configVariableReads{
		maxExpandedBytes: configInspectorMaxYAMLBytes,
		lookupEnv: func(name string) (string, bool) {
			if value, ok := inputs.env[name]; ok {
				return value, true
			}
			value, ok := os.LookupEnv(name)
			if ok {
				inputs.env[name] = value
			}
			return value, ok
		},
		readFile: func(path string) ([]byte, error) {
			if value, ok := inputs.variables[path]; ok {
				return value, nil
			}
			value, err := readConfigEditVariableFile(path, configInspectorMaxSourceBytes-variableBytes)
			if err == nil {
				inputs.variables[path] = value
				variableBytes += len(value)
			}
			return value, err
		},
	})
	if err != nil {
		return nil, errConfigEditInputs
	}
	return inputs, nil
}

// compile with an empty path reproduces the baseline. Other calls replace a
// single captured source in memory and use the same frozen variable inputs.
func (inputs *frozenConfigEditInputs) compile(path string, contents []byte) (*compiledConfigEdit, error) {
	return inputs.compileWithLayout(path, contents, false)
}

func (inputs *frozenConfigEditInputs) compileWithLayout(path string, contents []byte, changedLines bool) (*compiledConfigEdit, error) {
	if path == "" {
		return inputs.compileChanges(nil, changedLines)
	}
	source, exists := inputs.files[path]
	if !exists {
		return nil, errConfigEditInputs
	}
	return inputs.compileChanges([]configEditChange{{source, contents}}, changedLines)
}

// Every source substitution participates in one canonical compile and one
// expanded-tree proof. No intermediate candidate is accepted or initialized.
func (inputs *frozenConfigEditInputs) compileChanges(changes []configEditChange, changedLines bool) (*compiledConfigEdit, error) {
	return inputs.compileSourceGraph(changes, changedLines, false)
}

func (inputs *frozenConfigEditInputs) compileSourceGraph(changes []configEditChange, changedLines, graphEdit bool) (*compiledConfigEdit, error) {
	overrides := make(map[string]configEditChange, len(changes))
	for _, change := range changes {
		if _, exists := inputs.files[change.source.path]; !exists && !graphEdit {
			return nil, errConfigEditInputs
		}
		overrides[change.source.path] = change
	}
	captured := &configInspectorSources{
		rootPath: filepath.Dir(inputs.root.path),
		hash:     sha256.New(), files: make(map[string]int), editFiles: make(map[int]configEditSource),
	}
	parsed, err := expandConfigIncludes(inputs.root.path, nil, 0, captured, 0, 0,
		func(name string, _ int) ([]byte, bool, os.FileInfo, error) {
			if change, changed := overrides[name]; changed {
				return bytes.Clone(change.post), true, change.source.info, nil
			}
			source, ok := inputs.files[name]
			if !ok {
				source, ok = inputs.dependencies[name]
			}
			if !ok || captured.failure.Code != "" {
				return nil, false, nil, errConfigEditInputs
			}
			return source.contents, true, source.info, nil
		})
	if err != nil || captured.failure.Code != "" || len(parsed.Contents) > configInspectorMaxYAMLBytes ||
		!graphEdit && (!maps.Equal(inputs.original.Includes, parsed.Includes) ||
			!slices.EqualFunc(inputs.original.inspector.occurrences, captured.occurrences, func(a, b configInspectorSource) bool {
				if changedLines {
					// Verified line splices can move a directive's line, but must
					// leave the include graph and directive order intact.
					a.Directive, b.Directive = 0, 0
				}
				return a == b
			}) || !changedLines && (!slices.Equal(inputs.original.Sources, parsed.Sources) ||
			!slices.Equal(inputs.original.inspectorOccurrences, parsed.inspectorOccurrences))) {
		return nil, errConfigEditInputs
	}
	expanded, err := expandConfigVariables(parsed, configVariableReads{
		maxExpandedBytes: configInspectorMaxYAMLBytes,
		lookupEnv: func(name string) (string, bool) {
			value, ok := inputs.env[name]
			return value, ok
		},
		readFile: func(path string) ([]byte, error) {
			value, ok := inputs.variables[path]
			if !ok {
				return nil, errConfigEditInputs
			}
			return value, nil
		},
	})
	if err != nil || len(expanded.Contents) > configInspectorMaxYAMLBytes {
		return nil, errConfigEditInputs
	}
	compiled, err := compileExpandedConfig(expanded, false)
	if err != nil || len(configValidationIssues(compiled)) != 0 {
		return nil, errConfigEditValidation
	}
	return &compiledConfigEdit{source: parsed, expanded: expanded, config: compiled}, nil
}

func (inputs *frozenConfigEditInputs) variablesCurrent() bool {
	for name, expected := range inputs.env {
		if value, ok := os.LookupEnv(name); !ok || value != expected {
			return false
		}
	}
	for path, expected := range inputs.variables {
		if value, err := readConfigEditVariableFile(path, len(expected)); err != nil || !bytes.Equal(value, expected) {
			return false
		}
	}
	return true
}
