package config

import (
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// SetContainerDataOwner gives the configured container identity ownership of
// the bind-mounted tree. Callers use it on staged data or with the game stopped.
func (c *Config) SetContainerDataOwner(dir string) error {
	user := c.ContainerUser()
	if user == "" {
		return nil
	}
	rawUID, rawGID, _ := strings.Cut(user, ":")
	uid, uidErr := strconv.ParseUint(rawUID, 10, 32)
	gid, gidErr := strconv.ParseUint(rawGID, 10, 32)
	const unchanged = 1<<32 - 1
	if uidErr != nil || gidErr != nil || uid == unchanged || gid == unchanged {
		return fmt.Errorf("invalid numeric container UID/GID %q", user)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && uint64(stat.Uid) == uid && uint64(stat.Gid) == gid {
			return nil
		}
		return root.Lchown(path, int(uid), int(gid))
	})
}
