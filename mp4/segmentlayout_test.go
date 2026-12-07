package mp4_test

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Eyevinn/mp4ff/mp4"
	"github.com/go-test/deep"
)

// decodeTestData decodes a file from its bytes, as decodeTestFile does from its name, without
// reading its mdat boxes.
func decodeTestData(t *testing.T, data []byte, flags mp4.DecFileFlags) *mp4.File {
	t.Helper()
	f, err := mp4.DecodeFile(bytes.NewReader(data), mp4.WithDecodeMode(mp4.DecModeLazyMdat), mp4.WithDecodeFlags(flags))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// boxTypeAt returns the type of the box that starts at offset in data.
func boxTypeAt(data []byte, offset uint64) string {
	return string(data[offset+4 : offset+8])
}

// TestSegmentLayout checks the layout of test files, and that the byte ranges are those of
// the boxes in the files: the init segment ends where the next box starts, each media
// segment starts at a styp or moof box, and the segments follow each other.
func TestSegmentLayout(t *testing.T) {
	testCases := []struct {
		desc  string
		file  string
		flags mp4.DecFileFlags
		want  mp4.SegmentLayout
	}{
		{
			desc: "segments with styp",
			file: "v300_multiple_segments.mp4",
			want: mp4.SegmentLayout{
				Init: mp4.DataRange{Offset: 0, Size: 715}, TrackID: 2, Timescale: 90000,
				Segments: []mp4.SegmentRange{
					{Offset: 715, Size: 25592, DecodeTime: 0, PresentationTime: 6000, Duration: 180000},
					{Offset: 26307, Size: 36602, DecodeTime: 180000, PresentationTime: 186000, Duration: 180000},
					{Offset: 62909, Size: 37859, DecodeTime: 360000, PresentationTime: 366000, Duration: 180000},
					{Offset: 100768, Size: 38637, DecodeTime: 540000, PresentationTime: 546000, Duration: 180000},
				},
			},
		},
		{
			// The video track gives the times, with the sample durations of its trex box.
			desc: "video and audio track in one segment",
			file: "prog_8s_dec_dashinit.mp4",
			want: mp4.SegmentLayout{
				Init: mp4.DataRange{Offset: 0, Size: 1262}, TrackID: 2, Timescale: 90000,
				Segments: []mp4.SegmentRange{
					{Offset: 1262, Size: 187518, DecodeTime: 0, PresentationTime: 6000, Duration: 720000},
				},
			},
		},
		{
			desc:  "one segment for each moof",
			file:  "prog_8s_dec_dashinit.mp4",
			flags: mp4.DecStartOnMoof,
			want: mp4.SegmentLayout{
				Init: mp4.DataRange{Offset: 0, Size: 1262}, TrackID: 2, Timescale: 90000,
				Segments: []mp4.SegmentRange{
					{Offset: 1262, Size: 111649, DecodeTime: 0, PresentationTime: 6000, Duration: 450000},
					{Offset: 112911, Size: 75869, DecodeTime: 450000, PresentationTime: 456000, Duration: 270000},
				},
			},
		},
		{
			// The free box after the moov box is in the init segment. The sidx box is after it.
			desc: "audio file with a sidx box",
			file: "bbb5s_aac_sidx.mp4",
			want: mp4.SegmentLayout{
				Init: mp4.DataRange{Offset: 0, Size: 815}, TrackID: 3, Timescale: 48000,
				Segments: []mp4.SegmentRange{
					{Offset: 883, Size: 32044, DecodeTime: 0, PresentationTime: 0, Duration: 95232},
					{Offset: 32927, Size: 31928, DecodeTime: 95232, PresentationTime: 95232, Duration: 96256},
					{Offset: 64855, Size: 16326, DecodeTime: 191488, PresentationTime: 191488, Duration: 49152},
				},
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			f := decodeTestData(t, data, tc.flags)
			got, err := f.SegmentLayout()
			if err != nil {
				t.Fatal(err)
			}
			if diff := deep.Equal(got, &tc.want); diff != nil {
				t.Errorf("layout: %v", diff)
			}
			if moovEnd := f.Moov.StartPos + f.Moov.Size(); boxTypeAt(data, f.Moov.StartPos) != "moov" || moovEnd > got.Init.Size {
				t.Errorf("init segment of %d bytes does not hold the moov box, which ends at %d", got.Init.Size, moovEnd)
			}
			if boxType := boxTypeAt(data, got.Init.Size); boxType == "moov" || boxType == "ftyp" {
				t.Errorf("a %s box follows the init segment", boxType)
			}
			for i, seg := range got.Segments {
				if boxType := boxTypeAt(data, seg.Offset); boxType != "styp" && boxType != "moof" {
					t.Errorf("segment %d starts at a %s box", i, boxType)
				}
				end := seg.Offset + seg.Size
				if i+1 < len(got.Segments) {
					if next := got.Segments[i+1].Offset; end != next {
						t.Errorf("segment %d ends at %d, but segment %d starts at %d", i, end, i+1, next)
					}
				} else if end != uint64(len(data)) {
					t.Errorf("last segment ends at %d, the file has %d bytes", end, len(data))
				}
			}
		})
	}
}

// TestSegmentLayoutWithStypAndSidx checks that a segment starts at its styp box and holds all the sidx boxes
// after it, so that each segment ends where the next one starts, also with DecStartOnMoof.
func TestSegmentLayoutWithStypAndSidx(t *testing.T) {
	file, err := os.ReadFile("testdata/v300_multiple_segments.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for _, flags := range []mp4.DecFileFlags{mp4.DecNoFlags, mp4.DecStartOnMoof} {
		for nrSidx := 0; nrSidx <= 2; nrSidx++ {
			t.Run(fmt.Sprintf("flags %d, %d sidx boxes", flags, nrSidx), func(t *testing.T) {
				data := withSidxBoxesAfterStyp(t, file, nrSidx)
				got, err := decodeTestData(t, data, flags).SegmentLayout()
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Segments) != 4 {
					t.Fatalf("got %d segments, want 4", len(got.Segments))
				}
				for i, seg := range got.Segments {
					if boxType := boxTypeAt(data, seg.Offset); boxType != "styp" {
						t.Errorf("segment %d starts at a %s box, want styp", i, boxType)
					}
					next := uint64(len(data))
					if i+1 < len(got.Segments) {
						next = got.Segments[i+1].Offset
					}
					if end := seg.Offset + seg.Size; end != next {
						t.Errorf("segment %d ends at %d, want %d", i, end, next)
					}
				}
			})
		}
	}
}

