package extension

import (
	"regexp"
	"strconv"
	"strings"
)

var versionPattern = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,2}(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// ValidVersion は版の形（0.4.0・v1.2・1.0.0-beta.1 など。semver に近いもの）かです。
// 版は一覧や確認に出すので、それ以外の文字（制御文字など）を通さない。
func ValidVersion(s string) bool { return len(s) <= 64 && versionPattern.MatchString(s) }

// ParseVersion は "v0.4.1" や "0.4.1-rc1" を [0 4 1] にします。読めなければ nil。
// 比べるのは数字の3つだけです（拡張の requires.mtb と、更新の有無の判断に使う）。
func ParseVersion(s string) []int {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return nil
	}
	out := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil
		}
		out[i] = n
	}
	return out
}

// CompareVersions は a と b を比べます（a<b なら -1、等しければ 0、a>b なら 1）。読めないものは最も古いとみなします。
func CompareVersions(a, b string) int {
	va, vb := ParseVersion(a), ParseVersion(b)
	switch {
	case va == nil && vb == nil:
		return 0
	case va == nil:
		return -1
	case vb == nil:
		return 1
	}
	for i := 0; i < 3; i++ {
		if va[i] != vb[i] {
			if va[i] < vb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}
