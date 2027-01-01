package slsteam

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"hikari/internal/atomicfile"
)

// Steam 1797911173 ditched the single appcache/appinfo.vdf for 256 sharded
// files under appcache/appinfo/. slsteam-moon only splices the legacy v41 file,
// so for community apps Steam doesn't know yet we translate the validated
// picsbuffer cache pair into a v42 shard entry.
//
// strict reader/writer for that format: anything malformed rejects the update
// without touching the existing shard.

const (
	appInfoShardMagic  = 0x0756442A // v42
	appInfoShardCount  = 256
	appInfoShardHeader = 44
	appInfoSummaryMin  = 50 + 12 + 1 + 1 // fixed summary fields + release states + country NUL
)

var (
	// ErrAppInfoCacheMissing: slsteam-moon hasn't written the picsbuffer cache
	// pair yet.
	ErrAppInfoCacheMissing = errors.New("appinfo cache pair missing")
	// ErrAppInfoCacheInvalid: pair exists but doesn't validate. writes are
	// transactional, so this can be a mid-rename transient — safe to retry.
	ErrAppInfoCacheInvalid = errors.New("appinfo cache pair invalid")
)

// AppInfoProvisionResult is what happened while preparing sharded appinfo for
// one app.
type AppInfoProvisionResult struct {
	Layout       string `json:"layout"` // "sharded" or "legacy"
	ShardPath    string `json:"shard_path,omitempty"`
	ChangeNumber uint32 `json:"change_number,omitempty"`
	Changed      bool   `json:"changed"`
}

type appInfoShardRecord struct {
	AppID      uint32
	SummaryRaw []byte
	PayloadRaw []byte
}

type appInfoShard struct {
	Universe   uint32
	ShardIndex uint32
	ShardCount uint32
	Keys       []string
	Records    []appInfoShardRecord
}

type appInfoCache struct {
	AppID        uint32
	ChangeNumber uint32
	Wire         []byte
	SHA          [20]byte
}

type appInfoEntry struct {
	Key      string
	Value    string
	Object   bool
	Children []appInfoEntry
}

type appInfoKVType byte

const (
	appInfoKVChild      appInfoKVType = 0
	appInfoKVString     appInfoKVType = 1
	appInfoKVInt32      appInfoKVType = 2
	appInfoKVFloat32    appInfoKVType = 3
	appInfoKVPointer    appInfoKVType = 4
	appInfoKVWideString appInfoKVType = 5
	appInfoKVColor      appInfoKVType = 6
	appInfoKVUint64     appInfoKVType = 7
	appInfoKVEnd        appInfoKVType = 8
	appInfoKVInt64      appInfoKVType = 10
	appInfoKVEndAlt     appInfoKVType = 11
)

// AppInfoShardIndex computes the v42 bucket with the same MurmurHash3
// finalizer Steam uses for the appinfo_XX.vdf filename.
func AppInfoShardIndex(appID uint32) uint32 {
	h := appID
	h ^= h >> 16
	h *= 0x85EBCA6B
	h ^= h >> 13
	h *= 0xC2B2AE35
	h ^= h >> 16
	return h & 0xFF
}

// AppInfoUsesShards reports whether the active Steam uses the v42
// appcache/appinfo/ shards instead of legacy v41 appinfo.vdf.
func AppInfoUsesShards() (bool, error) {
	root, err := SteamRoot()
	if err != nil {
		return false, err
	}
	return appInfoUsesShardsAt(root), nil
}

func appInfoUsesShardsAt(steamRoot string) bool {
	appcache := filepath.Join(steamRoot, "appcache")
	if st, err := os.Stat(filepath.Join(appcache, "appinfo")); err == nil && st.IsDir() {
		return true
	}
	if _, err := os.Stat(filepath.Join(appcache, "appinfo.vdf")); err != nil && os.IsNotExist(err) {
		return true
	}
	return false
}

func appInfoShardPath(steamRoot string, shardIndex uint32) string {
	return filepath.Join(steamRoot, "appcache", "appinfo", fmt.Sprintf("appinfo_%02x.vdf", shardIndex))
}

// HasShardedAppInfo reports whether the app has an entry in its shard. it
// validates first so a corrupt shard is surfaced, not overwritten.
func HasShardedAppInfo(appID string) (bool, error) {
	app, err := parseAppID(appID)
	if err != nil {
		return false, err
	}
	root, err := SteamRoot()
	if err != nil {
		return false, err
	}
	if !appInfoUsesShardsAt(root) {
		return false, nil
	}
	path := appInfoShardPath(root, AppInfoShardIndex(app))
	shard, err := loadAppInfoShard(path, AppInfoShardIndex(app))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	for _, rec := range shard.Records {
		if rec.AppID == app {
			return true, nil
		}
	}
	return false, nil
}

