package main

// Updating the app from the repository's GitHub releases, with Wails' updater: it downloads the
// app's own archive for this platform (internal/desktop.Asset), checks it against the release's
// SHA256SUMS, swaps it in place of this app and restarts into it. A release build carries its
// office, so the office updates with it. See docs/desktop.md.

import (
	"context"
	"log"
	"time"

	"github.com/kritnambutt/agent-office/internal/desktop"
	"github.com/kritnambutt/agent-office/internal/version"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	repo = "kritnambutt/agent-office"
	// firstCheck is how long after it opens the app looks for a newer release, then every checkEvery.
	firstCheck = time.Minute
	checkEvery = 6 * time.Hour
)

// updates sets the app up to update itself, when it's a release build, and starts looking for
// newer releases in the background: when it finds one, the update window opens, downloads and
// checks it, and offers to restart into it. It returns what Check for Updates… does.
func updates(app *application.App) func() {
	v := version.Version
	if !desktop.Updatable(v, len(office) > 0) {
		return func() {
			app.Dialog.Info().
				SetTitle("Built from source").
				SetMessage("This Agent Office (" + v + ") was built from a checkout, so it doesn't update itself. Update it with git pull and make desktop.").
				Show()
		}
	}
	gh, err := provider("")
	if err == nil {
		err = app.Updater.Init(updater.Config{CurrentVersion: v, Providers: []updater.Provider{gh}})
	}
	if err != nil {
		log.Printf("updates: %v", err)
		return func() {
			app.Dialog.Error().SetTitle("Can't check for updates").SetMessage(err.Error()).Show()
		}
	}
	ctx := context.Background()
	checkAndInstall := func() {
		if err := app.Updater.CheckAndInstall(ctx); err != nil {
			log.Printf("update: %v", err)
		}
	}
	go func() {
		t := time.NewTimer(firstCheck)
		for range t.C {
			// Quietly: the window only opens when there's something newer. Not while an update is
			// already on its way or waits for a restart.
			switch app.Updater.State() {
			case updater.StateIdle, updater.StateUpToDate, updater.StateAvailable, updater.StateError:
				if rel, err := app.Updater.Check(ctx); err != nil {
					log.Printf("update check: %v", err)
				} else if rel != nil {
					checkAndInstall()
				}
			}
			t.Reset(checkEvery)
		}
	}()
	return func() { go checkAndInstall() }
}

// provider looks for releases of the repository on GitHub (baseURL "" is api.github.com), picks
// this app's archive out of each and the digest SHA256SUMS gives it.
func provider(baseURL string) (*github.Provider, error) {
	return github.New(github.Config{
		Repository:    repo,
		BaseURL:       baseURL,
		ChecksumAsset: "SHA256SUMS",
		AssetMatcher: func(req updater.CheckRequest, assets []github.ReleaseAsset) int {
			names := make([]string, len(assets))
			for i, a := range assets {
				names[i] = a.Name
			}
			return desktop.Asset(names, req.Platform, req.Arch)
		},
	})
}

// restartingForUpdate says whether the app is quitting to restart into a downloaded update, so the
// office hands its workers over to the new one instead of stopping them.
func restartingForUpdate(app *application.App) bool {
	return app.Updater.State() == updater.StateReady
}
