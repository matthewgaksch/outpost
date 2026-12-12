package files

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func serverDataHold(dest string) string {
	return filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".hold")
}

// RecoverServerDataDir returns the original world after an interrupted tree replacement.
// The server must be stopped and its operation lock held.
func RecoverServerDataDir(dest string) error {
	for _, hold := range []string{serverDataHold(dest), dest + ".wipe-hold"} {
		if err := recoverServerDataHold(dest, hold); err != nil {
			return err
		}
	}
	return nil
}

func recoverServerDataHold(dest, hold string) error {
	if _, err := os.Lstat(hold); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if _, err := os.Lstat(dest); err == nil {
		// The replacement might contain data written before the interruption.
		// Keep it aside while returning the original to its live path.
		recovery, err := os.MkdirTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".interrupted-")
		if err != nil {
			return err
		}
		if err := os.Rename(dest, filepath.Join(recovery, "data")); err != nil {
			_ = os.Remove(recovery)
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(hold, dest); err != nil {
		return fmt.Errorf("recover original server data from %s: %w", hold, err)
	}
	return nil
}

// ReplaceServerDataDir promotes a staged sibling directory. When verify is set,
// the original remains recoverable until verify accepts the replacement.
// The caller must recover earlier replacements and hold the server operation lock.
func ReplaceServerDataDir(staging, dest string, verify func() error) error {
	hold := serverDataHold(dest)
	if _, err := os.Lstat(hold); err == nil {
		return fmt.Errorf("unrecovered server data at %s", hold)
	} else if !os.IsNotExist(err) {
		return err
	}

	cleanup, err := os.MkdirTemp(filepath.Dir(dest), ".server-data-cleanup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(cleanup)

	hadOriginal := false
	if _, err := os.Lstat(dest); err == nil {
		if err := os.Rename(dest, hold); err != nil {
			return err
		}
		hadOriginal = true
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(staging, dest); err != nil {
		return errors.Join(err, recoverServerDataHold(dest, hold))
	}
	if verify != nil {
		if err := verify(); err != nil {
			if hadOriginal {
				return errors.Join(err, recoverServerDataHold(dest, hold))
			}
			return err
		}
	}
	if hadOriginal {
		// Moving the hold out of its recovery path commits the replacement.
		// Cleanup can be interrupted without exposing a partially deleted world
		// to recovery.
		if err := os.Rename(hold, filepath.Join(cleanup, "original")); err != nil {
			return fmt.Errorf("commit server data replacement: %w", err)
		}
	}
	return nil
}
