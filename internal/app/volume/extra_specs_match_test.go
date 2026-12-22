package volume

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/scheduler/filters/extra_specs_ops.py
func TestMatchExtraSpecOperators(t *testing.T) {
	nested := map[string]any{"qos": true}

	for _, test := range []struct {
		capability  any
		requirement string
		want        bool
		fails       bool
	}{
		{capability: "lvm", requirement: "lvm", want: true},
		{capability: "lvm", requirement: "lvm extra"},
		{capability: 10, requirement: "10"},
		{capability: "lvm", requirement: "<all-in> lvm"},
		{capability: "lvm", requirement: ""},
		{capability: 10, requirement: "= 9", want: true},
		{capability: 10, requirement: "= 11"},
		{capability: 10, requirement: "== 10", want: true},
		{capability: 10, requirement: "!= 10"},
		{capability: 10, requirement: ">= 10", want: true},
		{capability: 10, requirement: "<= 9"},
		{capability: 10, requirement: "< 11"},
		{capability: true, requirement: "== 1", want: true},
		{capability: "lvm", requirement: ">= 1"},
		{capability: 10, requirement: ">= x"},
		{capability: nested, requirement: ">= 1", fails: true},
		{capability: "b", requirement: "s== b", want: true},
		{capability: 10, requirement: "s== 10"},
		{capability: "b", requirement: "s!= b"},
		{capability: 10, requirement: "s!= 10", want: true},
		{capability: "b", requirement: "s> a", want: true},
		{capability: "b", requirement: "s>= b", want: true},
		{capability: "b", requirement: "s< c", want: true},
		{capability: "b", requirement: "s<= a"},
		{capability: 10, requirement: "s< 2", fails: true},
		{capability: "iSCSI", requirement: "<in> SCSI", want: true},
		{capability: "iSCSI", requirement: "<in> FC"},
		{capability: nested, requirement: "<in> qos", want: true},
		{capability: true, requirement: "<in> True", fails: true},
		{capability: true, requirement: "<is> yes", want: true},
		{capability: false, requirement: "<is> True"},
		{capability: "b", requirement: "<or> a <or> b", want: true},
		{capability: "c", requirement: "<or> a <or> b"},
		{capability: "b", requirement: "<or>", fails: true},
		{capability: nil, requirement: "<or> a"},
		{capability: "b", requirement: "s=="},
	} {
		t.Run(test.requirement, func(t *testing.T) {
			matched, err := matchExtraSpec(test.capability, test.requirement)

			assert.Equal(t, test.fails, err != nil, "%v", err)
			assert.Equal(t, test.want, matched)
		})
	}
}
