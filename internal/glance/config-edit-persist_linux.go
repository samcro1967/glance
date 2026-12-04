package glance

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
)

var errConfigEditPersistedInactive = errors.New("configuration was persisted but inputs changed before activation")

// The caller owns the generation coordinator and an open recovery lock. A
// successfully returned record stays pending until publication completes.
// An uncertain result leaves the record available for recovery.
func persistConfigEdit(recovery *configEditRecovery, transactionID string, candidate *configEditCandidate, beforeRename ...func() error) (*configEditRecord, error) {
	if err := recovery.bindWitness(candidate.inputs.root.path); err != nil {
		return nil, err
	}
	if len(candidate.changes) != 0 {
		return persistConfigEditBatch(recovery, transactionID, candidate, beforeRename...)
	}
	if candidate.post == nil {
		return nil, errConfigEditOperations
	}
	if !recovery.current() || !candidate.inputs.sourcesCurrent(configEditSource{}) {
		return nil, errConfigEditConflict
	}
	rootPath := filepath.Dir(candidate.inputs.root.path)
	file, err := openConfigEditFile(rootPath, candidate.target)
	if err != nil {
		return nil, err
	}
	defer file.close()
	staged, err := file.stage()
	if err != nil {
		return nil, err
	}
	defer staged.close()
	if err := staged.write(candidate.post); err != nil {
		return nil, err
	}
	if file.parent.Sync() != nil {
		return nil, errConfigEditFilesystem
	}
	record := staged.record(transactionID, candidate.post)
	if err := recovery.writePending(record); err != nil {
		return nil, err
	}

	abort := func(cause error) (*configEditRecord, error) {
		if err := removeConfigEditStage(file.parent, staged.name, staged.id); err != nil ||
			file.parent.Sync() != nil || recovery.finish(record, false) != nil {
			return record, errConfigEditUncertain
		}
		return nil, cause
	}
	if !candidate.inputs.sourcesCurrent(configEditSource{}) || !recovery.current() {
		return abort(errConfigEditConflict)
	}
	if err := staged.replace(func() error {
		if !recovery.current() {
			return errConfigEditUncertain
		}
		if len(beforeRename) != 0 {
			return beforeRename[0]()
		}
		return nil
	}); err != nil {
		if errors.Is(err, errConfigEditUncertain) {
			return record, err
		}
		return abort(err)
	}
	info, err := staged.handle.Stat()
	if err != nil {
		return record, errConfigEditUncertain
	}
	postimage := configEditSource{candidate.target.path, candidate.post, info}
	current := candidate.inputs.sourcesCurrent(postimage)
	if !file.sourceMatches(staged.id, candidate.post) {
		return record, errConfigEditUncertain
	}
	if !current {
		return record, errConfigEditPersistedInactive
	}
	candidate.persisted = postimage
	return record, nil
}

func (staged *configEditStagedFile) record(transactionID string, postimage []byte) *configEditRecord {
	file := staged.target
	return &configEditRecord{
		Version: 1, TransactionID: transactionID, Target: filepath.Join(file.parentName, file.name),
		Temp: staged.name, Root: file.rootID.forJournal(), Parent: file.parentID.forJournal(),
		Original: file.sourceID.forJournal(), Replacement: staged.id.forJournal(),
		Before: sha256.Sum256(file.preimage), After: sha256.Sum256(postimage), Preimage: file.preimage,
	}
}

// Check the complete graph including the byte preimage of unchanged files.
func (inputs *frozenConfigEditInputs) sourcesCurrent(replaced configEditSource) bool {
	var replacements map[string]configEditSource
	if replaced.path != "" {
		replacements = map[string]configEditSource{replaced.path: replaced}
	}
	return inputs.sourcesCurrentBatch(replacements)
}

func (inputs *frozenConfigEditInputs) sourcesCurrentBatch(replacements map[string]configEditSource) bool {
	// Read the include graph without requiring a partially replaced document
	// to parse as YAML. The complete candidate is strictly validated before
	// any write; no intermediate graph is published.
	files := make(map[int]configEditSource)
	parsed, err := readConfigIncludesCaptured(inputs.root.path, files)
	if err != nil || parsed.inspector.failure.Code != "" {
		return false
	}
	before := inputs.original.inspector.editFiles
	if len(before) != len(files) {
		return false
	}
	for occurrence, original := range before {
		current, ok := files[occurrence]
		if !ok || original.path != current.path {
			return false
		}
		expected := original
		if changed, ok := replacements[original.path]; ok {
			expected = changed
		}
		if !os.SameFile(expected.info, current.info) || !bytes.Equal(expected.contents, current.contents) {
			return false
		}
	}
	return inputs.variablesCurrent()
}

// Verify the canonical graph digest and each inode against the approved
// physical sources. Newly reachable paths must be present in replacements.
func (inputs *frozenConfigEditInputs) graphSourcesCurrent(replacements map[string]configEditSource, digest string) bool {
	files := make(map[int]configEditSource)
	parsed, err := readConfigIncludesCaptured(inputs.root.path, files)
	if err != nil || digest == "" || configEditorSourceDigest(parsed) != digest ||
		len(files) != len(parsed.inspector.occurrences) {
		return false
	}
	for _, file := range files {
		want, ok := replacements[file.path]
		if !ok {
			want, ok = inputs.files[file.path]
		}
		if !ok {
			want, ok = inputs.dependencies[file.path]
		}
		if !ok || want.info == nil || !os.SameFile(want.info, file.info) || !bytes.Equal(want.contents, file.contents) {
			return false
		}
	}
	return inputs.variablesCurrent()
}

func (inputs *frozenConfigEditInputs) dependenciesCurrent() bool {
	for path, expected := range inputs.dependencies {
		current, err := readConfigEditIncludeDependency(filepath.Dir(inputs.root.path), path)
		if err != nil || !sameConfigEditSourceIdentity(current, expected) || !bytes.Equal(current.contents, expected.contents) {
			return false
		}
	}
	return true
}
