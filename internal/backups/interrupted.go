package backups

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// RecoverInterrupted runs once before admitting new operations. Only remove
// scratch files derived from known jobs. Preserve finalized archives for
// manual recovery if publication was interrupted.
func (m *Manager) RecoverInterrupted() error {
	servers, err := m.db.ListServers()
	if err != nil {
		return err
	}
	var failures []error
	for _, srv := range servers {
		rows, err := m.db.ListBackups(srv.ID)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, b := range rows {
			if b.Status != "creating" {
				continue
			}
			if id, e := uuid.Parse(b.ID); e == nil && id.String() == b.ID {
				partial := filepath.Join(m.cfg.BackupsDir(srv.ID), b.ID+".tar.gz.partial")
				for _, path := range []string{partial, partial + ".snap"} {
					if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
						failures = append(failures, e)
					}
				}
			}
			if e := m.db.UpdateBackupResult(b.ID, "failed", 0, ""); e != nil {
				failures = append(failures, e)
			}
		}
	}
	return errors.Join(failures...)
}
