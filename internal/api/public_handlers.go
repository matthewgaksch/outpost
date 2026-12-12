package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/db"
	"github.com/matthewgaksch/outpost/internal/files"
	"github.com/matthewgaksch/outpost/internal/games"
	"github.com/matthewgaksch/outpost/internal/models"
	"golang.org/x/crypto/bcrypt"
)

var (
	validPublicSlug  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,47}$`)
	validAccentColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

func defaultPublicPage(srv *models.Server) *models.PublicPageConfig {
	return &models.PublicPageConfig{
		ServerID:         srv.ID,
		Enabled:          false,
		Slug:             strings.ToLower(srv.ShortID),
		Title:            srv.Name,
		AccentColor:      "#3b82f6",
		ShowAddress:      true,
		ShowVersion:      true,
		ShowStats:        false,
		ShowMOTD:         true,
		ShowScheduled:    true,
		AllowStart:       false,
		StartButtonLabel: "Start Server",
		StartCooldownSec: 60,
		Links:            []models.PublicPageLink{},
	}
}

func (s *Server) handleGetPublicPageConfig(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	cfg, err := s.db.GetPublicPage(srv.ID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			cfg = defaultPublicPage(srv)
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	cfg.HasBanner = fileExists(s.cfg.ServerBannerPath(srv.ID))
	cfg.HasStartPasscode = cfg.StartPasscodeHash != ""
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdatePublicPageConfig(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}

	var req struct {
		Enabled          bool                    `json:"enabled"`
		Slug             string                  `json:"slug"`
		Title            string                  `json:"title"`
		Subtitle         string                  `json:"subtitle"`
		Description      string                  `json:"description"`
		Announcement     string                  `json:"announcement"`
		ConnectAddress   string                  `json:"connect_address"`
		ConnectHint      string                  `json:"connect_hint"`
		AccentColor      string                  `json:"accent_color"`
		ShowAddress      bool                    `json:"show_address"`
		ShowVersion      bool                    `json:"show_version"`
		ShowStats        bool                    `json:"show_stats"`
		ShowMOTD         bool                    `json:"show_motd"`
		ShowScheduled    bool                    `json:"show_scheduled"`
		AllowStart       bool                    `json:"allow_start"`
		StartButtonLabel string                  `json:"start_button_label"`
		StartCooldownSec int                     `json:"start_cooldown_sec"`
		StartPasscode    string                  `json:"start_passcode"`
		ClearPasscode    bool                    `json:"clear_passcode"`
		FooterText       string                  `json:"footer_text"`
		Links            []models.PublicPageLink `json:"links"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	existing, err := s.db.GetPublicPage(srv.ID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			existing = defaultPublicPage(srv)
		} else {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	slug := strings.ToLower(strings.TrimSpace(req.Slug))
	if slug == "" {
		slug = strings.ToLower(srv.ShortID)
	}
	if !validPublicSlug.MatchString(slug) {
		writeError(w, http.StatusBadRequest, "slug must be 2-48 lowercase letters, digits, or hyphens")
		return
	}

	accent := strings.TrimSpace(req.AccentColor)
	if accent == "" {
		accent = "#3b82f6"
	}
	if !validAccentColor.MatchString(accent) {
		writeError(w, http.StatusBadRequest, "accent_color must be a 6-digit hex color like #3b82f6")
		return
	}

	cooldown := req.StartCooldownSec
	if cooldown < 0 {
		cooldown = 0
	}
	if cooldown > 3600 {
		cooldown = 3600
	}

	if len(req.Links) > 10 {
		writeError(w, http.StatusBadRequest, "maximum 10 community links allowed")
		return
	}
	cleanLinks := make([]models.PublicPageLink, 0, len(req.Links))
	for _, ln := range req.Links {
		lbl := truncateString(strings.TrimSpace(ln.Label), 60)
		rawURL := strings.TrimSpace(ln.URL)
		if lbl == "" && rawURL == "" {
			continue
		}
		if lbl == "" || rawURL == "" {
			writeError(w, http.StatusBadRequest, "each community link requires both a label and URL")
			return
		}
		parsed, err := url.Parse(rawURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid link URL %q (must start with http:// or https://)", rawURL))
			return
		}
		cleanLinks = append(cleanLinks, models.PublicPageLink{Label: lbl, URL: rawURL})
	}

	title := truncateString(strings.TrimSpace(req.Title), 120)
	if title == "" {
		title = srv.Name
	}
	btnLabel := truncateString(strings.TrimSpace(req.StartButtonLabel), 60)
	if btnLabel == "" {
		btnLabel = "Start Server"
	}

	passcodeHash := existing.StartPasscodeHash
	if req.ClearPasscode {
		passcodeHash = ""
	} else if trimmedPass := strings.TrimSpace(req.StartPasscode); trimmedPass != "" {
		if len(trimmedPass) > 128 {
			writeError(w, http.StatusBadRequest, "start passcode is too long")
			return
		}
		hashed, err := bcrypt.GenerateFromPassword([]byte(trimmedPass), bcrypt.DefaultCost)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to hash passcode")
			return
		}
		passcodeHash = string(hashed)
	}

	updated := &models.PublicPageConfig{
		ServerID:          srv.ID,
		Enabled:           req.Enabled,
		Slug:              slug,
		Title:             title,
		Subtitle:          truncateString(strings.TrimSpace(req.Subtitle), 200),
		Description:       truncateString(strings.TrimSpace(req.Description), 8000),
		Announcement:      truncateString(strings.TrimSpace(req.Announcement), 500),
		ConnectAddress:    truncateString(strings.TrimSpace(req.ConnectAddress), 200),
		ConnectHint:       truncateString(strings.TrimSpace(req.ConnectHint), 1000),
		AccentColor:       accent,
		ShowAddress:       req.ShowAddress,
		ShowVersion:       req.ShowVersion,
		ShowStats:         req.ShowStats,
		ShowMOTD:          req.ShowMOTD,
		ShowScheduled:     req.ShowScheduled,
		AllowStart:        req.AllowStart,
		StartButtonLabel:  btnLabel,
		StartCooldownSec:  cooldown,
		StartPasscodeHash: passcodeHash,
		FooterText:        truncateString(strings.TrimSpace(req.FooterText), 200),
		Links:             cleanLinks,
	}

	if err := s.db.UpsertPublicPage(updated); err != nil {
		if errors.Is(err, db.ErrSlugTaken) {
			writeError(w, http.StatusConflict, "this public URL slug is already used by another server")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	updated.HasStartPasscode = updated.StartPasscodeHash != ""
	updated.HasBanner = fileExists(s.cfg.ServerBannerPath(srv.ID))
	s.recordAudit(u, srv.ID, "server.public_page_update", fmt.Sprintf("enabled=%t slug=%s allow_start=%t", updated.Enabled, updated.Slug, updated.AllowStart))
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleUploadPublicBanner(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)

	var raw []byte
	var err error
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		err = r.ParseMultipartForm(4 << 20)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid banner upload: "+err.Error())
			return
		}
		fh := r.MultipartForm.File["banner"]
		if len(fh) == 0 {
			fh = r.MultipartForm.File["file"]
		}
		if len(fh) == 0 {
			writeError(w, http.StatusBadRequest, "no banner file provided")
			return
		}
		src, err := fh[0].Open()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		raw, err = io.ReadAll(io.LimitReader(src, 4<<20))
		_ = src.Close()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		raw, err = io.ReadAll(r.Body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to read banner body: "+err.Error())
			return
		}
	}
	if len(raw) == 0 {
		writeError(w, http.StatusBadRequest, "empty banner payload")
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
	outImg := img
	if b.Dx() > 1600 {
		outImg = scaleBannerMaxWidth(img, 1600)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, outImg); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode PNG: "+err.Error())
		return
	}

	bannerPath := s.cfg.ServerBannerPath(srv.ID)
	if err := os.MkdirAll(filepath.Dir(bannerPath), 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := bannerPath + ".tmp"
	if err := os.WriteFile(tmpPath, buf.Bytes(), 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.Rename(tmpPath, bannerPath); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.recordAudit(u, srv.ID, "server.public_banner_update", "updated public banner")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "has_banner": true})
}

