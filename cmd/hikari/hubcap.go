package main

import (
	"encoding/json"
	"flag"
	"fmt"
)

// hubcapCmd is `hikari hubcap`: browse the hubcapDB catalogue and install or
// remove slsteam-moon manifests with the stored API key.
func hubcapCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: hikari hubcap status | search [query] | contents <app_id> | install <app_id> [--name NAME] | uninstall <app_id> | sync")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status":
		fs := flag.NewFlagSet("hubcap status", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		var raw json.RawMessage
		if err := dial(c).Call("hubcap.status", nil, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		var res struct {
			Configured bool   `json:"configured"`
			Installed  int    `json:"installed"`
			SteamRoot  string `json:"steam_root"`
			SLSDir     string `json:"sls_dir"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		state := "no key set"
		if res.Configured {
			state = "key set"
		}
		fmt.Printf("hubcapDB: %s · %d installed · Steam %s · SLSsteam %s\n",
			state, res.Installed, res.SteamRoot, res.SLSDir)
		return nil

	case "search":
		fs := flag.NewFlagSet("hubcap search", flag.ExitOnError)
		c := addCommon(fs)
		sortBy := fs.String("sort", "popular", "sort: name, name_desc, appid, popular, trending")
		offset := fs.Int("offset", 0, "page offset")
		limit := fs.Int("limit", 30, "page size (max 100)")
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		params := map[string]any{
			"sort_by": *sortBy, "offset": *offset, "limit": *limit,
		}
		if pos := fs.Args(); len(pos) > 0 {
			params["query"] = joinArgs(pos)
		}
		var raw json.RawMessage
		if err := dial(c).Call("hubcap.search", params, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		var res struct {
			Games []struct {
				GameID  string `json:"game_id"`
				Name    string `json:"game_name"`
				AppType string `json:"app_type"`
			} `json:"games"`
			Total int `json:"total"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		fmt.Printf("%d matches\n", res.Total)
		for _, g := range res.Games {
			fmt.Printf("  %s  %s  (%s)\n", g.GameID, g.Name, g.AppType)
		}
		return nil

	case "contents":
		fs := flag.NewFlagSet("hubcap contents", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		pos := fs.Args()
		if len(pos) < 1 {
			return fmt.Errorf("usage: hikari hubcap contents <app_id>")
		}
		var raw json.RawMessage
		if err := dial(c).Call("hubcap.contents", map[string]any{"app_id": pos[0]}, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		var res struct {
			AppID         string `json:"app_id"`
			Branch        string `json:"branch"`
			ZipExists     bool   `json:"zip_exists"`
			ManifestCount int    `json:"manifest_count"`
			FileSize      int64  `json:"file_size"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return err
		}
		fmt.Printf("app %s (%s): %d manifests, %s zip\n",
			res.AppID, res.Branch, res.ManifestCount, humanBytes(res.FileSize))
		return nil

	case "install":
		fs := flag.NewFlagSet("hubcap install", flag.ExitOnError)
		c := addCommon(fs)
		name := fs.String("name", "", "display name")
		content := fs.String("content", "", "basegame or dlc")
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		pos := fs.Args()
		if len(pos) < 1 {
			return fmt.Errorf("usage: hikari hubcap install <app_id> [--name NAME] [--content basegame|dlc]")
		}
		params := map[string]any{"app_id": pos[0]}
		if *name != "" {
			params["name"] = *name
		}
		if *content != "" {
			params["content"] = *content
		}
		var raw json.RawMessage
		if err := dial(c).Call("hubcap.install", params, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		fmt.Printf("installing hubcapDB manifest for app %s\n", pos[0])
		return nil

	case "uninstall":
		fs := flag.NewFlagSet("hubcap uninstall", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		pos := fs.Args()
		if len(pos) < 1 {
			return fmt.Errorf("usage: hikari hubcap uninstall <app_id>")
		}
		var raw json.RawMessage
		if err := dial(c).Call("hubcap.uninstall", map[string]any{"app_id": pos[0]}, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		fmt.Printf("removed hubcapDB manifest for app %s\n", pos[0])
		return nil

	case "sync":
		fs := flag.NewFlagSet("hubcap sync", flag.ExitOnError)
		c := addCommon(fs)
		if err := fs.Parse(reorderFlags(fs, rest)); err != nil {
			return err
		}
		var raw json.RawMessage
		if err := dial(c).Call("hubcap.sync", nil, &raw); err != nil {
			return err
		}
		if c.json {
			return c.printRaw(raw)
		}
		fmt.Println("checking installed hubcapDB manifests for updates")
		return nil

	default:
		return fmt.Errorf("unknown hubcap command %q", sub)
	}
}

func joinArgs(parts []string) string {
	out := parts[0]
	for _, p := range parts[1:] {
		out += " " + p
	}
	return out
}
