package glance

import (
	"os"

	"golang.org/x/sys/unix"
)

func openInspectorRoot(path string) *os.File {
	return openInspectorNoSymlinks(unix.AT_FDCWD, path, unix.O_PATH|unix.O_DIRECTORY, 0)
}

func openInspectorSource(root *os.File, path string) *os.File {
	// A path replaced by a FIFO or terminal must not block or acquire a terminal.
	return openInspectorNoSymlinks(int(root.Fd()), path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY, unix.RESOLVE_BENEATH)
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
