package mp4_test

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"github.com/Eyevinn/mp4ff/bits"
	"github.com/Eyevinn/mp4ff/mp4"
)

func TestSsix(t *testing.T) {
	roundTrips := []struct {
		name        string
		subSegments []mp4.SubSegment
	}{
		{
			name: "two subsegments with ranges",
			subSegments: []mp4.SubSegment{
				{Ranges: []mp4.SubSegmentRange{
					mp4.NewSubSegmentRange(1, 2),
					mp4.NewSubSegmentRange(3, 4),
				}},
				{Ranges: []mp4.SubSegmentRange{
					mp4.NewSubSegmentRange(2, 2),
					mp4.NewSubSegmentRange(5, 4),
				}},
			},
		},
		{
			name:        "no subsegments",
			subSegments: []mp4.SubSegment{},
		},
		{
			name: "single empty subsegment",
			subSegments: []mp4.SubSegment{
				{Ranges: []mp4.SubSegmentRange{}},
			},
		},
		{
			name: "mixed empty and non-empty subsegments",
			subSegments: []mp4.SubSegment{
				{Ranges: []mp4.SubSegmentRange{}},
				{Ranges: []mp4.SubSegmentRange{mp4.NewSubSegmentRange(1, 100)}},
			},
		},
	}
	for _, tc := range roundTrips {
		t.Run(tc.name, func(t *testing.T) {
			boxDiffAfterEncodeAndDecode(t, &mp4.SsixBox{SubSegments: tc.subSegments})
		})
	}

	makeRawSsix := func(boxSize uint32, words ...uint32) []byte {
		buf := make([]byte, boxSize)
		binary.BigEndian.PutUint32(buf[0:4], boxSize)
		copy(buf[4:8], "ssix")
		for i, w := range words {
			binary.BigEndian.PutUint32(buf[8+i*4:12+i*4], w)
		}
		return buf
	}

	trailer := make([]byte, 16)
	binary.BigEndian.PutUint32(trailer[0:4], 16)
	copy(trailer[4:8], "free")

	bounds := []struct {
		name    string
		box     []byte
		wantErr string
	}{
		{
			name:    "box too small (8)",
			box:     makeRawSsix(8),
			wantErr: "box is too small",
		},
		{
			name:    "box too small (15)",
			box:     makeRawSsix(15, 0),
			wantErr: "box is too small",
		},
		{
			name:    "too many subsegments",
			box:     makeRawSsix(20, 0, 2, 0),
			wantErr: "too many subsegments: 2",
		},
		{
			name: "ranges exceed box size",
			box: makeRawSsix(32,
				0, 2,
				2, uint32(mp4.NewSubSegmentRange(1, 100)), uint32(mp4.NewSubSegmentRange(2, 200)),
				2,
			),
			wantErr: "too many ranges: 2",
		},
		{
			name: "ranges leave no room for next subsegment",
			box: makeRawSsix(32,
				0, 2,
				3, uint32(mp4.NewSubSegmentRange(1, 100)), uint32(mp4.NewSubSegmentRange(2, 200)), uint32(mp4.NewSubSegmentRange(3, 300)),
			),
			wantErr: "too many ranges: 3",
		},
		{
			name:    "range crosses non-word-aligned box end",
			box:     makeRawSsix(23, 0, 1, 1),
			wantErr: "too many ranges: 1",
		},
	}

	for _, tc := range bounds {
		t.Run(tc.name, func(t *testing.T) {
			raw := append(append([]byte(nil), tc.box...), trailer...)
			sr := bits.NewFixedSliceReader(raw)
			hdr, err := mp4.DecodeHeaderSR(sr)
			if err != nil {
				t.Fatalf("DecodeHeaderSR: %v", err)
			}
			box, err := mp4.DecodeSsixSR(hdr, 0, sr)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("DecodeSsixSR = (%+v, %v), want error containing %q", box, err, tc.wantErr)
			}
			if box != nil {
				t.Fatalf("DecodeSsixSR returned non-nil box on error: %+v", box)
			}
			if sr.GetPos() > len(tc.box) {
				t.Fatalf("DecodeSsixSR read to pos %d past hdr.Size %d", sr.GetPos(), len(tc.box))
			}

			if _, err := mp4.DecodeBoxSR(0, bits.NewFixedSliceReader(raw)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("DecodeBoxSR err = %v, want error containing %q", err, tc.wantErr)
			}
			if _, err := mp4.DecodeBox(0, bytes.NewReader(raw)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("DecodeBox err = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}