// readAppInfoCache loads/validates slsteam-moon's picsbuffer_<app>.bin/.yaml
// pair: metadata, wire size, SHA-1, PICS grammar, app ID.
func readAppInfoCache(appID string) (appInfoCache, error) {
	var out appInfoCache
	app, err := parseAppID(appID)
	if err != nil {
		return out, err
	}
	cfgDir, err := ConfigDir()
	if err != nil {
		return out, err
	}
	cacheDir := filepath.Join(cfgDir, "cache")
	metaPath := filepath.Join(cacheDir, fmt.Sprintf("picsbuffer_%d.yaml", app))
	wirePath := filepath.Join(cacheDir, fmt.Sprintf("picsbuffer_%d.bin", app))

	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		if os.IsNotExist(err) {
			return out, fmt.Errorf("%w: %s", ErrAppInfoCacheMissing, metaPath)
		}
		return out, fmt.Errorf("%w: read metadata: %v", ErrAppInfoCacheInvalid, err)
	}
	meta, err := parseAppInfoCacheMetadata(string(metaBytes))
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrAppInfoCacheInvalid, err)
	}
	if meta.appID != app {
		return out, fmt.Errorf("%w: metadata appid %d does not match %d", ErrAppInfoCacheInvalid, meta.appID, app)
	}
	if meta.synthetic {
		return out, fmt.Errorf("%w: synthetic appinfo is not real Steam metadata", ErrAppInfoCacheInvalid)
	}
	if meta.wireSize == 0 || meta.wireSize > 16<<20 {
		return out, fmt.Errorf("%w: wire_size %d is outside the accepted range", ErrAppInfoCacheInvalid, meta.wireSize)
	}
	shaBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(meta.shaB64))
	if err != nil || len(shaBytes) != sha1.Size {
		return out, fmt.Errorf("%w: sha_b64 is not a base64 SHA-1", ErrAppInfoCacheInvalid)
	}

	wire, err := os.ReadFile(wirePath)
	if err != nil {
		if os.IsNotExist(err) {
			return out, fmt.Errorf("%w: %s", ErrAppInfoCacheMissing, wirePath)
		}
		return out, fmt.Errorf("%w: read wire buffer: %v", ErrAppInfoCacheInvalid, err)
	}
	if uint64(len(wire)) != meta.wireSize {
		return out, fmt.Errorf("%w: wire size %d does not match metadata %d", ErrAppInfoCacheInvalid, len(wire), meta.wireSize)
	}
	digest := sha1.Sum(wire)
	if !bytes.Equal(digest[:], shaBytes) {
		return out, fmt.Errorf("%w: wire SHA-1 does not match metadata", ErrAppInfoCacheInvalid)
	}
	entries, err := parseAppInfoWire(wire)
	if err != nil {
		return out, fmt.Errorf("%w: parse appinfo wire: %v", ErrAppInfoCacheInvalid, err)
	}
	if err := validateAppInfoAppID(entries, app); err != nil {
		return out, fmt.Errorf("%w: %v", ErrAppInfoCacheInvalid, err)
	}

	out.AppID = app
	out.ChangeNumber = meta.changeNumber
	out.Wire = wire
	copy(out.SHA[:], shaBytes)
	return out, nil
}

type appInfoCacheMetadata struct {
	appID        uint32
	changeNumber uint32
	wireSize     uint64
	shaB64       string
	normalized   *bool
	synthetic    bool
}

func parseAppInfoCacheMetadata(text string) (appInfoCacheMetadata, error) {
	var out appInfoCacheMetadata
	seen := map[string]bool{}
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return out, fmt.Errorf("malformed metadata line %q", line)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') ||
			(value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1 : len(value)-1]
		}
		if seen[key] {
			return out, fmt.Errorf("duplicate metadata field %q", key)
		}
		seen[key] = true
		switch key {
		case "appid":
			n, err := strconv.ParseUint(value, 10, 32)
			if err != nil || n == 0 {
				return out, fmt.Errorf("invalid appid %q", value)
			}
			out.appID = uint32(n)
		case "change_number":
			n, err := strconv.ParseUint(value, 10, 32)
			if err != nil {
				return out, fmt.Errorf("invalid change_number %q", value)
			}
			out.changeNumber = uint32(n)
		case "wire_size":
			n, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return out, fmt.Errorf("invalid wire_size %q", value)
			}
			out.wireSize = n
		case "sha_b64":
			out.shaB64 = value
		case "normalized":
			b, err := strconv.ParseBool(value)
			if err != nil {
				return out, fmt.Errorf("invalid normalized flag %q", value)
			}
			out.normalized = &b
		case "synthetic":
			b, err := strconv.ParseBool(value)
			if err != nil {
				return out, fmt.Errorf("invalid synthetic flag %q", value)
			}
			out.synthetic = b
		default:
			// forward-compatible: ignore unknown metadata keys
		}
	}
	if !seen["appid"] || !seen["change_number"] || !seen["wire_size"] || !seen["sha_b64"] {
		return out, fmt.Errorf("metadata is missing required fields")
	}
	return out, nil
}

