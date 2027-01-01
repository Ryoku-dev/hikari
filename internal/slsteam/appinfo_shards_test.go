package slsteam

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const syntheticAppInfoAppID = uint32(1001)

func syntheticAppInfoWire(appID uint32) []byte {
	return []byte(fmt.Sprintf(`"appinfo"
{
	"appid" "%d"
	"common"
	{
		"name" "Synthetic Game %d"
		"type" "Game"
		"oslist" "windows"
		"releasestate" "released"
	}
	"extended"
	{
		"developer" "Synthetic Studio"
	}
}
`, appID, appID))
}

func syntheticAppInfoMeta(appID, changeNumber uint32, wire []byte, synthetic bool) []byte {
	sha := sha1.Sum(wire)
	return []byte(fmt.Sprintf("appid: %d\nchange_number: %d\nwire_size: %d\nsha_b64: %s\nnormalized: true\nsynthetic: %t\n",
		appID, changeNumber, len(wire), base64.StdEncoding.EncodeToString(sha[:]), synthetic))
}

func syntheticAppInfoCache(t *testing.T, appID, changeNumber uint32) (appInfoCache, []byte, []byte) {
	t.Helper()
	wire := syntheticAppInfoWire(appID)
	sha := sha1.Sum(wire)
	meta := syntheticAppInfoMeta(appID, changeNumber, wire, false)
	cache := appInfoCache{AppID: appID, ChangeNumber: changeNumber, Wire: wire, SHA: sha}
	return cache, wire, meta
}

func writeSyntheticCachePair(t *testing.T, cacheDir string, appID, changeNumber uint32) appInfoCache {
	t.Helper()
	cache, wire, meta := syntheticAppInfoCache(t, appID, changeNumber)
	if err := os.WriteFile(filepath.Join(cacheDir, fmt.Sprintf("picsbuffer_%d.bin", appID)), wire, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, fmt.Sprintf("picsbuffer_%d.yaml", appID)), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	return cache
}

