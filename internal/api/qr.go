package api

import (
	"fmt"
	"net/http"
	"strings"

	"rsc.io/qr"
)

// qr returns an SVG QR code for ?data=, which must be a W... or G... address (at most
// 69 characters), so the endpoint cannot be used to encode arbitrary text.
func (s *Server) qr(w http.ResponseWriter, r *http.Request) {
	data := r.URL.Query().Get("data")
	if len(data) < 56 || len(data) > 69 || !(strings.HasPrefix(data, "W") || strings.HasPrefix(data, "G")) ||
		strings.Trim(data, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		writeError(w, http.StatusBadRequest, "data must be a W... or G... address")
		return
	}
	code, err := qr.Encode(data, qr.M)
	if err != nil {
		s.fail(w, r, "encode QR code", err)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write([]byte(svg(code)))
}

// svg draws the code with a four-module quiet zone, one path, no styling.
func svg(c *qr.Code) string {
	const quiet = 4
	n := c.Size + 2*quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, n, n)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+quiet, y+quiet)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}
