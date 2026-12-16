package budget

import (
	"maps"
	"slices"
	"testing"
	"time"
)

func TestAllocate(t *testing.T) {
	standard := Limits{Total: 12, Tier: map[string]int{"general": 7, "docker": 3, "deploy": 2}}
	general := func(l int) Limits { return Limits{Total: 12, Tier: map[string]int{"general": l}} }
	gen := func(repo string) Key { return Key{repo, "general"} }
	dep := func(repo string) Key { return Key{repo, "deploy"} }
	older, newer := time.Unix(1, 0), time.Unix(2, 0)

	for _, tt := range []struct {
		name     string
		limits   Limits
		pools    []Pool
		start    []Key
		capacity map[Key]int
	}{
		{"one idle pool is offered every slot", standard,
			[]Pool{{Key: gen("a")}, {Key: dep("b")}},
			nil, map[Key]int{gen("a"): 7, dep("b"): 2}},
		{"idle pools share the free slots", standard,
			[]Pool{{Key: gen("a")}, {Key: gen("b")}, {Key: gen("c")}},
			nil, map[Key]int{gen("a"): 2, gen("b"): 2, gen("c"): 2}},
		{"every pool is offered at least one free slot", general(2),
			[]Pool{{Key: gen("a"), Assigned: 1, Occupied: 1, Served: 1}, {Key: gen("b")}, {Key: gen("c")}},
			nil, map[Key]int{gen("a"): 2, gen("b"): 1, gen("c"): 1}},
		{"starts what was assigned", standard,
			[]Pool{{Key: gen("a"), Assigned: 3, WaitingSince: older}},
			[]Key{gen("a"), gen("a"), gen("a")}, map[Key]int{gen("a"): 7}},
		{"a full tier offers nothing new", standard,
			[]Pool{{Key: gen("a"), Assigned: 7, Occupied: 7, Served: 7}, {Key: gen("b")}},
			nil, map[Key]int{gen("a"): 7, gen("b"): 0}},
		{"the longest wait goes first", standard,
			[]Pool{{Key: gen("a"), Assigned: 5, WaitingSince: newer}, {Key: gen("b"), Assigned: 5, WaitingSince: older}},
			[]Key{gen("b"), gen("b"), gen("b"), gen("b"), gen("b"), gen("a"), gen("a")},
			map[Key]int{gen("a"): 5, gen("b"): 5}},
		{"a full tier does not block another", standard,
			[]Pool{{Key: gen("a"), Assigned: 8, Occupied: 7, Served: 7, WaitingSince: older}, {Key: dep("b"), Assigned: 1, WaitingSince: newer}},
			[]Key{dep("b")}, map[Key]int{gen("a"): 8, dep("b"): 2}},
		{"the total limit binds", Limits{Total: 2, Tier: standard.Tier},
			[]Pool{{Key: gen("a"), Assigned: 2, WaitingSince: older}, {Key: dep("b"), Assigned: 1, WaitingSince: newer}},
			[]Key{gen("a"), gen("a")}, map[Key]int{gen("a"): 2, dep("b"): 1}},
		{"more running than a lowered limit", general(2),
			[]Pool{{Key: gen("a"), Assigned: 5, Occupied: 5, Served: 5}, {Key: gen("b"), Assigned: 1, WaitingSince: older}},
			nil, map[Key]int{gen("a"): 5, gen("b"): 1}},
		{"a finished runner still serves its job until GitHub reports it", standard,
			[]Pool{{Key: gen("a"), Assigned: 1, Occupied: 0, Served: 1}},
			nil, map[Key]int{gen("a"): 8}},
		{"a runner that is shutting down holds a slot but serves nothing", general(2),
			[]Pool{{Key: gen("a"), Assigned: 2, Occupied: 1, Served: 0, WaitingSince: older}},
			[]Key{gen("a")}, map[Key]int{gen("a"): 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			start, capacity := Allocate(tt.limits, tt.pools)
			if !slices.Equal(start, tt.start) {
				t.Errorf("start = %v, want %v", start, tt.start)
			}
			if !maps.Equal(capacity, tt.capacity) {
				t.Errorf("capacity = %v, want %v", capacity, tt.capacity)
			}
		})
	}
}
