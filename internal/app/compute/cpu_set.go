package compute

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/integers"
)

// ErrCPUSetExpression is a CPU set Nova's API does not expect to be malformed.
var ErrCPUSetExpression = errors.New("invalid CPU set expression")

type cpuRange struct{ first, last int }

// cpuSet holds sorted, separate ranges, so a wide range costs no memory.
type cpuSet []cpuRange

func newCPUSet(ranges ...cpuRange) cpuSet {
	ranges = slices.Clone(ranges)
	slices.SortFunc(ranges, func(a, b cpuRange) int { return cmp.Compare(a.first, b.first) })
	var set cpuSet
	for _, next := range ranges {
		if next.first > next.last {
			continue
		}
		if len(set) > 0 && next.first-1 <= set[len(set)-1].last {
			set[len(set)-1].last = max(set[len(set)-1].last, next.last)
			continue
		}
		set = append(set, next)
	}
	return set
}

func flavorCPUs(vcpus int) cpuSet { return newCPUSet(cpuRange{0, vcpus - 1}) }

func (s cpuSet) minus(other cpuSet) cpuSet {
	var left cpuSet
	for _, current := range s {
		covered := false
		for _, removed := range other {
			if removed.last < current.first || removed.first > current.last {
				continue
			}
			if removed.first > current.first {
				left = append(left, cpuRange{current.first, removed.first - 1})
			}
			if removed.last >= current.last {
				covered = true
				break
			}
			current.first = removed.last + 1
		}
		if !covered {
			left = append(left, current)
		}
	}
	return left
}

func (s cpuSet) within(other cpuSet) bool { return len(s.minus(other)) == 0 }

// String writes the set as Python prints one.
func (s cpuSet) String() string {
	var numbers []string
	for _, item := range s {
		for cpu := item.first; cpu <= item.last; cpu++ {
			numbers = append(numbers, strconv.Itoa(cpu))
		}
	}
	return "{" + strings.Join(numbers, ", ") + "}"
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L342-L401
func parseCPUSet(spec string) (cpuSet, error) {
	var included, excluded []cpuRange
	for _, rule := range strings.Split(spec, ",") {
		rule = strings.TrimSpace(rule)
		if rule == "" {
			continue
		}
		rule, exclude := strings.CutPrefix(rule, "^")
		first, last, ranged := strings.Cut(rule, "-")
		if !ranged {
			last = first
		}
		start, startOK := pythonInt(first)
		end, endOK := pythonInt(last)
		if !startOK || !endOK || start > end {
			return nil, ErrCPUSetExpression
		}
		if exclude {
			excluded = append(excluded, cpuRange{start, end})
		} else {
			included = append(included, cpuRange{start, end})
		}
	}
	return newCPUSet(included...).minus(newCPUSet(excluded...)), nil
}

// parseCPUMask reads a mask that may only name the CPUs to leave out.
func parseCPUMask(mask string, vcpus int) (cpuSet, error) {
	if strings.HasPrefix(strings.TrimSpace(mask), "^") {
		mask = "0-" + strconv.Itoa(vcpus-1) + "," + mask
	}
	return parseCPUSet(mask)
}

// pythonInt reads value as Python's int does, limited to the machine range.
func pythonInt(value string) (int, bool) {
	text, ok := integers.Parse(value)
	if !ok {
		return 0, false
	}
	number, _ := strconv.Atoi(text)
	return number, true
}
