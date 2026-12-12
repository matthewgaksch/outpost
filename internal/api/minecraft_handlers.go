package api

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/games"
)

var validMCUsername = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)

type mcWhitelistEntry struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type mcOpEntry struct {
	UUID                string `json:"uuid"`
	Name                string `json:"name"`
	Level               int    `json:"level"`
	BypassesPlayerLimit bool   `json:"bypassesPlayerLimit"`
}

type mcBanEntry struct {
	UUID    string `json:"uuid,omitempty"`
	Name    string `json:"name,omitempty"`
	IP      string `json:"ip,omitempty"`
	Created string `json:"created"`
	Source  string `json:"source"`
	Expires string `json:"expires"`
	Reason  string `json:"reason"`
}

func (s *Server) handleGetServerIcon(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	iconPath, err := files.SafeJoin(s.cfg.ServerDataDir(srv.ID), "server-icon.png")
	if err != nil {
		writeFileErr(w, err)
		return
	}
	data, err := readFileLimited(iconPath, 1<<20)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "server icon not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleUploadServerIcon(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)

	var raw []byte
	var err error
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		err = r.ParseMultipartForm(5 << 20)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid icon upload: "+err.Error())
			return
		}
		fh := r.MultipartForm.File["icon"]
		if len(fh) == 0 {
			fh = r.MultipartForm.File["file"]
		}
		if len(fh) == 0 {
			writeError(w, http.StatusBadRequest, "no icon file provided")
			return
		}
		src, err := fh[0].Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		raw, err = io.ReadAll(io.LimitReader(src, 5<<20))
		_ = src.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		raw, err = io.ReadAll(r.Body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read icon body: "+err.Error())
			return
		}
	}
	if len(raw) == 0 {
		writeError(w, http.StatusBadRequest, "empty icon payload")
		return
	}

	imgCfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		writeError(w, http.StatusBadRequest, "unsupported or invalid image format (use PNG, JPEG, or GIF)")
		return
	}
	if imgCfg.Width <= 0 || imgCfg.Height <= 0 || imgCfg.Width > 4096 || imgCfg.Height > 4096 {
		writeError(w, http.StatusBadRequest, "image dimensions exceed maximum allowed size (4096x4096)")
		return
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		writeError(w, http.StatusBadRequest, "unsupported or invalid image format (use PNG, JPEG, or GIF)")
		return
	}

	b := img.Bounds()
	var outImg image.Image = img
	if b.Dx() != 64 || b.Dy() != 64 {
		outImg = resizeCenterCrop64(img)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, outImg); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode PNG: "+err.Error())
		return
	}

	if err := files.WriteFile(s.cfg.ServerDataDir(srv.ID), "server-icon.png", buf.Bytes()); err != nil {
		writeFileErr(w, err)
		return
	}
	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "server.icon_update", "64x64 server-icon.png")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"width":  64,
		"height": 64,
	})
}

func (s *Server) handleDeleteServerIcon(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	iconPath, err := files.SafeJoin(s.cfg.ServerDataDir(srv.ID), "server-icon.png")
	if err != nil {
		writeFileErr(w, err)
		return
	}
	if err := os.Remove(iconPath); err != nil && !os.IsNotExist(err) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "server.icon_delete", "server-icon.png")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetMinecraftPlayers(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	if srv.Game != "minecraft-java" {
		writeError(w, http.StatusBadRequest, "player lists are only supported for Minecraft Java servers")
		return
	}
	writeJSON(w, http.StatusOK, buildMinecraftPlayersPayload(s.cfg.ServerDataDir(srv.ID)))
}

