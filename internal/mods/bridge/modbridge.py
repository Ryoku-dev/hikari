#!/usr/bin/env python3
"""Hikari's bridge to the vendored Amethyst backend.

One JSON event per line on fd 1, diagnostics on fd 2. The backend tree and the
native extension arrive in HIKARI_BACKEND_SRC and HIKARI_BACKEND_EXT; nothing
about this process is Amethyst's CLI contract.
"""

from __future__ import annotations

import contextlib
import importlib.util
import json
import os
import pathlib
import re
import sys
import threading
import time
import traceback
import urllib.parse

try:
    import fcntl
except ImportError:  # pragma: no cover - non-POSIX fallback
    fcntl = None

sys.dont_write_bytecode = True  # the Amethyst tree is never written to

SRC = os.environ.get("HIKARI_BACKEND_SRC", "")
EXT = os.environ.get("HIKARI_BACKEND_EXT", "")

REQUIRED_MODULES = (
    "msgpack", "py7zr", "lz4", "bsdiff4", "keyring", "requests", "zstandard",
    "xxhash", "yaml", "PIL",
)

LOGIN_TIMEOUT = 300

FLAGS = {"--game", "--profile", "--archive", "--url", "--name", "--action",
         "--query", "--sort", "--page", "--mod-id", "--file-id", "--root",
         "--after", "--until", "--path", "--staging", "--prefix", "--replace",
         "--clear-key"}

ARCHIVE_EXTS = (".zip", ".7z", ".rar", ".tar", ".tar.gz", ".tgz", ".tar.xz",
                ".tar.bz2", ".tar.zst", ".gz", ".xz", ".bz2", ".zst")


def _truthy(value) -> bool:
    if isinstance(value, bool):
        return value
    return str(value or "").strip().lower() in ("1", "true", "yes", "on")


class BridgeError(Exception):
    def __init__(self, kind: str, message: str) -> None:
        super().__init__(message)
        self.kind = kind


_out = None
_out_lock = threading.Lock()


def emit(event: dict) -> None:
    with _out_lock:
        try:
            _out.write(json.dumps(event, ensure_ascii=False) + "\n")
            _out.flush()
        except (BrokenPipeError, ValueError):
            os._exit(0)


def log(message) -> None:
    emit({"t": "log", "m": " ".join(str(message).split())})


def progress(current, total, message=None) -> None:
    emit({"t": "progress", "cur": int(current or 0),
          "total": int(total or 0), "m": str(message or "")})


def _one_line(exc: BaseException) -> str:
    text = " ".join(str(exc).split())
    return text or exc.__class__.__name__


def _parse(argv: list) -> tuple:
    if not argv:
        raise BridgeError("usage", "usage: modbridge.py <doctor|games|configure|"
                                   "deploy|restore|clear-deploy|install|nexus|search|files|"
                                   "account|installed|updates|update|health|lastlog>"
                                   " [--flag value]")
    command, rest = argv[0], argv[1:]
    opts: dict = {}
    index = 0
    while index < len(rest):
        flag = rest[index]
        if flag not in FLAGS:
            raise BridgeError("usage", f"unknown option {flag}")
        if index + 1 >= len(rest):
            raise BridgeError("usage", f"{flag} needs a value")
        opts[flag[2:]] = rest[index + 1]
        index += 2
    return command, opts


def _setup() -> None:
    if sys.version_info < (3, 12):
        raise BridgeError(
            "config",
            f"Python {sys.version_info.major}.{sys.version_info.minor} is too old; "
            "the modding backend requires Python 3.12 or newer")
    if not SRC or not os.path.isfile(os.path.join(SRC, "app_bootstrap.py")):
        raise BridgeError(
            "config",
            "the modding backend was not unpacked; run `hikari mods setup`")
    ext = EXT
    if not ext or not os.path.isfile(ext):
        root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
        for candidate in ("amethyst_filegraph.abi3.so", "amethyst_filegraph.so"):
            p = os.path.join(root, candidate)
            if os.path.isfile(p):
                ext = p
                break
    if ext and os.path.isfile(ext):
        os.environ["AMETHYST_FILEGRAPH_EXTENSION"] = ext
        ext_dir = os.path.dirname(ext)
        if ext_dir and ext_dir not in sys.path:
            sys.path.insert(0, ext_dir)
    if SRC not in sys.path:
        sys.path.insert(0, SRC)
    missing = [name for name in REQUIRED_MODULES
               if importlib.util.find_spec(name) is None]
    if missing:
        raise BridgeError(
            "unavailable",
            "the modding backend's Python packages are incomplete (" +
            ", ".join(missing) + "); run `hikari mods setup`")
    import app_bootstrap
    app_bootstrap.setup_environment(capture_diagnostics=False)


def _bootstrap() -> dict:
    _setup()
    from Utils.games.discovery import discover_games
    return discover_games()


def _steam_ids(game) -> set:
    ids = {str(getattr(game, "steam_id", "") or "")}
    ids.update(str(value) for value in getattr(game, "alt_steam_ids", []) or ())
    ids.discard("")
    return ids


def _find(games: dict, key: str):
    wanted = key.lower()
    by_game_id = None
    by_steam_id = None
    for name, game in games.items():
        if name.lower() == wanted:
            return game
        if by_game_id is None and getattr(game, "game_id", "").lower() == wanted:
            by_game_id = game
        if by_steam_id is None and wanted in _steam_ids(game):
            by_steam_id = game
    return by_game_id if by_game_id is not None else by_steam_id


def _require(games: dict, key: str):
    game = _find(games, key or "")
    if game is None:
        raise BridgeError("notfound", f"no handler for '{key}'; `hikari mods games` lists the keys")
    if not game.is_configured():
        raise BridgeError(
            "unconfigured",
            f"{game.name} has no game folder yet; set it in Mods before installing anything")
    return game


def _profile(game, requested: str) -> tuple:
    """The profile to act on, creating the standard layout on first use."""
    name = requested or game.get_last_deployed_profile() or "default"
    path = game.get_profile_root() / "profiles" / name
    if not path.is_dir() and not requested:
        from Utils.profiles.structure import create_profile_structure
        create_profile_structure(game)
        name = game.get_last_deployed_profile() or "default"
        path = game.get_profile_root() / "profiles" / name
    if not path.is_dir():
        raise BridgeError("notfound", f"{game.name} has no profile '{name}'")
    return name, path


def _domain(game) -> str:
    try:
        return str(getattr(game, "nexus_game_domain", "") or "")
    except Exception:
        return ""


@contextlib.contextmanager
def _nexus_oauth_lock(nexus_oauth):
    """Serialize OAuth token checks/refreshes across concurrent bridge processes."""
    lock_path = None
    token_path_fn = getattr(nexus_oauth, "_token_file_path", None)
    if callable(token_path_fn):
        try:
            lock_path = pathlib.Path(token_path_fn()).with_name("nexus_oauth.lock")
        except Exception:
            lock_path = None
    if lock_path is None:
        xdg = os.environ.get("XDG_CONFIG_HOME") or os.path.join(os.path.expanduser("~"), ".config")
        lock_path = pathlib.Path(xdg) / "AmethystModManager" / "nexus_oauth.lock"
    fh = None
    try:
        lock_path.parent.mkdir(parents=True, exist_ok=True)
        fd = os.open(str(lock_path), os.O_CREAT | os.O_RDWR, 0o600)
        fh = os.fdopen(fd, "r+", encoding="utf-8")
        if fcntl is not None:
            fcntl.flock(fh.fileno(), fcntl.LOCK_EX)
        yield
    finally:
        if fh is not None:
            try:
                if fcntl is not None:
                    fcntl.flock(fh.fileno(), fcntl.LOCK_UN)
            except OSError:
                pass
            try:
                fh.close()
            except OSError:
                pass


def _reload_oauth_tokens(nexus_oauth):
    if hasattr(nexus_oauth, "_token_cache_loaded"):
        nexus_oauth._token_cache_loaded = False
    if hasattr(nexus_oauth, "_token_cache"):
        nexus_oauth._token_cache = None
    loader = getattr(nexus_oauth, "_load_oauth_tokens_uncached", None)
    if callable(loader):
        return loader()
    return nexus_oauth.load_oauth_tokens()