func syntheticShardBytes(t *testing.T, appID, changeNumber uint32) []byte {
	t.Helper()
	wire := syntheticAppInfoWire(appID)
	entries, err := parseAppInfoWire(wire)
	if err != nil {
		t.Fatal(err)
	}
	sha := sha1.Sum(wire)
	shard := &appInfoShard{
		Universe:   1,
		ShardIndex: AppInfoShardIndex(appID),
		ShardCount: appInfoShardCount,
	}
	if _, err := shard.upsertApp(appID, changeNumber, sha, 1700000000, entries); err != nil {
		t.Fatal(err)
	}
	raw, err := shard.marshal()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func emptySyntheticShard(t *testing.T, index uint32) []byte {
	t.Helper()
	shard := &appInfoShard{Universe: 1, ShardIndex: index, ShardCount: appInfoShardCount}
	raw, err := shard.marshal()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func setupAppInfoProvisionEnv(t *testing.T) (cfgDir, steamRoot, cacheDir string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir = filepath.Join(t.TempDir(), "SLSsteam")
	t.Setenv("SLSSTEAM_CONFIG_HOME", cfgDir)
	steamRoot = filepath.Join(home, ".local", "share", "Steam")
	if err := os.MkdirAll(filepath.Join(steamRoot, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(steamRoot, "appcache", "appinfo"), 0o755); err != nil {
		t.Fatal(err)
	}
	cacheDir = filepath.Join(cfgDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return cfgDir, steamRoot, cacheDir
}

func TestAppInfoShardIndex(t *testing.T) {
	cases := map[uint32]uint32{
		1001:   0xdc,
		1002:   0x07,
		2001:   0x3c,
		999999: 0x51,
	}
	for appID, want := range cases {
		if got := AppInfoShardIndex(appID); got != want {
			t.Errorf("AppInfoShardIndex(%d) = 0x%x, want 0x%x", appID, got, want)
		}
	}
}

func TestAppInfoShardRoundTripIsByteIdentical(t *testing.T) {
	for _, tc := range []struct {
		name  string
		index uint32
		raw   []byte
	}{
		{"empty", 0x02, emptySyntheticShard(t, 0x02)},
		{"populated", AppInfoShardIndex(syntheticAppInfoAppID), syntheticShardBytes(t, syntheticAppInfoAppID, 17)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shard, err := parseAppInfoShard(tc.raw, "appinfo_test.vdf", tc.index)
			if err != nil {
				t.Fatal(err)
			}
			out, err := shard.marshal()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out, tc.raw) {
				t.Fatalf("round trip changed synthetic shard (%d -> %d bytes)", len(tc.raw), len(out))
			}
		})
	}
}

func TestEmptyShardLayout(t *testing.T) {
	raw := emptySyntheticShard(t, 0x02)
	if len(raw) != appInfoShardHeader {
		t.Fatalf("empty shard size = %d, want %d", len(raw), appInfoShardHeader)
	}
	shard, err := parseAppInfoShard(raw, "appinfo_02.vdf", 0x02)
	if err != nil {
		t.Fatal(err)
	}
	if shard.Universe != 1 || shard.ShardIndex != 0x02 || shard.ShardCount != appInfoShardCount {
		t.Fatalf("unexpected empty shard header: %+v", shard)
	}
	if len(shard.Records) != 0 || len(shard.Keys) != 0 {
		t.Fatalf("empty shard has records or keys: %+v", shard)
	}
}

func TestAppInfoUpsertSummaryAndNoOp(t *testing.T) {
	appID := syntheticAppInfoAppID
	wire := syntheticAppInfoWire(appID)
	entries, err := parseAppInfoWire(wire)
	if err != nil {
		t.Fatal(err)
	}
	sha := sha1.Sum(wire)
	shard := &appInfoShard{
		Universe:   1,
		ShardIndex: AppInfoShardIndex(appID),
		ShardCount: appInfoShardCount,
	}
	changed, err := shard.upsertApp(appID, 41, sha, 1700000000, entries)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || len(shard.Records) != 1 {
		t.Fatalf("upsert changed=%v records=%d, want new record", changed, len(shard.Records))
	}
	rec := shard.Records[0]
	if rec.AppID != appID {
		t.Fatalf("record app = %d, want %d", rec.AppID, appID)
	}
	summary := rec.SummaryRaw
	if binary.LittleEndian.Uint32(summary[0:4]) != 41 ||
		binary.LittleEndian.Uint32(summary[4:8]) != 1700000000 ||
		summary[16] != 0 ||
		binary.LittleEndian.Uint32(summary[37:41]) != 1 || // Game
		binary.LittleEndian.Uint32(summary[41:45]) != 0 || // parent
		int32(binary.LittleEndian.Uint32(summary[50:54])) != 4 || // released
		int32(binary.LittleEndian.Uint32(summary[58:62])) != 1 { // steam china default
		t.Fatalf("unexpected synthetic summary: %x", summary)
	}
	body := rec.PayloadRaw[sha1.Size:]
	bodySHA := sha1.Sum(body)
	if !bytes.Equal(bodySHA[:], rec.PayloadRaw[:sha1.Size]) {
		t.Fatal("payload body SHA-1 mismatch")
	}
	keyIndex := make(map[string]uint32, len(shard.Keys))
	for i, k := range shard.Keys {
		keyIndex[k] = uint32(i)
	}
	if err := validateBinaryKV(body, keyIndex); err != nil {
		t.Fatalf("generated binary VDF is invalid: %v", err)
	}

	changed, err = shard.upsertApp(appID, 41, sha, 1700000001, entries)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("identical upsert should be a no-op")
	}

	raw, err := shard.marshal()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseAppInfoShard(raw, "appinfo_test.vdf", AppInfoShardIndex(appID))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Records) != 1 || !bytes.Equal(parsed.Records[0].PayloadRaw, rec.PayloadRaw) {
		t.Fatal("marshalled synthetic shard did not preserve the record")
	}
}