// ProvisionAppInfoFromCache splices the validated cache pair into the app's v42
// shard when Steam uses shards. atomic replace; an up-to-date entry is left
// alone.
func ProvisionAppInfoFromCache(appID string) (AppInfoProvisionResult, error) {
	var result AppInfoProvisionResult
	app, err := parseAppID(appID)
	if err != nil {
		return result, err
	}
	root, err := SteamRoot()
	if err != nil {
		return result, err
	}
	if !appInfoUsesShardsAt(root) {
		result.Layout = "legacy"
		return result, nil
	}
	result.Layout = "sharded"

	cache, err := readAppInfoCache(appID)
	if err != nil {
		return result, err
	}
	result.ChangeNumber = cache.ChangeNumber
	entries, err := parseAppInfoWire(cache.Wire)
	if err != nil {
		return result, fmt.Errorf("%w: parse appinfo wire: %v", ErrAppInfoCacheInvalid, err)
	}

	shardIndex := AppInfoShardIndex(app)
	shardPath := appInfoShardPath(root, shardIndex)
	result.ShardPath = shardPath
	shard, err := loadAppInfoShard(shardPath, shardIndex)
	if err != nil {
		if !os.IsNotExist(err) {
			return result, err
		}
		shard = &appInfoShard{
			Universe:   1,
			ShardIndex: shardIndex,
			ShardCount: appInfoShardCount,
		}
	}

	changed, err := shard.upsertApp(app, cache.ChangeNumber, cache.SHA, uint32(time.Now().Unix()), entries)
	if err != nil {
		return result, err
	}
	if changed {
		data, err := shard.marshal()
		if err != nil {
			return result, err
		}
		if err := atomicfile.Write(shardPath, data); err != nil {
			return result, fmt.Errorf("write appinfo shard %s: %w", shardPath, err)
		}
	}
	result.Changed = changed
	return result, nil
}

func parseAppID(appID string) (uint32, error) {
	if !isDigits(appID) {
		return 0, fmt.Errorf("invalid Steam app id %q", appID)
	}
	n, err := strconv.ParseUint(appID, 10, 32)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("invalid Steam app id %q", appID)
	}
	return uint32(n), nil
}

func validateAppInfoAppID(entries []appInfoEntry, want uint32) error {
	if len(entries) != 1 || entries[0].Key != "appinfo" || !entries[0].Object {
		return fmt.Errorf("wire buffer must be a single appinfo object")
	}
	app := entries[0].Children
	raw, ok := lookupAppInfoValue(app, "appid")
	if !ok {
		return fmt.Errorf("wire buffer has no appid")
	}
	n, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	if err != nil || uint32(n) != want {
		return fmt.Errorf("wire appid %q does not match %d", raw, want)
	}
	return nil
}

type appInfoTextLexer struct {
	data []byte
	pos  int
}

type appInfoTextToken int

const (
	appInfoTokEnd appInfoTextToken = iota
	appInfoTokString
	appInfoTokOpen
	appInfoTokClose
)

func (l *appInfoTextLexer) next() (appInfoTextToken, string, error) {
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			l.pos++
			continue
		}
		if c == '/' && l.pos+1 < len(l.data) && l.data[l.pos+1] == '/' {
			for l.pos < len(l.data) && l.data[l.pos] != '\n' {
				l.pos++
			}
			continue
		}
		break
	}
	if l.pos >= len(l.data) {
		return appInfoTokEnd, "", nil
	}
	switch l.data[l.pos] {
	case '{':
		l.pos++
		return appInfoTokOpen, "", nil
	case '}':
		l.pos++
		return appInfoTokClose, "", nil
	case '"':
		l.pos++
		var b strings.Builder
		for l.pos < len(l.data) {
			c := l.data[l.pos]
			l.pos++
			if c == '"' {
				return appInfoTokString, b.String(), nil
			}
			if c == '\\' && l.pos < len(l.data) {
				e := l.data[l.pos]
				l.pos++
				switch e {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				case 'r':
					b.WriteByte('\r')
				case '"':
					b.WriteByte('"')
				case '\\':
					b.WriteByte('\\')
				default:
					b.WriteByte(e)
				}
				continue
			}
			b.WriteByte(c)
		}
		return appInfoTokEnd, "", fmt.Errorf("unterminated quoted string")
	}
	start := l.pos
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '{' || c == '}' || c == '"' {
			break
		}
		l.pos++
	}
	if l.pos == start {
		return appInfoTokEnd, "", fmt.Errorf("unexpected byte %q in appinfo text", l.data[l.pos])
	}
	return appInfoTokString, string(l.data[start:l.pos]), nil
}

func parseAppInfoWire(wire []byte) ([]appInfoEntry, error) {
	if len(wire) == 0 {
		return nil, fmt.Errorf("empty wire buffer")
	}
	// PICS wire buffers sometimes end in NULs/whitespace.
	end := len(wire)
	for end > 0 {
		switch wire[end-1] {
		case 0, '\n', ' ', '\t', '\r':
			end--
			continue
		}
		break
	}
	if end == 0 {
		return nil, fmt.Errorf("empty wire buffer")
	}
	if bytes.HasPrefix(wire[:end], []byte{0xEF, 0xBB, 0xBF}) {
		wire = wire[3:end]
	} else {
		wire = wire[:end]
	}
	lex := appInfoTextLexer{data: wire}
	tok, key, err := lex.next()
	if err != nil {
		return nil, err
	}
	if tok != appInfoTokString {
		return nil, fmt.Errorf("wire buffer does not start with a key")
	}
	tok, _, err = lex.next()
	if err != nil {
		return nil, err
	}
	if tok != appInfoTokOpen {
		return nil, fmt.Errorf("expected '{' after %q", key)
	}
	children, err := parseAppInfoObject(&lex, 0)
	if err != nil {
		return nil, err
	}
	tok, _, err = lex.next()
	if err != nil {
		return nil, err
	}
	if tok != appInfoTokEnd {
		return nil, fmt.Errorf("unexpected trailing data after appinfo object")
	}
	return []appInfoEntry{{Key: key, Object: true, Children: children}}, nil
}

