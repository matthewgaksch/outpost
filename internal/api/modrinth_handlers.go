package api

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/matthewgaksch/outpost/internal/auth"
	"github.com/matthewgaksch/outpost/internal/config"
	"github.com/matthewgaksch/outpost/internal/files"
)

var (
	modrinthAPIBase              = "https://api.modrinth.com/v2"
	modrinthAllowedDownloadHosts = []string{"cdn.modrinth.com"}
	validModrinthID              = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	validModrinthCategory        = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
)

var modrinthMetaHTTP = &http.Client{Timeout: 15 * time.Second}
var modrinthFileHTTP = &http.Client{Timeout: 5 * time.Minute}

var recommendedModrinthSlugs = map[string]bool{
	"chunky":            true,
	"spark":             true,
	"luckperms":         true,
	"lithium":           true,
	"fabric-api":        true,
	"ferrite-core":      true,
	"simple-voice-chat": true,
	"bluemap":           true,
	"geyser":            true,
	"viaversion":        true,
	"viabackwards":      true,
	"ledger":            true,
	"lmd":               true,
	"veinminer":         true,
	"essentialsx":       true,
	"discordsrv":        true,
	"floodgate":         true,
	"c2me-fabric":       true,
	"krypton":           true,
	"noisium":           true,
}

type modrinthVariantSpec struct {
	Supported    bool
	TargetDir    string
	Loaders      []string
	SearchFacets [][]string
	ItemLabel    string
	Reason       string
}

func modrinthSpecForVariant(game, variant string) modrinthVariantSpec {
	if game != "minecraft-java" {
		return modrinthVariantSpec{
			Supported: false,
			Reason:    "Modrinth plugins & mods are supported for Minecraft: Java Edition servers.",
		}
	}
	switch strings.ToLower(strings.TrimSpace(variant)) {
	case "paper":
		return modrinthVariantSpec{
			Supported:    true,
			TargetDir:    "plugins",
			Loaders:      []string{"paper"},
			SearchFacets: [][]string{{"categories:paper"}},
			ItemLabel:    "Plugin",
		}
	case "purpur":
		return modrinthVariantSpec{
			Supported:    true,
			TargetDir:    "plugins",
			Loaders:      []string{"purpur", "paper"},
			SearchFacets: [][]string{{"categories:purpur", "categories:paper"}},
			ItemLabel:    "Plugin",
		}
	case "fabric":
		return modrinthVariantSpec{
			Supported:    true,
			TargetDir:    "mods",
			Loaders:      []string{"fabric"},
			SearchFacets: [][]string{{"categories:fabric"}, {"project_type:mod"}},
			ItemLabel:    "Mod",
		}
	case "forge":
		return modrinthVariantSpec{
			Supported:    true,
			TargetDir:    "mods",
			Loaders:      []string{"forge"},
			SearchFacets: [][]string{{"categories:forge"}, {"project_type:mod"}},
			ItemLabel:    "Mod",
		}
	default:
		return modrinthVariantSpec{
			Supported: false,
			Reason:    "Vanilla Minecraft cannot load plugins or mods. Switch to Paper, Purpur, Fabric, or Forge in the Software tab.",
		}
	}
}

type modrinthManifestEntry struct {
	Filename      string    `json:"filename"`
	ProjectID     string    `json:"project_id"`
	Slug          string    `json:"slug"`
	Title         string    `json:"title"`
	IconURL       string    `json:"icon_url,omitempty"`
	ProjectType   string    `json:"project_type,omitempty"`
	VersionID     string    `json:"version_id"`
	VersionNumber string    `json:"version_number"`
	ProjectURL    string    `json:"project_url,omitempty"`
	TargetDir     string    `json:"target_dir"`
	InstalledAt   time.Time `json:"installed_at"`
}

func (s *Server) handleModrinthCatalogSearch(w http.ResponseWriter, r *http.Request) {
	game := strings.TrimSpace(r.URL.Query().Get("game"))
	if game == "" {
		game = "minecraft-java"
	}
	variant := strings.TrimSpace(r.URL.Query().Get("variant"))
	version := strings.TrimSpace(r.URL.Query().Get("version"))
	s.executeModrinthSearch(w, r, game, variant, version, nil)
}

