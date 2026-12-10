package cmd

import (
	"testing"

	"github.com/ideamans/mtb/internal/spec"
)

func TestIsDestructiveLooksAtTheEffectiveMethod(t *testing.T) {
	cases := []struct {
		op   *spec.Operation
		want bool
	}{
		{&spec.Operation{Method: "DELETE", Path: "/sites/{site_id}"}, true},
		{&spec.Operation{Method: "GET", Path: "/sites/{site_id}"}, false},
		{&spec.Operation{Method: "POST", Path: "/sites/{site_id}?__method=DELETE"}, true},
		{&spec.Operation{Method: "POST", Path: "/x", Body: []*spec.Param{{Name: "__METHOD"}}}, true},
		{&spec.Operation{Method: "GET", Path: "/x", Query: []*spec.Param{{Name: "__method"}}}, true},
	}
	for _, c := range cases {
		if got := isDestructive(c.op); got != c.want {
			t.Errorf("isDestructive(%s %s) = %v", c.op.Method, c.op.Path, got)
		}
	}
}
