package glance

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Version 2 records existing-file exchanges. Version 3 records creation
// followed by its referencing edit. Version 4 records existing-file graph
// changes. Version 1 remains the legacy single-file format.
type configEditJournalMetadata struct{ Mode, UID, GID uint32 }

func (record *configEditRecord) batch() bool {
	return record.Version >= 2 && record.Version <= 4
}

func (record *configEditRecord) validBatch() bool {
	if !record.batch() || record.Absent || record.TransactionID == "" || len(record.Entries) < 1 || len(record.Entries) > configEditMaxFiles || record.Target != "" || record.Temp != "" || len(record.Preimage) != 0 || record.Metadata != nil || !validConfigEditGraphDigest(record.BeforeGraph) || !validConfigEditGraphDigest(record.AfterGraph) || record.BeforeSemantic == nil || record.AfterSemantic == nil {
		return false
	}
	if record.Version == 2 && len(record.Entries) < 2 || record.Version == 4 && len(record.Entries) != 1 {
		return false
	}
	if record.Version == 3 && (len(record.Entries) != 2 || !record.Entries[0].Absent || record.Entries[1].Absent) {
		return false
	}
	names := make(map[string]bool, len(record.Entries))
	identities := make(map[configEditJournalIdentity]bool, len(record.Entries)*2)
	total := 0
	for i := range record.Entries {
		entry := &record.Entries[i]
		valid := entry.valid()
		if entry.Absent && record.Version == 3 && i == 0 {
			valid = entry.validEntry() && entry.Original == (configEditJournalIdentity{}) &&
				entry.Before == ([32]byte{}) && entry.After != ([32]byte{}) && entry.Preimage == nil &&
				entry.Metadata != nil && entry.Metadata.Mode == 0o600
		}
		if entry.Version != 1 || !valid || entry.TransactionID != record.TransactionID || entry.Metadata == nil || names[entry.Target] || identities[entry.Original] || identities[entry.Replacement] || entry.Original == entry.Replacement || entry.Metadata.Mode & ^uint32(0o777) != 0 {
			return false
		}
		names[entry.Target] = true
		if !entry.Absent {
			identities[entry.Original] = true
		}
		identities[entry.Replacement] = true
		total += len(entry.Preimage)
		if total > configInspectorMaxSourceBytes {
			return false
		}
	}
	return true
}

func validConfigEditGraphDigest(value string) bool {
	digest, err := hex.DecodeString(value)
	return err == nil && len(digest) == sha256.Size
}

func sameConfigEditRecord(a, b *configEditRecord) bool {
	// Both records have passed bounded validation. Compare all journal fields,
	// including the complete batch and metadata, before retiring evidence.
	left, err := json.Marshal(a)
	right, otherErr := json.Marshal(b)
	return err == nil && otherErr == nil && bytes.Equal(left, right)
}

func (candidate *configEditCandidate) sourcesPersisted() bool {
	if len(candidate.changes) != 0 {
		return candidate.batchSourcesCurrent(candidate.persistedFiles)
	}
	return candidate.inputs.sourcesCurrent(candidate.persisted)
}

// A newly installed include is unreachable until its reference is written.
// Existing include edges change in one exchange. Verify the original graph
// through the last pre-write boundary and the candidate graph afterward.
func (candidate *configEditCandidate) batchSourcesCurrent(replaced map[string]configEditSource) bool {
	if !candidate.graphEdit {
		return candidate.inputs.sourcesCurrentBatch(replaced)
	}
	if !candidate.inputs.dependenciesCurrent() {
		return false
	}
	if len(replaced) < len(candidate.changes) {
		return candidate.inputs.sourcesCurrent(configEditSource{})
	}
	return candidate.inputs.graphSourcesCurrent(replaced, configEditorSourceDigest(candidate.compiled.source))
}