func parseAppInfoObject(lex *appInfoTextLexer, depth int) ([]appInfoEntry, error) {
	if depth > 128 {
		return nil, fmt.Errorf("appinfo nesting is too deep")
	}
	var entries []appInfoEntry
	for {
		tok, key, err := lex.next()
		if err != nil {
			return nil, err
		}
		switch tok {
		case appInfoTokClose:
			return entries, nil
		case appInfoTokEnd:
			return nil, fmt.Errorf("unterminated appinfo object")
		case appInfoTokOpen:
			return nil, fmt.Errorf("expected key, got '{'")
		}
		if !utf8.ValidString(key) || strings.IndexByte(key, 0) >= 0 {
			return nil, fmt.Errorf("invalid appinfo key")
		}
		vtok, val, err := lex.next()
		if err != nil {
			return nil, err
		}
		switch vtok {
		case appInfoTokString:
			if strings.IndexByte(val, 0) >= 0 || !utf8.ValidString(val) {
				return nil, fmt.Errorf("invalid appinfo value for key %q", key)
			}
			entries = append(entries, appInfoEntry{Key: key, Value: val})
		case appInfoTokOpen:
			children, err := parseAppInfoObject(lex, depth+1)
			if err != nil {
				return nil, err
			}
			entries = append(entries, appInfoEntry{Key: key, Object: true, Children: children})
		default:
			return nil, fmt.Errorf("expected value or '{' after key %q", key)
		}
	}
}

// case fixes Steam applies when it stores PICS text keys in binary appinfo —
// canonical names from Steam's own shard key tables.
var appInfoKeyRenames = map[string]string{
	"betakey":                       "BetaKey",
	"canskipinstallappchooser":      "CanSkipInstallAppChooser",
	"dlcavailableonstore":           "DLCAvailableOnStore",
	"disablestreaming":              "DisableStreaming",
	"gamemanualurl":                 "GameManualURL",
	"guideappid":                    "GuideAppID",
	"minclientversion":              "MinClientVersion",
	"ostype":                        "OSType",
	"registry":                      "Registry",
	"releasestate":                  "ReleaseState",
	"releasestateoverride":          "ReleaseStateOverride",
	"releasestateoverridecountries": "ReleaseStateOverrideCountries",
	"releasestateoverrideinverse":   "ReleaseStateOverrideInverse",
	"showcdkeyinmenu":               "ShowCDKeyInMenu",
	"supportscdkeycopytoclipboard":  "SupportsCDKeyCopyToClipboard",
	"visibleonlywheninstalled":      "VisibleOnlyWhenInstalled",
}

func canonicalAppInfoKey(key string) string {
	if renamed, ok := appInfoKeyRenames[strings.ToLower(key)]; ok {
		return renamed
	}
	return key
}

// recursive encoding grows the string table as it goes; the caller's keys/intern
// stay authoritative across calls.
func encodeAppInfoBodyWithTable(entries []appInfoEntry, keys *[]string, intern map[string]uint32) ([]byte, error) {
	var out bytes.Buffer
	if err := encodeAppInfoEntriesWithTable(&out, entries, keys, intern); err != nil {
		return nil, err
	}
	out.WriteByte(byte(appInfoKVEnd))
	return out.Bytes(), nil
}

var appInfoTextFields = map[string]bool{
	"name":        true,
	"sortas":      true,
	"developer":   true,
	"publisher":   true,
	"homepage":    true,
	"description": true,
}

func encodeAppInfoEntriesWithTable(out *bytes.Buffer, entries []appInfoEntry, keys *[]string, intern map[string]uint32) error {
	for _, entry := range entries {
		key := canonicalAppInfoKey(entry.Key)
		idx, ok := intern[key]
		if !ok {
			idx = uint32(len(*keys))
			intern[key] = idx
			*keys = append(*keys, key)
		}
		if entry.Object {
			out.WriteByte(byte(appInfoKVChild))
			_ = binary.Write(out, binary.LittleEndian, idx)
			if err := encodeAppInfoEntriesWithTable(out, entry.Children, keys, intern); err != nil {
				return err
			}
			out.WriteByte(byte(appInfoKVEnd))
			continue
		}
		if !appInfoTextFields[strings.ToLower(key)] {
			if n, ok := appInfoInt32(entry.Value); ok {
				out.WriteByte(byte(appInfoKVInt32))
				_ = binary.Write(out, binary.LittleEndian, idx)
				_ = binary.Write(out, binary.LittleEndian, n)
				continue
			}
		}
		out.WriteByte(byte(appInfoKVString))
		_ = binary.Write(out, binary.LittleEndian, idx)
		out.WriteString(entry.Value)
		out.WriteByte(0)
	}
	return nil
}

func appInfoInt32(s string) (int32, bool) {
	if s == "" || s[0] == '+' {
		return 0, false
	}
	if s == "-0" {
		return 0, false
	}
	digits := s
	if digits[0] == '-' {
		digits = digits[1:]
	}
	if digits == "" {
		return 0, false
	}
	if len(digits) > 1 && digits[0] == '0' {
		return 0, false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0, false
	}
	return int32(n), true
}

