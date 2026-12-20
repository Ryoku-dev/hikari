package scripts

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Run the publish step against an existing tag without contacting GitHub.
func TestReleasePromotion(t *testing.T) {
	yml, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, publish, ok := strings.Cut(string(yml), "          assets=(dist/")
	if !ok {
		t.Fatal("publish step missing")
	}
	for _, tc := range []struct{ preview, flags string }{
		{"true", "--prerelease --latest=false"},
		{"false", "--prerelease=false --latest"},
	} {
		cmd := exec.Command("bash", "-eu", "-c", `
git() { echo commit; }
gh() { if [[ $2 == edit ]]; then echo "$@"; fi; }
assets=(dist/`+publish)
		cmd.Env = []string{"TAG=v1.2.3", "PRERELEASE=" + tc.preview}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "release edit v1.2.3 --draft=false "+tc.flags+" --target commit") {
			t.Errorf("prerelease %s: %s (%v)", tc.preview, out, err)
		}
	}
}
