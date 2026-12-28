//go:build linux

package backups

import (
	"os"

	"golang.org/x/sys/unix"
)

// Advisory only. Never discard shared world pages used by running games.
func adviseStream(f *os.File) {
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_SEQUENTIAL)
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_NOREUSE)
}

// The archive was synced before publication and any upload has finished.
func releaseArchive(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	_ = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
}
