# conformance — 実装によらない「できること」の試験

mtb（CLI）と、同じことを別の口で行う実装（mtb MCP）が、同じ要件を満たすことを確かめる。

| | |
| --- | --- |
| `requirements.json` | 抽象要件 R01〜R27・CLI の全コマンドと全フラグの行き先・意図した違い |
| `generate.py [mtb-pro の spec.json]` | 要件を全操作に当てはめ、事例 `cases.json`（入力・MT の応答・期待する要求と結末）を作る。期待は実装とは別に求める。**生成物はコミットしない**（商用の mtb-pro の資料の引用を含む。無ければ `go test` が作る。mtb-pro が隣に無ければ飛ばす） |
| `verify.py` | 観測と期待を突き合わせる。`--report` で報告を書く |

駆動役は観測を書き出すだけで、合否を決めない。CLI は `internal/cmd/conformance_test.go`（`go test` で走る）、MCP は `mt-plugin-mtb-mcp/plugins/MtbMcp/t/30_conformance.t`。

**コマンド・フラグを足したら `requirements.json` の `surface` に行き先を書く**（書かないと試験が落ちる）。挙動を変えたら要件と `generate.py` を直し、MCP の側も合わせる。
