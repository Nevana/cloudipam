// Package web embeds the vanilla HTML/CSS/JS UI.
package web

import "embed"

//go:embed static
var FS embed.FS
