//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Cocoa
#include "tray_darwin.h"
*/
import "C"

import (
	"log"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var trayApp struct {
	sync.RWMutex
	app *App
}

func (a *App) initTray() {
	trayApp.Lock()
	trayApp.app = a
	trayApp.Unlock()
	if C.tray_create() == 0 {
		log.Print("tcpforwarder: failed to create menu bar item")
		return
	}
	log.Print("tcpforwarder: menu bar item ready")
	a.updateTray()
}

func (a *App) updateTray() {
	trayApp.RLock()
	ready := trayApp.app == a
	trayApp.RUnlock()
	if !ready {
		return
	}
	a.mu.Lock()
	total := len(a.rules)
	running := 0
	errors := 0
	for _, rule := range a.rules {
		switch rule.Status {
		case "running":
			running++
		case "error":
			errors++
		}
	}
	a.mu.Unlock()
	C.tray_update(C.int(running), C.int(errors), C.int(total))
}

func (a *App) destroyTray() {
	C.tray_destroy()
	trayApp.Lock()
	trayApp.app = nil
	trayApp.Unlock()
}

func currentTrayApp() *App {
	trayApp.RLock()
	defer trayApp.RUnlock()
	return trayApp.app
}

//export trayGoShowWindow
func trayGoShowWindow() {
	if app := currentTrayApp(); app != nil && app.ctx != nil {
		runtime.WindowShow(app.ctx)
		runtime.WindowUnminimise(app.ctx)
	}
}

//export trayGoStartAll
func trayGoStartAll() {
	if app := currentTrayApp(); app != nil {
		go func() {
			if err := app.setAllRulesEnabled(true); err != nil {
				app.appendLog("", "error", "Start all failed: "+err.Error())
			}
		}()
	}
}

//export trayGoStopAll
func trayGoStopAll() {
	if app := currentTrayApp(); app != nil {
		go func() {
			if err := app.setAllRulesEnabled(false); err != nil {
				app.appendLog("", "error", "Stop all failed: "+err.Error())
			}
		}()
	}
}

//export trayGoQuit
func trayGoQuit() {
	if app := currentTrayApp(); app != nil && app.ctx != nil {
		runtime.Quit(app.ctx)
	}
}