// A multi-file commit uses the same verified stage and rename primitive as a
// single file. No rename is attempted until all replacement bytes and the
// complete journal and its independent witness are durable. Once any file has changed, an interruption is
// never reported as a clean conflict. Leave evidence for operator recovery.
// The generation coordinator continues serving the last accepted runtime.
func persistConfigEditBatch(recovery *configEditRecovery, id string, candidate *configEditCandidate, beforeRename ...func() error) (*configEditRecord, error) {
	if len(candidate.changes) == 0 || len(candidate.changes) > configEditMaxFiles || !recovery.current() || !candidate.batchSourcesCurrent(nil) {
		return nil, errConfigEditConflict
	}
	root := filepath.Dir(candidate.inputs.root.path)
	staged := make([]*configEditStagedFile, 0, len(candidate.changes))
	preserve := false
	defer func() {
		for _, s := range staged {
			if preserve {
				_ = s.handle.Close()
			} else {
				s.close()
			}
			s.target.close()
		}
	}()
	tree, err := configEditSyntaxTree(candidate.compiled.expanded.Contents)
	if err != nil {
		return nil, errConfigEditValidation
	}
	beforeSemantic, afterSemantic := candidate.baseline, configEditSemanticDigest(tree)
	record := &configEditRecord{Version: 2, TransactionID: id,
		BeforeGraph: configEditorSourceDigest(candidate.inputs.original), AfterGraph: configEditorSourceDigest(candidate.compiled.source),
		BeforeSemantic: &beforeSemantic, AfterSemantic: &afterSemantic}
	if candidate.graphEdit {
		record.Version = 4
	}
	if candidate.changes[0].source.info == nil {
		if !configEditIncludeCreationAllowed(candidate.compiled.config, root, candidate.changes[0].source.path) {
			return nil, errConfigEditFilesystem
		}
		record.Version = 3
	}
	for _, change := range candidate.changes {
		file, err := openConfigEditFile(root, change.source)
		if err != nil {
			return nil, err
		}
		stage, err := file.stage()
		if err != nil {
			file.close()
			return nil, err
		}
		staged = append(staged, stage)
		if err := stage.write(change.post); err != nil {
			return nil, err
		}
		// Sync the name as well as the replacement inode before journal publication.
		if file.parent.Sync() != nil {
			return nil, errConfigEditFilesystem
		}
		entry := stage.record(id, change.post)
		if file.absent {
			entry.Absent, entry.Before = true, [32]byte{}
		}
		entry.Metadata = &configEditJournalMetadata{file.metadata.mode, file.metadata.uid, file.metadata.gid}
		record.Entries = append(record.Entries, *entry)
	}
	if !recovery.current() || !candidate.batchSourcesCurrent(nil) {
		return nil, errConfigEditConflict
	}
	if err := recovery.writePending(record); err != nil {
		// A failed publication may still have installed a pending record.
		preserve = errors.Is(err, errConfigEditUncertain)
		return nil, err
	}
	preserve = true
	replaced := make(map[string]configEditSource, len(staged))
	abort := func(cause error) (*configEditRecord, error) {
		// Roll back only when every changed source and surviving stage is
		// still the verified image. A nonparticipating writer blocks rollback.
		if len(replaced) != 0 {
			if !recovery.current() || !candidate.batchSourcesCurrent(replaced) {
				return record, errConfigEditUncertain
			}
			for _, s := range staged {
				if s.target.absent {
					if s.renamed && (!s.target.sourceMatches(s.id, s.image) || !s.target.nameAbsent(s.name)) {
						return record, errConfigEditUncertain
					}
					continue
				}
				liveID, tempID, live, temp := s.target.sourceID, s.id, s.target.preimage, s.image
				if s.renamed {
					liveID, tempID, live, temp = tempID, liveID, temp, live
				}
				if !s.target.sourceMatches(liveID, live) || !s.target.stageMatches(s.name, tempID, temp) {
					return record, errConfigEditUncertain
				}
			}
			for i := len(staged) - 1; i >= 0; i-- {
				s := staged[i]
				if !s.renamed {
					continue
				}
				if !recovery.current() || !candidate.batchSourcesCurrent(replaced) || s.rollbackBatch() != nil {
					return record, errConfigEditUncertain
				}
				s.renamed = false
				delete(replaced, candidate.changes[i].source.path)
			}
			if !candidate.inputs.sourcesCurrent(configEditSource{}) {
				return record, errConfigEditUncertain
			}
		}
		for _, s := range staged {
			if !s.target.stageMatches(s.name, s.id, s.image) || removeConfigEditStage(s.target.parent, s.name, s.id) != nil || s.target.parent.Sync() != nil {
				return record, errConfigEditUncertain
			}
		}
		if recovery.finish(record, false) != nil {
			return record, errConfigEditUncertain
		}
		preserve = false
		return nil, cause
	}
	for i, s := range staged {
		// Check the entire source graph at each boundary, not just the next
		// file. Also recheck previously replaced metadata and identities.
		if !recovery.current() || !candidate.batchSourcesCurrent(replaced) {
			return abort(errConfigEditConflict)
		}
		for j := 0; j < i; j++ {
			if !staged[j].target.sourceMatches(staged[j].id, staged[j].image) {
				return abort(errConfigEditConflict)
			}
		}
		verifyDependencies := func() error {
			if len(beforeRename) != 0 {
				if err := beforeRename[0](); err != nil {
					return err
				}
			}
			if !candidate.inputs.dependenciesCurrent() {
				return errConfigEditConflict
			}
			return nil
		}
		if err := s.installBatch(verifyDependencies); err != nil {
			if errors.Is(err, errConfigEditUncertain) {
				return record, err
			}
			return abort(err)
		}
		s.renamed = true
		info, err := s.handle.Stat()
		if err != nil {
			return record, errConfigEditUncertain
		}
		change := candidate.changes[i]
		replaced[change.source.path] = configEditSource{change.source.path, change.post, info}
	}
	for _, s := range staged {
		if !s.target.sourceMatches(s.id, s.image) {
			return record, errConfigEditUncertain
		}
	}
	if !candidate.batchSourcesCurrent(replaced) {
		return record, errConfigEditPersistedInactive
	}
	// The whole batch is now durable. Retire retained original inodes before
	// publication; the private journal still holds every original preimage.
	for _, s := range staged {
		if s.target.absent {
			if !s.target.nameAbsent(s.name) {
				return record, errConfigEditUncertain
			}
			continue
		}
		if !s.target.stageMatches(s.name, s.target.sourceID, s.target.preimage) || removeConfigEditStage(s.target.parent, s.name, s.target.sourceID) != nil || s.target.parent.Sync() != nil {
			return record, errConfigEditUncertain
		}
	}
	for _, s := range staged {
		if !s.target.sourceMatches(s.id, s.image) {
			return record, errConfigEditUncertain
		}
	}
	if !candidate.batchSourcesCurrent(replaced) {
		return record, errConfigEditPersistedInactive
	}
	candidate.persistedFiles = replaced
	preserve = false
	return record, nil
}