// TestSegmentLayoutAgainstSidx checks the layout of a file against the sidx box that the
// file has: the same offsets, sizes, durations and timescale.
func TestSegmentLayoutAgainstSidx(t *testing.T) {
	f, _ := decodeTestFile(t, "testdata/bbb5s_aac_sidx.mp4", mp4.WithDecodeMode(mp4.DecModeLazyMdat))
	sidx := f.Sidx
	if sidx == nil {
		t.Fatal("no sidx box in the file")
	}
	layout, err := f.SegmentLayout()
	if err != nil {
		t.Fatal(err)
	}
	if layout.Timescale != sidx.Timescale {
		t.Errorf("timescale %d, the sidx box has %d", layout.Timescale, sidx.Timescale)
	}
	if len(layout.Segments) != len(sidx.SidxRefs) {
		t.Fatalf("%d segments, the sidx box has %d references", len(layout.Segments), len(sidx.SidxRefs))
	}
	offset := sidx.AnchorPoint + sidx.FirstOffset
	for i, ref := range sidx.SidxRefs {
		seg := layout.Segments[i]
		if seg.Offset != offset || seg.Size != uint64(ref.ReferencedSize) || seg.Duration != uint64(ref.SubSegmentDuration) {
			t.Errorf("segment %d: %d bytes at %d with duration %d, the sidx box has %d bytes at %d with duration %d",
				i, seg.Size, seg.Offset, seg.Duration, ref.ReferencedSize, offset, ref.SubSegmentDuration)
		}
		offset += uint64(ref.ReferencedSize)
	}
}

