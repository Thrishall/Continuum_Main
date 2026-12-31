package main

import (
	"reflect"
	"testing"
)

func TestComparison(t *testing.T) {
	for seed := uint64(1); seed <= 3; seed++ {
		r, err := compare(200, seed)
		if err != nil {
			t.Fatal(err)
		}
		c := r[2]
		if c.total == 0 {
			t.Fatalf("seed %d: nothing sent", seed)
		}
		if c.afterPaid+c.inDispute+c.fullToPartial+c.optedOut+c.outsideHours != 0 {
			t.Errorf("seed %d: unwanted messages: %+v", seed, c)
		}
		if c.maxWeek > 3 || r[1].maxWeek > 3 || r[1].afterPaid != 0 {
			t.Errorf("seed %d: limit broken: %+v", seed, r)
		}
		again, err := compare(200, seed)
		if err != nil || !reflect.DeepEqual(r, again) {
			t.Errorf("seed %d: not repeatable", seed)
		}
	}
}
