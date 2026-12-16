// Package web holds the demo exchange UI: plain HTML, CSS and JavaScript, embedded in
// the manivardd binary.
package web

import "embed"

// FS is index.html plus the static/ folder.
//
//go:embed index.html static
var FS embed.FS