func lookupAppInfoValue(entries []appInfoEntry, key string) (string, bool) {
	for _, e := range entries {
		if !e.Object && strings.EqualFold(e.Key, key) {
			return e.Value, true
		}
	}
	return "", false
}

func lookupAppInfoObject(entries []appInfoEntry, key string) ([]appInfoEntry, bool) {
	for _, e := range entries {
		if e.Object && strings.EqualFold(e.Key, key) {
			return e.Children, true
		}
	}
	return nil, false
}

func appInfoUint32Field(entries []appInfoEntry, key string) uint32 {
	raw, ok := lookupAppInfoValue(entries, key)
	if !ok {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

func appInfoTypeCode(typ string) uint32 {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "game":
		return 1
	case "application":
		return 2
	case "tool":
		return 4
	case "demo":
		return 8
	case "dlc":
		return 32
	case "config":
		return 256
	case "beta":
		return 65536
	default:
		return 0
	}
}

func appInfoReleaseState(raw string, typecode uint32) int32 {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "released":
		return 4
	case "prerelease":
		return 2
	}
	if typecode != 0 {
		return 4
	}
	return 0
}

func appInfoReleaseStateSteamChina(raw string, typ string, typecode uint32) int32 {
	if strings.TrimSpace(raw) != "" {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "released":
			return 4
		case "prerelease":
			return 2
		default:
			return 0
		}
	}
	if typecode == 0 {
		return 0
	}
	if strings.EqualFold(strings.TrimSpace(typ), "config") || typecode == 256 {
		return 4
	}
	return 1
}

func buildAppInfoSummary(appID uint32, changeNumber uint32, lastUpdated uint32, sha [20]byte, entries []appInfoEntry) ([]byte, error) {
	app := entries[0].Children
	common, _ := lookupAppInfoObject(app, "common")
	typ, _ := lookupAppInfoValue(common, "type")
	typecode := appInfoTypeCode(typ)

	parent := appInfoUint32Field(common, "parent")
	var exfgls byte
	if raw, ok := lookupAppInfoValue(common, "exfgls"); ok && strings.TrimSpace(raw) != "" {
		if n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil {
			if n != 0 {
				exfgls = 1
			}
		} else if strings.TrimSpace(raw) != "0" {
			exfgls = 1
		}
	}

	relRaw, _ := lookupAppInfoValue(common, "ReleaseState")
	rel := appInfoReleaseState(relRaw, typecode)
	cnRaw, _ := lookupAppInfoValue(common, "releasestatesteamchina")
	cn := appInfoReleaseStateSteamChina(cnRaw, typ, typecode)

	var additional []uint32
	if ext, ok := lookupAppInfoObject(app, "extended"); ok {
		if extra, ok := lookupAppInfoObject(ext, "additionalcontentforapps"); ok {
			for _, child := range extra {
				if child.Object {
					if id, err := strconv.ParseUint(strings.TrimSpace(child.Key), 10, 32); err == nil && uint32(id) != 0 && uint32(id) != appID {
						additional = append(additional, uint32(id))
					}
				}
			}
		}
	}

	var prerelease byte
	if strings.EqualFold(strings.TrimSpace(relRaw), "prerelease") || typecode == 0 {
		prerelease = 1
	}

	var summary bytes.Buffer
	writeU32 := func(v uint32) { _ = binary.Write(&summary, binary.LittleEndian, v) }
	writeU32(changeNumber)
	writeU32(lastUpdated)
	_ = binary.Write(&summary, binary.LittleEndian, uint64(0)) // PICS token
	summary.WriteByte(prerelease)
	summary.Write(sha[:])
	writeU32(typecode)
	writeU32(parent)
	summary.WriteByte(exfgls)
	writeU32(uint32(len(additional)))
	for _, id := range additional {
		writeU32(id)
	}
	_ = binary.Write(&summary, binary.LittleEndian, rel)
	_ = binary.Write(&summary, binary.LittleEndian, int32(0)) // release state override
	_ = binary.Write(&summary, binary.LittleEndian, cn)
	summary.WriteByte(0) // override inverse
	summary.WriteByte(0) // empty country list
	if summary.Len() != appInfoSummaryMin && len(additional) == 0 {
		return nil, fmt.Errorf("internal summary size %d", summary.Len())
	}
	return summary.Bytes(), nil
}

func loadAppInfoShard(path string, expectedIndex uint32) (*appInfoShard, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseAppInfoShard(data, path, expectedIndex)
}

