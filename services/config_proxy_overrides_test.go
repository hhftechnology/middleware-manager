package services

import (
	"slices"
	"testing"
)

// TestSortAssignedBreaksTiesTheSameWay covers middlewares with equal
// priorities: whatever order they are read in, they come out in one order,
// the ones made here before those from other providers, then by name.
func TestSortAssignedBreaksTiesTheSameWay(t *testing.T) {
	want := []string{"top", "auth", "headers", "crowdsec@file", "geoblock@file", "last"}
	in := []assignedMiddleware{
		{Name: "last", Priority: 10},
		{Name: "geoblock@file", Priority: 100, External: true},
		{Name: "headers", Priority: 100},
		{Name: "crowdsec@file", Priority: 100, External: true},
		{Name: "auth", Priority: 100},
		{Name: "top", Priority: 300},
	}
	for range 20 {
		list := slices.Clone(in)
		slices.Reverse(in)
		sortAssigned(list)
		got := make([]string, len(list))
		for i, m := range list {
			got[i] = m.Name
		}
		if !slices.Equal(got, want) {
			t.Fatalf("order = %v, want %v", got, want)
		}
		in[0], in[len(in)/2] = in[len(in)/2], in[0]
	}
}
