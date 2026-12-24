package main

import (
	"encoding/json"
	"flag"
	"fmt"
)

// slsteamCmd manages the slsteam-moon runtime.
func slsteamCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: hikari slsteam status | install")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status":
		fs := flag.NewFlagSet("slsteam status", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		var raw json.RawMessage
		if err := dial(c).Call("slsteam.status", nil, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		var res struct {
			Installed       bool   `json:"installed"`
			Version         string `json:"version"`
			Latest          string `json:"latest"`
			UpdateAvailable bool   `json:"update_available"`
			SteamFound      bool   `json:"steam_found"`
			Wrapper         string `json:"wrapper"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		state := "not installed"
		if res.Installed {
			state = "installed " + res.Version
			if res.UpdateAvailable {
				state += " (update " + res.Latest + " available)"
			}
		}
		fmt.Printf("slsteam-moon: %s · Steam found: %v · wrapper: %s\n",
			state, res.SteamFound, res.Wrapper)
		return nil

	case "install":
		fs := flag.NewFlagSet("slsteam install", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		if !c.json {
			fmt.Println("downloading slsteam-moon from its release mirror and running setup (Steam will be restarted)")
		}
		var raw json.RawMessage
		if err := dial(c).Call("slsteam.install", nil, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		fmt.Println("slsteam-moon installation started")
		return nil

	default:
		return fmt.Errorf("unknown slsteam command %q", sub)
	}
}
