package backups

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Velocity has no world save barrier. Keep the full restorable tree except
// active logs and reject changes to regular files during the live copy.
type velocitySnapshot struct {
	root  *os.Root
	files map[string]os.FileInfo
}

func (v *velocitySnapshot) copyFile(dst io.Writer, rel string, info os.FileInfo) error {
	f, err := openFileWithTimeout(v.root.Open, rel, openTimeout)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return fmt.Errorf("Velocity file changed before copy: %s", rel)
	}
	v.files[filepath.ToSlash(rel)] = info
	// Bound reads even when a plugin continually appends to a file.
	_, err = io.CopyN(dst, f, info.Size())
	return err
}

func (v *velocitySnapshot) verify(ctx context.Context) error {
	if config := v.files["velocity.toml"]; config == nil || config.Size() == 0 {
		return fmt.Errorf("live Velocity backup requires a non-empty regular velocity.toml")
	}
	count := 0
	err := fs.WalkDir(v.root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "logs" && entry.IsDir() {
			return fs.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		old := v.files[name]
		if old == nil || !os.SameFile(old, info) || old.Size() != info.Size() || !old.ModTime().Equal(info.ModTime()) || old.Mode() != info.Mode() {
			return fmt.Errorf("Velocity file changed during backup: %s", name)
		}
		count++
		return nil
	})
	if err != nil {
		return err
	}
	if count != len(v.files) {
		return fmt.Errorf("Velocity files disappeared during backup")
	}
	return nil
}
