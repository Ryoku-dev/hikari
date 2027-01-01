package launch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"hikari/internal/config"
	"hikari/internal/engine"
	"hikari/internal/providers/common"
)

const stopTimeout = 30 * time.Second

func StopPrefix(ctx context.Context, r *engine.Runner, eng *engine.Manager, settings config.GameSettings) error {
	if settings.WinePrefix == "" {
		return fmt.Errorf("no wine prefix configured for this game")
	}

	if _, err := os.Stat(settings.WinePrefix); err != nil {
		return fmt.Errorf("no wine prefix at %s", settings.WinePrefix)
	}
	env := map[string]string{"WINEPREFIX": settings.WinePrefix}

	var argv []string
	if settings.WineVersion.Type == "proton" {
		env["STEAM_COMPAT_DATA_PATH"] = settings.WinePrefix
		env["STEAM_COMPAT_CLIENT_INSTALL_PATH"] = filepath.Join(userHomeDir(), ".steam", "steam")
		if settings.WineVersion.Bin != "" {
			argv = []string{settings.WineVersion.Bin, "run", "wineboot", "-k"}
			if dir := filepath.Dir(settings.WineVersion.Bin); dir != "" {
				env["PROTONPATH"] = dir
			}
		} else {
			umuBin, err := eng.Require(engine.Umu)
			if err != nil {
				return fmt.Errorf("proton prefix but no proton binary set and umu-run unavailable: set wine_version.bin (%w)", err)
			}
			argv = []string{umuBin, "wineboot", "-k"}
		}
	} else {
		bin := settings.WineVersion.Bin
		if bin == "" {
			var err error
			bin, err = eng.Require(engine.Wine)
			if err != nil {
				return err
			}
		}
		wineserver := filepath.Join(filepath.Dir(bin), "wineserver")
		argv = []string{wineserver, "-k"}
	}

	runCtx, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	res := r.Run(runCtx, argv[0], argv[1:], engine.RunOptions{Env: env})
	if res.Canceled {
		err := runCtx.Err()
		if err == nil {
			err = context.Canceled
		}
		return fmt.Errorf("wine shutdown canceled (%s): %w", filepath.Base(argv[0]), err)
	}
	if res.Err != nil {
		return fmt.Errorf("wine shutdown failed (%s): %s", filepath.Base(argv[0]), common.FirstLines(res.Stderr, 3))
	}
	return nil
}
