package launch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestValidateGameLocale(t *testing.T) {
	cases := []struct {
		in      string
		src     string
		charmap string
		canon   string
		wantErr bool
	}{
		{"ja_JP.UTF-8", "ja_JP", "UTF-8", "ja_JP.UTF-8", false},
		{"ja_JP.utf8", "ja_JP", "UTF-8", "ja_JP.UTF-8", false},
		{"ja_JP.SHIFT_JIS", "ja_JP", "SHIFT_JIS", "ja_JP.SHIFT_JIS", false},
		{"ja_JP.sjis", "ja_JP", "SHIFT_JIS", "ja_JP.SHIFT_JIS", false},
		{"ja_JP.eucJP", "ja_JP", "EUC-JP", "ja_JP.EUC-JP", false},
		{"zh_CN.UTF-8", "zh_CN", "UTF-8", "zh_CN.UTF-8", false},
		{"ko_KR.utf8", "ko_KR", "UTF-8", "ko_KR.UTF-8", false},
		{"../evil.UTF-8", "", "", "", true},
		{"ja_JP.UTF-8;rm -rf /", "", "", "", true},
		{"notalocale", "", "", "", true},
	}
	for _, tc := range cases {
		src, cm, canon, err := ValidateGameLocale(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ValidateGameLocale(%q): expected error, got %q", tc.in, canon)
			}
			continue
		}
		if err != nil {
			t.Errorf("ValidateGameLocale(%q): unexpected error: %v", tc.in, err)
			continue
		}
		if src != tc.src || cm != tc.charmap || canon != tc.canon {
			t.Errorf("ValidateGameLocale(%q) = (%q, %q, %q), want (%q, %q, %q)",
				tc.in, src, cm, canon, tc.src, tc.charmap, tc.canon)
		}
	}
}

func TestEnsureUserLocaleAndApplyGameLocaleEnv(t *testing.T) {
	if _, err := exec.LookPath("localedef"); err != nil {
		t.Skip("localedef not installed on test host")
	}
	if _, err := exec.LookPath("locale"); err != nil {
		t.Skip("locale not installed on test host")
	}
	if _, err := os.Stat("/usr/share/i18n/locales/ja_JP"); err != nil {
		t.Skip("ja_JP locale source not installed on test host")
	}

	ctx := context.Background()
	userDir := filepath.Join(t.TempDir(), "locales")

	// Empty userDir must not activate ja_JP.SHIFT_JIS (unlikely to be generated system-wide).
	target := "ja_JP.SHIFT_JIS"
	if IsLocaleActive(ctx, target, "") {
		t.Skipf("%s is already installed system-wide on this host", target)
	}
	if IsLocaleActive(ctx, target, userDir) {
		t.Fatalf("%s unexpectedly active before compilation", target)
	}

	active, already, usedUserDir, err := EnsureUserLocale(ctx, userDir, target)
	if err != nil {
		t.Fatalf("EnsureUserLocale(%s) failed: %v", target, err)
	}
	if active != target || already || !usedUserDir {
		t.Fatalf("EnsureUserLocale(%s) = (%q, already=%v, usedUserDir=%v), want (%q, false, true)",
			target, active, already, usedUserDir, target)
	}
	if !IsLocaleActive(ctx, target, userDir) {
		t.Fatalf("expected %s to activate with LOCPATH=%s", target, userDir)
	}
	// Host without LOCPATH must remain completely unaffected.
	if IsLocaleActive(ctx, target, "") {
		t.Fatalf("EnsureUserLocale must never change host/system locales")
	}

	// Second call is an idempotent no-op reporting alreadyReady=true.
	active2, already2, used2, err := EnsureUserLocale(ctx, userDir, target)
	if err != nil || active2 != target || !already2 || !used2 {
		t.Fatalf("second EnsureUserLocale(%s) = (%q, %v, %v, %v), want (%q, true, true, nil)",
			target, active2, already2, used2, err, target)
	}

	// ApplyGameLocaleEnv attaches LOCPATH only when the game requests that locale.
	unrelatedEnv := map[string]string{"LANG": "C"}
	ApplyGameLocaleEnv(ctx, unrelatedEnv, userDir)
	if unrelatedEnv["LOCPATH"] != "" {
		t.Fatalf("unrelated game must not get LOCPATH, got %q", unrelatedEnv["LOCPATH"])
	}

	gameEnv := map[string]string{"LANG": target, "LC_ALL": target}
	ApplyGameLocaleEnv(ctx, gameEnv, userDir)
	if gameEnv["LOCPATH"] != userDir {
		t.Fatalf("expected game LOCPATH=%q, got %q", userDir, gameEnv["LOCPATH"])
	}
	// Preserves existing LOCPATH entries instead of clobbering.
	otherDir := filepath.Join(t.TempDir(), "other")
	gameEnv2 := map[string]string{"LANG": target, "LOCPATH": otherDir}
	ApplyGameLocaleEnv(ctx, gameEnv2, userDir)
	if gameEnv2["LOCPATH"] != userDir+string(os.PathListSeparator)+otherDir {
		t.Fatalf("unexpected merged LOCPATH: %q", gameEnv2["LOCPATH"])
	}

	list := ListUserLocales(userDir)
	if len(list) != 1 || list[0] != target {
		t.Fatalf("ListUserLocales = %v, want [%s]", list, target)
	}
}
