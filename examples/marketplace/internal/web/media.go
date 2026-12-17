package web

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	im, err := s.Store.ImageByID(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", im.ContentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(im.Data)
}

func (s *Server) art(w http.ResponseWriter, r *http.Request) {
	kind, color := r.PathValue("kind"), strings.TrimSuffix(r.PathValue("color"), ".svg")
	known := false
	for _, k := range ArtKinds {
		known = known || k == kind
	}
	if !known {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = io.WriteString(w, artSVG(kind, "#"+color))
}

// qr proxies Manivard's QR image so the page loads everything from one origin.
func (s *Server) qr(w http.ResponseWriter, r *http.Request) {
	data := r.URL.Query().Get("data")
	if data == "" || len(data) > 200 {
		http.Error(w, "no data", http.StatusBadRequest)
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, strings.TrimRight(s.ManivardURL, "/")+"/api/qr?data="+url.QueryEscape(data), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		http.Error(w, "the QR code is not available", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = io.Copy(w, resp.Body)
}
