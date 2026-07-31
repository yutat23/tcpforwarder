package main

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var embeddedVersion string

func applicationVersion() string {
	return strings.TrimSpace(embeddedVersion)
}

func (a *App) GetVersion() string {
	return applicationVersion()
}