func (s *Server) handleModrinthSearch(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	spec := modrinthSpecForVariant(srv.Game, srv.Variant)
	manifest := readModrinthManifest(s.cfg.ServerDataDir(srv.ID))
	installedByProject := make(map[string]modrinthManifestEntry, len(manifest))
	for _, m := range manifest {
		if m.TargetDir == spec.TargetDir && m.ProjectID != "" {
			installedByProject[m.ProjectID] = m
		}
	}
	s.executeModrinthSearch(w, r, srv.Game, srv.Variant, srv.Version, installedByProject)
}

func (s *Server) executeModrinthSearch(w http.ResponseWriter, r *http.Request, game, variant, mcVersion string, installedByProject map[string]modrinthManifestEntry) {
	spec := modrinthSpecForVariant(game, variant)
	if !spec.Supported {
		writeJSON(w, http.StatusOK, map[string]any{
			"supported":  false,
			"target_dir": "",
			"item_label": "",
			"reason":     spec.Reason,
			"hits":       []any{},
			"total_hits": 0,
		})
		return
	}

	q := strings.TrimSpace(r.URL.Query().Get("q"))
	category := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("category")))
	sortBy := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort")))
	allVersions := r.URL.Query().Get("all_versions") == "1" || r.URL.Query().Get("all_versions") == "true"

	limit := 20
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		limit = min(n, 100)
	}
	offset := 0
	if n, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && n >= 0 {
		offset = n
	}

	switch sortBy {
	case "downloads", "relevance", "updated", "newest":
	default:
		if q != "" {
			sortBy = "relevance"
		} else {
			sortBy = "downloads"
		}
	}

	facets := make([][]string, 0, len(spec.SearchFacets)+3)
	facets = append(facets, spec.SearchFacets...)
	facets = append(facets, []string{"server_side:required", "server_side:optional"})
	if !allVersions && strings.TrimSpace(mcVersion) != "" && !strings.EqualFold(mcVersion, "latest") {
		facets = append(facets, []string{"versions:" + strings.TrimSpace(mcVersion)})
	}
	if category != "" && validModrinthCategory.MatchString(category) {
		facets = append(facets, []string{"categories:" + category})
	}
	facetsRaw, _ := json.Marshal(facets)

	params := url.Values{}
	if q != "" {
		params.Set("query", q)
	}
	params.Set("facets", string(facetsRaw))
	params.Set("index", sortBy)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(offset))

	searchURL := strings.TrimRight(modrinthAPIBase, "/") + "/search?" + params.Encode()
	var mr struct {
		Hits []struct {
			ProjectID     string   `json:"project_id"`
			Slug          string   `json:"slug"`
			Title         string   `json:"title"`
			Description   string   `json:"description"`
			Author        string   `json:"author"`
			IconURL       string   `json:"icon_url"`
			ProjectType   string   `json:"project_type"`
			Downloads     int64    `json:"downloads"`
			Categories    []string `json:"categories"`
			Versions      []string `json:"versions"`
			LatestVersion string   `json:"latest_version"`
		} `json:"hits"`
		TotalHits int `json:"total_hits"`
		Offset    int `json:"offset"`
		Limit     int `json:"limit"`
	}
	if err := fetchModrinthJSON(r.Context(), searchURL, &mr); err != nil {
		writeError(w, http.StatusBadGateway, "Modrinth search failed: "+err.Error())
		return
	}

	hits := make([]map[string]any, 0, len(mr.Hits))
	for _, h := range mr.Hits {
		pt := h.ProjectType
		if pt == "" {
			pt = "mod"
		}
		var inst modrinthManifestEntry
		var isInst bool
		if installedByProject != nil {
			inst, isInst = installedByProject[h.ProjectID]
		}
		hits = append(hits, map[string]any{
			"project_id":         h.ProjectID,
			"slug":               h.Slug,
			"title":              h.Title,
			"description":        h.Description,
			"author":             h.Author,
			"icon_url":           h.IconURL,
			"project_type":       pt,
			"downloads":          h.Downloads,
			"categories":         h.Categories,
			"latest_version":     h.LatestVersion,
			"recommended":        recommendedModrinthSlugs[strings.ToLower(h.Slug)],
			"project_url":        fmt.Sprintf("https://modrinth.com/%s/%s", pt, h.Slug),
			"installed":          isInst,
			"installed_filename": inst.Filename,
			"installed_version":  inst.VersionNumber,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"supported":  true,
		"target_dir": spec.TargetDir,
		"item_label": spec.ItemLabel,
		"mc_version": mcVersion,
		"hits":       hits,
		"total_hits": mr.TotalHits,
		"offset":     mr.Offset,
		"limit":      mr.Limit,
	})
}