var validBedrockGamertag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_ ]{0,31}$`)

func (s *Server) handleMinecraftPlayerAction(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, "")
	if !ok {
		return
	}
	if srv.Game != "minecraft-java" && srv.Game != "minecraft-bedrock" {
		writeError(w, http.StatusBadRequest, "player actions are only supported for Minecraft servers")
		return
	}
	bedrock := srv.Game == "minecraft-bedrock"

	var req struct {
		Action  string `json:"action"` // whitelist_toggle | whitelist_add | whitelist_remove | op_add | op_remove | ban_add | ban_remove | kick
		Player  string `json:"player"`
		Enabled bool   `json:"enabled"`
		Level   int    `json:"level"`
		Reason  string `json:"reason"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	running := s.runtime != nil && (s.runtime.GetStatus(srv.ID) == "running" || s.runtime.GetStatus(srv.ID) == "starting")
	if req.Action == "kick" {
		if !auth.HasPermission(s.db, u, srv, auth.PermConsoleWrite) {
			writeError(w, http.StatusForbidden, "missing permission: "+auth.PermConsoleWrite)
			return
		}
		if !running {
			writeError(w, http.StatusConflict, "server must be running to kick players")
			return
		}
	} else if req.Action == "whitelist_toggle" {
		if running {
			if !auth.HasPermission(s.db, u, srv, auth.PermConsoleWrite) && !auth.HasPermission(s.db, u, srv, auth.PermFilesWrite) {
				writeError(w, http.StatusForbidden, "missing permission: "+auth.PermConsoleWrite)
				return
			}
		} else if !auth.HasPermission(s.db, u, srv, auth.PermFilesWrite) {
			writeError(w, http.StatusForbidden, "missing permission: "+auth.PermFilesWrite)
			return
		}
	} else if running {
		if !auth.HasPermission(s.db, u, srv, auth.PermConsoleWrite) {
			writeError(w, http.StatusForbidden, "missing permission: "+auth.PermConsoleWrite)
			return
		}
	} else if !auth.HasPermission(s.db, u, srv, auth.PermFilesWrite) {
		writeError(w, http.StatusForbidden, "missing permission: "+auth.PermFilesWrite)
		return
	}

	player := strings.TrimSpace(req.Player)
	if bedrock && (req.Action == "op_add" || req.Action == "op_remove" || req.Action == "ban_add" || req.Action == "ban_remove") {
		writeError(w, http.StatusBadRequest, "operator and ban management is not available for Bedrock servers in Outpost yet")
		return
	}
	if req.Action != "whitelist_toggle" {
		if bedrock && !validBedrockGamertag.MatchString(player) {
			writeError(w, http.StatusBadRequest, "player name must be 1-32 letters, numbers, underscores, or spaces")
			return
		}
		if !bedrock && !validMCUsername.MatchString(player) {
			writeError(w, http.StatusBadRequest, "player name must be 1-16 alphanumeric or underscore characters")
			return
		}
	}

	reason := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(req.Reason, "\r", ""), "\n", " "))
	if len(reason) > 200 {
		reason = reason[:200]
	}

	level := req.Level
	if level < 1 || level > 4 {
		level = 4
	}

	dataDir := s.cfg.ServerDataDir(srv.ID)
	propsPath, _ := files.SafeJoin(dataDir, "server.properties")

	if running {
		var cmd string
		if bedrock {
			quoted := player
			if strings.Contains(player, " ") {
				quoted = `"` + player + `"`
			}
			switch req.Action {
			case "whitelist_toggle":
				cmd = "allowlist off"
				if req.Enabled {
					cmd = "allowlist on"
				}
				val := "false"
				if req.Enabled {
					val = "true"
				}
				if propsPath != "" {
					_ = games.WriteKeyValueFile(propsPath, map[string]string{"allow-list": val}, "Minecraft server properties - managed by Gaksch Outpost")
				}
			case "whitelist_add":
				cmd = "allowlist add " + quoted
			case "whitelist_remove":
				cmd = "allowlist remove " + quoted
			case "kick":
				cmd = "kick " + quoted
				if reason != "" {
					cmd += " " + reason
				}
			default:
				writeError(w, http.StatusBadRequest, "invalid bedrock player action")
				return
			}
			if err := s.runtime.SendCommand(srv.ID, cmd); err != nil {
				writeError(w, http.StatusConflict, "failed to send command: "+err.Error())
				return
			}
			time.Sleep(250 * time.Millisecond)
			s.recordAudit(u, srv.ID, "server.mc_player", cmd)
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		switch req.Action {
		case "whitelist_toggle":
			if req.Enabled {
				cmd = "whitelist on"
			} else {
				cmd = "whitelist off"
			}
			val := "false"
			if req.Enabled {
				val = "true"
			}
			if propsPath != "" {
				_ = games.WriteKeyValueFile(propsPath, map[string]string{"white-list": val}, "Minecraft server properties - managed by Gaksch Outpost")
			}
		case "whitelist_add":
			cmd = "whitelist add " + player
		case "whitelist_remove":
			cmd = "whitelist remove " + player
		case "op_add":
			cmd = "op " + player
		case "op_remove":
			cmd = "deop " + player
		case "ban_add":
			if reason != "" {
				cmd = "ban " + player + " " + reason
			} else {
				cmd = "ban " + player
			}
		case "ban_remove":
			cmd = "pardon " + player
		case "kick":
			if reason != "" {
				cmd = "kick " + player + " " + reason
			} else {
				cmd = "kick " + player
			}
		default:
			writeError(w, http.StatusBadRequest, "invalid minecraft player action")
			return
		}

		if err := s.runtime.SendCommand(srv.ID, cmd); err != nil {
			writeError(w, http.StatusConflict, "failed to send command: "+err.Error())
			return
		}
		// Give Minecraft a moment to flush updated JSON list files
		time.Sleep(250 * time.Millisecond)
		s.recordAudit(u, srv.ID, "server.mc_player", cmd)
		writeJSON(w, http.StatusOK, buildMinecraftPlayersPayload(dataDir))
		return
	}

	// Offline edits modify the JSON files / server.properties directly
	if bedrock {
		switch req.Action {
		case "whitelist_toggle":
			val := "false"
			if req.Enabled {
				val = "true"
			}
			if err := games.WriteKeyValueFile(propsPath, map[string]string{"allow-list": val}, "Minecraft server properties - managed by Gaksch Outpost"); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		case "whitelist_add":
			list := readJSONSlice[bedrockAllowlistEntry](dataDir, "allowlist.json")
			found := false
			for _, entry := range list {
				if strings.EqualFold(entry.Name, player) {
					found = true
				}
			}
			if !found {
				list = append(list, bedrockAllowlistEntry{Name: player})
			}
			if err := writeJSONSlice(dataDir, "allowlist.json", list); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		case "whitelist_remove":
			list := readJSONSlice[bedrockAllowlistEntry](dataDir, "allowlist.json")
			out := list[:0]
			for _, entry := range list {
				if !strings.EqualFold(entry.Name, player) {
					out = append(out, entry)
				}
			}
			if err := writeJSONSlice(dataDir, "allowlist.json", out); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		default:
			writeError(w, http.StatusBadRequest, "invalid bedrock player action")
			return
		}
		s.invalidateDiskCache(srv.ID)
		s.recordAudit(u, srv.ID, "server.mc_player", req.Action+" "+player)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	switch req.Action {
	case "whitelist_toggle":
		val := "false"
		if req.Enabled {
			val = "true"
		}
		if err := games.WriteKeyValueFile(propsPath, map[string]string{"white-list": val}, "Minecraft server properties - managed by Gaksch Outpost"); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "whitelist_add":
		list := readJSONSlice[mcWhitelistEntry](dataDir, "whitelist.json")
		uuid := resolveMinecraftUUID(r.Context(), player)
		list = upsertByName(list, func(e mcWhitelistEntry) string { return e.Name }, mcWhitelistEntry{UUID: uuid, Name: player})
		if err := writeJSONSlice(dataDir, "whitelist.json", list); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "whitelist_remove":
		list := readJSONSlice[mcWhitelistEntry](dataDir, "whitelist.json")
		list = removeByName(list, func(e mcWhitelistEntry) string { return e.Name }, player)
		if err := writeJSONSlice(dataDir, "whitelist.json", list); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "op_add":
		list := readJSONSlice[mcOpEntry](dataDir, "ops.json")
		uuid := resolveMinecraftUUID(r.Context(), player)
		list = upsertByName(list, func(e mcOpEntry) string { return e.Name }, mcOpEntry{
			UUID:                uuid,
			Name:                player,
			Level:               level,
			BypassesPlayerLimit: false,
		})
		if err := writeJSONSlice(dataDir, "ops.json", list); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "op_remove":
		list := readJSONSlice[mcOpEntry](dataDir, "ops.json")
		list = removeByName(list, func(e mcOpEntry) string { return e.Name }, player)
		if err := writeJSONSlice(dataDir, "ops.json", list); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "ban_add":
		list := readJSONSlice[mcBanEntry](dataDir, "banned-players.json")
		uuid := resolveMinecraftUUID(r.Context(), player)
		banReason := reason
		if banReason == "" {
			banReason = "Banned by operator"
		}
		list = upsertByName(list, func(e mcBanEntry) string { return e.Name }, mcBanEntry{
			UUID:    uuid,
			Name:    player,
			Created: time.Now().UTC().Format("2006-01-02 15:04:05 -0700"),
			Source:  "Gaksch Outpost",
			Expires: "forever",
			Reason:  banReason,
		})
		if err := writeJSONSlice(dataDir, "banned-players.json", list); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	case "ban_remove":
		list := readJSONSlice[mcBanEntry](dataDir, "banned-players.json")
		list = removeByName(list, func(e mcBanEntry) string { return e.Name }, player)
		if err := writeJSONSlice(dataDir, "banned-players.json", list); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "invalid minecraft player action")
		return
	}

	detail := req.Action
	if player != "" {
		detail += " " + player
	}
	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "server.mc_player", detail)
	writeJSON(w, http.StatusOK, buildMinecraftPlayersPayload(dataDir))
}

