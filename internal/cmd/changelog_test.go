package cmd

import (
	"os"
	"strings"
	"testing"
)

// TestChangelogHasPluginVersion は、CHANGELOG.md に PluginVersion の節があることを見ます。
// リリースノートはこの節から作る（scripts/release-notes.sh）ので、版だけ上げて
// 節を書き忘れると、リリースワークフローが止まります。その前にここで気づかせます。
func TestChangelogHasPluginVersion(t *testing.T) {
	b, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	head := "## [" + PluginVersion + "] - "
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, head) {
			return
		}
	}
	t.Errorf("CHANGELOG.md に %q で始まる見出しがありません（版を上げたら変更履歴の節も足す）", head+"YYYY-MM-DD")
}
