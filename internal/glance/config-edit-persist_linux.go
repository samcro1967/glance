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
	if err := staged.write(candidate.post); err != nil {
		return abort(err)
	}
	if !candidate.inputs.sourcesCurrent(configEditSource{}) || !recovery.current() {
		return abort(errConfigEditConflict)
	}
	if err := staged.replace(beforeRename...); err != nil {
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
	document, err := readConfigEditDocument(inputs.root.path)
	if err != nil {
		return false
	}
	before := inputs.original.inspector.editFiles
	after := document.parsed.inspector.editFiles
	if len(before) != len(after) {
		return false
	}
	for occurrence, original := range before {
		current, ok := after[occurrence]
		if !ok || original.path != current.path {
			return false
		}
		expected := original
		if replaced.path == original.path {
			expected = replaced
		}
		if !os.SameFile(expected.info, current.info) || !bytes.Equal(expected.contents, current.contents) {
			return false
		}
	}
	return inputs.variablesCurrent()
}