def _nexus_api():
    """Return (api, mode): Amethyst's own OAuth session if it has one, else the stored key."""
    _setup()
    from Nexus import nexus_oauth
    from Nexus.nexus_api import NexusAPI, load_api_key

    with _nexus_oauth_lock(nexus_oauth):
        try:
            tokens = _reload_oauth_tokens(nexus_oauth)
        except Exception as exc:
            log(f"ignoring unreadable Nexus login: {_one_line(exc)}")
            tokens = None
        if tokens is not None:
            try:
                return NexusAPI.from_oauth(tokens), "oauth"
            except nexus_oauth.OAuthRefreshError as exc:
                if getattr(exc, "token_revoked", False):
                    log("the Nexus login expired; sign in again")
                    try:
                        nexus_oauth.clear_oauth_tokens()
                    except Exception:
                        pass
                else:
                    log(f"could not refresh the Nexus login: {_one_line(exc)}")

    key = load_api_key()
    if not key:
        raise BridgeError("config",
                          "not signed in to Nexus; run `hikari mods login`")
    return NexusAPI(key), "key"


def _nexus_game(games: dict, key: str):
    game = _require(games, key)
    domain = _domain(game)
    if not domain:
        raise BridgeError("unsupported",
                          f"{game.name} has no Nexus game domain")
    return game, domain


def _iso(stamp, text) -> str:
    """Nexus hands either an ISO string or a unix stamp; clients get one shape."""
    text = str(text or "")
    if text:
        return text
    try:
        return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(int(stamp or 0))) if stamp else ""
    except (TypeError, ValueError, OSError):
        return ""


def _entry(info) -> dict:
    return {
        "mod_id": int(getattr(info, "mod_id", 0) or 0),
        "name": info.name or "",
        "summary": info.summary or "",
        "author": info.author or getattr(info, "uploaded_by", "") or "",
        "version": info.version or "",
        "downloads": int(info.downloads_total or 0),
        "endorsements": int(info.endorsement_count or 0),
        "adult": bool(info.contains_adult_content),
        "updated": _iso(getattr(info, "updated_timestamp", 0), getattr(info, "updated_at", "")),
        "created": _iso(getattr(info, "created_timestamp", 0), getattr(info, "created_at", "")),
        "category": getattr(info, "category_name", "") or "",
        "picture_url": info.picture_url or "",
    }


SORTS = {"downloads": "downloads", "endorsements": "endorsements",
         "created": "createdAt", "updated": "updatedAt"}


def _describe(game) -> dict:
    root = game.get_profile_root() / "profiles"
    try:
        path = str(game.get_game_path() or "")
    except Exception:
        path = ""
    return {
        "id": getattr(game, "game_id", "") or game.name,
        "name": game.name,
        "steam_app_id": str(getattr(game, "steam_id", "") or ""),
        "configured": bool(game.is_configured()),
        "path": path,
        "profiles": sorted(entry.name for entry in root.iterdir()
                           if entry.is_dir()) if root.is_dir() else [],
        "deployed_profile": game.get_last_deployed_profile() or "",
        "deploy_active": bool(game.get_deploy_active()),
        "nexus_domain": _domain(game),
    }


def _is_native_load_error(exc: BaseException) -> bool:
    name = exc.__class__.__name__
    text = str(exc).lower()
    if "filegraphunavailable" in name.lower():
        return True
    if isinstance(exc, (ImportError, OSError)):
        for needle in ("amethyst_filegraph", "filegraph", ".so", "undefined symbol", "abi"):
            if needle in text:
                return True
    return False


def cmd_doctor(_opts: dict) -> dict:
    report = {"python": "%d.%d.%d" % sys.version_info[:3], "src": SRC,
              "games": 0, "available": False, "reason": "", "kind": ""}
    if sys.version_info < (3, 12):
        report["kind"] = "config"
        report["reason"] = (
            f"Python {sys.version_info.major}.{sys.version_info.minor} is too old; "
            "the modding backend requires Python 3.12 or newer")
        return report
    missing = [name for name in REQUIRED_MODULES
               if importlib.util.find_spec(name) is None]
    if missing:
        report["missing_modules"] = missing
        report["kind"] = "unavailable"
        report["reason"] = (
            "the modding backend's Python packages are incomplete (" +
            ", ".join(missing) + "); run `hikari mods setup`")
        return report
    try:
        report["games"] = len(_bootstrap())
        report["available"] = True
    except BridgeError as exc:
        report["kind"] = exc.kind
        report["reason"] = str(exc)
    except ModuleNotFoundError as exc:
        if _is_native_load_error(exc):
            report["kind"] = "config"
            report["native_error"] = _one_line(exc)
        else:
            report["kind"] = "unavailable"
            if getattr(exc, "name", None):
                report["missing_modules"] = [exc.name]
        report["reason"] = _one_line(exc)
    except Exception as exc:
        if _is_native_load_error(exc):
            report["kind"] = "config"
            report["native_error"] = _one_line(exc)
        else:
            report["kind"] = "failure"
        report["reason"] = _one_line(exc)
    return report


def cmd_games(_opts: dict) -> dict:
    games = _bootstrap()
    return {"games": [_describe(game) for _, game in sorted(games.items())]}


def cmd_deploy(opts: dict) -> dict:
    game = _require(_bootstrap(), opts.get("game", ""))
    name, _ = _profile(game, opts.get("profile", ""))
    from Utils.deployment.pipeline import run_deploy_pipeline
    if not run_deploy_pipeline(game, name, log_fn=log, progress_fn=progress):
        raise BridgeError("failure",
                          f"deploying {game.name} / {name} failed; see the log")
    return {"game": game.name, "profile": name, "deployed": True}


def cmd_restore(opts: dict) -> dict:
    game = _require(_bootstrap(), opts.get("game", ""))
    from Utils.deployment import restore_root_folder_for_game
    from Utils.deployment.pipeline import (
        finalize_filegraph_recovery, prepare_restore_profile,
    )
    recovery = prepare_restore_profile(game, log_fn=log)
    if hasattr(game, "restore"):
        game.restore(log_fn=log)
    root_folder = game.get_effective_root_folder_path()
    game_root = game.get_game_path()
    if root_folder.is_dir() and game_root:
        restore_root_folder_for_game(game, root_folder_dir=root_folder,
                                     game_root=game_root, log_fn=log)
    finalize_filegraph_recovery(game, recovery, log_fn=log)
    game.clear_deploy_active()
    return {"game": game.name, "deployed": False}


def cmd_clear_deploy(opts: dict) -> dict:
    """Clear stale deploy_active / deploy_state.json after game uninstall without touching game files."""
    games = _bootstrap()
    key = opts.get("game", "")
    game = _find(games, key or "")
    if game is None:
        raise BridgeError("notfound", f"no handler for '{key}'; `hikari mods games` lists the keys")
    if hasattr(game, "clear_deploy_active"):
        try:
            game.clear_deploy_active()
        except Exception as exc:
            log(f"could not clear deploy_active for {game.name}: {_one_line(exc)}")
    state_file = getattr(game, "_deploy_state_file", None)
    if state_file is not None:
        try:
            pathlib.Path(state_file).unlink(missing_ok=True)
        except OSError as exc:
            log(f"could not remove deploy_state.json for {game.name}: {_one_line(exc)}")
    try:
        from Utils.filegraph.service import FileGraphService
        root = game.get_profile_root()
        profiles_dir = pathlib.Path(root) / "profiles"
        if profiles_dir.is_dir():
            for pdir in profiles_dir.iterdir():
                if not pdir.is_dir():
                    continue
                try:
                    library = FileGraphService.open_library(game, pdir, log_fn=log)
                    fg_profile = library.open_profile(pdir)
                    names = sorted({e.mod_name for e in fg_profile.deployed_entries()})
                    if names:
                        fg_profile.forget_deployed_mods(names)
                except Exception:
                    continue
    except Exception:
        pass
    return {"game": game.name, "deploy_active": False}


