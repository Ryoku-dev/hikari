package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"hikari/window/i18n"
)

// The daemon and the CLI speak English, so what the window shows of theirs is
// translated here, where it is drawn. These are the messages and values the
// daemon sends; %s, %d, %q and %w are the parts it fills in.

// T marks a key for the catalog's extractor. It is looked up when shown.
func T(s string) string { return s }

var words = []string{
	// states and phases
	T("checking"), T("downloading"), T("installing"), T("configuring"), T("extracting"), T("verifying"),
	T("repairing"), T("updating"), T("removing"), T("deploying"), T("restoring"), T("signing in"),
	T("setting up"), T("starting"), T("running"), T("canceled"), T("error"), T("done"),
	T("keyring"), T("file"), T("environment"),
	T("starting torrent"), T("torrent added to transmission"),

	// the link to the daemon
	T("hikarid is not answering: %w"),
	T("hikari: daemon is not answering at %s: %w"),
	T("the daemon connection closed"),

	// accounts
	T("store %s has no login"), T("demo mode has no real store login"), T("a %s login is already open"),
	T("%s returned no login URL"), T("automatic %s login: %s"),
	T("open the URL, log in to Amazon, and paste the code from the redirect URL's openid.oa2.authorization_code parameter"),
	T("open the URL, log in to Epic, copy the code it shows and pass it back as the login code"),
	T("open the URL, log in to GOG, then copy the code parameter from the final embed.gog.com/on_login_success URL"),
	T("demo mode: any code completes the login"),
	T("no Chromium-family browser found; install chromium or use manual login"),
	T("cannot create a private browser profile: %w"), T("cannot reserve a browser debugging port: %w"),
	T("cannot start %s: %w"), T("login window timed out"), T("login window closed before the store returned a code"),
	T("the browser did not open a debugging endpoint"), T("the browser exited before it could open the login page"),
	T("epic login failed: %s"), T("epic logout failed: %s"), T("GOG login failed: %s"), T("not logged in to GOG"),
	T("amazon login failed: %s"), T("no pending amazon login; call login begin first"),
	T("nile auth failed: %s"), T("nile auth returned no login URL"), T("nile logout failed: %s"),

	// library and games
	T("%s refresh failed: %s"), T("unknown store: %s"), T("store %s cannot install games"),
	T("an operation is already running for %s"), T("store %s cannot describe installs"),
	T("store %s cannot update games"), T("store %s cannot repair games"), T("store %s cannot sync saves yet"),
	T("%s is not installed"), T("no install is running for %s/%s"),
	T("the running operation on %s/%s cannot be canceled"), T("install canceled"), T("no game with id %q in store %q"),
	T("set the game's save path in its settings first"), T("the game's install directory is unknown"),
	T("GOG game %q is not installed through Hikari"),
	T("GOG game %q is not known to Hikari; only Hikari-installed games can be uninstalled"),
	T("GOG library fetch failed: %w"), T("GOG library came back empty; keeping the local cache"),
	T("nile library sync failed: %s"), T("legendary list failed: %w"), T("legendary info failed: %w"),
	T("legendary install failed (exit %d): %s"), T("legendary update failed (exit %d): %s"),
	T("legendary repair failed (exit %d): %s"), T("legendary uninstall failed: %s"), T("legendary sync-saves failed: %s"),
	T("gogdl info failed (exit %d): %s"), T("gogdl download failed (exit %d): %s"),
	T("gogdl update failed (exit %d): %s"), T("gogdl repair failed (exit %d): %s"),
	T("gogdl auth refresh failed; are you logged in? (%s)"), T("install path is required for GOG games"),
	T("nile install info failed: %s"), T("nile install failed (exit %d): %s"), T("nile update failed (exit %d): %s"),
	T("nile verify failed (exit %d): %s"), T("nile uninstall failed: %s"),
	T("could not find the install path for %s"), T("cannot remove install dir %s: %w"),
	T("a title is required"), T("the executable path must be absolute"), T("%s is not an executable file"),
	T("platform must be Linux or Windows"), T("the artwork path must be absolute: %s"),
	T("the artwork file does not exist: %s"), T("%s is already in the library"), T("no local game with id %q"),

	// launching
	T("demo games have no real launch command"), T("steam not found; install Steam to launch Steam games"),
	T("\"%s\" is relative, so the game needs an install folder to resolve it"),
	T("there is no executable at %s; pick it again or clear the field to use the game's own"),
	T("no executable to launch for %s"), T("%s is already running"), T("%s is not running"),
	T("%s did not stop within 5s; it may need SIGKILL"), T("unsupported wine type %q"),
	T("no engine for runner %q"), T("no launch runner for store %q"),
	T("proton selected but no proton binary set; set wine_version.bin or install umu-launcher"),
	T("proton selected but no proton binary set; set wine_version.bin"),
	T("wine type %q is not supported on Linux yet"), T("no wine configured: %s"),
	T("cannot prepare a prefix for wine type %q"), T("no wine prefix configured; set wine_prefix in the game settings"),
	T("cannot create wine prefix %s: %w"), T("prefix setup failed (%s): %s"),
	T("no wine prefix configured for this game"), T("no wine prefix at %s"), T("wine shutdown failed (%s): %s"),
	T("%s not found; install its package or set engines.%s in settings.toml"),
	T("The game stopped while %s was loading %s"),
	T("The game stopped and the last thing %s wrote was: %s"),

	// artwork and keys
	T("a title or url is required"), T("artwork not found"), T("not an http(s) artwork URL"),
	T("artwork fetch status %d"), T("artwork search: status %d"), T("steamgriddb rejected that key: %w"),
	T("the key is empty"), T("the desktop keyring is locked; unlock it and try again"),

	// download sources
	T("%s downloaded into your library"), T("source %s: %s"), T("no source %q"), T("source %q already added"),
	T("no game %q in any source"), T("no game %q in source %s"), T("no source game %q"),
	T("a download is already running for %s"), T("the source for option %q is no longer added"),
	T("the download option %q is no longer offered by %s"), T("game %q has no download options"),
	T("no download option named %q"), T("url must not be empty"), T("bad file url %q: %w"),
	T("file %q not found"), T("%q is not an http(s) url or local file"), T("fetching %s: %w"),
	T("fetching %s: status %d"), T("manifest is empty"), T("manifest: %w"), T("manifest contains no games"),
	T("download option %q has no uris"), T("no http or magnet uri in option %q"), T("extracting %s: %w"),
	T("downloading %s: %w"), T("downloading %s: status %d"),
	T("magnet downloads need aria2c (or transmission-remote) installed"), T("aria2c failed: %w"),
	T("aria2c finished but produced no files in %s"), T("magnet downloads need transmission-remote installed"),
	T("transmission finished but produced no files in %s"), T("no .exe found in %s"),
	T("7z not found; install 7zip so release archives can be extracted"), T("7z extraction failed: %s"),

	// Wine and OptiScaler
	T("wine releases: status %d"), T("%s is already installed in %s"), T("no downloadable release with tag %q"),
	T("wine download: status %d"), T("wine download interrupted: %w"), T("checksum mismatch for %s (got %s, want %s)"),
	T("%q is not a valid version name"), T("%q is not a Hikari-installed version"),
	T("no GPU detected"), T("no GPU detected (neither lspci nor sysfs reported one)"),
	T("no OptiScaler release to install (offline? pass a downloaded tag)"), T("network unavailable"),
	T("download failed"), T("install failed"), T("no OptiScaler install found for %s"),
	T("github releases: status %d"), T("asset download: status %d"), T("checksum mismatch for %s: got %s, want %s"),
	T("release %s has no .7z asset"), T("7z not found; install p7zip (or 7zip) so OptiScaler releases can be extracted"),
	T("%q is not an OptiScaler hook name"), T("cannot back up existing %s: %w"),
	T("no Hikari OptiScaler install found in %s"), T("a version tag is required"),
	T("release %s extracted without OptiScaler.dll; not an OptiScaler archive?"),
	T("%s already contains an extracted OptiScaler.dll"),

	// mods
	T("no mods job is running"), T("a mods job (%s) is already running"), T("the mods job was cancelled"),
	T("the job was cancelled"), T("nothing a redeploy would fix"), T("which mod?"), T("mod id missing"),
	T("an API key is needed to store one"), T("install needs an archive path, an nxm:// url or a Nexus mod id and file id"),
	T("the profile has no mod called %s"), T("Amethyst has no handler for '%s'"),
	T("not signed in to Nexus; run `hikari mods login`"),
	T("python3 was not found; install Python 3.12 or newer and run `hikari mods setup`"),
	T("python3 was not found; install Python 3.11 or newer first"),
	T("cannot write the mods backend into %s: %v"), T("cannot write the mods bridge into %s: %v"),
	T("installing the modding backend's Python packages failed: %s"),
	T("the modding backend stopped: %s"), T("the Amethyst backend produced no result: %s"),
	T("the Amethyst backend sent an unreadable game list"), T("the modding backend sent an unreadable configuration"),
	T("the modding backend sent an unreadable update list"), T("the modding backend sent an unreadable update result"),
	T("the Amethyst backend sent an unreadable install result"), T("the Amethyst backend sent an unreadable result"),
	T("the Amethyst backend sent an unreadable account"), T("the Amethyst backend sent an unreadable search page"),
	T("the Amethyst backend sent an unreadable file list"), T("the Amethyst backend sent an unreadable toggle answer"),
	T("the Amethyst backend sent an unreadable requirement list"), T("the Amethyst backend sent unreadable DLL overrides"),
	T("the Amethyst backend sent an unreadable health report"), T("the Amethyst backend sent unreadable loader logs"),
	T("the Amethyst backend sent an unreadable download answer"), T("the Amethyst backend sent an unreadable modlist"),
	T("the Amethyst backend sent an unreadable status"),

	// updates
	T("demo mode does not update"), T("an update is already running"),
	T("release check: status %d"), T("commit check: status %d"), T("commit check: %s has no commits"),

	// Ryoni / Ask and Wine prefix management
	T("Oni Helper is not installed"),
	T("Oni Helper did not answer"),
	T("Oni Helper could not be opened"),
	T("Oni Helper does not support Hikari yet. Update Ryoni, then restart Oni Helper"),
	T("This plan is no longer available. Ask again"),
	T("This plan was already applied"),
	T("This plan can no longer be applied. Ask again"),
	T("This plan expired after 15 minutes. Ask again"),
	T("There is nothing to put back"),
	T("Nothing changed, it was already undone"),
	T("This change cannot be undone automatically"),
	T("There is nothing to redo"),
	T("this is a native Linux game and has no Wine prefix"),
	T("Ryoni is already working on a request"),
	T("Ryoni engine (ryoku-ryoni-engine) is not installed"),
	T("could not read Ryoni models"),
	T("Ryoni could not finish this request"),
}