func TestProvisionAppInfoFromCache(t *testing.T) {
	_, steamRoot, cacheDir := setupAppInfoProvisionEnv(t)
	appA, appB := uint32(1001), uint32(1002)
	writeSyntheticCachePair(t, cacheDir, appA, 41)
	writeSyntheticCachePair(t, cacheDir, appB, 42)

	sharded, err := AppInfoUsesShards()
	if err != nil || !sharded {
		t.Fatalf("AppInfoUsesShards = %v, %v", sharded, err)
	}

	res, err := ProvisionAppInfoFromCache(fmt.Sprintf("%d", appA))
	if err != nil {
		t.Fatal(err)
	}
	if res.Layout != "sharded" || !res.Changed || filepath.Base(res.ShardPath) != "appinfo_dc.vdf" {
		t.Fatalf("unexpected provision result: %+v", res)
	}
	has, err := HasShardedAppInfo(fmt.Sprintf("%d", appA))
	if err != nil || !has {
		t.Fatalf("HasShardedAppInfo = %v, %v", has, err)
	}
	raw, err := os.ReadFile(filepath.Join(steamRoot, "appcache", "appinfo", "appinfo_dc.vdf"))
	if err != nil {
		t.Fatal(err)
	}
	shard, err := parseAppInfoShard(raw, "appinfo_dc.vdf", 0xdc)
	if err != nil {
		t.Fatal(err)
	}
	if len(shard.Records) != 1 || shard.Records[0].AppID != appA {
		t.Fatalf("shard records = %+v", shard.Records)
	}
	summary := shard.Records[0].SummaryRaw
	if binary.LittleEndian.Uint32(summary[37:41]) != 1 || // Game
		binary.LittleEndian.Uint32(summary[41:45]) != 0 || // parent
		summary[16] != 0 || // normal
		int32(binary.LittleEndian.Uint32(summary[50:54])) != 4 || // released
		int32(binary.LittleEndian.Uint32(summary[58:62])) != 1 { // steam china default
		t.Fatalf("unexpected synthetic summary: %x", summary)
	}

	res2, err := ProvisionAppInfoFromCache(fmt.Sprintf("%d", appA))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed {
		t.Fatal("second identical provision should be a no-op")
	}

	res, err = ProvisionAppInfoFromCache(fmt.Sprintf("%d", appB))
	if err != nil {
		t.Fatal(err)
	}
	if res.Layout != "sharded" || !res.Changed || filepath.Base(res.ShardPath) != "appinfo_07.vdf" {
		t.Fatalf("unexpected provision result: %+v", res)
	}
}