def _downloads_dir() -> pathlib.Path:
    target = os.environ.get("HIKARI_MODS_DOWNLOADS", "")
    if not target:
        target = os.path.join(
            os.environ.get("XDG_CACHE_HOME") or
            os.path.join(os.path.expanduser("~"), ".cache"),
            "hikari", "mods", "downloads")
    return pathlib.Path(target)


def _remove_downloaded_archive(archive_path: str) -> None:
    if not archive_path:
        return
    try:
        p = pathlib.Path(archive_path).resolve()
        if p.is_relative_to(_downloads_dir().resolve()):
            p.unlink(missing_ok=True)
    except (OSError, ValueError):
        pass


def _download(url: str) -> str:
    from Nexus.nxm_handler import parse_nxm_url
    link, _collection = parse_nxm_url(url)
    if link is None:
        raise BridgeError("unsupported",
                          "only mod downloads are supported; install "
                          "collections from Amethyst itself")
    from Nexus.nexus_download import NexusDownloader
    api, _mode = _nexus_api()
    target = _downloads_dir()
    os.makedirs(target, exist_ok=True)
    downloader = NexusDownloader(api, target)
    result = downloader.download_from_nxm(
        link, progress_cb=lambda done, total: progress(done, total))
    if not result.success or not result.file_path:
        raise BridgeError("failure", result.error or "the Nexus download failed")
    return str(result.file_path)


BROWSE_COUNT = 20


def cmd_search(opts: dict) -> dict:
    api, _ = _nexus_api()
    game, domain = _nexus_game(_bootstrap(), opts.get("game", ""))
    page = max(0, int(opts.get("page", "0") or 0))
    sort = SORTS.get(opts.get("sort", ""), "downloads")
    query = (opts.get("query", "") or "").strip()
    if query.isdigit():
        entries = api.search_mod_by_id(domain, int(query))
    elif query:
        entries = api.search_mods(domain, query, count=BROWSE_COUNT,
                                  offset=page * BROWSE_COUNT, sort_key=sort)
    else:
        entries = api.get_top_mods(domain, count=BROWSE_COUNT,
                                   offset=page * BROWSE_COUNT, sort_key=sort)
    results = [_entry(entry) for entry in entries]
    log(f"{len(results)} mod(s) for {game.name}")
    return {"game": game.name, "domain": domain, "page": page,
            "more": len(results) == BROWSE_COUNT, "results": results}


def cmd_files(opts: dict) -> dict:
    api, _ = _nexus_api()
    game, domain = _nexus_game(_bootstrap(), opts.get("game", ""))
    try:
        mod_id = int(opts.get("mod-id", "0") or 0)
    except ValueError:
        raise BridgeError("usage", "files needs a numeric --mod-id")
    if mod_id <= 0:
        raise BridgeError("usage", "files needs --mod-id")
    info = api.get_mod(domain, mod_id)
    files = api.get_mod_files(domain, mod_id).files
    # Nexus lists files oldest first; anyone installing wants the newest build on top.
    files = sorted(files, key=lambda f: (int(f.uploaded_timestamp or 0), int(f.file_id or 0)),
                   reverse=True)
    return {"mod": _entry(info), "files": [{
        "file_id": int(file.file_id),
        "name": file.name or "",
        "version": file.version or file.mod_version or "",
        "category": file.category_name or "",
        "size": _size(file.size_kb or 0),
        "uploaded": _iso(file.uploaded_timestamp, ""),
        "primary": bool(file.is_primary),
    } for file in files]}


def _size(kb: int) -> str:
    if kb >= 1024 * 1024:
        return f"{kb / (1024.0 * 1024.0):.1f} GB"
    if kb >= 1024:
        return f"{kb / 1024.0:.1f} MB"
    return f"{kb} KB"


def cmd_downloads(opts: dict) -> dict:
    """Is one of the mod's files already sitting in the browser's folder?

    A free account installs by downloading the archive by hand; this tells the
    UI when that download has landed so it can install it."""
    api, _ = _nexus_api()
    game, domain = _nexus_game(_bootstrap(), opts.get("game", ""))
    mod_id = int(opts.get("mod-id", "0") or 0)
    file_id = int(opts.get("file-id", "0") or 0)
    if mod_id <= 0:
        raise BridgeError("usage", "downloads needs --mod-id")
    from Nexus.manual_download_watch import find_existing_archive
    files = api.get_mod_files(domain, mod_id).files
    if file_id > 0:
        wanted = [f for f in files if int(f.file_id or 0) == file_id]
        files = wanted or files
    hit = find_existing_archive(mod_id, files)
    return {"found": str(hit[0]) if hit else ""}


def cmd_account(_opts: dict) -> dict:
    try:
        api, mode = _nexus_api()
    except BridgeError as exc:
        if exc.kind == "config":
            return {"stored": False}
        raise
    try:
        user = api.validate()
    except Exception as exc:
        raise BridgeError("config", f"Nexus rejected the stored credentials: {_one_line(exc)}")
    return {"stored": True, "mode": mode, "user": getattr(user, "name", "") or "",
            "premium": bool(getattr(user, "is_premium", False))}


def cmd_login(_opts: dict) -> dict:
    """Amethyst's own browser login: PKCE, loopback callback, its token store."""
    _setup()
    from Nexus import nexus_oauth
    from Nexus.nexus_api import NexusAPI

    done = threading.Event()
    box = {}

    def on_url(url):
        emit({"t": "url", "u": url})

    def on_token(tokens):
        box["tokens"] = tokens
        done.set()

    def on_error(message):
        box["error"] = message
        done.set()

    client = nexus_oauth.NexusOAuthClient(
        on_token, on_error, lambda m: log(m), on_authorization_url=on_url)
    log("waiting for you to authorise Hikari on the Nexus page")
    client.start()
    if not done.wait(LOGIN_TIMEOUT):
        client.cancel()
        raise BridgeError("auth", "Nexus did not answer in five minutes; start the login again")
    if "error" in box:
        raise BridgeError("auth", str(box["error"]))
    tokens = box.get("tokens") or nexus_oauth.load_oauth_tokens()
    if tokens is None:
        raise BridgeError("auth", "the login finished without tokens")
    try:
        user = NexusAPI.from_oauth(tokens).validate(bypass_cache=True)
    except Exception as exc:
        raise BridgeError("auth", f"signed in, but Nexus refused the new session: {_one_line(exc)}")
    return {"stored": True, "mode": "oauth", "user": getattr(user, "name", "") or "",
            "premium": bool(getattr(user, "is_premium", False))}


def cmd_logout(opts: dict) -> dict:
    _setup()
    from Nexus import nexus_oauth
    from Nexus.nexus_api import clear_api_key
    had_oauth = False
    try:
        had_oauth = nexus_oauth.load_oauth_tokens() is not None
    except Exception:
        had_oauth = False
    nexus_oauth.clear_oauth_tokens()
    clear_key = _truthy(opts.get("clear-key")) or _truthy(opts.get("clear_key")) or not had_oauth
    if clear_key:
        clear_api_key()
    return {"stored": False, "cleared_key": bool(clear_key)}


def _modlist(profile_dir):
    from Utils.mods.modlist import read_modlist, write_modlist
    path = profile_dir / "modlist.txt"
    return path, read_modlist(path), write_modlist


def _entry_named(entries, name: str):
    for entry in entries:
        if entry.name == name:
            return entry
    return None


def cmd_toggle(opts: dict) -> dict:
    """Flip one modlist row on or off; deploying is what applies it."""
    game = _require(_bootstrap(), opts.get("game", ""))
    _name, profile_dir = _profile(game, opts.get("profile", ""))
    wanted = opts.get("name", "") or ""
    from Utils.mods.modlist import modlist_lock, read_modlist, write_modlist
    path = profile_dir / "modlist.txt"
    with modlist_lock(path):
        entries = read_modlist(path)
        entry = _entry_named(entries, wanted)
        if entry is None or entry.is_separator:
            raise BridgeError("notfound", f"the profile has no mod called '{wanted}'")
        if entry.locked:
            raise BridgeError("unsupported",
                              f"'{wanted}' is locked by its own manager and cannot be toggled")
        entry.enabled = not entry.enabled
        write_modlist(path, entries)
        enabled = bool(entry.enabled)
    state = "enabled" if enabled else "disabled"
    log(f"{wanted} is {state}; deploy the profile to apply it")
    return {"name": wanted, "enabled": enabled}