var verb = regexp.MustCompile(`%[sdqw]`)

type pattern struct {
	match *regexp.Regexp
	key   string
}

// patterns are the words with blanks, the one with the most fixed text first,
// so a loose one never takes a message a closer one fits.
var patterns = sync.OnceValue(func() []pattern {
	keys := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return !verb.MatchString(w) })
	fixed := func(w string) int { return len(verb.ReplaceAllString(w, "")) }
	slices.SortStableFunc(keys, func(a, b string) int { return fixed(b) - fixed(a) })
	out := make([]pattern, len(keys))
	for i, key := range keys {
		parts := verb.Split(key, -1)
		kinds := verb.FindAllString(key, -1)
		expr := "(?s)^" + regexp.QuoteMeta(parts[0])
		for j, kind := range kinds {
			switch kind {
			case "%d":
				expr += `(-?\d+)`
			case "%q":
				expr += `("(?:[^"\\]|\\.)*")`
			default:
				expr += "(.*?)"
			}
			expr += regexp.QuoteMeta(parts[j+1])
		}
		out[i] = pattern{regexp.MustCompile(expr + "$"), key}
	}
	return out
})

// say translates one message from the daemon. What it does not know comes back
// as written, as does everything in English.
func say(message string) string {
	if len(i18n.Table()) == 0 {
		return message
	}
	if slices.Contains(words, message) {
		return i18n.T(message)
	}
	for _, p := range patterns() {
		found := p.match.FindStringSubmatch(message)
		if found == nil {
			continue
		}
		n := 0
		return verb.ReplaceAllStringFunc(i18n.T(p.key), func(string) string {
			if n++; n >= len(found) {
				return ""
			}
			// a wrapped error is one of these messages too
			if _, err := strconv.Unquote(found[n]); err == nil || !strings.Contains(found[n], " ") {
				return found[n]
			}
			return say(found[n])
		})
	}
	return message
}
