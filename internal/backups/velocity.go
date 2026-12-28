package backups

import (
	"context"
	"fmt"
	"io/fs"
	"os"
)

// Velocity has no world save barrier. Keep the full restorable tree except
// active logs and reject changes to regular files during the live copy.
type velocitySnapshot struct {
	root  *os.Root
	files map[string]os.FileInfo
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