func (s *Server) handleDeletePublicBanner(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermSettings)
	if !ok {
		return
	}
	bannerPath := s.cfg.ServerBannerPath(srv.ID)
	if err := os.Remove(bannerPath); err != nil && !os.IsNotExist(err) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAudit(u, srv.ID, "server.public_banner_delete", "removed public banner")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) resolveEnabledPublicPage(slug string) (*models.PublicPageConfig, *models.Server, bool) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if slug == "" {
		return nil, nil, false
	}
	page, err := s.db.GetPublicPageBySlug(slug)
	if err != nil || !page.Enabled {
		return nil, nil, false
	}
	srv, err := s.db.GetServer(page.ServerID)
	if err != nil {
		return nil, nil, false
	}
	return page, srv, true
}

func (s *Server) handleGetPublicPage(w http.ResponseWriter, r *http.Request) {
	page, srv, ok := s.resolveEnabledPublicPage(r.PathValue("slug"))
	if !ok {
		writeError(w, http.StatusNotFound, "public server page not found")
		return
	}

	status := srv.Status
	if s.runtime != nil {
		status = s.runtime.GetStatus(srv.ID)
	}
	if status == "" {
		status = "offline"
	}

	gameName := srv.Game
	if drv, err := s.games.Get(srv.Game); err == nil {
		gameName = drv.Meta().Name
	}

	cooldownRemaining := 0
	if page.AllowStart && page.StartCooldownSec > 0 {
		s.publicStartMu.Lock()
		last, hasLast := s.publicLastStart[srv.ID]
		s.publicStartMu.Unlock()
		if hasLast {
			rem := time.Duration(page.StartCooldownSec)*time.Second - time.Since(last)
			if rem > 0 {
				cooldownRemaining = int(rem.Seconds()) + 1
			}
		}
	}

	payload := map[string]any{
		"slug":                   page.Slug,
		"enabled":                page.Enabled,
		"title":                  page.Title,
		"subtitle":               page.Subtitle,
		"description":            page.Description,
		"announcement":           page.Announcement,
		"accent_color":           page.AccentColor,
		"game":                   srv.Game,
		"game_name":              gameName,
		"status":                 status,
		"has_banner":             fileExists(s.cfg.ServerBannerPath(srv.ID)),
		"show_address":           page.ShowAddress,
		"show_version":           page.ShowVersion,
		"show_stats":             page.ShowStats,
		"show_motd":              page.ShowMOTD,
		"show_scheduled":         page.ShowScheduled,
		"allow_start":            page.AllowStart,
		"start_button_label":     page.StartButtonLabel,
		"has_start_passcode":     page.StartPasscodeHash != "",
		"start_cooldown_sec":     page.StartCooldownSec,
		"cooldown_remaining_sec": cooldownRemaining,
		"footer_text":            page.FooterText,
		"links":                  page.Links,
	}

	if page.ShowAddress {
		addr := strings.TrimSpace(page.ConnectAddress)
		if addr == "" && strings.TrimSpace(s.cfg.PublicHost) != "" {
			addr = fmt.Sprintf("%s:%d", strings.TrimSpace(s.cfg.PublicHost), srv.Port)
		}
		payload["connect_address"] = addr
		payload["connect_hint"] = page.ConnectHint
		payload["port"] = srv.Port
		payload["protocol"] = srv.Protocol
		payload["extra_ports"] = srv.ExtraPorts
	}

	if page.ShowVersion {
		payload["variant"] = srv.Variant
		payload["version"] = srv.Version
	}

	if page.ShowStats && s.runtime != nil && (status == "running" || status == "starting") {
		if st := s.runtime.GetStats(srv.ID); st != nil {
			payload["stats"] = map[string]any{
				"cpu_percent":     st.CPUPercent,
				"memory_bytes":    st.MemoryBytes,
				"memory_limit_mb": srv.MemoryMB,
			}
		}
	}

	if page.ShowMOTD && (srv.Game == "minecraft-java" || srv.Game == "minecraft-bedrock") {
		dataDir := s.cfg.ServerDataDir(srv.ID)
		if propsPath, err := files.SafeJoin(dataDir, "server.properties"); err == nil {
			if props, err := games.ParseKeyValueFile(propsPath); err == nil {
				motdKey := "motd"
				if srv.Game == "minecraft-bedrock" {
					motdKey = "server-name"
				}
				if m := props[motdKey]; m != "" {
					payload["motd"] = m
				}
				if mp := props["max-players"]; mp != "" {
					payload["max_players"] = mp
				}
			}
		}
		if srv.Game == "minecraft-java" {
			if iconPath, err := files.SafeJoin(dataDir, "server-icon.png"); err == nil {
				payload["has_icon"] = fileExists(iconPath)
			}
		}
		if status == "running" && s.runtime != nil {
			if players := s.runtime.MinecraftPlayers(r.Context(), srv); players != nil {
				payload["players_online"] = players.Online
				payload["max_players"] = strconv.Itoa(players.Max)
			}
		}
	}

	if page.ShowScheduled && s.runtime != nil {
		if p := s.runtime.GetPendingPower(srv.ID); p != nil {
			payload["pending_power"] = map[string]any{
				"action":     p.Action,
				"execute_at": p.ExecuteAt,
			}
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleGetPublicPageIcon(w http.ResponseWriter, r *http.Request) {
	page, srv, ok := s.resolveEnabledPublicPage(r.PathValue("slug"))
	if !ok || !page.ShowMOTD || srv.Game != "minecraft-java" {
		writeError(w, http.StatusNotFound, "icon not found")
		return
	}
	iconPath, err := files.SafeJoin(s.cfg.ServerDataDir(srv.ID), "server-icon.png")
	if err != nil {
		writeError(w, http.StatusNotFound, "icon not found")
		return
	}
	data, err := readFileLimited(iconPath, 1<<20)
	if err != nil {
		writeError(w, http.StatusNotFound, "icon not found")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleGetPublicPageBanner(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.resolveEnabledPublicPage(r.PathValue("slug"))
	if !ok {
		writeError(w, http.StatusNotFound, "banner not found")
		return
	}
	data, err := readFileLimited(s.cfg.ServerBannerPath(srv.ID), 8<<20)
	if err != nil {
		writeError(w, http.StatusNotFound, "banner not found")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handlePublicStartServer(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r, s.cfg)
	if s.publicStartLimiter != nil && !s.publicStartLimiter.Allow(ip) {
		writeError(w, http.StatusTooManyRequests, "too many start requests, please try again later")
		return
	}

	page, srv, ok := s.resolveEnabledPublicPage(r.PathValue("slug"))
	if !ok {
		writeError(w, http.StatusNotFound, "public server page not found")
		return
	}
	if !page.AllowStart {
		writeError(w, http.StatusForbidden, "public start is not enabled for this server")
		return
	}

	var req struct {
		Passcode string `json:"passcode"`
	}
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if page.StartPasscodeHash != "" {
		if err := bcrypt.CompareHashAndPassword([]byte(page.StartPasscodeHash), []byte(strings.TrimSpace(req.Passcode))); err != nil {
			if s.publicStartLimiter != nil {
				s.publicStartLimiter.RecordFailure(ip)
			}
			writeError(w, http.StatusUnauthorized, "invalid start passcode")
			return
		}
	}

	if s.runtime == nil {
		writeError(w, http.StatusServiceUnavailable, "runtime not initialized")
		return
	}

	status := s.runtime.GetStatus(srv.ID)
	if status == "running" || status == "starting" || status == "installing" || status == "stopping" {
		writeError(w, http.StatusConflict, "server is already running or starting")
		return
	}

	s.publicStartMu.Lock()
	if page.StartCooldownSec > 0 {
		if last, hasLast := s.publicLastStart[srv.ID]; hasLast {
			rem := time.Duration(page.StartCooldownSec)*time.Second - time.Since(last)
			if rem > 0 {
				s.publicStartMu.Unlock()
				writeError(w, http.StatusTooManyRequests, fmt.Sprintf("please wait %d seconds before starting again", int(rem.Seconds())+1))
				return
			}
		}
	}
	s.publicLastStart[srv.ID] = time.Now()
	s.publicStartMu.Unlock()

	srvCopy := *srv
	go func() { _ = s.runtime.Start(context.Background(), &srvCopy) }()

	s.recordAudit(nil, srv.ID, "server.public_start", "started via public page by "+ip)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "installing"})
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func truncateString(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen])
}

// scaleBannerMaxWidth proportionally resizes src so its width is at most maxWidth using bilinear sampling.
func scaleBannerMaxWidth(src image.Image, maxWidth int) image.Image {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= maxWidth || sw <= 0 || sh <= 0 {
		return src
	}
	dw := maxWidth
	dh := int(float64(sh) * float64(dw) / float64(sw))
	if dh < 1 {
		dh = 1
	}

	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for dy := 0; dy < dh; dy++ {
		sy := float64(sb.Min.Y) + (float64(dy)+0.5)*float64(sh)/float64(dh) - 0.5
		y0 := int(sy)
		if y0 < sb.Min.Y {
			y0 = sb.Min.Y
		}
		y1 := y0 + 1
		if y1 >= sb.Max.Y {
			y1 = sb.Max.Y - 1
		}
		fy := sy - float64(y0)
		if fy < 0 {
			fy = 0
		}

		for dx := 0; dx < dw; dx++ {
			sx := float64(sb.Min.X) + (float64(dx)+0.5)*float64(sw)/float64(dw) - 0.5
			x0 := int(sx)
			if x0 < sb.Min.X {
				x0 = sb.Min.X
			}
			x1 := x0 + 1
			if x1 >= sb.Max.X {
				x1 = sb.Max.X - 1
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