def cmd_remove(opts: dict) -> dict:
    """Delete a mod for real: deployed files, plugins, staging folder, catalog."""
    game = _require(_bootstrap(), opts.get("game", ""))
    _name, profile_dir = _profile(game, opts.get("profile", ""))
    wanted = opts.get("name", "") or ""
    game.set_active_profile_dir(profile_dir)
    game.load_paths()
    from Utils.mods.modlist import modlist_lock, read_modlist, write_modlist
    path = profile_dir / "modlist.txt"
    entries = read_modlist(path)
    entry = _entry_named(entries, wanted)
    if entry is None:
        raise BridgeError("notfound", f"the profile has no mod called '{wanted}'")
    if entry.is_separator:
        raise BridgeError("unsupported",
                          "'%s' is a separator, not a mod" % wanted)
    from Utils.mods.remove import remove_mods
    log(f"removing {wanted}")
    remove_mods(game, profile_dir, [wanted], log_fn=log)
    with modlist_lock(path):
        latest = read_modlist(path)
        write_modlist(path, [e for e in latest if e.name != wanted])
    deploy_active = bool(game.get_deploy_active())
    deployed_profile = ""
    try:
        deployed_profile = game.get_last_deployed_profile() or ""
    except Exception:
        deployed_profile = ""
    deployed = False
    if deploy_active and (not deployed_profile or deployed_profile == _name):
        from Utils.deployment.pipeline import run_deploy_pipeline
        deployed = bool(run_deploy_pipeline(game, _name, log_fn=log,
                                            progress_fn=progress))
    if deployed:
        log(f"{wanted} is gone and {_name} has been redeployed")
    else:
        log(f"{wanted} is gone; deploy the profile to update the game")
    return {"removed": wanted, "deployed": deployed}


def cmd_overrides(opts: dict) -> dict:
    """Wine DLL overrides this game's mods need, straight from its handler.

    MelonLoader, script extenders and anything else shipping a proxy DLL in the
    game folder only loads under Wine when its name is forced to native."""
    games = _bootstrap()
    key = opts.get("game", "")
    game = _require(games, key)
    table = getattr(game, "wine_dll_overrides", None) or {}
    try:
        table = dict(table)
    except Exception:
        table = {}
    return {"overrides": {str(k): str(v) for k, v in table.items()}}


_LOADER_SUFFIXES = {".dll", ".asi", ".exe", ".so", ".dylib", ".esp", ".esm",
                    ".esl", ".bsa", ".ba2", ".pak", ".vpk", ".jar", ".lua"}


def _deployed_anywhere(root, data_root, rel):
    """Whether a staged file reached the game folder, wherever its handler puts it."""
    for base in (data_root, root):
        try:
            if (base / rel).is_file():
                return True
        except OSError:
            continue
    return False


def _loader_files(mod_dir, staging):
    """A mod's loaders: the files that decide whether it loads at all."""
    out = []
    for path in mod_dir.rglob("*"):
        if not path.is_file() or len(path.relative_to(mod_dir).parts) > 8:
            continue
        if {suffix.lower() for suffix in path.suffixes} & _LOADER_SUFFIXES:
            out.append(path.relative_to(mod_dir).as_posix())
    return out


_LOG_SKIP = {"content", "archive", "deriveddatacache", "packs", "steamapps",
             "node_modules", ".git", "__pycache__", "shadercache"}
_LOG_TAIL_BYTES = 1 << 18

# Display names for the loaders that are common enough to recognise; anything
# else is named after the folder that holds its log.
_LOG_LOADERS = (("archivexl", "ArchiveXL"), ("cyber_engine_tweaks", "CET"),
                ("redscript", "redscript"), ("red4ext", "RED4ext"),
                ("skse", "SKSE"), ("f4se", "F4SE"), ("nvse", "NVSE"),
                ("scriptextender", "the script extender"))


def _loader_name(path: pathlib.Path, root: pathlib.Path) -> str:
    """Which loader wrote a log, judging by the folder it sits in."""
    text = path.as_posix().lower()
    for needle, name in _LOG_LOADERS:
        if needle in text:
            return name
    try:
        return path.parent.relative_to(root).as_posix()
    except Exception:
        return path.parent.name


def _tail(path: pathlib.Path, count: int) -> list:
    """The last lines of a log, without reading a whole gigabyte of it."""
    try:
        with path.open("rb") as handle:
            handle.seek(0, os.SEEK_END)
            size = handle.tell()
            handle.seek(max(0, size - _LOG_TAIL_BYTES))
            raw = handle.read()
    except OSError:
        return []
    lines = raw.decode("utf-8", "replace").splitlines()
    if size > _LOG_TAIL_BYTES and lines:
        lines = lines[1:]
    return [line.rstrip() for line in lines[-count:]]


def _walk_logs(root, after=0.0, until=0.0):
    """Logs under a game folder, newest first, without crawling the whole game."""
    found, seen = [], 0
    for here, dirs, names in os.walk(root):
        seen += 1
        if seen > 60000:
            break
        dirs[:] = [d for d in dirs if d.lower() not in _LOG_SKIP]
        if len(pathlib.Path(here).relative_to(root).parts) >= 5:
            dirs[:] = []
        for name in names:
            if not name.endswith(".log"):
                continue
            path = pathlib.Path(here) / name
            try:
                stamp = path.stat().st_mtime
            except OSError:
                continue
            if stamp >= after and (until <= 0 or stamp <= until):
                found.append((stamp, path))
    found.sort(key=lambda item: item[0], reverse=True)
    return found


def _newest_log(root):
    """The newest log under a folder, so "did it even run" has an answer."""
    if not root.is_dir():
        return "", 0.0
    found = _walk_logs(root)
    if not found:
        return "", 0.0
    return found[0][1].as_posix(), found[0][0]


def cmd_lastlog(opts: dict) -> dict:
    """Every log one launch wrote, newest first, so a game that dies has a last word."""
    root = pathlib.Path(opts.get("root", "")).expanduser()
    if not root.is_dir():
        raise BridgeError("notfound", f"there is no folder at {root}")
    found = _walk_logs(root, float(opts.get("after") or 0),
                       float(opts.get("until") or 0))
    return {"logs": [{"path": path.as_posix(), "loader": _loader_name(path, root),
                      "when": stamp, "lines": _tail(path, 40)}
                     for stamp, path in found[:8]]}


def cmd_configure(opts: dict) -> dict:
    """Point a game at its folder and staging root, and lay out its profile."""
    games = _bootstrap()
    game = _find(games, opts.get("game", ""))
    if game is None:
        raise BridgeError("notfound", f"no handler for '{opts.get('game', '')}'")
    path = pathlib.Path(os.path.expanduser(opts.get("path", "")))
    if not opts.get("path") or not path.is_dir():
        raise BridgeError("usage", f"{path or 'that'} is not a folder; pass --path <game folder>")
    staging = opts.get("staging") or ""
    if not staging:
        base = os.environ.get("MOD_MANAGER_PROFILES_DIR") or str(pathlib.Path.home() / "Games" / "Amethyst")
        staging = str(pathlib.Path(base) / game.name)
    paths_file = game._paths_file
    data = {}
    if paths_file.is_file():
        try:
            data = json.loads(paths_file.read_text(encoding="utf-8"))
        except Exception:
            data = {}
    data.update({
        "game_path": str(path),
        "staging_path": str(pathlib.Path(os.path.expanduser(staging))),
        "deploy_mode": data.get("deploy_mode") or "hardlink",
    })
    for key, value in (("prefix_path_cleared", False), ("save_path_override", ""),
                       ("shortcut_appid", "")):
        data.setdefault(key, value)
    if opts.get("prefix"):
        data["prefix_path"] = str(pathlib.Path(os.path.expanduser(opts["prefix"])))
        data["prefix_path_cleared"] = False
    data.setdefault("prefix_path", "")
    paths_file.parent.mkdir(parents=True, exist_ok=True)
    paths_file.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    game.load_paths()
    if not game.is_configured():
        from Utils.profiles.structure import create_profile_structure
        create_profile_structure(game)
    name, profile_dir = _profile(game, "")
    return {
        "game": game.name, "profile": name,
        "game_path": str(game.get_game_path() or ""),
        "staging": str(game.get_effective_mod_staging_path()),
        "profile_dir": str(profile_dir),
        "configured": bool(game.is_configured()),
        "problems": game.validate_install(),
    }