// TestSegmentLayoutKeepsFile checks that the file is not changed: the samples that take their
// duration from the trex box keep their duration 0 in the trun box, and a second call gives
// the same layout.
func TestSegmentLayoutKeepsFile(t *testing.T) {
	f, _ := decodeTestFile(t, "testdata/prog_8s_dec_dashinit.mp4", mp4.WithDecodeMode(mp4.DecModeLazyMdat))
	trun := f.Segments[0].Fragments[0].Moof.Traf.Trun
	if trun.HasSampleDuration() {
		t.Fatal("the trun box of the test file has sample durations")
	}
	before := append([]mp4.Sample{}, trun.Samples...)
	nrBoxes := len(f.Children)
	first, err := f.SegmentLayout()
	if err != nil {
		t.Fatal(err)
	}
	if first.Segments[0].Duration == 0 {
		t.Fatal("segment without duration")
	}
	if diff := deep.Equal(trun.Samples, before); diff != nil {
		t.Errorf("samples of the trun box changed: %v", diff)
	}
	if f.Sidx != nil || len(f.Children) != nrBoxes {
		t.Errorf("the boxes of the file changed: %d top-level boxes, there were %d", len(f.Children), nrBoxes)
	}
	second, err := f.SegmentLayout()
	if err != nil {
		t.Fatal(err)
	}
	if diff := deep.Equal(second, first); diff != nil {
		t.Errorf("second layout differs: %v", diff)
	}
}

// TestSegmentLayoutWithoutTfdt checks that fragments without tfdt box start where the
// samples before them end.
func TestSegmentLayoutWithoutTfdt(t *testing.T) {
	data, err := os.ReadFile("testdata/v300_multiple_segments.mp4")
	if err != nil {
		t.Fatal(err)
	}
	want, err := decodeTestData(t, data, mp4.DecNoFlags).SegmentLayout()
	if err != nil {
		t.Fatal(err)
	}
	// One tfdt box for each segment: withBoxRenamed takes the first one that is left.
	for range want.Segments {
		data = withBoxRenamed(t, data, "tfdt")
	}
	f := decodeTestData(t, data, mp4.DecNoFlags)
	for i, seg := range f.Segments {
		if seg.Fragments[0].Moof.Traf.Tfdt != nil {
			t.Fatalf("segment %d still has a tfdt box", i)
		}
	}
	got, err := f.SegmentLayout()
	if err != nil {
		t.Fatal(err)
	}
	if diff := deep.Equal(got, want); diff != nil {
		t.Errorf("layout without tfdt boxes differs: %v", diff)
	}
}

const (
	layoutAudioTimescale = 48000
	layoutVideoTimescale = 90000
)

// layoutTestSample returns a sample of size bytes for a test fragment.
func layoutTestSample(decodeTime uint64, dur uint32, cto int32, size int) mp4.FullSample {
	return mp4.FullSample{
		Sample:     mp4.Sample{Flags: mp4.SyncSampleFlags, Dur: dur, Size: uint32(size), CompositionTimeOffset: cto},
		DecodeTime: decodeTime,
		Data:       make([]byte, size),
	}
}