func TestProvisionAppInfoLegacyLayoutUntouched(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(t.TempDir(), "SLSsteam")
	t.Setenv("SLSSTEAM_CONFIG_HOME", cfgDir)
	steamRoot := filepath.Join(home, ".local", "share", "Steam")
	if err := os.MkdirAll(filepath.Join(steamRoot, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(steamRoot, "appcache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(steamRoot, "appcache", "appinfo.vdf"), []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	sharded, err := AppInfoUsesShards()
	if err != nil || sharded {
		t.Fatalf("AppInfoUsesShards = %v, %v", sharded, err)
	}
	res, err := ProvisionAppInfoFromCache(fmt.Sprintf("%d", syntheticAppInfoAppID))
	if err != nil {
		t.Fatal(err)
	}
	if res.Layout != "legacy" || res.Changed {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestProvisionRejectsCorruptShardWithoutOverwriting(t *testing.T) {
	_, steamRoot, cacheDir := setupAppInfoProvisionEnv(t)
	shardDir := filepath.Join(steamRoot, "appcache", "appinfo")
	corrupt := append([]byte(nil), syntheticShardBytes(t, syntheticAppInfoAppID, 17)...)
	corrupt[len(corrupt)-1] ^= 0xff
	shardPath := filepath.Join(shardDir, "appinfo_dc.vdf")
	if err := os.WriteFile(shardPath, corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	writeSyntheticCachePair(t, cacheDir, syntheticAppInfoAppID, 41)
	if _, err := ProvisionAppInfoFromCache(fmt.Sprintf("%d", syntheticAppInfoAppID)); err == nil {
		t.Fatal("provision accepted a corrupt shard")
	}
	after, err := os.ReadFile(shardPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, corrupt) {
		t.Fatal("corrupt shard was modified")
	}
}

func TestAppInfoCachePairValidation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(t.TempDir(), "SLSsteam")
	t.Setenv("SLSSTEAM_CONFIG_HOME", cfgDir)
	cacheDir := filepath.Join(cfgDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	appID := syntheticAppInfoAppID
	if _, err := readAppInfoCache(fmt.Sprintf("%d", appID)); !errors.Is(err, ErrAppInfoCacheMissing) {
		t.Fatalf("missing cache error = %v", err)
	}
	_, wire, meta := syntheticAppInfoCache(t, appID, 41)
	binPath := filepath.Join(cacheDir, fmt.Sprintf("picsbuffer_%d.bin", appID))
	yamlPath := filepath.Join(cacheDir, fmt.Sprintf("picsbuffer_%d.yaml", appID))
	if err := os.WriteFile(binPath, wire, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yamlPath, meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readAppInfoCache(fmt.Sprintf("%d", appID)); err != nil {
		t.Fatalf("valid cache pair rejected: %v", err)
	}

	badWire := append([]byte(nil), wire...)
	badWire[0] ^= 0xff
	if err := os.WriteFile(binPath, badWire, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readAppInfoCache(fmt.Sprintf("%d", appID)); !errors.Is(err, ErrAppInfoCacheInvalid) {
		t.Fatalf("corrupt wire error = %v", err)
	}

	if err := os.WriteFile(binPath, wire, 0o644); err != nil {
		t.Fatal(err)
	}
	synth := syntheticAppInfoMeta(appID, 41, wire, true)
	if err := os.WriteFile(yamlPath, synth, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readAppInfoCache(fmt.Sprintf("%d", appID)); !errors.Is(err, ErrAppInfoCacheInvalid) {
		t.Fatalf("synthetic cache error = %v", err)
	}
}

func TestAppInfoInt32AndTextFields(t *testing.T) {
	for _, reject := range []string{"", "007", "01", "+42", "-0", "-01", "12a"} {
		if _, ok := appInfoInt32(reject); ok {
			t.Errorf("appInfoInt32(%q) should be rejected", reject)
		}
	}
	for s, want := range map[string]int32{"0": 0, "42": 42, "-7": -7} {
		got, ok := appInfoInt32(s)
		if !ok || got != want {
			t.Errorf("appInfoInt32(%q) = (%d, %v), want (%d, true)", s, got, ok, want)
		}
	}

	var buf bytes.Buffer
	var keys []string
	intern := map[string]uint32{}
	entries := []appInfoEntry{
		{Key: "name", Value: "1942"},
		{Key: "parent", Value: "440"},
	}
	if err := encodeAppInfoEntriesWithTable(&buf, entries, &keys, intern); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	if appInfoKVType(raw[0]) != appInfoKVString {
		t.Fatalf("text field \"name\" encoded as type %d, want string (%d)", raw[0], appInfoKVString)
	}
	// Advance past type(1) + keyIdx(4) + "1942\x00"(5) = 10.
	if appInfoKVType(raw[10]) != appInfoKVInt32 {
		t.Fatalf("numeric field \"parent\" encoded as type %d, want int32 (%d)", raw[10], appInfoKVInt32)
	}
}