func buildMinecraftPlayersPayload(dataDir string) map[string]any {
	whitelistEnabled := false
	if propsPath, err := files.SafeJoin(dataDir, "server.properties"); err == nil {
		if props, err := games.ParseKeyValueFile(propsPath); err == nil {
			whitelistEnabled = strings.EqualFold(strings.TrimSpace(props["white-list"]), "true")
		}
	}
	return map[string]any{
		"whitelist_enabled": whitelistEnabled,
		"whitelist":         readJSONSlice[mcWhitelistEntry](dataDir, "whitelist.json"),
		"ops":               readJSONSlice[mcOpEntry](dataDir, "ops.json"),
		"banned_players":    readJSONSlice[mcBanEntry](dataDir, "banned-players.json"),
		"banned_ips":        readJSONSlice[mcBanEntry](dataDir, "banned-ips.json"),
	}
}

func readJSONSlice[T any](dataDir, rel string) []T {
	p, err := files.SafeJoin(dataDir, rel)
	if err != nil {
		return []T{}
	}
	b, err := readFileLimited(p, 2<<20)
	if err != nil {
		return []T{}
	}
	var out []T
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return []T{}
	}
	return out
}

func writeJSONSlice[T any](dataDir, rel string, items []T) error {
	if items == nil {
		items = []T{}
	}
	b, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return files.WriteFile(dataDir, rel, b)
}