def cmd_health(opts: dict) -> dict:
    """What silently stops mods from loading, and whether a redeploy heals it."""
    game = _require(_bootstrap(), opts.get("game", ""))
    _name, profile_dir = _profile(game, opts.get("profile", ""))
    game.set_active_profile_dir(profile_dir)
    game.load_paths()
    staging = pathlib.Path(game.get_effective_mod_staging_path())
    root = pathlib.Path(game.get_game_path() or "")
    data_root = pathlib.Path(game.get_mod_data_path() or root)
    path, entries, _write = _modlist(profile_dir)
    findings = []
    enabled = [e for e in entries if e.enabled and not e.is_separator]
    deploy_active = bool(game.get_deploy_active())
    if not deploy_active:
        findings.append({
            "id": "not-deployed", "severity": "info", "mod": "", "file": "",
            "fixable": True,
            "detail": "the game folder holds none of this profile yet; Deploy "
                      "writes the enabled mods into it",
        })
    try:
        if root.is_dir() and staging.is_dir() and \
                root.stat().st_dev != staging.stat().st_dev:
            findings.append({
                "id": "staging-other-filesystem", "severity": "warning",
                "mod": "", "file": str(staging), "fixable": False,
                "detail": "the staging folder and the game folder are on "
                          "different filesystems, so every deploy copies files "
                          "instead of linking them; move staging beside the game",
            })
    except OSError:
        pass

    for entry in entries:
        if entry.is_separator:
            continue
        if not (staging / entry.name).is_dir():
            findings.append({
                "id": "mod-folder-missing", "severity": "error",
                "mod": entry.name, "file": "", "fixable": False,
                "detail": "the modlist row has no folder in the staging root, "
                          "so nothing can be deployed for it",
            })

    deployed = 0
    for entry in enabled:
        mod_dir = staging / entry.name
        if not mod_dir.is_dir():
            continue
        for rel in _loader_files(mod_dir, staging):
            if not deploy_active:
                break
            deployed += 1
            if not _deployed_anywhere(root, data_root, rel):
                findings.append({
                    "id": "loader-not-deployed", "severity": "error",
                    "mod": entry.name, "file": rel, "fixable": True,
                    "detail": "part of this mod is missing from the game folder, "
                              "so the game runs as if it were not installed",
                })

    # Did the game get as far as writing anything? A game folder that has never
    # produced a log cannot say whether its mods load, whatever engine it runs.
    log_path, log_when = _newest_log(root)
    findings.append({
        "id": "loader-log" if log_path else "loader-never-ran",
        "severity": "info" if log_path else "warning", "mod": "",
        "file": log_path, "fixable": False,
        "detail": ("newest log the game wrote: " + _iso(log_when, "")) if log_path else
                  "this game has written no log at all, so nothing here can tell "
                  "whether its mods load — launch it once",
    })

    overrides = getattr(game, "wine_dll_overrides", None) or {}
    if overrides:
        try:
            from Utils.wine.dll_config import read_prefix_wine_dll_overrides
            prefix = pathlib.Path(game.get_prefix_path()) if game.get_prefix_path() else None
            present = {k.lower() for k in read_prefix_wine_dll_overrides(prefix)}
        except Exception as err:  # a missing prefix is not a mod problem
            log(f"wine prefix not readable: {err}")
            present = set()
        missing = [dll for dll in overrides if dll.lower() not in present]
        if missing:
            findings.append({
                "id": "overrides-missing", "severity": "warning", "mod": "",
                "file": "", "fixable": True,
                "detail": "the Wine prefix has no override for "
                          + ", ".join(sorted(missing))
                          + "; Hikari still sets them at launch",
            })

    if deploy_active and deployed == 0 and enabled:
        findings.append({
            "id": "nothing-deployed", "severity": "error", "mod": "",
            "file": "", "fixable": True,
            "detail": "not one loader file from this profile is in the game "
                      "folder, so the profile was never really deployed",
        })

    if opts.get("network"):
        try:
            api, _mode = _nexus_api()
            from Nexus.nexus_requirements import check_missing_requirements
            _key, domain = _nexus_game(_bootstrap(), opts.get("game", ""))
            for item in check_missing_requirements(api, staging, domain, progress_cb=log):
                findings.append({
                    "id": "requirement-missing", "severity": "warning",
                    "mod": item.mod_name, "file": "", "fixable": False,
                    "detail": "needs " + ", ".join(
                        f"{r.mod_name} [mod {r.mod_id}]" for r in item.missing),
                })
        except Exception as err:
            findings.append({
                "id": "requirements-unknown", "severity": "info", "mod": "",
                "file": "", "fixable": False,
                "detail": f"could not ask Nexus about requirements: {err}",
            })

    return {"findings": findings}


def cmd_missing(opts: dict) -> dict:
    """Nexus-listed requirements that the installed mods do not satisfy."""
    game = _require(_bootstrap(), opts.get("game", ""))
    _name, profile_dir = _profile(game, opts.get("profile", ""))
    game.set_active_profile_dir(profile_dir)
    game.load_paths()
    api, _mode = _nexus_api()
    _key, domain = _nexus_game(_bootstrap(), opts.get("game", ""))
    from Nexus.nexus_requirements import check_missing_requirements
    staging = game.get_effective_mod_staging_path()
    found = check_missing_requirements(api, staging, domain, progress_cb=log)
    return {"missing": [{
        "mod": item.mod_name,
        "mod_id": int(item.mod_id or 0),
        "needs": [{
            "mod_id": int(req.mod_id or 0),
            "name": req.mod_name or "",
            "external": bool(req.is_external),
            "notes": req.notes or "",
        } for req in item.missing],
    } for item in found]}


def cmd_updates(opts: dict) -> dict:
    """Installed Nexus mods with a newer file published since they were added."""
    game = _require(_bootstrap(), opts.get("game", ""))
    _name, profile_dir = _profile(game, opts.get("profile", ""))
    game.set_active_profile_dir(profile_dir)
    game.load_paths()
    api, _mode = _nexus_api()
    _key, domain = _nexus_game(_bootstrap(), opts.get("game", ""))
    from Utils.mods.modlist import read_modlist
    from Nexus.nexus_update_checker import check_for_updates
    staging = pathlib.Path(game.get_effective_mod_staging_path())
    enabled = {entry.name for entry in read_modlist(profile_dir / "modlist.txt")
               if entry.enabled and not entry.is_separator}
    if not enabled:
        return {"game": game.name, "updates": []}
    found, _missing = check_for_updates(
        api, staging, game_domain=domain, progress_cb=log, save_results=False,
        enabled_only=enabled)
    updates = []
    for item in found:
        updates.append({
            "mod": item.mod_name,
            "mod_id": int(item.mod_id or 0),
            "installed_version": item.installed_version or "",
            "latest_version": item.latest_version or "",
            "file_id": int(item.latest_file_id or 0),
            "file_name": item.latest_file_name or "",
            "url": item.nexus_url or "",
        })
    return {"game": game.name, "updates": updates}


def _remove_modlist_entries(path, names: set) -> None:
    from Utils.mods.modlist import modlist_lock, read_modlist, write_modlist
    with modlist_lock(path):
        entries = read_modlist(path)
        kept = [e for e in entries if e.name not in names]
        if len(kept) != len(entries):
            write_modlist(path, kept)


