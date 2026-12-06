package extension

import (
	"strconv"
	"strings"
)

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
