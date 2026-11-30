package glance

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	configEditPending  = "pending.json"
	configEditPrevious = "previous.json"
	configEditShadow   = ".pending-next"
	configEditLock     = "transaction.lock"
	configEditLogLimit = 2*configInspectorMaxSourceBytes + 16384
)

type configEditRecovery struct {
	dir     *os.File
	lock    *os.File
	id      configEditFileIdentity
	witness *configEditWitness
}

type configEditJournalIdentity struct {
	Inode       uint64 `json:"inode"`
	DeviceMajor uint32 `json:"deviceMajor"`
	DeviceMinor uint32 `json:"deviceMinor"`
}

func (id configEditFileIdentity) forJournal() configEditJournalIdentity {
	return configEditJournalIdentity{id.inode, id.deviceMajor, id.deviceMinor}
}

// The on-disk record is operator-private. It must never be marshaled into an
// inspector API response or included in diagnostic logs.
type configEditRecord struct {
	Version        int                        `json:"version"`
	TransactionID  string                     `json:"transactionId"`
	Target         string                     `json:"target"`
	Temp           string                     `json:"temporaryName"`
	Root           configEditJournalIdentity  `json:"root"`
	Parent         configEditJournalIdentity  `json:"parent"`
	Original       configEditJournalIdentity  `json:"original"`
	Replacement    configEditJournalIdentity  `json:"replacement"`
	Before         [32]byte                   `json:"preimageDigest"`
	After          [32]byte                   `json:"postimageDigest"`
	Absent         bool                       `json:"absentPreimage,omitempty"`
	Preimage       []byte                     `json:"preimage"`
	Entries        []configEditRecord         `json:"entries,omitempty"`
	Metadata       *configEditJournalMetadata `json:"metadata,omitempty"`
	BeforeGraph    string                     `json:"beforeGraph,omitempty"`
	AfterGraph     string                     `json:"afterGraph,omitempty"`
	BeforeSemantic *[32]byte                  `json:"beforeSemantic,omitempty"`
	AfterSemantic  *[32]byte                  `json:"afterSemantic,omitempty"`
}

func configEditPathWithin(parent, path string) bool {
	relative, err := filepath.Rel(parent, path)
	return err == nil && filepath.IsLocal(relative)
}

func openConfigEditRecovery(path string, forbidden ...string) (*configEditRecovery, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errConfigEditFilesystem
	}
	dir := openInspectorNoSymlinks(unix.AT_FDCWD, path, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if dir == nil {
		return nil, errConfigEditFilesystem
	}
	recovery := &configEditRecovery{dir: dir}
	valid := false
	defer func() {
		if !valid {
			recovery.close()
		}
	}()
	info, err := dir.Stat()
	if err != nil || info.Mode().Perm() != 0o700 {
		return nil, errConfigEditFilesystem
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &stat); err != nil || stat.Uid != uint32(os.Geteuid()) {
		return nil, errConfigEditFilesystem
	}
	recovery.id, err = configEditDirectory(dir)
	if err != nil {
		return nil, err
	}
	if !configEditRecoveryOutside(path, forbidden...) {
		return nil, errConfigEditFilesystem
	}
	fd, err := unix.Openat(int(dir.Fd()), configEditLock,
		unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, errConfigEditFilesystem
	}
	recovery.lock = os.NewFile(uintptr(fd), configEditLock)
	if !configEditPrivateRecord(recovery.lock) {
		return nil, errConfigEditFilesystem
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errConfigEditConflict
		}
		return nil, errConfigEditFilesystem
	}
	if !recovery.current() || recovery.lock.Sync() != nil || dir.Sync() != nil {
		return nil, errConfigEditFilesystem
	}
	valid = true
	return recovery, nil
}

func configEditRecoveryOutside(path string, forbidden ...string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	for _, name := range forbidden {
		if name == "" {
			continue
		}
		absolute, err := filepath.Abs(name)
		if err != nil || configEditPathWithin(absolute, path) || configEditPathWithin(path, absolute) {
			return false
		}
		if resolved, err := filepath.EvalSymlinks(absolute); err == nil &&
			(configEditPathWithin(resolved, path) || configEditPathWithin(path, resolved)) {
			return false
		}
		if other, err := os.Stat(absolute); err == nil && os.SameFile(info, other) {
			return false
		}
	}
	return true
}

