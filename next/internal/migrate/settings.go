package migrate

import (
	"encoding/json/v2"
	"errors"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Only the six values saved by Viva 2.x are portable. Preserve the original
// strings as well as the interpreted summary, including background metadata.
const (
	settingsFile  = "viva-settings.json"
	sqliteFile    = "localstorage.sqlite3"
	settingsLimit = 8 << 20
	sessionKey    = "viva.session.v2"
	themeKey      = "viva.theme"
	languageKey   = "viva.language"
	sidebarKey    = "viva.sidebarWidth"
	splitKey      = "viva.splitPosition"
	backgroundKey = "viva.background.settings.v1"
)

var allowed = []string{sessionKey, themeKey, languageKey, sidebarKey, splitKey, backgroundKey}

type RecentWorkspace struct {
	Path         string `json:"path"`
	Name         string `json:"name"`
	LastOpenedAt int64  `json:"lastOpenedAt"`
}

type session struct {
	Workspace      string            `json:"lastWorkspacePath"`
	OpenDocuments  []string          `json:"openDocuments"`
	ActiveDocument string            `json:"activeDocumentPath"`
	Recent         []RecentWorkspace `json:"recentWorkspaces"`
	ViewMode       string            `json:"viewMode"`
	SidebarVisible bool              `json:"sidebarVisible"`
}

type background struct {
	Source   string  `json:"source"`
	Version  int     `json:"version"`
	Fit      string  `json:"fit"`
	Position string  `json:"position"`
	Opacity  float64 `json:"opacity"`
	Blur     float64 `json:"blur"`
	Custom   *struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		MediaType string `json:"mediaType"`
		Height    int    `json:"height"`
		Width     int    `json:"width"`
		Bytes     int    `json:"bytes"`
		Updated   int64  `json:"updatedAt"`
	} `json:"customImage"`
}

func validWorkspace(p string) bool {
	// Display only. A profile must never grant access to the paths it names.
	if p == "" || strings.IndexFunc(p, unicode.IsControl) >= 0 || len(p) > 32768 {
		return false
	}
	// Rust canonicalizes drive letters to the extended Windows form.
	q := strings.ReplaceAll(strings.TrimPrefix(p, `\\?\`), "\\", "/")
	drive := len(q) > 2 && ((q[0] >= 'A' && q[0] <= 'Z') || (q[0] >= 'a' && q[0] <= 'z')) && q[1] == ':' && q[2] == '/'
	if drive {
		q = q[2:]
	}
	return strings.HasPrefix(q, "/") && path.Clean(q) == q && !strings.Contains(q, ":")
}

func validDocument(p string) bool {
	if p == "" || len(p) > 32768 || strings.Count(p, "/") >= 64 || path.Clean(p) != p || !filepath.IsLocal(p) || strings.ContainsAny(p, "\\:") || strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return false
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".md", ".markdown", ".mdx", ".txt":
	default:
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
		switch strings.ToLower(part) {
		case "node_modules", "target", "dist", "build", "out", "coverage", "vendor", "deriveddata":
			return false
		}
	}
	return true
}

func number(v string, fallback, low, high float64) (float64, error) {
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(n) || n < low || n > high {
		return 0, errors.New("invalid Viva layout setting")
	}
	return n, nil
}

func parseSettings(values map[string]string) (Summary, error) {
	var result Summary
	for k, v := range values {
		if !slices.Contains(allowed, k) || v == "" {
			return result, errors.New("unexpected or empty Viva setting")
		}
	}
	s := session{ViewMode: "live", SidebarVisible: true}
	if raw := values[sessionKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &s, json.RejectUnknownMembers(true)); err != nil {
			return result, errors.New("invalid Viva session")
		}
		if (s.Workspace != "" && !validWorkspace(s.Workspace)) || (s.Workspace == "" && len(s.OpenDocuments) > 0) ||
			len(s.OpenDocuments) > 50000 || len(s.Recent) > 8 || !slices.Contains([]string{"edit", "live", "split", "preview"}, s.ViewMode) {
			return result, errors.New("invalid Viva workspace or view")
		}
		for _, r := range s.Recent {
			if !validWorkspace(r.Path) || strings.IndexFunc(r.Name, unicode.IsControl) >= 0 || r.LastOpenedAt < 0 {
				return result, errors.New("invalid recent workspace")
			}
		}
		seen := make(map[string]bool)
		for _, p := range s.OpenDocuments {
			if !validDocument(p) || seen[p] {
				return result, errors.New("unsafe or duplicate open document")
			}
			seen[p] = true
		}
		if s.ActiveDocument != "" && !seen[s.ActiveDocument] {
			return result, errors.New("active document is not open")
		}
	}
	result.Workspace, result.ActiveDocument, result.OpenDocuments, result.RecentWorkspaces = s.Workspace, s.ActiveDocument, s.OpenDocuments, s.Recent
	result.ViewMode, result.SidebarVisible = s.ViewMode, s.SidebarVisible
	result.Theme, result.Language = values[themeKey], values[languageKey]
	if result.Theme == "" {
		result.Theme = "system"
	}
	if result.Language == "" {
		result.Language = "system"
	}
	if !slices.Contains([]string{"system", "light", "dark"}, result.Theme) || !slices.Contains([]string{"system", "en", "zh-Hans"}, result.Language) {
		return result, errors.New("invalid Viva appearance or language")
	}
	var err error
	result.SidebarWidth, err = number(values[sidebarKey], 236, 200, 360)
	if err != nil {
		return result, err
	}
	result.SplitPosition, err = number(values[splitKey], 48, 30, 70)
	if err != nil {
		return result, err
	}
	if raw := values[backgroundKey]; raw != "" {
		var bg background
		if json.Unmarshal([]byte(raw), &bg, json.RejectUnknownMembers(true)) != nil ||
			bg.Version != 1 || !slices.Contains([]string{"viva", "none", "custom"}, bg.Source) ||
			!slices.Contains([]string{"cover", "contain"}, bg.Fit) ||
			!slices.Contains([]string{"top-left", "top", "top-right", "left", "center", "right", "bottom-left", "bottom", "bottom-right"}, bg.Position) ||
			bg.Opacity < 0 || bg.Opacity > 0.28 || bg.Blur < 0 || bg.Blur > 24 || (bg.Source == "custom" && bg.Custom == nil) {
			return result, errors.New("invalid Viva background setting")
		}
		if c := bg.Custom; c != nil && (c.ID == "" || c.Bytes <= 0 || c.Bytes > 8<<20 || c.Width <= 0 || c.Height <= 0 ||
			c.Width > 3840 || c.Height > 3840 || c.Width*c.Height > 12000000 || c.Updated <= 0 ||
			(c.MediaType != "image/jpeg" && c.MediaType != "image/webp")) {
			return result, errors.New("invalid Viva background metadata")
		}
		result.HasCustomBackground = bg.Custom != nil
	}
	return result, nil
}
