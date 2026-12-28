//go:build !linux

package backups

import "os"

func adviseStream(*os.File) {}
func releaseArchive(string) {}