func upsertByName[T any](items []T, getName func(T) string, entry T) []T {
	target := getName(entry)
	for i, item := range items {
		if strings.EqualFold(getName(item), target) {
			items[i] = entry
			return items
		}
	}
	return append(items, entry)
}

func removeByName[T any](items []T, getName func(T) string, name string) []T {
	out := make([]T, 0, len(items))
	for _, item := range items {
		if !strings.EqualFold(getName(item), name) {
			out = append(out, item)
		}
	}
	return out
}

func resolveMinecraftUUID(ctx context.Context, username string) string {
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://api.mojang.com/users/profiles/minecraft/"+username, nil)
	if err == nil {
		req.Header.Set("User-Agent", "GakschOutpost/1.0")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var out struct {
					ID string `json:"id"`
				}
				if err := json.NewDecoder(resp.Body).Decode(&out); err == nil && len(out.ID) == 32 {
					return fmt.Sprintf("%s-%s-%s-%s-%s", out.ID[0:8], out.ID[8:12], out.ID[12:16], out.ID[16:20], out.ID[20:32])
				}
			}
		}
	}
	return offlineMinecraftUUID(username)
}

// offlineMinecraftUUID matches Mojang's UUID.nameUUIDFromBytes("OfflinePlayer:<name>").
func offlineMinecraftUUID(username string) string {
	sum := md5.Sum([]byte("OfflinePlayer:" + username))
	sum[6] = (sum[6] & 0x0f) | 0x30 // version 3
	sum[8] = (sum[8] & 0x3f) | 0x80 // IETF variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// resizeCenterCrop64 center-crops src to a square and bilinear-resamples it to 64x64 RGBA.
func resizeCenterCrop64(src image.Image) image.Image {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	side := sw
	if sh < side {
		side = sh
	}
	if side <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, 64, 64))
	}
	cropX := sb.Min.X + (sw-side)/2
	cropY := sb.Min.Y + (sh-side)/2

	dst := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for dy := 0; dy < 64; dy++ {
		sy := float64(cropY) + (float64(dy)+0.5)*float64(side)/64.0 - 0.5
		y0 := int(sy)
		if y0 < cropY {
			y0 = cropY
		}
		y1 := y0 + 1
		if y1 >= cropY+side {
			y1 = cropY + side - 1
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		}

		for dx := 0; dx < 64; dx++ {
			sx := float64(cropX) + (float64(dx)+0.5)*float64(side)/64.0 - 0.5
			x0 := int(sx)
			if x0 < cropX {
				x0 = cropX
			}
			x1 := x0 + 1
			if x1 >= cropX+side {
				x1 = cropX + side - 1
			}
			fx := sx - float64(x0)
			if fx < 0 {
				fx = 0
			}

			c00 := color.NRGBAModel.Convert(src.At(x0, y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(x1, y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(x0, y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(x1, y1)).(color.NRGBA)

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			r := uint8(float64(c00.R)*w00 + float64(c10.R)*w10 + float64(c01.R)*w01 + float64(c11.R)*w11 + 0.5)
			g := uint8(float64(c00.G)*w00 + float64(c10.G)*w10 + float64(c01.G)*w01 + float64(c11.G)*w11 + 0.5)
			b := uint8(float64(c00.B)*w00 + float64(c10.B)*w10 + float64(c01.B)*w01 + float64(c11.B)*w11 + 0.5)
			a := uint8(float64(c00.A)*w00 + float64(c10.A)*w10 + float64(c01.A)*w01 + float64(c11.A)*w11 + 0.5)

			dst.SetNRGBA(dx, dy, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst
}
