package mp4_test

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/Eyevinn/mp4ff/bits"
	"github.com/Eyevinn/mp4ff/mp4"
)

func TestSsix(t *testing.T) {
	ssix := mp4.SsixBox{}
	ss := mp4.SubSegment{
		Ranges: []mp4.SubSegmentRange{
			mp4.NewSubSegmentRange(1, 2),
			mp4.NewSubSegmentRange(3, 4),
		}}
	ssix.SubSegments = append(ssix.SubSegments, ss)
	ss = mp4.SubSegment{
		Ranges: []mp4.SubSegmentRange{
			mp4.NewSubSegmentRange(2, 2),
			mp4.NewSubSegmentRange(5, 0), // Size 0 in the last range means the rest of the segment
		}}
	ssix.SubSegments = append(ssix.SubSegments, ss)
	boxDiffAfterEncodeAndDecode(t, &ssix)
}

func TestDecodeSsixSRErrors(t *testing.T) {
	cases := []struct {
		name    string
		size    uint64
		words   []uint32 // Payload, possibly followed by data after the box
		wantErr string
	}{
		{"too small box", 15, []uint32{0, 0}, "box is too small"},
		{"one range", 28, []uint32{0, 1, 1, 0x01000001, 0x02000000}, "too few ranges: 1"},
		{"ranges beyond box end", 40, []uint32{0, 2, 2, 0x01000001, 0x02000001, 3, 0x01000001, 0x02000001, 0x03000001},
			"too many ranges: 3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var data []byte
			for _, w := range c.words {
				data = binary.BigEndian.AppendUint32(data, w)
			}
			hdr := mp4.BoxHeader{Name: "ssix", Size: c.size, Hdrlen: 8}
			_, err := mp4.DecodeSsixSR(hdr, 0, bits.NewFixedSliceReader(data))
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("got error %v, want %q", err, c.wantErr)
			}
		})
	}
}
