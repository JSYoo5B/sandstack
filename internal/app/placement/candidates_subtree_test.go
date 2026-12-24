package placement_test

import "github.com/JSYoo5B/sandstack/internal/app/placement"

// A suffixed group may ask for traits only and tie other groups to the subtree
// of the provider that has them.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/objects/allocation_candidate.py#L1023-L1072
func (s *CandidateSuite) TestResourcelessGroupTiesDevicesToItsSubtree() {
	const (
		fpga0  = "00000000-0000-4000-8000-0000000000f0"
		fpga10 = "00000000-0000-4000-8000-0000000000f1"
		fpga11 = "00000000-0000-4000-8000-0000000000f2"
	)
	s.provide(hostA, "", nil)
	s.provide(numaA0, hostA, nil, "HW_NUMA_ROOT")
	s.provide(numaA1, hostA, nil, "HW_NUMA_ROOT")
	s.provide(fpga0, numaA0, map[string]int{"FPGA": 1})
	s.provide(fpga10, numaA1, map[string]int{"FPGA": 1})
	s.provide(fpga11, numaA1, map[string]int{"FPGA": 1})

	candidates, _ := s.search(placement.CandidateQuery{
		Isolate: true, SameSubtrees: [][]string{{"_NUMA", "_ACCEL1", "_ACCEL2"}},
		Groups: []placement.RequestGroup{
			{Suffix: "_NUMA", Required: [][]string{{"HW_NUMA_ROOT"}}},
			{Suffix: "_ACCEL1", Resources: amounts("FPGA", 1)},
			{Suffix: "_ACCEL2", Resources: amounts("FPGA", 1)},
		},
	})

	s.Require().Len(candidates, 2)
	s.Equal([][]string{{fpga10, fpga11}, {fpga11, fpga10}}, providersOf(candidates))
	for _, candidate := range candidates {
		s.Contains(candidate.Mappings, placement.GroupMapping{Suffix: "_NUMA", Providers: []string{numaA1}})
	}
}
