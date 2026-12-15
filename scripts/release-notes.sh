#!/bin/sh
# CHANGELOG.md から1つの版の節を取り出す（見出しの行は除く）。
#   scripts/release-notes.sh 1.0.1 > notes.md
# 節が無いか空なら終了コード 1。リリースワークフローが GitHub Releases の本文に使う。
set -eu
v="${1#v}"
notes=$(awk -v v="$v" '
  /^## \[/ { if (on) exit; if (index($0, "## [" v "]") == 1) { on = 1; next } }
  on { print }
' "$(dirname "$0")/../CHANGELOG.md" | sed -e :a -e '/^\n*$/{$d;N;ba' -e '}')
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
  echo "CHANGELOG.md に版 $v の節がありません" >&2
  exit 1
fi
printf '%s\n' "$notes"