func parseAppInfoShard(data []byte, path string, expectedIndex uint32) (*appInfoShard, error) {
	if len(data) < appInfoShardHeader {
		return nil, fmt.Errorf("appinfo shard %s is truncated", path)
	}
	header := data[:appInfoShardHeader]
	if binary.LittleEndian.Uint32(header[0:4]) != appInfoShardMagic {
		return nil, fmt.Errorf("appinfo shard %s has unsupported magic 0x%x", path, binary.LittleEndian.Uint32(header[0:4]))
	}
	universe := binary.LittleEndian.Uint32(header[4:8])
	shardIndex := binary.LittleEndian.Uint32(header[8:12])
	shardCount := binary.LittleEndian.Uint32(header[12:16])
	appCount := binary.LittleEndian.Uint32(header[16:20])
	indexSize := binary.LittleEndian.Uint32(header[20:24])
	stringCount := binary.LittleEndian.Uint32(header[24:28])
	stringTableSize := binary.LittleEndian.Uint32(header[28:32])
	dataSize := binary.LittleEndian.Uint32(header[32:36])
	indexCRC := binary.LittleEndian.Uint32(header[36:40])
	headerCRC := binary.LittleEndian.Uint32(header[40:44])

	if universe != 1 {
		return nil, fmt.Errorf("appinfo shard %s has unsupported universe %d", path, universe)
	}
	if shardCount != appInfoShardCount {
		return nil, fmt.Errorf("appinfo shard %s has unsupported shard count %d", path, shardCount)
	}
	if shardIndex != expectedIndex || shardIndex >= shardCount {
		return nil, fmt.Errorf("appinfo shard %s has index %d, want %d", path, shardIndex, expectedIndex)
	}
	if crc32.ChecksumIEEE(header[:40]) != headerCRC {
		return nil, fmt.Errorf("appinfo shard %s header CRC mismatch", path)
	}
	total := uint64(appInfoShardHeader) + uint64(indexSize) + uint64(stringTableSize) + uint64(dataSize)
	if total != uint64(len(data)) {
		return nil, fmt.Errorf("appinfo shard %s size does not match header", path)
	}
	index := data[appInfoShardHeader : appInfoShardHeader+indexSize]
	keyTableStart := appInfoShardHeader + indexSize
	keyTable := data[keyTableStart : keyTableStart+stringTableSize]
	dataSection := data[keyTableStart+stringTableSize:]
	if crc32.ChecksumIEEE(data[appInfoShardHeader:keyTableStart+stringTableSize]) != indexCRC {
		return nil, fmt.Errorf("appinfo shard %s index CRC mismatch", path)
	}

	keys := make([]string, 0, stringCount)
	if stringTableSize == 0 {
		if stringCount != 0 {
			return nil, fmt.Errorf("appinfo shard %s has keys but an empty string table", path)
		}
	} else {
		if keyTable[len(keyTable)-1] != 0 {
			return nil, fmt.Errorf("appinfo shard %s string table is not NUL-terminated", path)
		}
		pos := 0
		for i := uint32(0); i < stringCount; i++ {
			if pos >= len(keyTable) {
				return nil, fmt.Errorf("appinfo shard %s string table ended early", path)
			}
			end := bytes.IndexByte(keyTable[pos:], 0)
			if end < 0 {
				return nil, fmt.Errorf("appinfo shard %s string table entry is unterminated", path)
			}
			key := string(keyTable[pos : pos+end])
			if key == "" {
				return nil, fmt.Errorf("appinfo shard %s has an empty key", path)
			}
			keys = append(keys, key)
			pos += end + 1
		}
		if pos != len(keyTable) {
			return nil, fmt.Errorf("appinfo shard %s string table has trailing data", path)
		}
	}
	keySet := make(map[string]struct{}, len(keys))
	keyIndex := make(map[string]uint32, len(keys))
	for i, k := range keys {
		if _, dup := keySet[k]; dup {
			return nil, fmt.Errorf("appinfo shard %s has duplicate key %q", path, k)
		}
		keySet[k] = struct{}{}
		keyIndex[k] = uint32(i)
	}

	records := make([]appInfoShardRecord, 0, appCount)
	seenApps := make(map[uint32]struct{}, appCount)
	indexPos := 0
	for i := uint32(0); i < appCount; i++ {
		if len(index)-indexPos < 16 {
			return nil, fmt.Errorf("appinfo shard %s index entry %d is truncated", path, i)
		}
		appID := binary.LittleEndian.Uint32(index[indexPos : indexPos+4])
		dataOffset := binary.LittleEndian.Uint32(index[indexPos+4 : indexPos+8])
		dataLength := binary.LittleEndian.Uint32(index[indexPos+8 : indexPos+12])
		summarySize := binary.LittleEndian.Uint32(index[indexPos+12 : indexPos+16])
		indexPos += 16
		if appID == 0 {
			return nil, fmt.Errorf("appinfo shard %s has a zero app id", path)
		}
		if _, dup := seenApps[appID]; dup {
			return nil, fmt.Errorf("appinfo shard %s has duplicate app %d", path, appID)
		}
		seenApps[appID] = struct{}{}
		if summarySize < appInfoSummaryMin || uint64(summarySize) > uint64(len(index)-indexPos) {
			return nil, fmt.Errorf("appinfo shard %s app %d summary is invalid", path, appID)
		}
		summary := append([]byte(nil), index[indexPos:indexPos+int(summarySize)]...)
		indexPos += int(summarySize)
		if err := validateAppInfoSummary(summary); err != nil {
			return nil, fmt.Errorf("appinfo shard %s app %d summary: %w", path, appID, err)
		}
		if uint64(dataOffset)+uint64(dataLength) > uint64(len(dataSection)) || dataLength < sha1.Size {
			return nil, fmt.Errorf("appinfo shard %s app %d data range is invalid", path, appID)
		}
		payload := append([]byte(nil), dataSection[dataOffset:dataOffset+dataLength]...)
		digest := sha1.Sum(payload[sha1.Size:])
		if !bytes.Equal(digest[:], payload[:sha1.Size]) {
			return nil, fmt.Errorf("appinfo shard %s app %d binary SHA-1 mismatch", path, appID)
		}
		if err := validateBinaryKV(payload[sha1.Size:], keyIndex); err != nil {
			return nil, fmt.Errorf("appinfo shard %s app %d binary VDF: %w", path, appID, err)
		}
		records = append(records, appInfoShardRecord{
			AppID:      appID,
			SummaryRaw: summary,
			PayloadRaw: payload,
		})
	}
	if indexPos != len(index) {
		return nil, fmt.Errorf("appinfo shard %s index has trailing data", path)
	}
	return &appInfoShard{
		Universe:   universe,
		ShardIndex: shardIndex,
		ShardCount: shardCount,
		Keys:       keys,
		Records:    records,
	}, nil
}

