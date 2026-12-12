package auth

import (
	"fmt"
	"slices"

	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/models"
)

const (
	PermConsoleRead  = "console.read"
	PermConsoleWrite = "console.write"
	PermPower        = "power"
	PermFilesRead    = "files.read"
	PermFilesWrite   = "files.write"
	PermBackups      = "backups"
	PermSchedules    = "schedules"
	PermSettings     = "settings"
	PermSFTP         = "sftp"
	PermSubusers     = "subusers"
)

var AllPermissions = []string{
	PermConsoleRead,
	PermConsoleWrite,
	PermPower,
	PermFilesRead,
	PermFilesWrite,
	PermBackups,
	PermSchedules,
	PermSettings,
	PermSFTP,
	PermSubusers,
}

func IsValidPermission(p string) bool {
	return slices.Contains(AllPermissions, p)
}

func SanitizePermissions(perms []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range perms {
		if IsValidPermission(p) && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func EffectivePermissions(database *db.DB, user *models.User, srv *models.Server) ([]string, bool) {
	if user == nil || srv == nil {
		return nil, false
	}
	if user.Role == models.RoleAdmin || srv.OwnerID == user.ID {
		return AllPermissions, true
	}
	perms, err := database.GetServerPermissions(srv.ID, user.ID)
	if err != nil {
		return nil, false
	}
	return SanitizePermissions(perms), true
}

func HasPermission(database *db.DB, user *models.User, srv *models.Server, perm string) bool {
	perms, ok := EffectivePermissions(database, user, srv)
	if !ok {
		return false
	}
	return slices.Contains(perms, perm)
}

// ScheduleActionPermission is the permission required to store or run a schedule action.
func ScheduleActionPermission(actionType string) (string, error) {
	switch actionType {
	case "command":
		return PermConsoleWrite, nil
	case "backup":
		return PermBackups, nil
	case "start", "stop", "restart":
		return PermPower, nil
	case "update":
		return PermSettings, nil
	default:
		return "", fmt.Errorf("unknown action type %q", actionType)
	}
}