def _cleanup_staged_mod(game, profile_dir, staging, path, stage_name: str) -> None:
    import shutil
    _remove_modlist_entries(path, {stage_name})
    staged_dir = staging / stage_name
    if staged_dir.is_symlink():
        try:
            staged_dir.unlink()
        except OSError:
            pass
    elif staged_dir.is_dir():
        shutil.rmtree(staged_dir, ignore_errors=True)
    try:
        from Utils.filegraph.service import FileGraphService
        library = FileGraphService.open_library(game, profile_dir, log_fn=log)
        library.remove_mod(stage_name)
    except Exception:
        pass


def _swap_staged_mod(game, profile_dir, staging, path, stage_name: str,
                     target_name: str, slot: int, was_enabled: bool,
                     deploy_active: bool) -> None:
    """Atomically swap a newly staged mod folder over an existing one with rollback."""
    import shutil
    import uuid

    staged_dir = staging / stage_name
    target_dir = staging / target_name
    if not staged_dir.is_dir():
        _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
        raise BridgeError("failure", f"the new files of {target_name} did not install")

    from Utils.mods.modlist import modlist_lock, read_modlist
    with modlist_lock(path):
        current_entries = read_modlist(path)
        current_entry = _entry_named(current_entries, target_name)
        if current_entry is not None and not current_entry.is_separator:
            was_enabled = bool(current_entry.enabled)
            filtered = [e for e in current_entries if e.name != stage_name]
            slot = filtered.index(current_entry)

    library = None
    fg_profile = None
    try:
        from Utils.filegraph.service import FileGraphService
        library = FileGraphService.open_library(game, profile_dir, log_fn=log)
        fg_profile = library.open_profile(profile_dir)
    except Exception as exc:
        log(f"filegraph unavailable during swap: {exc}")

    if stage_name != target_name:
        if deploy_active and fg_profile is not None:
            try:
                from Utils.mods.remove import undeploy_catalog_mods
                undeploy_catalog_mods(game, fg_profile, staging, [target_name], log_fn=log)
            except Exception as exc:
                log(f"undeploy during swap failed: {exc}")

        try:
            from Utils.mods.remove import _remove_plugins_for_mods
            _remove_plugins_for_mods(game, profile_dir, staging, [target_name], log,
                                     preserve_remaining=True)
        except Exception as exc:
            log(f"plugin cleanup during swap failed: {exc}")

        backup_dir = staging / f".hikari-backup-{uuid.uuid4().hex[:12]}"
        was_symlink = target_dir.is_symlink()
        moved_backup = False
        try:
            if target_dir.exists() or target_dir.is_symlink():
                os.rename(target_dir, backup_dir)
                moved_backup = True
            os.rename(staged_dir, target_dir)
        except BaseException:
            if moved_backup and not target_dir.exists() and not target_dir.is_symlink():
                try:
                    os.rename(backup_dir, target_dir)
                    from Utils.mods.install import _add_plugins
                    _add_plugins(game, profile_dir, target_dir, log)
                except Exception as restore_exc:
                    log(f"could not restore backup of {target_name}: {restore_exc}")
            _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
            raise

        if moved_backup:
            if was_symlink:
                try:
                    backup_dir.unlink()
                    from Utils.mods.links import remove_link_state
                    remove_link_state(profile_dir, target_name)
                except OSError as exc:
                    log(f"could not remove old staging link for '{target_name}': {exc}")
            elif backup_dir.is_dir():
                shutil.rmtree(backup_dir, ignore_errors=True)

        if library is not None:
            try:
                if fg_profile is not None:
                    fg_profile.forget_deployed_mods([target_name, stage_name])
                library.remove_mod(target_name)
                library.remove_mod(stage_name)
                library.update_mod_from_disk(profile_dir, target_name)
            except Exception as exc:
                log(f"catalog update during swap failed ({exc}) - explicit Refresh will repair it.")

    drop = (stage_name,) if stage_name != target_name else ()
    _restore_modlist_slot(path, target_name, slot, was_enabled, drop=drop, exact=True)


def _install_with_fomod(archive: str, game, profile_dir, *, preferred_name: str,
                        fomod_for: str = "", on_exists=None, stage_override: str = ""):
    """Install via prepare_archive + finish_install when available.

    Returns (installed_name, target_name, fomod_defaults_used, saved_fomod_selections).
    """
    import Utils.mods.install as install_mod

    has_two_phase = (callable(getattr(install_mod, "prepare_archive", None)) and
                     callable(getattr(install_mod, "finish_install", None)))
    if not has_two_phase:
        use_name = stage_override or preferred_name
        mod = install_mod.install_archive(archive, game, profile_dir, log_fn=log,
                                          progress_fn=progress,
                                          preferred_name=use_name)
        return mod, (preferred_name or mod or ""), False, None

    prepared = install_mod.prepare_archive(
        archive, game, profile_dir, log_fn=log, progress_fn=progress,
        preferred_name=preferred_name)
    if prepared is None:
        return None, preferred_name, False, None

    resolved_target = getattr(prepared, "mod_name", "") or preferred_name
    fomod_selections = None
    fomod_defaults = False
    is_fomod = False
    try:
        is_fomod = bool(prepared.is_fomod())
    except Exception:
        is_fomod = False
    if is_fomod:
        if fomod_for and callable(getattr(install_mod, "_read_saved_fomod_selections", None)):
            try:
                fomod_selections = install_mod._read_saved_fomod_selections(
                    game, fomod_for, log, profile_dir=profile_dir)
            except Exception as exc:
                log(f"could not read saved FOMOD selections for {fomod_for}: {_one_line(exc)}")
                fomod_selections = None
        if fomod_selections is None:
            fomod_defaults = True

    if stage_override:
        prepared.mod_name = stage_override

    try:
        mod = install_mod.finish_install(
            prepared, fomod_selections, log_fn=log, progress_fn=progress,
            on_exists=on_exists, interactive=False)
    except BaseException:
        if callable(getattr(prepared, "cleanup", None)):
            try:
                prepared.cleanup()
            except Exception:
                pass
        raise
    return mod, resolved_target, fomod_defaults, (fomod_selections if is_fomod else None)


def _persist_fomod_for_target(game, profile_dir, stage_name: str, target_name: str,
                              selections) -> None:
    if selections is None or stage_name == target_name:
        return
    try:
        import Utils.mods.install as install_mod
        persist = getattr(install_mod, "_persist_fomod_selection", None)
        if callable(persist):
            persist(game, target_name, selections, profile_dir=profile_dir, log_fn=log)
    except Exception as exc:
        log(f"could not persist FOMOD selections for {target_name}: {_one_line(exc)}")
    for sub, suffix in (("fomod", ".json"), ("fomod", ".xml")):
        try:
            (pathlib.Path(profile_dir) / sub / f"{stage_name}{suffix}").unlink(missing_ok=True)
        except OSError:
            pass