func (s *configEditStagedFile) installBatch(beforeRename ...func() error) error {
	if s.target.absent {
		return s.target.relocateCreation(s.name, s.id, s.image, true, beforeRename...)
	}
	return s.target.exchange(s.name, s.target.sourceID, s.id, s.target.preimage, s.image, beforeRename...)
}

func (s *configEditStagedFile) rollbackBatch() error {
	if s.target.absent {
		return s.target.relocateCreation(s.name, s.id, s.image, false)
	}
	return s.target.exchange(s.name, s.id, s.target.sourceID, s.image, s.target.preimage)
}

// Recovery inspects the complete journal before touching any staging name.
// During an ordinary reload it is evidence-only. Startup may request an exact
// rollback of a known partial exchange, before serving any application.
func (recovery *configEditRecovery) reconcileBatch(inputs *frozenConfigEditInputs, record *configEditRecord) (string, error) {
	return recovery.reconcileBatchImages(inputs, record, false)
}

func (recovery *configEditRecovery) reconcileBatchImages(inputs *frozenConfigEditInputs, record *configEditRecord, rollback bool) (string, error) {
	if !record.validBatch() || !recovery.current() || !inputs.sourcesCurrent(configEditSource{}) {
		return "", errConfigEditUncertain
	}
	root := filepath.Dir(inputs.root.path)
	type evidence struct {
		file     *configEditFile
		entry    configEditRecord
		source   configEditSource
		outcome  string
		stageID  configEditFileIdentity
		stage    []byte
		hasStage bool
	}
	images := make([]evidence, 0, len(record.Entries))
	defer func() {
		for _, image := range images {
			image.file.close()
		}
	}()
	before, after := make([]configEditChange, 0, len(record.Entries)), make([]configEditChange, 0, len(record.Entries))
	stagesBytes := 0
	for _, entry := range record.Entries {
		path := filepath.Join(root, entry.Target)
		source, ok := inputs.files[path]
		var file *configEditFile
		var err error
		if entry.Absent {
			file, source, err = openConfigEditCreationImage(root, path, entry)
		} else if ok {
			file, err = openConfigEditFile(root, source)
		} else {
			return "", errConfigEditUncertain
		}
		if err != nil {
			return "", errConfigEditUncertain
		}
		images = append(images, evidence{file: file, entry: entry, source: source})
		image := &images[len(images)-1]
		if file.rootID.forJournal() != entry.Root || file.parentID.forJournal() != entry.Parent || file.metadata != (configEditFileMetadata{entry.Metadata.Mode, entry.Metadata.UID, entry.Metadata.GID}) {
			return "", errConfigEditUncertain
		}
		image.outcome = entry.classify(source.contents)
		if entry.Absent && file.absent {
			image.outcome = "preimage"
		}
		expected, other := entry.Original, entry.Replacement
		stageDigest := entry.After
		if image.outcome == "postimage" {
			expected, other = other, expected
			stageDigest = entry.Before
		}
		if image.outcome == "unknown" || file.sourceID.forJournal() != expected {
			return "", errConfigEditUncertain
		}
		image.stageID = configEditFileIdentity{file.parentID.mount, other.Inode, other.DeviceMajor, other.DeviceMinor}
		stage := openInspectorNoSymlinks(int(file.parent.Fd()), entry.Temp, unix.O_RDONLY|unix.O_NONBLOCK, configEditResolve)
		if stage != nil {
			if other.Inode == 0 {
				_ = stage.Close()
				return "", errConfigEditUncertain
			}
			stageID, idErr := configEditIdentity(stage)
			metadata, metaErr := configEditMetadata(stage)
			data, readErr := io.ReadAll(io.LimitReader(stage, int64(2*configInspectorMaxSourceBytes-stagesBytes)+1))
			_ = stage.Close()
			stagesBytes += len(data)
			if idErr != nil || metaErr != nil || readErr != nil || stagesBytes > 2*configInspectorMaxSourceBytes || stageID != image.stageID || metadata != file.metadata || sha256.Sum256(data) != stageDigest {
				return "", errConfigEditUncertain
			}
			image.stage, image.hasStage = data, true
		} else {
			var info unix.Stat_t
			if !errors.Is(unix.Fstatat(int(file.parent.Fd()), entry.Temp, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
				return "", errConfigEditUncertain
			}
		}
		if !entry.Absent {
			before = append(before, configEditChange{source, entry.Preimage})
		}
		post := source.contents
		if image.outcome == "preimage" {
			post = image.stage
		}
		after = append(after, configEditChange{source, post})
	}
	outcome := images[0].outcome
	for _, image := range images {
		if image.outcome != outcome {
			outcome = "partial"
			break
		}
	}
	verify := func(changes []configEditChange, graph string, semantic [32]byte) bool {
		compiled, err := inputs.compileSourceGraph(changes, true, record.Version >= 3)
		if err != nil || configEditorSourceDigest(compiled.source) != graph {
			return false
		}
		tree, err := configEditSyntaxTree(compiled.expanded.Contents)
		return err == nil && configEditSemanticDigest(tree) == semantic
	}
	switch outcome {
	case "preimage":
		if !verify(nil, record.BeforeGraph, *record.BeforeSemantic) {
			return "", errConfigEditUncertain
		}
	case "postimage":
		if !verify(nil, record.AfterGraph, *record.AfterSemantic) {
			return "", errConfigEditUncertain
		}
	case "partial":
		for _, image := range images {
			if !image.hasStage && !(image.entry.Absent && image.outcome == "postimage") {
				return "", errConfigEditUncertain
			}
		}
		if !verify(before, record.BeforeGraph, *record.BeforeSemantic) || !verify(after, record.AfterGraph, *record.AfterSemantic) {
			return "", errConfigEditUncertain
		}
		if !rollback {
			return "partial", errConfigEditUncertain
		}
		if record.Version == 3 {
			// Creation always happens first. The only recoverable partial
			// topology is the original graph plus its unreferenced new file.
			first := &images[0]
			if first.outcome != "postimage" || images[1].outcome != "preimage" ||
				!inputs.graphSourcesCurrent(nil, record.BeforeGraph) || !recovery.current() ||
				first.file.relocateCreation(first.entry.Temp, first.file.sourceID, first.source.contents, false) != nil {
				return "", errConfigEditUncertain
			}
			first.stageID, first.stage, first.hasStage = first.file.sourceID, first.source.contents, true
			first.file.absent = true
		}
		replaced := make(map[string]configEditSource)
		// The captured current graph includes both images; switch each
		// postimage to its original retained inode in reverse order.
		for i := len(images) - 1; i >= 0; i-- {
			image := &images[i]
			if image.outcome != "postimage" || image.entry.Absent {
				continue
			}
			if !recovery.current() || !inputs.sourcesCurrentBatch(replaced) || image.file.exchange(image.entry.Temp, image.file.sourceID, image.stageID, image.source.contents, image.stage) != nil {
				return "", errConfigEditUncertain
			}
			active := image.file.openSource()
			if active == nil {
				return "", errConfigEditUncertain
			}
			info, err := active.Stat()
			_ = active.Close()
			if err != nil {
				return "", errConfigEditUncertain
			}
			replaced[image.source.path] = configEditSource{image.source.path, image.stage, info}
			// Reuse exact identities and metadata for final stage cleanup.
			image.file.sourceID, image.stageID = image.stageID, image.file.sourceID
			image.stage = image.source.contents
			image.source = replaced[image.source.path]
		}
		if !inputs.sourcesCurrentBatch(replaced) {
			return "", errConfigEditUncertain
		}
		// Verify the restored canonical input before removing recovery evidence.
		document, err := readConfigEditDocument(inputs.root.path)
		if err != nil {
			return "", errConfigEditUncertain
		}
		restored, err := freezeConfigEditInputs(document)
		if err != nil {
			return "", errConfigEditUncertain
		}
		compiled, err := restored.compile("", nil)
		if err != nil || configEditorSourceDigest(compiled.source) != record.BeforeGraph {
			return "", errConfigEditUncertain
		}
		tree, err := configEditSyntaxTree(compiled.expanded.Contents)
		if err != nil || configEditSemanticDigest(tree) != *record.BeforeSemantic {
			return "", errConfigEditUncertain
		}
		inputs = restored
		outcome = "rolled-back"
	}
	for _, image := range images {
		file := image.file
		if file.absent {
			if !file.nameAbsent(file.name) {
				return "", errConfigEditUncertain
			}
		} else if !file.syncSource(image.source.contents) {
			return "", errConfigEditUncertain
		}
		if image.hasStage && !file.stageMatches(image.entry.Temp, image.stageID, image.stage) {
			return "", errConfigEditUncertain
		}
		if !image.hasStage {
			var info unix.Stat_t
			if !errors.Is(unix.Fstatat(int(file.parent.Fd()), image.entry.Temp, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
				return "", errConfigEditUncertain
			}
		}
		if !recovery.current() || removeConfigEditStage(file.parent, image.entry.Temp, image.stageID) != nil || file.parent.Sync() != nil {
			return "", errConfigEditUncertain
		}
	}
	if !inputs.sourcesCurrent(configEditSource{}) || recovery.finish(record, outcome == "postimage") != nil {
		return "", errConfigEditUncertain
	}
	return outcome, nil
}

// The staged creation can already exist on disk without being reachable
// from the current graph. Capture it through the same rooted descriptors.
func openConfigEditCreationImage(root, path string, entry configEditRecord) (*configEditFile, configEditSource, error) {
	source := configEditSource{path: path}
	file, err := openConfigEditAnchors(root, path)
	if err != nil {
		return nil, source, err
	}
	file.metadata = configEditFileMetadata{entry.Metadata.Mode, entry.Metadata.UID, entry.Metadata.GID}
	if file.nameAbsent(file.name) {
		file.absent = true
		return file, source, nil
	}
	active := file.openSource()
	if active != nil {
		defer func() { _ = active.Close() }()
		id, idErr := configEditIdentity(active)
		meta, metaErr := configEditMetadata(active)
		data, readErr := io.ReadAll(io.LimitReader(active, configInspectorMaxSourceBytes+1))
		info, statErr := active.Stat()
		if idErr == nil && id.forJournal() == entry.Replacement && metaErr == nil && meta == file.metadata &&
			readErr == nil && len(data) <= configInspectorMaxSourceBytes && sha256.Sum256(data) == entry.After && statErr == nil {
			file.sourceID = id
			return file, configEditSource{path, data, info}, nil
		}
	}
	file.close()
	return nil, source, errConfigEditUncertain
}

func (file *configEditFile) syncSource(contents []byte) bool {
	active := file.openSource()
	if active == nil {
		return false
	}
	defer func() { _ = active.Close() }()
	id, err := configEditIdentity(active)
	return err == nil && id == file.sourceID && active.Sync() == nil && file.sourceMatches(file.sourceID, contents)
}
