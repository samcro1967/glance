package glance

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

var (
	errConfigEditFilesystem = errors.New("configuration filesystem is ineligible")
	errConfigEditConflict   = errors.New("configuration source changed")
	errConfigEditUncertain  = errors.New("configuration persistence could not be verified")
)

const configEditResolve = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_XDEV

type configEditFileIdentity struct {
	mount, inode uint64
	deviceMajor  uint32
	deviceMinor  uint32
}

type configEditFileMetadata struct {
	mode     uint32
	uid, gid uint32
}

type configEditFile struct {
	root, parent *os.File
	rootID       configEditFileIdentity
	parentID     configEditFileIdentity
	sourceID     configEditFileIdentity
	metadata     configEditFileMetadata
	parentName   string
	name         string
	preimage     []byte
	absent       bool
}

func configEditIdentity(file *os.File) (configEditFileIdentity, error) {
	var info unix.Statx_t
	const mask = unix.STATX_INO | unix.STATX_MNT_ID
	if err := unix.Statx(int(file.Fd()), "", unix.AT_EMPTY_PATH|unix.AT_STATX_SYNC_AS_STAT, mask, &info); err != nil ||
		info.Mask&mask != mask {
		return configEditFileIdentity{}, errConfigEditFilesystem
	}
	return configEditFileIdentity{info.Mnt_id, info.Ino, info.Dev_major, info.Dev_minor}, nil
}

func configEditDirectory(file *os.File) (configEditFileIdentity, error) {
	var fs unix.Statfs_t
	// This is the initial qualified local-filesystem profile. A directory
	// bind mount can still qualify when the underlying filesystem matches.
	if err := unix.Fstatfs(int(file.Fd()), &fs); err != nil ||
		fs.Type != unix.EXT4_SUPER_MAGIC || fs.Flags&unix.ST_RDONLY != 0 {
		return configEditFileIdentity{}, errConfigEditFilesystem
	}
	info, err := file.Stat()
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o002 != 0 {
		return configEditFileIdentity{}, errConfigEditFilesystem
	}
	return configEditIdentity(file)
}

func configEditMetadata(file *os.File) (configEditFileMetadata, error) {
	fd := int(file.Fd())
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Nlink != 1 || info.Mode&0o7133 != 0 || info.Mode&0o222 == 0 {
		return configEditFileMetadata{}, errConfigEditFilesystem
	}
	if attrs, err := unix.Flistxattr(fd, nil); err != nil || attrs != 0 {
		return configEditFileMetadata{}, errConfigEditFilesystem
	}
	// The ordinary extents flag is permitted on the qualified ext filesystem.
	const extentsFlag = 0x80000
	if flags, err := unix.IoctlGetInt(fd, unix.FS_IOC_GETFLAGS); err != nil || flags & ^extentsFlag != 0 {
		return configEditFileMetadata{}, errConfigEditFilesystem
	}
	if err := unix.Faccessat2(fd, "", unix.W_OK, unix.AT_EMPTY_PATH|unix.AT_EACCESS); err != nil {
		return configEditFileMetadata{}, errConfigEditFilesystem
	}
	return configEditFileMetadata{uint32(info.Mode) & 0o777, info.Uid, info.Gid}, nil
}

func openConfigEditAnchors(rootPath, path string) (*configEditFile, error) {
	relative, err := filepath.Rel(rootPath, path)
	if err != nil || !filepath.IsLocal(relative) || relative == "." || inspectorHasParentTraversal(path) {
		return nil, errConfigEditFilesystem
	}
	file := &configEditFile{
		root:       openInspectorNoSymlinks(unix.AT_FDCWD, rootPath, unix.O_RDONLY|unix.O_DIRECTORY, 0),
		parentName: filepath.Dir(relative),
		name:       filepath.Base(relative),
	}
	if file.root == nil {
		return nil, errConfigEditFilesystem
	}
	valid := false
	defer func() {
		if !valid {
			file.close()
		}
	}()
	if file.rootID, err = configEditDirectory(file.root); err != nil {
		return nil, err
	}
	file.parent = openInspectorNoSymlinks(int(file.root.Fd()), file.parentName, unix.O_RDONLY|unix.O_DIRECTORY, configEditResolve)
	if file.parent == nil {
		return nil, errConfigEditFilesystem
	}
	if file.parentID, err = configEditDirectory(file.parent); err != nil {
		return nil, err
	}
	valid = true
	return file, nil
}

