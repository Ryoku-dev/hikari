package main

import (
	"errors"
	"flag"
	"fmt"
)

// scanCmd lists the game sources found on this machine and turns them on or
// off. The daemon owns the settings write; this only calls the RPCs.
func scanCmd(args []string) error {
	sub := "sources"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	switch sub {
	case "sources":
		fs := flag.NewFlagSet("scan sources", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(args); err != nil {
			return err
		}
		var res struct {
			Sources []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Found   bool   `json:"found"`
				Enabled bool   `json:"enabled"`
			} `json:"sources"`
		}
		if err := dial(c).Call("scan.sources", nil, &res); err != nil {
			return err
		}
		if c.json {
			return c.print(res)
		}
		for _, s := range res.Sources {
			state := "off"
			if s.Enabled {
				state = "on"
			}
			found := "not found"
			if s.Found {
				found = "found"
			}
			fmt.Printf("%-10s %-4s %s\n", s.ID, state, found)
		}
		return nil

	case "set":
		fs := flag.NewFlagSet("scan set", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(args); err != nil {
			return err
		}
		pos := fs.Args()
		if len(pos) != 2 {
			return errors.New("usage: hikari scan set <source> on|off")
		}
		var enabled bool
		switch pos[1] {
		case "on":
			enabled = true
		case "off":
			enabled = false
		default:
			return fmt.Errorf("want on or off, got %q", pos[1])
		}
		var res map[string]any
		if err := dial(c).Call("scan.set", map[string]any{"source": pos[0], "enabled": enabled}, &res); err != nil {
			return err
		}
		return c.print(res)
	}
	return fmt.Errorf("unknown scan command %q", sub)
}