func validateAppInfoSummary(summary []byte) error {
	if len(summary) < appInfoSummaryMin {
		return fmt.Errorf("length %d is too small", len(summary))
	}
	count := binary.LittleEndian.Uint32(summary[46:50])
	countBytes := uint64(count) * 4
	releasePos := uint64(50) + countBytes
	if releasePos+12+1+1 > uint64(len(summary)) {
		return fmt.Errorf("additional content count %d exceeds summary", count)
	}
	countryStart := int(releasePos + 12 + 1)
	if summary[len(summary)-1] != 0 {
		return fmt.Errorf("override countries is not NUL-terminated")
	}
	if bytes.IndexByte(summary[countryStart:], 0) != len(summary)-1-countryStart {
		return fmt.Errorf("override countries has trailing data")
	}
	return nil
}

func validateBinaryKV(body []byte, keys map[string]uint32) error {
	pos := 0
	var parse func(depth int) error
	parse = func(depth int) error {
		if depth > 128 {
			return fmt.Errorf("nesting is too deep")
		}
		for {
			if pos >= len(body) {
				return fmt.Errorf("object is missing its end marker")
			}
			typ := appInfoKVType(body[pos])
			pos++
			// binary KV has two end markers (8 and 11)
			if typ == appInfoKVEnd || typ == appInfoKVEndAlt {
				return nil
			}
			if len(body)-pos < 4 {
				return fmt.Errorf("truncated key index")
			}
			idx := binary.LittleEndian.Uint32(body[pos : pos+4])
			pos += 4
			if int(idx) >= len(keys) {
				return fmt.Errorf("key index %d is outside string table", idx)
			}
			switch typ {
			case appInfoKVChild:
				if err := parse(depth + 1); err != nil {
					return err
				}
			case appInfoKVString:
				nul := bytes.IndexByte(body[pos:], 0)
				if nul < 0 {
					return fmt.Errorf("unterminated string")
				}
				pos += nul + 1
			case appInfoKVInt32, appInfoKVFloat32, appInfoKVPointer:
				if len(body)-pos < 4 {
					return fmt.Errorf("truncated 4-byte value")
				}
				pos += 4
			case appInfoKVWideString:
				// rare wstring form: just check for the two-byte NUL
				found := false
				for pos+1 < len(body) {
					if body[pos] == 0 && body[pos+1] == 0 {
						pos += 2
						found = true
						break
					}
					pos += 2
				}
				if !found {
					return fmt.Errorf("unterminated wide string")
				}
			case appInfoKVColor:
				if len(body)-pos < 4 {
					return fmt.Errorf("truncated color")
				}
				pos += 4
			case appInfoKVUint64, appInfoKVInt64:
				if len(body)-pos < 8 {
					return fmt.Errorf("truncated 8-byte value")
				}
				pos += 8
			default:
				return fmt.Errorf("unsupported KV type %d", typ)
			}
		}
	}
	if err := parse(0); err != nil {
		return err
	}
	if pos != len(body) {
		return fmt.Errorf("trailing bytes after root object")
	}
	return nil
}

func (s *appInfoShard) upsertApp(appID, changeNumber uint32, sha [20]byte, lastUpdated uint32, entries []appInfoEntry) (bool, error) {
	if len(entries) != 1 || entries[0].Key != "appinfo" || !entries[0].Object {
		return false, fmt.Errorf("wire buffer must be a single appinfo object")
	}
	if err := validateAppInfoAppID(entries, appID); err != nil {
		return false, err
	}

	replaceAt := -1
	for i, rec := range s.Records {
		if rec.AppID != appID {
			continue
		}
		replaceAt = i
		if len(rec.SummaryRaw) >= 37 {
			existingChange := binary.LittleEndian.Uint32(rec.SummaryRaw[0:4])
			existingSHA := rec.SummaryRaw[17:37]
			if existingChange == changeNumber && bytes.Equal(existingSHA, sha[:]) {
				return false, nil
			}
		}
		break
	}

	// encode against a private copy of the key table so a failure can't leave
	// the shard half-mutated.
	newKeys := append([]string(nil), s.Keys...)
	intern := make(map[string]uint32, len(newKeys))
	for i, k := range newKeys {
		intern[k] = uint32(i)
	}
	body, err := encodeAppInfoBodyWithTable(entries, &newKeys, intern)
	if err != nil {
		return false, err
	}
	if err := validateBinaryKV(body, intern); err != nil {
		return false, fmt.Errorf("generated binary VDF is invalid: %w", err)
	}
	payload := make([]byte, sha1.Size+len(body))
	digest := sha1.Sum(body)
	copy(payload[:sha1.Size], digest[:])
	copy(payload[sha1.Size:], body)

	summary, err := buildAppInfoSummary(appID, changeNumber, lastUpdated, sha, entries)
	if err != nil {
		return false, err
	}
	if err := validateAppInfoSummary(summary); err != nil {
		return false, err
	}

	s.Keys = newKeys
	rec := appInfoShardRecord{AppID: appID, SummaryRaw: summary, PayloadRaw: payload}
	if replaceAt >= 0 {
		s.Records[replaceAt] = rec
	} else {
		s.Records = append(s.Records, rec)
	}
	return true, nil
}