def cmd_update(opts: dict) -> dict:
    """Install the newer file Nexus published for one installed mod."""
    import uuid

    game = _require(_bootstrap(), opts.get("game", ""))
    profile, profile_dir = _profile(game, opts.get("profile", ""))
    wanted = opts.get("name", "") or ""
    if not wanted:
        raise BridgeError("usage", "update needs --name <mod>")
    game.set_active_profile_dir(profile_dir)
    game.load_paths()
    path, entries, _write_modlist = _modlist(profile_dir)
    entry = _entry_named(entries, wanted)
    if entry is None:
        raise BridgeError("notfound", f"the profile has no mod called '{wanted}'")
    if entry.is_separator:
        raise BridgeError("usage", f"'{wanted}' is a separator, not a mod")
    api, _mode = _nexus_api()
    _key, domain = _nexus_game(_bootstrap(), opts.get("game", ""))
    from Nexus.nexus_update_checker import check_for_updates
    staging = pathlib.Path(game.get_effective_mod_staging_path())
    found, _missing = check_for_updates(
        api, staging, game_domain=domain, progress_cb=log, save_results=False,
        enabled_only={wanted})
    if not found or int(found[0].latest_file_id or 0) <= 0:
        raise BridgeError("notfound", f"{wanted} is already the newest file")
    info = found[0]
    slot = entries.index(entry)
    was_enabled = bool(entry.enabled)
    deploy_active = bool(game.get_deploy_active())
    archive = _download_file(domain, int(info.mod_id), int(info.latest_file_id))
    log(f"{wanted}: {info.installed_version or '?'} -> {info.latest_version or '?'}")

    # Install into a temporary staging folder first so a failed download,
    # extraction, or installer never destroys the installed mod.
    stage_name = f".hikari-update-{uuid.uuid4().hex[:12]}"
    try:
        staged_mod, _target, fomod_defaults, saved_fomod = _install_with_fomod(
            archive, game, profile_dir, preferred_name=stage_name, fomod_for=wanted)
    except BaseException:
        _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
        raise
    if not staged_mod:
        _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
        raise BridgeError("failure", f"the new files of {wanted} did not install")

    if staged_mod != wanted:
        try:
            _swap_staged_mod(game, profile_dir, staging, path, staged_mod,
                             wanted, slot, was_enabled, deploy_active)
        except BaseException:
            if staged_mod != stage_name:
                _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
            raise
        if staged_mod != stage_name:
            _remove_modlist_entries(path, {stage_name})
        _persist_fomod_for_target(game, profile_dir, staged_mod, wanted, saved_fomod)
    else:
        _restore_modlist_slot(path, wanted, slot, was_enabled, exact=True)

    deployed = False
    if deploy_active:
        from Utils.deployment.pipeline import run_deploy_pipeline
        deployed = bool(run_deploy_pipeline(game, profile, log_fn=log,
                                            progress_fn=progress))
    _remove_downloaded_archive(archive)
    result = {"game": game.name, "profile": profile, "mod": wanted,
              "from": info.installed_version or "", "to": info.latest_version or "",
              "deployed": deployed}
    if fomod_defaults:
        result["fomod_defaults"] = True
    return result


def _restore_modlist_slot(path, name, slot, enabled, *, drop=(), exact=False):
    """Put an updated mod back where it was in the load order, still disabled if it was."""
    from Utils.mods.modlist import modlist_lock, read_modlist, write_modlist
    drop_set = set(drop)
    with modlist_lock(path):
        entries = read_modlist(path)
        row = next((e for e in entries if e.name == name), None)
        if row is None and drop_set:
            row = next((e for e in entries if e.name in drop_set), None)
            if row is not None:
                row.name = name
        if row is None:
            return
        row.enabled = enabled
        rest = [e for e in entries if e.name != name and e.name not in drop_set]
        if exact:
            index = max(0, min(slot, len(rest)))
        else:
            rows = [e for e in rest if not e.is_separator]
            if slot < len(rows):
                index = rest.index(rows[slot])
            else:
                index = len(rest)
        rest.insert(index, row)
        write_modlist(path, rest)


def cmd_installed(opts: dict) -> dict:
    game = _require(_bootstrap(), opts.get("game", ""))
    name, profile_dir = _profile(game, opts.get("profile", ""))
    from Utils.mods.modlist import read_modlist
    entries = read_modlist(profile_dir / "modlist.txt")
    return {"game": game.name, "profile": name, "mods": [
        {"name": entry.name, "enabled": bool(entry.enabled)}
        for entry in entries if not entry.is_separator]}


def _file_page(domain: str, mod_id: int, file_id: int) -> str:
    """The page whose buttons mint a download key; free accounts need it."""
    return (f"https://www.nexusmods.com/{domain}/mods/{mod_id}"
            f"?tab=files&file_id={file_id}")


def _sanitize_preferred_name(raw: str) -> str:
    """Validate and normalize a user-supplied mod folder name against path traversal."""
    if not raw:
        return ""
    if "\x00" in raw or "/" in raw or "\\" in raw:
        raise BridgeError("usage", f"invalid mod name '{raw}': path separators are not allowed")
    stripped = raw.strip()
    if stripped in ("", ".", ".."):
        raise BridgeError("usage", f"invalid mod name '{raw}'")
    try:
        from Utils.mods.names import sanitize_mod_folder_name
        clean = sanitize_mod_folder_name(stripped)
    except Exception:
        clean = re.sub(r'[<>:"/\\|?*]', "", stripped)
        clean = "".join(ch for ch in clean if ord(ch) >= 32).rstrip(". ")
    if not clean or clean in (".", "..") or "/" in clean or "\\" in clean or "\x00" in clean:
        raise BridgeError("usage", f"invalid mod name '{raw}'")
    return clean


def _ensure_within_staging(staging: pathlib.Path, name: str) -> pathlib.Path:
    if not name or name in (".", "..") or "/" in name or "\\" in name or "\x00" in name:
        raise BridgeError("usage", f"invalid mod name '{name}'")
    root = staging.resolve()
    target = (staging / name).resolve()
    if not target.is_relative_to(root) or target == root:
        raise BridgeError("usage", f"mod name '{name}' escapes the staging folder")
    return staging / name


def _content_disposition_filename(headers) -> str:
    value = headers.get("Content-Disposition") or headers.get("content-disposition") or ""
    if not value:
        return ""
    match = re.search(r"filename\*=(?:UTF-8''|utf-8'')?([^;\s]+)", value)
    if match:
        return urllib.parse.unquote(match.group(1).strip('"\''))
    match = re.search(r'filename="?([^";]+)"?', value)
    if match:
        return match.group(1).strip()
    return ""


def _has_archive_ext(name: str) -> bool:
    lower = name.lower()
    return any(lower.endswith(ext) for ext in ARCHIVE_EXTS)


def _download_file(domain: str, mod_id: int, file_id: int) -> str:
    """Fetch one browsed file; Nexus hands direct links to premium accounts."""
    import requests
    api, _ = _nexus_api()
    info = api.get_file_info(domain, mod_id, file_id)
    try:
        links = api.get_download_links(domain, mod_id, file_id)
    except Exception as exc:
        text = _one_line(exc)
        if "403" in text or "premium" in text.lower():
            raise BridgeError(
                "unsupported",
                "Nexus hands direct download links to premium accounts only; "
                "press Mod manager download on "
                f"{_file_page(domain, mod_id, file_id)} and Hikari takes the "
                "link from there")
        raise
    if not links:
        raise BridgeError("failure", "Nexus returned no download mirror")
    verify = True
    try:
        from Utils.ca_bundle import resolve_ca_bundle
        verify = resolve_ca_bundle() or True
    except Exception:
        verify = True
    target = _downloads_dir()
    os.makedirs(target, exist_ok=True)
    raw_name = os.path.basename((getattr(info, "file_name", "") or "").replace("\\", "/")).strip()
    safe_name = raw_name if (raw_name and _has_archive_ext(raw_name)) else ""
    last_exc = None
    for idx, link in enumerate(links):
        uri = getattr(link, "URI", "") or ""
        if not uri:
            continue
        part = ""
        try:
            with requests.get(uri, stream=True, timeout=60, verify=verify) as resp:
                resp.raise_for_status()
                chosen_name = safe_name
                if not chosen_name:
                    cd_name = os.path.basename(_content_disposition_filename(resp.headers).replace("\\", "/")).strip()
                    if cd_name and _has_archive_ext(cd_name):
                        chosen_name = cd_name
                if not chosen_name:
                    # Avoid deriving a mod name from an extensionless CDN UUID path.
                    chosen_name = f"nexus-{mod_id}-{file_id}.zip"
                path = os.path.join(str(target), chosen_name.replace("/", "_"))
                part = path + ".part"
                total = int(resp.headers.get("Content-Length") or 0)
                done = 0
                with open(part, "wb") as fh:
                    for chunk in resp.iter_content(chunk_size=1 << 20):
                        if not chunk:
                            continue
                        fh.write(chunk)
                        done += len(chunk)
                        if total > 0:
                            progress(done, total)
            os.replace(part, path)
            return path
        except Exception as exc:
            last_exc = exc
            if part:
                try:
                    os.unlink(part)
                except OSError:
                    pass
            if idx + 1 < len(links):
                log(f"mirror {idx + 1} failed ({_one_line(exc)}); trying next mirror")
    raise BridgeError("failure",
                      f"all Nexus download mirrors failed: {_one_line(last_exc) if last_exc else 'no usable link'}")


