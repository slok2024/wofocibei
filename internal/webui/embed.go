package webui

import "embed"

// FS embeds all HTML/CSS/JS frontend assets into the Go binary.
//
//go:embed static/*
var FS embed.FS
