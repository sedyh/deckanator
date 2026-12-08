package main

import (
	"embed"
	"fmt"
	"os"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"

	"deckanator/internal"
	"deckanator/internal/outfilter"
	"deckanator/internal/update"
)

//go:embed all:frontend/dist
var assets embed.FS

var version = "dev"

func init() {
	application.RegisterEvent[update.State](update.StateEvent)
	application.RegisterEvent[internal.InstallProgress]("install:progress")
	application.RegisterEvent[bool]("actionset")
}

func main() {
	outfilter.Install()
	fmt.Fprintf(os.Stderr, "Deckanator %s\n", version)

	app := application.New(application.Options{
		Name:   "Deckanator",
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Mac:    application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Linux:  application.LinuxOptions{ApplicationID: "io.github.sedyh.Deckanator"},
	})
	app.RegisterService(application.NewService(internal.New(app, version)))
	app.RegisterService(application.NewService(update.NewService(version, func(state update.State) {
		app.Event.Emit(update.StateEvent, state)
	})))

	// The Deck's screen is exactly 1280x800: in KDE desktop mode a window
	// that size ends up behind the taskbar. Maximising instead lets the
	// WM fit us to the work area; the UI scales itself to the viewport.
	startState := application.WindowStateNormal
	if runtime.GOOS == "linux" {
		startState = application.WindowStateMaximised
	}

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "launcher",
		Title:            "Deckanator",
		Width:            1280,
		Height:           800,
		StartState:       startState,
		BackgroundColour: application.NewRGB(15, 17, 21),
		URL:              "/",
	})
	if err := app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err.Error())
		os.Exit(1)
	}
}
