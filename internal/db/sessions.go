package db

import "time"

// RevokeSession records a signed-out session token ID until the token would
// have expired anyway, and prunes entries that are no longer needed.
func (d *DB) RevokeSession(jti, userID string, expiresAt time.Time) error {
	if _, err := d.sql.Exec(
		`INSERT OR IGNORE INTO revoked_sessions (jti, user_id, expires_unix) VALUES (?, ?, ?)`,
		jti, userID, expiresAt.Unix(),
	); err != nil {
		return err
	}
	_, err := d.sql.Exec(`DELETE FROM revoked_sessions WHERE expires_unix < ?`, time.Now().Unix())
	return err
}

// IsSessionRevoked reports whether the session token ID was signed out.
func (d *DB) IsSessionRevoked(jti string) (bool, error) {
	var n int
	if err := d.sql.QueryRow(`SELECT COUNT(1) FROM revoked_sessions WHERE jti = ?`, jti).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}