func (s *Server) handleModrinthListInstalled(w http.ResponseWriter, r *http.Request) {
	_, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesRead)
	if !ok {
		return
	}
	spec := modrinthSpecForVariant(srv.Game, srv.Variant)
	if !spec.Supported {
		writeJSON(w, http.StatusOK, map[string]any{
			"supported":  false,
			"target_dir": "",
			"item_label": "",
			"reason":     spec.Reason,
			"items":      []any{},
		})
		return
	}

	dataDir := s.cfg.ServerDataDir(srv.ID)
	items := buildInstalledModrinthList(dataDir, spec)
	writeJSON(w, http.StatusOK, map[string]any{
		"supported":  true,
		"target_dir": spec.TargetDir,
		"item_label": spec.ItemLabel,
		"items":      items,
	})
}

func (s *Server) handleModrinthInstall(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	spec := modrinthSpecForVariant(srv.Game, srv.Variant)
	if !spec.Supported {
		writeError(w, http.StatusBadRequest, spec.Reason)
		return
	}

	var req struct {
		ProjectID   string `json:"project_id"`
		VersionID   string `json:"version_id"`
		AllVersions bool   `json:"all_versions"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	projectID := strings.TrimSpace(req.ProjectID)
	if !validModrinthID.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, "invalid Modrinth project_id")
		return
	}

	// Fetch project metadata (for clean title/slug/icon in manifest)
	var proj struct {
		ID          string `json:"id"`
		Slug        string `json:"slug"`
		Title       string `json:"title"`
		IconURL     string `json:"icon_url"`
		ProjectType string `json:"project_type"`
	}
	if err := fetchModrinthJSON(r.Context(), strings.TrimRight(modrinthAPIBase, "/")+"/project/"+url.PathEscape(projectID), &proj); err != nil {
		writeError(w, http.StatusBadGateway, "failed to load Modrinth project: "+err.Error())
		return
	}
	if proj.ID == "" {
		proj.ID = projectID
	}
	if srv.GeyserPort != 0 && (proj.Slug == "geyser" || proj.Slug == "floodgate") {
		writeError(w, http.StatusConflict, "Geyser and Floodgate are managed in the Software tab")
		return
	}
	if proj.ProjectType == "" {
		proj.ProjectType = "mod"
	}

	type mrFile struct {
		Hashes   map[string]string `json:"hashes"`
		URL      string            `json:"url"`
		Filename string            `json:"filename"`
		Primary  bool              `json:"primary"`
		Size     int64             `json:"size"`
	}
	type mrVersion struct {
		ID            string   `json:"id"`
		VersionNumber string   `json:"version_number"`
		VersionType   string   `json:"version_type"`
		Files         []mrFile `json:"files"`
	}

	var chosenVer *mrVersion
	if vid := strings.TrimSpace(req.VersionID); vid != "" {
		if !validModrinthID.MatchString(vid) {
			writeError(w, http.StatusBadRequest, "invalid Modrinth version_id")
			return
		}
		var v mrVersion
		if err := fetchModrinthJSON(r.Context(), strings.TrimRight(modrinthAPIBase, "/")+"/version/"+url.PathEscape(vid), &v); err != nil {
			writeError(w, http.StatusBadGateway, "failed to load Modrinth version: "+err.Error())
			return
		}
		chosenVer = &v
	} else {
		loadersJSON, _ := json.Marshal(spec.Loaders)
		vp := url.Values{}
		vp.Set("loaders", string(loadersJSON))
		if !req.AllVersions && strings.TrimSpace(srv.Version) != "" && !strings.EqualFold(srv.Version, "latest") {
			gvsJSON, _ := json.Marshal([]string{strings.TrimSpace(srv.Version)})
			vp.Set("game_versions", string(gvsJSON))
		}
		verURL := fmt.Sprintf("%s/project/%s/version?%s", strings.TrimRight(modrinthAPIBase, "/"), url.PathEscape(projectID), vp.Encode())
		var versions []mrVersion
		if err := fetchModrinthJSON(r.Context(), verURL, &versions); err != nil {
			writeError(w, http.StatusBadGateway, "failed to query Modrinth versions: "+err.Error())
			return
		}
		if len(versions) == 0 {
			writeError(w, http.StatusNotFound, fmt.Sprintf("no compatible %s release found on Modrinth for Minecraft %s", spec.Loaders[0], srv.Version))
			return
		}
		for i := range versions {
			if versions[i].VersionType == "release" && len(versions[i].Files) > 0 {
				chosenVer = &versions[i]
				break
			}
		}
		if chosenVer == nil {
			chosenVer = &versions[0]
		}
	}

	var chosenFile *mrFile
	for i := range chosenVer.Files {
		f := &chosenVer.Files[i]
		if !strings.HasSuffix(strings.ToLower(f.Filename), ".jar") {
			continue
		}
		if f.Primary || chosenFile == nil {
			chosenFile = f
			if f.Primary {
				break
			}
		}
	}
	if chosenFile == nil {
		writeError(w, http.StatusBadRequest, "selected Modrinth version has no downloadable .jar file")
		return
	}

	cleanFilename := filepath.Base(strings.TrimSpace(chosenFile.Filename))
	if cleanFilename == "" || cleanFilename == "." || cleanFilename == ".." || !strings.HasSuffix(strings.ToLower(cleanFilename), ".jar") {
		writeError(w, http.StatusBadRequest, "invalid filename returned by Modrinth")
		return
	}

	if err := validateModrinthDownloadURL(chosenFile.URL); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	dataDir := s.cfg.ServerDataDir(srv.ID)
	expected512 := strings.ToLower(strings.TrimSpace(chosenFile.Hashes["sha512"]))
	installJar := func() error {
		if s.runtime != nil {
			st := s.runtime.GetStatus(srv.ID)
			if st == "running" || st == "starting" || st == "stopping" {
				return errors.New("server must be stopped")
			}
		}
		return streamModrinthJar(r.Context(), chosenFile.URL, dataDir, spec.TargetDir+"/"+cleanFilename, expected512, 100<<20)
	}
	var instErr error
	if s.runtime != nil {
		instErr = s.runtime.WithServerLock(srv.ID, installJar)
	} else {
		instErr = installJar()
	}
	if instErr != nil {
		writeError(w, http.StatusConflict, instErr.Error())
		return
	}

	manifest := readModrinthManifest(dataDir)

	// Remove previous file for the same project_id if upgrading to a new filename
	for i := len(manifest) - 1; i >= 0; i-- {
		if manifest[i].ProjectID == proj.ID && manifest[i].TargetDir == spec.TargetDir {
			if manifest[i].Filename != cleanFilename {
				if oldPath, perr := files.SafeJoin(dataDir, spec.TargetDir+"/"+manifest[i].Filename); perr == nil {
					_ = os.Remove(oldPath)
				}
			}
			manifest = append(manifest[:i], manifest[i+1:]...)
		}
	}

	entry := modrinthManifestEntry{
		Filename:      cleanFilename,
		ProjectID:     proj.ID,
		Slug:          proj.Slug,
		Title:         proj.Title,
		IconURL:       proj.IconURL,
		ProjectType:   proj.ProjectType,
		VersionID:     chosenVer.ID,
		VersionNumber: chosenVer.VersionNumber,
		ProjectURL:    fmt.Sprintf("https://modrinth.com/%s/%s", proj.ProjectType, proj.Slug),
		TargetDir:     spec.TargetDir,
		InstalledAt:   time.Now().UTC(),
	}
	manifest = append(manifest, entry)
	_ = writeModrinthManifest(dataDir, manifest)

	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "server.modrinth_install", fmt.Sprintf("%s/%s (%s)", spec.TargetDir, cleanFilename, chosenVer.VersionNumber))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"item":  entry,
		"items": buildInstalledModrinthList(dataDir, spec),
	})
}

func (s *Server) handleModrinthRemoveInstalled(w http.ResponseWriter, r *http.Request) {
	u, srv, ok := s.loadServerWithPerm(w, r, auth.PermFilesWrite)
	if !ok {
		return
	}
	spec := modrinthSpecForVariant(srv.Game, srv.Variant)
	if !spec.Supported {
		writeError(w, http.StatusBadRequest, spec.Reason)
		return
	}

	filename := strings.TrimSpace(r.URL.Query().Get("filename"))
	if filename == "" || strings.ContainsAny(filename, "/\\") || filename == "." || filename == ".." || !strings.HasSuffix(strings.ToLower(filename), ".jar") {
		writeError(w, http.StatusBadRequest, "invalid .jar filename")
		return
	}

	dataDir := s.cfg.ServerDataDir(srv.ID)
	targetPath, err := files.SafeJoin(dataDir, spec.TargetDir+"/"+filename)
	if err != nil {
		writeFileErr(w, err)
		return
	}
	if err := os.Remove(targetPath); err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	manifest := readModrinthManifest(dataDir)
	filtered := make([]modrinthManifestEntry, 0, len(manifest))
	for _, m := range manifest {
		if m.TargetDir == spec.TargetDir && m.Filename == filename {
			continue
		}
		filtered = append(filtered, m)
	}
	_ = writeModrinthManifest(dataDir, filtered)

	s.invalidateDiskCache(srv.ID)
	s.recordAudit(u, srv.ID, "server.modrinth_remove", spec.TargetDir+"/"+filename)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"items": buildInstalledModrinthList(dataDir, spec),
	})
}

func buildInstalledModrinthList(dataDir string, spec modrinthVariantSpec) []map[string]any {
	manifest := readModrinthManifest(dataDir)
	byFile := make(map[string]modrinthManifestEntry, len(manifest))
	for _, m := range manifest {
		if m.TargetDir == spec.TargetDir {
			byFile[m.Filename] = m
		}
	}

	dirPath, err := files.SafeJoin(dataDir, spec.TargetDir)
	if err != nil {
		return []map[string]any{}
	}
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return []map[string]any{}
	}

	items := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".jar") {
			continue
		}
		info, _ := e.Info()
		var size int64
		var modTime time.Time
		if info != nil {
			size = info.Size()
			modTime = info.ModTime()
		}
		item := map[string]any{
			"filename":   e.Name(),
			"size_bytes": size,
			"updated_at": modTime,
			"target_dir": spec.TargetDir,
		}
		if m, ok := byFile[e.Name()]; ok {
			item["project_id"] = m.ProjectID
			item["slug"] = m.Slug
			item["title"] = m.Title
			item["icon_url"] = m.IconURL
			item["version_id"] = m.VersionID
			item["version_number"] = m.VersionNumber
			item["project_url"] = m.ProjectURL
			item["managed"] = true
		} else {
			item["title"] = strings.TrimSuffix(e.Name(), ".jar")
			item["managed"] = false
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return strings.ToLower(items[i]["filename"].(string)) < strings.ToLower(items[j]["filename"].(string))
	})
	return items
}

func readModrinthManifest(dataDir string) []modrinthManifestEntry {
	p, err := files.SafeJoin(dataDir, ".outpost-modrinth.json")
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var entries []modrinthManifestEntry
	_ = json.Unmarshal(b, &entries)
	return entries
}

func writeModrinthManifest(dataDir string, entries []modrinthManifestEntry) error {
	if entries == nil {
		entries = []modrinthManifestEntry{}
	}
	b, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return files.WriteFile(dataDir, ".outpost-modrinth.json", b)
}

func fetchModrinthJSON(ctx context.Context, targetURL string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", fmt.Sprintf("GakschOutpost/%s (https://outpost.gaksch.net)", config.DisplayVersion()))
	req.Header.Set("Accept", "application/json")
	resp, err := modrinthMetaHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d from Modrinth", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(dst)
}

func validateModrinthDownloadURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid Modrinth download URL")
	}
	host := strings.ToLower(u.Hostname())
	for _, allowed := range modrinthAllowedDownloadHosts {
		if strings.EqualFold(host, allowed) {
			if u.Scheme == "https" || (host == "127.0.0.1" && u.Scheme == "http") {
				return nil
			}
		}
	}
	return fmt.Errorf("disallowed download host %q", u.Host)
}

func streamModrinthJar(ctx context.Context, rawURL, rootDir, rel, expectedSHA512 string, maxBytes int64) error {
	target, err := files.SafeJoin(rootDir, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to replace a symlink")
	}
	client := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return validateModrinthDownloadURL(req.URL.String())
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", fmt.Sprintf("GakschOutpost/%s (https://outpost.gaksch.net)", config.DisplayVersion()))
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".modrinth-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	h := sha512.New()
	n, copyErr := io.Copy(h, io.TeeReader(io.LimitReader(resp.Body, maxBytes+1), tmp))
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil || n > maxBytes {
		_ = os.Remove(tmpName)
		if n > maxBytes {
			return fmt.Errorf("file exceeds %d byte limit", maxBytes)
		}
		if copyErr != nil {
			return copyErr
		}
		if syncErr != nil {
			return syncErr
		}
		return closeErr
	}
	if expectedSHA512 != "" && hex.EncodeToString(h.Sum(nil)) != expectedSHA512 {
		_ = os.Remove(tmpName)
		return errors.New("SHA-512 verification failed for downloaded Modrinth JAR")
	}
	if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(tmpName)
		return errors.New("refusing to replace a symlink")
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
