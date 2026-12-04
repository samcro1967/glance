package glance

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type configEditWitness struct {
	dir  *os.File
	id   configEditFileIdentity
	name string
	live []byte
}

func (recovery *configEditRecovery) bindWitness(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return errConfigEditFilesystem
	}
	name := configEditWitnessPath(path)
	if witness := recovery.witness; witness != nil {
		if filepath.Join(witness.dir.Name(), witness.name) == name {
			return nil
		}
		return errConfigEditFilesystem
	}
	dir := openInspectorNoSymlinks(unix.AT_FDCWD, filepath.Dir(path), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if dir == nil {
		return errConfigEditFilesystem
	}
	id, err := configEditIdentity(dir)
	if err != nil {
		_ = dir.Close()
		return errConfigEditFilesystem
	}
	recovery.witness = &configEditWitness{dir: dir, id: id, name: filepath.Base(name)}
	return nil
}

func (w *configEditWitness) current() bool {
	dir := openInspectorNoSymlinks(unix.AT_FDCWD, w.dir.Name(), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if dir == nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	id, err := configEditIdentity(dir)
	return err == nil && id == w.id
}

// The journal fingerprint covers the transaction ID and full evidence. The
// witness contains no paths or YAML. Directory identity and the scoped name
// prevent a copied witness from being used to authorize a different root.
func (w *configEditWitness) image(journal []byte) []byte {
	value := struct {
		Version int
		Scope   string
		Root    configEditJournalIdentity
		Journal [32]byte
	}{1, w.name, w.id.forJournal(), sha256.Sum256(journal)}
	image, _ := json.Marshal(value)
	return image
}

func (w *configEditWitness) read() ([]byte, error) {
	if !w.current() {
		return nil, errConfigEditUncertain
	}
	dir := int(w.dir.Fd())
	file := openInspectorNoSymlinks(dir, w.name, unix.O_RDONLY|unix.O_NONBLOCK, configEditResolve)
	if file == nil {
		var stat unix.Stat_t
		if errors.Is(unix.Fstatat(dir, w.name, &stat, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT) {
			return nil, nil
		}
		return nil, errConfigEditUncertain
	}
	defer func() { _ = file.Close() }()
	if !configEditPrivateRecord(file) {
		return nil, errConfigEditUncertain
	}
	const limit = 512
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return nil, errConfigEditUncertain
	}
	return data, nil
}

func (w *configEditWitness) begin(journal []byte) error {
	if !w.current() {
		return errConfigEditUncertain
	}
	fd, err := unix.Openat(int(w.dir.Fd()), w.name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return errConfigEditUncertain
	}
	file := os.NewFile(uintptr(fd), w.name)
	defer func() { _ = file.Close() }()
	image := w.image(journal)
	// A partial witness is intentionally left in place. Startup cannot
	// confuse it with a clean state, and no exchange preceded this boundary.
	if !configEditPrivateRecord(file) {
		return errConfigEditUncertain
	}
	if _, err := file.Write(image); err != nil || file.Sync() != nil || w.dir.Sync() != nil {
		return errConfigEditUncertain
	}
	w.live = image
	return nil
}

func (w *configEditWitness) matches() bool {
	actual, err := w.read()
	return err == nil && bytes.Equal(actual, w.live)
}

func (w *configEditWitness) finish() error {
	if !w.matches() {
		return errConfigEditUncertain
	}
	if w.live != nil {
		if err := unix.Unlinkat(int(w.dir.Fd()), w.name, 0); err != nil || w.dir.Sync() != nil {
			return errConfigEditUncertain
		}
		w.live = nil
	}
	return nil
}
