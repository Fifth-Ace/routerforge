package main

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Fifth-Ace/routerforge/internal/safety"
)

const dashboardPath = "/opt/etc/routerforge/dashboard.json"
const dashboardLimit = 65536

type dashboardPosition struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type dashboardTile struct {
	dashboardPosition
	ID            string                       `json:"id"`
	Kind          string                       `json:"kind,omitempty"`
	Size          string                       `json:"size"`
	Source        string                       `json:"source,omitempty"`
	Title         string                       `json:"title,omitempty"`
	URL           string                       `json:"url,omitempty"`
	Accent        string                       `json:"accent,omitempty"`
	ExpandedWidth int                          `json:"expandedWidth,omitempty"`
	Locked        bool                         `json:"locked,omitempty"`
	Expanded      bool                         `json:"expanded,omitempty"`
	ShowDetail    *bool                        `json:"showDetail,omitempty"`
	Anchors       map[string]dashboardPosition `json:"anchors,omitempty"`
	AllVolumes    *bool                        `json:"allVolumes,omitempty"`
	VolumeAliases map[string]string            `json:"volumeAliases,omitempty"`
	Volumes       []string                     `json:"volumes,omitempty"`
}

type dashboardSpace struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Profile   string          `json:"profile"`
	Density   string          `json:"density,omitempty"`
	AutoAlign *bool           `json:"autoAlign,omitempty"`
	Tiles     []dashboardTile `json:"tiles"`
}

type dashboardDocument struct {
	SchemaVersion int              `json:"schemaVersion"`
	Active        string           `json:"active"`
	Spaces        []dashboardSpace `json:"spaces"`
}

var dashboardID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)

func isDashboardLabel(value string, limit int) bool {
	return len([]rune(value)) <= limit && !strings.ContainsFunc(value, func(r rune) bool { return r < 32 || r == 127 })
}

func decodeDashboard(input io.Reader) (dashboardDocument, error) {
	var doc dashboardDocument
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return doc, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return doc, errors.New("unexpected trailing data")
	}
	if doc.SchemaVersion != 1 || len(doc.Spaces) < 1 || len(doc.Spaces) > 8 {
		return doc, errors.New("invalid dashboard version or spaces")
	}
	spaces := make(map[string]bool)
	for _, space := range doc.Spaces {
		if !dashboardID.MatchString(space.ID) || spaces[space.ID] || !isDashboardLabel(space.Name, 64) ||
			space.Tiles == nil || !isDashboardLabel(space.Profile, 32) || !isDashboardLabel(space.Density, 32) {
			return doc, errors.New("invalid dashboard space")
		}
		spaces[space.ID] = true
		tiles := make(map[string]bool)
		var grid [96][4]bool
		sizes := map[string][2]int{"1x1": {1, 1}, "2x1": {2, 1}, "2x2": {2, 2}, "4x2": {4, 2}, "4x4": {4, 4}}
		for _, tile := range space.Tiles {
			size, supported := sizes[tile.Size]
			if !dashboardID.MatchString(tile.ID) || tiles[tile.ID] ||
				(tile.Kind != "" && !dashboardID.MatchString(tile.Kind)) || !supported ||
				tile.X < 0 || tile.Y < 0 || tile.X > 4-size[0] || tile.Y > 96-size[1] ||
				!isDashboardLabel(tile.Title, 64) || !isDashboardLabel(tile.Source, 256) ||
				!isDashboardLabel(tile.Accent, 12) {
				return doc, errors.New("invalid dashboard tile")
			}
			tiles[tile.ID] = true
			for y := tile.Y; y < tile.Y+size[1]; y++ {
				for x := tile.X; x < tile.X+size[0]; x++ {
					if grid[y][x] {
						return doc, errors.New("overlapping dashboard tiles")
					}
					grid[y][x] = true
				}
			}
			if tile.URL != "" {
				u, err := url.Parse(tile.URL)
				if err != nil || len(tile.URL) > 512 || !strings.HasPrefix(tile.ID, "link-") ||
					(u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil ||
					strings.ContainsAny(tile.URL, "\\?#") || !isDashboardLabel(tile.URL, 512) {
					return doc, errors.New("invalid dashboard link")
				}
			}
			for id, name := range tile.VolumeAliases {
				if id == "" || !isDashboardLabel(id, 256) || !isDashboardLabel(name, 64) {
					return doc, errors.New("invalid dashboard volume alias")
				}
				if name = strings.TrimSpace(name); name == "" {
					delete(tile.VolumeAliases, id)
				} else {
					tile.VolumeAliases[id] = name
				}
			}
			for _, id := range tile.Volumes {
				if !isDashboardLabel(id, 256) {
					return doc, errors.New("invalid dashboard volume")
				}
			}
		}
	}
	if !spaces[doc.Active] {
		return doc, errors.New("invalid active dashboard space")
	}
	return doc, nil
}

func dashboardSettings(path string, authorize func(*http.Request) bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		reject := func(status int, code string) { writeAuthJSON(w, status, map[string]string{"error": code}) }
		if !authorize(r) {
			reject(http.StatusForbidden, "DASHBOARD_FORBIDDEN")
			return
		}
		switch r.Method {
		case http.MethodGet:
			st, err := os.Lstat(path)
			if os.IsNotExist(err) {
				writeAuthJSON(w, http.StatusOK, map[string]any{"layout": nil, "volumeAliases": true})
				return
			}
			if err != nil || !st.Mode().IsRegular() || st.Size() > dashboardLimit {
				reject(http.StatusInternalServerError, "DASHBOARD_UNAVAILABLE")
				return
			}
			file, err := os.Open(path)
			if err != nil {
				reject(http.StatusInternalServerError, "DASHBOARD_UNAVAILABLE")
				return
			}
			defer file.Close()
			opened, err := file.Stat()
			if err != nil || !os.SameFile(opened, st) {
				reject(http.StatusInternalServerError, "DASHBOARD_UNAVAILABLE")
				return
			}
			doc, err := decodeDashboard(io.LimitReader(file, dashboardLimit+1))
			if err != nil {
				reject(http.StatusInternalServerError, "DASHBOARD_INVALID")
				return
			}
			writeAuthJSON(w, http.StatusOK, map[string]any{"layout": doc, "volumeAliases": true})
		case http.MethodPost:
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/json" || !sameOriginRequest(r) {
				reject(http.StatusForbidden, "DASHBOARD_ORIGIN")
				return
			}
			doc, err := decodeDashboard(http.MaxBytesReader(w, r.Body, dashboardLimit))
			if err != nil {
				reject(http.StatusBadRequest, "DASHBOARD_INVALID")
				return
			}
			data, err := json.Marshal(doc)
			if err == nil {
				st, statErr := os.Lstat(filepath.Dir(path))
				if statErr != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
					err = errors.New("unsafe settings directory")
				} else {
					err = safety.WriteFileAtomic(path, append(data, '\n'), 0600)
				}
			}
			if err != nil {
				reject(http.StatusInternalServerError, "DASHBOARD_SAVE_FAILED")
				return
			}
			writeAuthJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			w.Header().Set("Allow", "GET, POST")
			reject(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
		}
	}
}