def cmd_install(opts: dict) -> dict:
    import uuid

    clean_name = _sanitize_preferred_name(opts.get("name", ""))
    replace = _truthy(opts.get("replace"))
    game = _require(_bootstrap(), opts.get("game", ""))
    name, profile_dir = _profile(game, opts.get("profile", ""))
    game.set_active_profile_dir(profile_dir)
    game.load_paths()
    staging = pathlib.Path(game.get_effective_mod_staging_path())
    if clean_name:
        target_dir = _ensure_within_staging(staging, clean_name)
        if not replace and (target_dir.exists() or target_dir.is_symlink()):
            raise BridgeError(
                "conflict",
                f"a mod named '{clean_name}' is already installed; choose a different --name or replace it")

    archive = opts.get("archive", "")
    downloaded = False
    if opts.get("url"):
        archive = _download(opts["url"])
        downloaded = True
        log(f"Downloaded {os.path.basename(archive)}")
    elif opts.get("mod-id"):
        domain = _domain(game)
        if not domain:
            raise BridgeError("unsupported", f"{game.name} has no Nexus game domain")
        mod_id = int(opts.get("mod-id", "0") or 0)
        file_id = int(opts.get("file-id", "0") or 0)
        if mod_id <= 0 or file_id <= 0:
            raise BridgeError("usage", "install needs --mod-id and --file-id")
        archive = _download_file(domain, mod_id, file_id)
        downloaded = True
        log(f"Downloaded {os.path.basename(archive)}")
    if not archive or not os.path.isfile(archive):
        raise BridgeError("usage", "install needs an existing archive path or "
                                   "an nxm:// url")

    fomod_defaults = False
    if replace:
        path, entries, _write = _modlist(profile_dir)
        stage_name = f".hikari-install-{uuid.uuid4().hex[:12]}"
        try:
            staged_mod, resolved_target, fomod_defaults, saved_fomod = _install_with_fomod(
                archive, game, profile_dir, preferred_name=clean_name,
                stage_override=stage_name)
        except BaseException:
            _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
            raise
        if not staged_mod:
            _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
            raise BridgeError("failure",
                              f"the backend could not install "
                              f"{os.path.basename(archive)}")
        final_name = clean_name or _sanitize_preferred_name(resolved_target)
        if not final_name:
            _cleanup_staged_mod(game, profile_dir, staging, path, staged_mod)
            raise BridgeError("failure", f"could not determine a mod name for {os.path.basename(archive)}")
        _ensure_within_staging(staging, final_name)
        existing_entry = _entry_named(entries, final_name)
        slot = entries.index(existing_entry) if existing_entry is not None else len(entries)
        was_enabled = bool(existing_entry.enabled) if existing_entry is not None else True
        deploy_active = bool(game.get_deploy_active())
        if staged_mod != final_name:
            try:
                _swap_staged_mod(game, profile_dir, staging, path, staged_mod,
                                 final_name, slot, was_enabled, deploy_active)
            except BaseException:
                if staged_mod != stage_name:
                    _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
                raise
            if staged_mod != stage_name:
                _remove_modlist_entries(path, {stage_name})
            _persist_fomod_for_target(game, profile_dir, staged_mod, final_name, saved_fomod)
        mod = final_name
    else:
        def refuse_exists(mod_name, _conflict, _prepared):
            raise BridgeError(
                "conflict",
                f"a mod named '{mod_name}' is already installed; choose a different --name or replace it")

        import Utils.mods.install as install_mod
        has_two_phase = (callable(getattr(install_mod, "prepare_archive", None)) and
                         callable(getattr(install_mod, "finish_install", None)))
        if has_two_phase:
            mod, resolved_target, fomod_defaults, _saved = _install_with_fomod(
                archive, game, profile_dir, preferred_name=clean_name,
                on_exists=refuse_exists)
        else:
            # Fallback for callers/mocks exposing only install_archive: stage into
            # a unique folder so an existing mod is never silently wiped by rmtree.
            path, _entries, _write = _modlist(profile_dir)
            stage_name = f".hikari-install-{uuid.uuid4().hex[:12]}"
            try:
                staged_mod = install_mod.install_archive(
                    archive, game, profile_dir, log_fn=log,
                    progress_fn=progress, preferred_name=stage_name)
            except BaseException:
                _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
                raise
            if not staged_mod:
                _cleanup_staged_mod(game, profile_dir, staging, path, stage_name)
                raise BridgeError("failure",
                                  f"the backend could not install "
                                  f"{os.path.basename(archive)}")
            final_name = clean_name or _sanitize_preferred_name(pathlib.Path(archive).stem)
            final_dir = _ensure_within_staging(staging, final_name)
            if final_dir.exists() or final_dir.is_symlink():
                _cleanup_staged_mod(game, profile_dir, staging, path, staged_mod)
                raise BridgeError(
                    "conflict",
                    f"a mod named '{final_name}' is already installed; choose a different --name or replace it")
            staged_dir = staging / staged_mod
            if staged_dir.is_dir():
                os.rename(staged_dir, final_dir)
            from Utils.mods.modlist import modlist_lock, read_modlist, write_modlist
            with modlist_lock(path):
                cur = read_modlist(path)
                for row in cur:
                    if row.name == staged_mod:
                        row.name = final_name
                write_modlist(path, cur)
            mod = final_name

        if not mod:
            raise BridgeError("failure",
                              f"the backend could not install "
                              f"{os.path.basename(archive)}")

    if downloaded:
        _remove_downloaded_archive(archive)
    result = {"game": game.name, "profile": name, "mod": mod, "archive": archive}
    if fomod_defaults:
        result["fomod_defaults"] = True
    return result


def cmd_nexus(opts: dict) -> dict:
    _setup()
    from Nexus.nexus_api import clear_api_key, load_api_key, save_api_key
    action = opts.get("action", "status")
    if action == "set":
        # The key arrives in the environment so it never shows up in ps.
        key = os.environ.get("HIKARI_NEXUS_KEY", "").strip()
        if not key:
            raise BridgeError("usage", "nexus set needs an API key")
        save_api_key(key)
        log("Nexus API key stored.")
    elif action == "clear":
        clear_api_key()
        log("Nexus API key removed.")
    elif action != "status":
        raise BridgeError("usage", f"unknown nexus action '{action}'")
    return {"action": action, "stored": bool(load_api_key())}


COMMANDS = {
    "doctor": cmd_doctor,
    "configure": cmd_configure,
    "games": cmd_games,
    "deploy": cmd_deploy,
    "restore": cmd_restore,
    "clear-deploy": cmd_clear_deploy,
    "install": cmd_install,
    "nexus": cmd_nexus,
    "search": cmd_search,
    "files": cmd_files,
    "downloads": cmd_downloads,
    "account": cmd_account,
    "login": cmd_login,
    "logout": cmd_logout,
    "installed": cmd_installed,
    "updates": cmd_updates,
    "update": cmd_update,
    "toggle": cmd_toggle,
    "remove": cmd_remove,
    "missing": cmd_missing,
    "health": cmd_health,
    "lastlog": cmd_lastlog,
    "overrides": cmd_overrides,
}


def main(argv: list) -> int:
    global _out
    # Amethyst prints to stdout; the protocol keeps a private handle on fd 1 and
    # every other writer ends up on stderr.
    _out = os.fdopen(os.dup(1), "w", encoding="utf-8", buffering=1)
    os.dup2(2, 1)
    try:
        command, opts = _parse(argv)
        handler = COMMANDS.get(command)
        if handler is None:
            raise BridgeError("usage", f"unknown command {command}")
        data = handler(opts)
    except BridgeError as exc:
        emit({"t": "error", "m": str(exc), "kind": exc.kind})
        return 2 if exc.kind == "usage" else 1
    except BaseException as exc:
        traceback.print_exc()
        emit({"t": "error", "m": _one_line(exc), "kind": "failure"})
        return 1
    emit({"t": "result", "data": data})
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
