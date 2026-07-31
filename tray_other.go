//go:build !darwin || !cgo

package main

func (a *App) initTray()    {}
func (a *App) updateTray()  {}
func (a *App) destroyTray() {}