// layoutTestFile returns a file with an audio track (ID 1) before a video track (ID 2), and
// three fragments: audio and video, then audio only, then video only.
func layoutTestFile(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(layoutAudioTimescale, "audio", "und")
	init.AddEmptyTrack(layoutVideoTimescale, "video", "und")
	if err := init.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	both, err := mp4.CreateMultiTrackFragment(1, []uint32{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []struct {
		trackID uint32
		sample  mp4.FullSample
	}{
		{1, layoutTestSample(4800, 1024, 0, 10)},
		{1, layoutTestSample(5824, 1024, 0, 10)},
		{2, layoutTestSample(9000, 3000, 1500, 30)},
		{2, layoutTestSample(12000, 3000, 0, 20)},
	} {
		if err := both.AddFullSampleToTrack(s.sample, s.trackID); err != nil {
			t.Fatal(err)
		}
	}
	if err := both.Encode(&buf); err != nil {
		t.Fatal(err)
	}
	addDefragFragment(t, &buf, 2, 1, []mp4.FullSample{layoutTestSample(6848, 1024, 0, 10)})
	addDefragFragment(t, &buf, 3, 2, []mp4.FullSample{layoutTestSample(15000, 4500, 0, 40)})
	return buf.Bytes()
}

// TestSegmentLayoutPresentationTime checks that the presentation time of a segment is the earliest one of its
// samples, in all its fragments, that it can be negative, and that UpdateSidx writes it as the earliest
// presentation time, or returns an error for a negative one.
func TestSegmentLayoutPresentationTime(t *testing.T) {
	testCases := []struct {
		desc      string
		fragments [][]mp4.FullSample
		want      int64
	}{
		{
			desc:      "no composition time offset",
			fragments: [][]mp4.FullSample{{layoutTestSample(9000, 3000, 0, 10), layoutTestSample(12000, 3000, 0, 10)}},
			want:      9000,
		},
		{
			// As in an open GOP: the pictures after the first one in decode order are presented before it.
			desc: "first sample is not the earliest",
			fragments: [][]mp4.FullSample{{
				layoutTestSample(9000, 3000, 9000, 10),
				layoutTestSample(12000, 3000, 0, 10),
				layoutTestSample(15000, 3000, 0, 10),
			}},
			want: 12000,
		},
		{
			desc: "earliest sample in the second fragment",
			fragments: [][]mp4.FullSample{
				{layoutTestSample(9000, 3000, 9000, 10)},
				{layoutTestSample(12000, 3000, -1000, 10), layoutTestSample(15000, 3000, 0, 10)},
			},
			want: 11000,
		},
		{
			desc:      "negative composition time offset at decode time 0",
			fragments: [][]mp4.FullSample{{layoutTestSample(0, 3000, -1500, 10), layoutTestSample(3000, 3000, 0, 10)}},
			want:      -1500,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			var buf bytes.Buffer
			init := mp4.CreateEmptyInit()
			init.AddEmptyTrack(layoutVideoTimescale, "video", "und")
			if err := init.Encode(&buf); err != nil {
				t.Fatal(err)
			}
			for i, samples := range tc.fragments {
				addDefragFragment(t, &buf, uint32(i+1), 1, samples)
			}
			f := decodeTestData(t, buf.Bytes(), mp4.DecNoFlags)
			got, err := f.SegmentLayout()
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Segments) != 1 {
				t.Fatalf("got %d segments, want 1", len(got.Segments))
			}
			seg := got.Segments[0]
			if seg.PresentationTime != tc.want {
				t.Errorf("presentation time %d, want %d", seg.PresentationTime, tc.want)
			}
			if want := tc.fragments[0][0].DecodeTime; seg.DecodeTime != want {
				t.Errorf("decode time %d, want %d", seg.DecodeTime, want)
			}
			err = f.UpdateSidx(true, true)
			if tc.want < 0 {
				if err == nil || !strings.Contains(err.Error(), "negative") {
					t.Errorf("error %v, want one for a negative time", err)
				}
				if f.Sidx != nil {
					t.Errorf("the file got a sidx box")
				}
				if err := f.UpdateSidx(true, false); err != nil || f.Sidx == nil {
					t.Errorf("without earliest presentation time: error %v, sidx box %v", err, f.Sidx)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Sidx.EarliestPresentationTime; got != uint64(tc.want) {
				t.Errorf("earliest presentation time of the sidx box %d, want %d", got, tc.want)
			}
		})
	}
}

// TestSegmentLayoutReferenceTrack checks which track gives the times: a video track before
// an earlier audio track, then an audio track, then the first track.
func TestSegmentLayoutReferenceTrack(t *testing.T) {
	data := layoutTestFile(t)
	handlerOf := func(f *mp4.File, trackNr int) *mp4.HdlrBox {
		return f.Moov.Traks[trackNr].Mdia.Hdlr
	}

	t.Run("video track", func(t *testing.T) {
		f := decodeTestData(t, data, mp4.DecStartOnMoof)
		got, err := f.SegmentLayout()
		if err != nil {
			t.Fatal(err)
		}
		if got.TrackID != 2 || got.Timescale != layoutVideoTimescale {
			t.Fatalf("reference track %d with timescale %d, want the video track 2", got.TrackID, got.Timescale)
		}
		// The second segment has no video sample: it starts at the end of the video samples before it.
		wantTimes := []mp4.SegmentRange{
			{DecodeTime: 9000, PresentationTime: 10500, Duration: 6000},
			{DecodeTime: 15000, PresentationTime: 15000, Duration: 0},
			{DecodeTime: 15000, PresentationTime: 15000, Duration: 4500},
		}
		if len(got.Segments) != len(wantTimes) {
			t.Fatalf("got %d segments, want %d", len(got.Segments), len(wantTimes))
		}
		for i, want := range wantTimes {
			seg := got.Segments[i]
			want.Offset, want.Size = seg.Offset, seg.Size
			if seg != want {
				t.Errorf("segment %d: %+v, want %+v", i, seg, want)
			}
		}
	})
	t.Run("audio track", func(t *testing.T) {
		f := decodeTestData(t, data, mp4.DecStartOnMoof)
		handlerOf(f, 1).HandlerType = "text"
		got, err := f.SegmentLayout()
		if err != nil {
			t.Fatal(err)
		}
		if got.TrackID != 1 || got.Timescale != layoutAudioTimescale {
			t.Fatalf("reference track %d with timescale %d, want the audio track 1", got.TrackID, got.Timescale)
		}
		if seg := got.Segments[1]; seg.DecodeTime != 6848 || seg.Duration != 1024 {
			t.Errorf("second segment at %d with duration %d, want 6848 and 1024", seg.DecodeTime, seg.Duration)
		}
	})
	t.Run("first track", func(t *testing.T) {
		f := decodeTestData(t, data, mp4.DecStartOnMoof)
		handlerOf(f, 0).HandlerType = "text"
		handlerOf(f, 1).HandlerType = "subt"
		got, err := f.SegmentLayout()
		if err != nil {
			t.Fatal(err)
		}
		if got.TrackID != 1 {
			t.Errorf("reference track %d, want the first track 1", got.TrackID)
		}
	})
}

func TestSegmentLayoutErrors(t *testing.T) {
	testCases := []struct {
		desc      string
		file      string
		renameBox string // a box type to take out of the file, if not empty
		wantErr   string
	}{
		{desc: "progressive file", file: "prog_8s.mp4", wantErr: "not fragmented"},
		{desc: "media segment without init segment", file: "1.m4s", wantErr: "init segment"},
		{desc: "no tkhd box", file: "v300_multiple_segments.mp4", renameBox: "tkhd", wantErr: "tkhd"},
		{desc: "no mdhd box", file: "v300_multiple_segments.mp4", renameBox: "mdhd", wantErr: "mdhd"},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			if tc.renameBox != "" {
				data = withBoxRenamed(t, data, tc.renameBox)
			}
			f := decodeTestData(t, data, mp4.DecNoFlags)
			if _, err := f.SegmentLayout(); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %v, want one with %q", err, tc.wantErr)
			}
		})
	}
}
