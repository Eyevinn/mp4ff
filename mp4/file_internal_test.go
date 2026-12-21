package mp4

import "testing"

// TestSidxSegmentStarts checks segments in any order, segment numbers past the last reference, an index reference
// that ends the segments of its sidx, and a sidx added after the first lookup.
func TestSidxSegmentStarts(t *testing.T) {
	media := SidxRef{ReferencedSize: 100}
	index := SidxRef{ReferenceType: 1, ReferencedSize: 50}
	sidxs := []*SidxBox{{AnchorPoint: 1000, SidxRefs: []SidxRef{media, media, index, media}}}
	var starts sidxSegmentStarts
	check := func(segment int, pos uint64, want bool) {
		t.Helper()
		if got := starts.startsAt(sidxs, segment, pos); got != want {
			t.Errorf("segment %d at %d: got %t, want %t", segment, pos, got, want)
		}
	}
	check(1, 1100, true)
	check(0, 1000, true)
	check(0, 1100, false)
	check(2, 1200, false)
	sidxs = append(sidxs, &SidxBox{AnchorPoint: 5000, SidxRefs: []SidxRef{media}})
	check(2, 5000, true)
	check(3, 5100, false)
}