func configEditPrivateRecord(file *os.File) bool {
	metadata, err := configEditMetadata(file)
	return err == nil && metadata.mode == 0o600 && metadata.uid == uint32(os.Geteuid())
}

func (recovery *configEditRecovery) current() bool {
	dir := openInspectorNoSymlinks(unix.AT_FDCWD, recovery.dir.Name(), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if dir == nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	id, err := configEditDirectory(dir)
	if err != nil || id != recovery.id {
		return false
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(dir.Fd()), &stat); err != nil ||
		stat.Mode&0o7777 != 0o700 || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	lock := openInspectorNoSymlinks(int(dir.Fd()), configEditLock, unix.O_RDONLY|unix.O_NONBLOCK, configEditResolve)
	if lock == nil {
		return false
	}
	defer func() { _ = lock.Close() }()
	first, firstErr := lock.Stat()
	second, secondErr := recovery.lock.Stat()
	return firstErr == nil && secondErr == nil && os.SameFile(first, second) && configEditPrivateRecord(lock) &&
		(recovery.witness == nil || recovery.witness.live == nil || recovery.witness.matches())
}

func (recovery *configEditRecovery) close() {
	if recovery.witness != nil {
		_ = recovery.witness.dir.Close()
	}
	if recovery.lock != nil {
		_ = recovery.lock.Close()
	}
	_ = recovery.dir.Close()
}

func (recovery *configEditRecovery) read(name string) (*configEditRecord, error) {
	dir := int(recovery.dir.Fd())
	file := openInspectorNoSymlinks(dir, name, unix.O_RDONLY|unix.O_NONBLOCK, configEditResolve)
	if file == nil {
		var info unix.Stat_t
		if err := unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
			if name == configEditPending && !recovery.verifyWitness(nil) {
				return nil, errConfigEditUncertain
			}
			return nil, nil
		}
		return nil, errConfigEditUncertain
	}
	defer func() { _ = file.Close() }()
	if !configEditPrivateRecord(file) {
		return nil, errConfigEditUncertain
	}
	data, err := io.ReadAll(io.LimitReader(file, configEditLogLimit+1))
	if err != nil || len(data) > configEditLogLimit {
		return nil, errConfigEditUncertain
	}
	var record configEditRecord
	if err := json.Unmarshal(data, &record); err != nil || !record.valid() {
		return nil, errConfigEditUncertain
	}
	if name == configEditPending && !recovery.verifyWitness(data) {
		return nil, errConfigEditUncertain
	}
	return &record, nil
}

func (recovery *configEditRecovery) verifyWitness(journal []byte) bool {
	witness := recovery.witness
	if witness == nil {
		return true
	}
	actual, err := witness.read()
	if err != nil {
		return false
	}
	if actual == nil {
		return witness.live == nil // Includes journals written by older builds.
	}
	if journal == nil || !bytes.Equal(actual, witness.image(journal)) ||
		witness.live != nil && !bytes.Equal(actual, witness.live) {
		return false
	}
	witness.live = actual
	return true
}

func (record *configEditRecord) valid() bool {
	if record.batch() {
		return record.validBatch()
	}
	return record.validEntry() && !record.Absent && record.Original.Inode != 0 &&
		len(record.Preimage) <= configInspectorMaxSourceBytes && sha256.Sum256(record.Preimage) == record.Before &&
		record.Before != record.After
}

func (record *configEditRecord) validEntry() bool {
	return len(record.Entries) == 0 && record.Version == 1 && record.TransactionID != "" &&
		filepath.IsLocal(record.Target) && record.Target != "." && filepath.Clean(record.Target) == record.Target &&
		record.Temp == filepath.Base(record.Temp) && strings.HasPrefix(record.Temp, ".glance-edit-") &&
		record.Root.Inode != 0 && record.Parent.Inode != 0 && record.Replacement.Inode != 0
}