func (s *appInfoShard) marshal() ([]byte, error) {
	if s.ShardCount != appInfoShardCount {
		return nil, fmt.Errorf("unsupported shard count %d", s.ShardCount)
	}
	if s.ShardIndex >= s.ShardCount {
		return nil, fmt.Errorf("invalid shard index %d", s.ShardIndex)
	}
	universe := s.Universe
	if universe == 0 {
		universe = 1
	}

	var keyTable bytes.Buffer
	keySet := make(map[string]struct{}, len(s.Keys))
	for _, k := range s.Keys {
		if k == "" || strings.IndexByte(k, 0) >= 0 {
			return nil, fmt.Errorf("invalid shard key %q", k)
		}
		if _, dup := keySet[k]; dup {
			return nil, fmt.Errorf("duplicate shard key %q", k)
		}
		keySet[k] = struct{}{}
		keyTable.WriteString(k)
		keyTable.WriteByte(0)
	}

	var index bytes.Buffer
	var dataSection bytes.Buffer
	seenApps := make(map[uint32]struct{}, len(s.Records))
	for _, rec := range s.Records {
		if rec.AppID == 0 {
			return nil, fmt.Errorf("invalid zero app id")
		}
		if _, dup := seenApps[rec.AppID]; dup {
			return nil, fmt.Errorf("duplicate app id %d", rec.AppID)
		}
		seenApps[rec.AppID] = struct{}{}
		if err := validateAppInfoSummary(rec.SummaryRaw); err != nil {
			return nil, fmt.Errorf("app %d summary: %w", rec.AppID, err)
		}
		if len(rec.PayloadRaw) < sha1.Size {
			return nil, fmt.Errorf("app %d payload is truncated", rec.AppID)
		}
		digest := sha1.Sum(rec.PayloadRaw[sha1.Size:])
		if !bytes.Equal(digest[:], rec.PayloadRaw[:sha1.Size]) {
			return nil, fmt.Errorf("app %d payload SHA-1 mismatch", rec.AppID)
		}
		offset := uint64(dataSection.Len())
		if offset > 0xFFFFFFFF || uint64(len(rec.PayloadRaw)) > 0xFFFFFFFF {
			return nil, fmt.Errorf("shard data exceeds 32-bit offsets")
		}
		_ = binary.Write(&index, binary.LittleEndian, rec.AppID)
		_ = binary.Write(&index, binary.LittleEndian, uint32(offset))
		_ = binary.Write(&index, binary.LittleEndian, uint32(len(rec.PayloadRaw)))
		_ = binary.Write(&index, binary.LittleEndian, uint32(len(rec.SummaryRaw)))
		index.Write(rec.SummaryRaw)
		dataSection.Write(rec.PayloadRaw)
	}
	if index.Len() > 0xFFFFFFFF || keyTable.Len() > 0xFFFFFFFF || dataSection.Len() > 0xFFFFFFFF || len(s.Keys) > 0xFFFFFFFF {
		return nil, fmt.Errorf("shard exceeds 32-bit section sizes")
	}
	if len(s.Records) > 0xFFFFFFFF {
		return nil, fmt.Errorf("shard has too many records")
	}

	indexCRC := crc32.NewIEEE()
	_, _ = indexCRC.Write(index.Bytes())
	_, _ = indexCRC.Write(keyTable.Bytes())

	var header [appInfoShardHeader]byte
	fields := []uint32{
		appInfoShardMagic,
		universe,
		s.ShardIndex,
		s.ShardCount,
		uint32(len(s.Records)),
		uint32(index.Len()),
		uint32(len(s.Keys)),
		uint32(keyTable.Len()),
		uint32(dataSection.Len()),
		indexCRC.Sum32(),
	}
	for i, v := range fields {
		binary.LittleEndian.PutUint32(header[i*4:i*4+4], v)
	}
	binary.LittleEndian.PutUint32(header[40:44], crc32.ChecksumIEEE(header[:40]))

	var out bytes.Buffer
	out.Grow(appInfoShardHeader + index.Len() + keyTable.Len() + dataSection.Len())
	out.Write(header[:])
	out.Write(index.Bytes())
	out.Write(keyTable.Bytes())
	out.Write(dataSection.Bytes())
	return out.Bytes(), nil
}
