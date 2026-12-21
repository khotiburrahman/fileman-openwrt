package web

import "embed"

//go:embed index.html style.css app.js editor.js icons.svg
var Assets embed.FS