func (recovery *configEditRecovery) writePending(record *configEditRecord) error {
	if !recovery.current() || !record.valid() {
		return errConfigEditFilesystem
	}
	if old, err := recovery.read(configEditPending); err != nil || old != nil {
		return errConfigEditUncertain
	}
	if _, err := recovery.read(configEditPrevious); err != nil {
		return errConfigEditUncertain
	}
	data, err := json.Marshal(record)
	if err != nil || len(data) > configEditLogLimit {
		return errConfigEditFilesystem
	}
	dir := int(recovery.dir.Fd())
	fd, err := unix.Openat(dir, configEditShadow,
		unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return errConfigEditUncertain
	}
	file := os.NewFile(uintptr(fd), configEditShadow)
	defer func() {
		_ = file.Close()
		_ = unix.Unlinkat(dir, configEditShadow, 0)
	}()
	if !configEditPrivateRecord(file) {
		return errConfigEditFilesystem
	}
	if _, err := file.Write(data); err != nil || file.Sync() != nil {
		return errConfigEditFilesystem
	}
	if !recovery.current() {
		return errConfigEditUncertain
	}
	if err := unix.Renameat2(dir, configEditShadow, dir, configEditPending, unix.RENAME_NOREPLACE); err != nil ||
		recovery.dir.Sync() != nil {
		return errConfigEditUncertain
	}
	if recovery.witness != nil {
		return recovery.witness.begin(data)
	}
	return nil
}

func (recovery *configEditRecovery) finish(record *configEditRecord, keep bool) error {
	if !recovery.current() {
		return errConfigEditUncertain
	}
	current, err := recovery.read(configEditPending)
	if err != nil || current == nil || !sameConfigEditRecord(current, record) {
		return errConfigEditUncertain
	}
	// Both complete images and file metadata have already been verified by
	// the caller. Clear and sync the witness while the journal still exists.
	if recovery.witness != nil && recovery.witness.finish() != nil {
		return errConfigEditUncertain
	}
	dir := int(recovery.dir.Fd())
	if keep {
		err = unix.Renameat(dir, configEditPending, dir, configEditPrevious)
	} else {
		err = unix.Unlinkat(dir, configEditPending, 0)
	}
	if err != nil || recovery.dir.Sync() != nil {
		return errConfigEditUncertain
	}
	return nil
}

func (record *configEditRecord) classify(contents []byte) string {
	switch sha256.Sum256(contents) {
	case record.Before:
		if bytes.Equal(contents, record.Preimage) {
			return "preimage"
		}
	case record.After:
		return "postimage"
	}
	return "unknown"
}

// The inputs must be from the canonically validated startup configuration.
// Pending records describe past outcomes. Recovery never writes a YAML file.
func (recovery *configEditRecovery) reconcile(inputs *frozenConfigEditInputs) (string, error) {
	record, err := recovery.read(configEditPending)
	if err != nil {
		return "", err
	}
	if err := recovery.checkShadow(); err != nil {
		return "", err
	}
	if record == nil {
		return "", nil
	}
	if record.batch() {
		return recovery.reconcileBatch(inputs, record)
	}
	rootPath := filepath.Dir(inputs.root.path)
	source, available := inputs.files[filepath.Join(rootPath, record.Target)]
	if !available || !inputs.sourcesCurrent(configEditSource{}) {
		return "", errConfigEditUncertain
	}
	file, err := openConfigEditFile(rootPath, source)
	if err != nil {
		return "", errConfigEditUncertain
	}
	defer file.close()
	if file.rootID.forJournal() != record.Root || file.parentID.forJournal() != record.Parent {
		return "", errConfigEditUncertain
	}
	match := record.classify(source.contents)
	keep := match == "postimage"
	expected := record.Original
	if keep {
		expected = record.Replacement
	}
	if match == "unknown" || file.sourceID.forJournal() != expected {
		return "", errConfigEditUncertain
	}
	active := file.openSource()
	if active == nil {
		return "", errConfigEditUncertain
	}
	defer func() { _ = active.Close() }()
	openedID, err := configEditIdentity(active)
	if err != nil || openedID != file.sourceID || active.Sync() != nil {
		return "", errConfigEditUncertain
	}
	stageID := configEditFileIdentity{file.parentID.mount, record.Replacement.Inode,
		record.Replacement.DeviceMajor, record.Replacement.DeviceMinor}
	if err := removeConfigEditStage(file.parent, record.Temp, stageID); err != nil ||
		file.parent.Sync() != nil || !file.sourceMatches(file.sourceID, source.contents) {
		return "", errConfigEditUncertain
	}
	if err := recovery.finish(record, keep); err != nil {
		return "", err
	}
	return match, nil
}

func (recovery *configEditRecovery) checkShadow() error {
	var info unix.Stat_t
	err := unix.Fstatat(int(recovery.dir.Fd()), configEditShadow, &info, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	// An interrupted journal publication remains private. Require operator
	// reconciliation before another edit can discard its evidence.
	return errConfigEditUncertain
}
