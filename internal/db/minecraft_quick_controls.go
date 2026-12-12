package db

func (d *DB) MinecraftQuickCheatsEnabled(serverID string) (bool, error) {
	var enabled bool
	err := d.sql.QueryRow(
		"SELECT EXISTS (SELECT 1 FROM minecraft_quick_cheats WHERE server_id = ?)", serverID,
	).Scan(&enabled)
	return enabled, err
}

func (d *DB) SetMinecraftQuickCheats(serverID string, enabled bool) error {
	if enabled {
		_, err := d.sql.Exec("INSERT INTO minecraft_quick_cheats (server_id) VALUES (?) ON CONFLICT DO NOTHING", serverID)
		return err
	}
	_, err := d.sql.Exec("DELETE FROM minecraft_quick_cheats WHERE server_id = ?", serverID)
	return err
}
