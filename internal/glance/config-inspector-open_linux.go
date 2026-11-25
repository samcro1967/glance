package glance

import (
	"io"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func readConfigEditVariableFile(path string, limit int) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, errConfigEditInputs
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, errConfigEditInputs
	}
	return data, nil
}

func openInspectorRoot(path string) *os.File {
	return openInspectorNoSymlinks(unix.AT_FDCWD, path, unix.O_PATH|unix.O_DIRECTORY, 0)
}

func openInspectorSource(root *os.File, path string) *os.File {
	// A path replaced by a FIFO or terminal must not block or acquire a terminal.
	return openInspectorNoSymlinks(int(root.Fd()), path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY, unix.RESOLVE_BENEATH)
}

// The writable profile additionally excludes mount crossings and hard links.
// Keep read-only provenance working even when this stronger proof is unavailable.
func openConfigEditSource(root *os.File, path string, original *os.File) (*os.File, os.FileInfo) {
	absolute, err := filepath.Abs(path)
	if err != nil || inspectorHasParentTraversal(path) {
		return nil, nil
	}
	relative, err := filepath.Rel(root.Name(), absolute)
	if err != nil || !filepath.IsLocal(relative) {
		return nil, nil
	}
	file := openInspectorNoSymlinks(int(root.Fd()), relative, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY,
		unix.RESOLVE_BENEATH|unix.RESOLVE_NO_XDEV)
	if file == nil {
		return nil, nil
	}
	info, err := file.Stat()
	if err == nil && info.Mode().IsRegular() {
		stat, valid := info.Sys().(*syscall.Stat_t)
		if valid && stat.Nlink == 1 {
			if original == nil {
				return file, info
			}
			if current, err := original.Stat(); err == nil && os.SameFile(current, info) {
				return file, info
			}
		}
	}
	_ = file.Close()
	return nil, nil
}

func openInspectorNoSymlinks(dir int, path string, flags, resolve uint64) *os.File {
	fd, err := unix.Openat2(dir, path, &unix.OpenHow{
		Flags: flags | unix.O_CLOEXEC, Resolve: resolve | unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil
	}
	return os.NewFile(uintptr(fd), path)
}