func openConfigEditFile(rootPath string, target configEditSource) (*configEditFile, error) {
	file, err := openConfigEditAnchors(rootPath, target.path)
	if err != nil {
		return nil, err
	}
	valid := false
	defer func() {
		if !valid {
			file.close()
		}
	}()
	file.preimage = target.contents
	if target.info == nil {
		if !file.nameAbsent(file.name) {
			return nil, errConfigEditConflict
		}
		file.absent = true
		valid = true
		return file, nil
	}
	opened := file.openSource()
	if opened == nil {
		return nil, errConfigEditConflict
	}
	defer func() { _ = opened.Close() }()
	info, err := opened.Stat()
	if err != nil || !os.SameFile(target.info, info) {
		return nil, errConfigEditConflict
	}
	if file.metadata, err = configEditMetadata(opened); err != nil {
		return nil, err
	}
	if file.sourceID, err = configEditIdentity(opened); err != nil {
		return nil, err
	}
	if !configEditBytesEqual(opened, file.preimage) {
		return nil, errConfigEditConflict
	}
	valid = true
	return file, nil
}

func (file *configEditFile) close() {
	if file.parent != nil {
		_ = file.parent.Close()
	}
	_ = file.root.Close()
}

func (file *configEditFile) nameAbsent(name string) bool {
	var info unix.Stat_t
	return file.anchorsCurrent() &&
		errors.Is(unix.Fstatat(int(file.parent.Fd()), name, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func (file *configEditFile) openSource() *os.File {
	return openInspectorNoSymlinks(int(file.parent.Fd()), file.name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY, configEditResolve)
}

func configEditBytesEqual(file *os.File, expected []byte) bool {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(len(expected))+1))
	return err == nil && bytes.Equal(data, expected)
}

func (file *configEditFile) anchorsCurrent() bool {
	root := openInspectorNoSymlinks(unix.AT_FDCWD, file.root.Name(), unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if root == nil {
		return false
	}
	defer func() { _ = root.Close() }()
	if id, err := configEditDirectory(root); err != nil || id != file.rootID {
		return false
	}
	parent := openInspectorNoSymlinks(int(root.Fd()), file.parentName, unix.O_RDONLY|unix.O_DIRECTORY, configEditResolve)
	if parent == nil {
		return false
	}
	defer func() { _ = parent.Close() }()
	id, err := configEditDirectory(parent)
	return err == nil && id == file.parentID
}

func (file *configEditFile) sourceMatches(identity configEditFileIdentity, contents []byte) bool {
	if !file.anchorsCurrent() {
		return false
	}
	current := file.openSource()
	if current == nil {
		return false
	}
	defer func() { _ = current.Close() }()
	id, identityErr := configEditIdentity(current)
	metadata, metadataErr := configEditMetadata(current)
	return identityErr == nil && id == identity && metadataErr == nil && metadata == file.metadata &&
		configEditBytesEqual(current, contents)
}

type configEditStagedFile struct {
	target  *configEditFile
	handle  *os.File
	name    string
	id      configEditFileIdentity
	image   []byte
	renamed bool
}

func (file *configEditFile) stage() (*configEditStagedFile, error) {
	if !file.anchorsCurrent() {
		return nil, errConfigEditFilesystem
	}
	name := ".glance-edit-" + rand.Text()
	fd, err := unix.Openat(int(file.parent.Fd()), name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, errConfigEditFilesystem
	}
	staged := &configEditStagedFile{target: file, handle: os.NewFile(uintptr(fd), name), name: name}
	staged.id, err = configEditIdentity(staged.handle)
	if err != nil {
		_ = staged.handle.Close()
		return nil, err
	}
	if !configEditPrivateRecord(staged.handle) {
		staged.close()
		return nil, errConfigEditFilesystem
	}
	if file.absent {
		file.metadata, err = configEditMetadata(staged.handle)
		if err != nil {
			staged.close()
			return nil, err
		}
	}
	return staged, nil
}

func (staged *configEditStagedFile) write(contents []byte) error {
	if len(contents) > configInspectorMaxSourceBytes || staged.image != nil {
		return errConfigEditFilesystem
	}
	file := staged.target
	if _, err := staged.handle.Write(contents); err != nil {
		return errConfigEditFilesystem
	}
	if err := staged.handle.Chown(int(file.metadata.uid), int(file.metadata.gid)); err != nil {
		return errConfigEditFilesystem
	}
	if err := staged.handle.Chmod(os.FileMode(file.metadata.mode)); err != nil {
		return errConfigEditFilesystem
	}
	if metadata, err := configEditMetadata(staged.handle); err != nil || metadata != file.metadata {
		return errConfigEditFilesystem
	}
	if staged.handle.Sync() != nil {
		return errConfigEditFilesystem
	}
	staged.image = bytes.Clone(contents)
	return nil
}

func (staged *configEditStagedFile) close() {
	if !staged.renamed {
		_ = removeConfigEditStage(staged.target.parent, staged.name, staged.id)
	}
	_ = staged.handle.Close()
}

func removeConfigEditStage(parent *os.File, name string, expected configEditFileIdentity) error {
	fd := int(parent.Fd())
	file := openInspectorNoSymlinks(fd, name, unix.O_PATH, configEditResolve)
	if file == nil {
		var info unix.Stat_t
		if err := unix.Fstatat(fd, name, &info, unix.AT_SYMLINK_NOFOLLOW); errors.Is(err, unix.ENOENT) {
			return nil
		}
		return errConfigEditUncertain
	}
	defer func() { _ = file.Close() }()
	if id, err := configEditIdentity(file); err != nil || id != expected {
		return errConfigEditUncertain
	}
	if err := unix.Unlinkat(fd, name, 0); err != nil {
		return errConfigEditUncertain
	}
	return nil
}

func (staged *configEditStagedFile) replace(beforeRename ...func() error) error {
	if staged.image == nil || staged.renamed {
		return errConfigEditFilesystem
	}
	file := staged.target
	parent := int(file.parent.Fd())
	temp := openInspectorNoSymlinks(parent, staged.name, unix.O_RDONLY|unix.O_NONBLOCK, configEditResolve)
	if temp == nil {
		return errConfigEditConflict
	}
	defer func() { _ = temp.Close() }()
	id, err := configEditIdentity(temp)
	metadata, metadataErr := configEditMetadata(temp)
	if err != nil || metadataErr != nil || id != staged.id || metadata != file.metadata ||
		!configEditBytesEqual(temp, staged.image) || !file.sourceMatches(file.sourceID, file.preimage) {
		return errConfigEditConflict
	}
	if len(beforeRename) != 0 {
		if err := beforeRename[0](); err != nil {
			return err
		}
	}
	if !file.sourceMatches(file.sourceID, file.preimage) ||
		!file.stageMatches(staged.name, staged.id, staged.image) {
		return errConfigEditConflict
	}
	// The recovery lock coordinates cooperating writers. A writer ignoring
	// it can still replace the pathname between this check and rename.
	if err := unix.Renameat(parent, staged.name, parent, file.name); err != nil {
		// Establish a clean failure only when the original inode and
		// contents remain verifiable.
		if file.sourceMatches(file.sourceID, file.preimage) {
			return errConfigEditFilesystem
		}
		return errConfigEditUncertain
	}
	staged.renamed = true
	if err := file.parent.Sync(); err != nil || !file.sourceMatches(staged.id, staged.image) {
		return errConfigEditUncertain
	}
	return nil
}

// Verify the other name in a batch exchange with the same metadata and byte
// requirements as the live source. The original inode is retained until the
// complete batch has been persisted or rolled back.
func (file *configEditFile) stageMatches(name string, identity configEditFileIdentity, contents []byte) bool {
	if !file.anchorsCurrent() {
		return false
	}
	temp := openInspectorNoSymlinks(int(file.parent.Fd()), name, unix.O_RDONLY|unix.O_NONBLOCK, configEditResolve)
	if temp == nil {
		return false
	}
	defer func() { _ = temp.Close() }()
	id, err := configEditIdentity(temp)
	metadata, metaErr := configEditMetadata(temp)
	return err == nil && metaErr == nil && id == identity && metadata == file.metadata && configEditBytesEqual(temp, contents)
}

// Exchange is atomic for one pair of names, not for a batch. Unlike an
// ordinary replacement it retains the old inode under the private stage name,
// making an exact inverse possible while all source evidence is still current.
func (file *configEditFile) exchange(name string, liveID, tempID configEditFileIdentity, live, temp []byte, beforeRename ...func() error) error {
	current := func() bool { return file.sourceMatches(liveID, live) && file.stageMatches(name, tempID, temp) }
	if !current() {
		return errConfigEditConflict
	}
	if len(beforeRename) != 0 {
		if err := beforeRename[0](); err != nil {
			return err
		}
	}
	// The callback can take time; recheck immediately before the exchange.
	if !current() {
		return errConfigEditConflict
	}
	parent := int(file.parent.Fd())
	if err := unix.Renameat2(parent, name, parent, file.name, unix.RENAME_EXCHANGE); err != nil {
		if current() {
			return errConfigEditFilesystem
		}
		return errConfigEditUncertain
	}
	if file.parent.Sync() != nil || !file.sourceMatches(tempID, temp) || !file.stageMatches(name, liveID, live) {
		return errConfigEditUncertain
	}
	return nil
}

// relocateCreation publishes or parks the same verified inode. The
// destination must be absent at the syscall, including for rollback.
func (file *configEditFile) relocateCreation(name string, id configEditFileIdentity, image []byte, publish bool, beforeRename ...func() error) error {
	from, to := name, file.name
	moved := func() bool { return file.sourceMatches(id, image) && file.nameAbsent(name) }
	current := func() bool { return file.stageMatches(name, id, image) && file.nameAbsent(file.name) }
	if !publish {
		from, to = to, from
		current, moved = moved, current
	}
	if !current() {
		return errConfigEditConflict
	}
	if len(beforeRename) != 0 {
		if err := beforeRename[0](); err != nil {
			return err
		}
	}
	if !current() {
		return errConfigEditConflict
	}
	parent := int(file.parent.Fd())
	if err := unix.Renameat2(parent, from, parent, to, unix.RENAME_NOREPLACE); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return errConfigEditConflict
		}
		if current() {
			return errConfigEditFilesystem
		}
		return errConfigEditUncertain
	}
	if file.parent.Sync() != nil || !moved() {
		return errConfigEditUncertain
	}
	return nil
}

func readConfigEditIncludeDependency(root, path string) (configEditSource, error) {
	file, err := openConfigEditAnchors(root, path)
	if err != nil {
		return configEditSource{}, err
	}
	defer file.close()
	active := file.openSource()
	if active == nil {
		return configEditSource{}, errConfigEditSource
	}
	defer func() { _ = active.Close() }()
	if _, err := configEditMetadata(active); err != nil {
		return configEditSource{}, err
	}
	info, err := active.Stat()
	data, readErr := io.ReadAll(io.LimitReader(active, configInspectorMaxSourceBytes+1))
	if err != nil || readErr != nil || len(data) > configInspectorMaxSourceBytes || !file.anchorsCurrent() {
		return configEditSource{}, errConfigEditSource
	}
	return configEditSource{path, data, info}, nil
}
