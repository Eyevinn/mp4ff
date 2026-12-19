package mp4_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Eyevinn/mp4ff/bits"
	"github.com/Eyevinn/mp4ff/mp4"
	"github.com/go-test/deep"
)

func TestMediaSegmentFragmentation(t *testing.T) {

	trex := &mp4.TrexBox{
		TrackID: 2,
	}

	inFile := "testdata/1.m4s"
	inFileGoldenDumpPath := "testdata/golden_1_m4s_dump.txt"
	goldenFragPath := "testdata/golden_1_frag.m4s"
	goldenFragDumpPath := "testdata/golden_1_frag_m4s_dump.txt"
	fd, err := os.Open(inFile)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()

	f, err := mp4.DecodeFile(fd)
	if err != io.EOF && err != nil {
		t.Error(err)
	}
	if len(f.Segments) != 1 {
		t.Errorf("Not exactly one mediasegment")
	}

	var bufInSeg bytes.Buffer
	f.EncOptimize = mp4.OptimizeNone // Avoid trun optimization
	f.FragEncMode = mp4.EncModeBoxTree
	err = f.Encode(&bufInSeg)
	if err != nil {
		t.Error(err)
	}

	inSeg, err := os.ReadFile(inFile)
	if err != nil {
		t.Fatal(err)
	}

	diff := deep.Equal(inSeg, bufInSeg.Bytes())
	if diff != nil {
		t.Errorf("Written segment differs from %s", inFile)
	}

	err = compareOrUpdateInfo(t, f, inFileGoldenDumpPath)

	if err != nil {
		t.Error(err)
	}

	mediaSegment := f.Segments[0]
	var timeScale uint64 = 90000
	var duration uint32 = 45000

	fragments, err := mediaSegment.Fragmentify(timeScale, trex, duration)
	if err != nil {
		t.Errorf("Fragmentation went wrong")
	}
	if len(fragments) != 4 {
		t.Errorf("%d fragments instead of 4", len(fragments))
	}

	var bufFrag bytes.Buffer
	fragmentedSegment := mp4.NewMediaSegment()
	fragmentedSegment.EncOptimize = mp4.OptimizeTrun
	fragmentedSegment.Styp = f.Segments[0].Styp
	fragmentedSegment.Fragments = fragments

	err = fragmentedSegment.Encode(&bufFrag)
	if err != nil {
		t.Error(err)
	}

	err = compareOrUpdateInfo(t, fragmentedSegment, goldenFragDumpPath)
	if err != nil {
		t.Error(err)
	}

	if *update {
		err = writeGolden(t, goldenFragPath, bufFrag.Bytes())
		if err != nil {
			t.Error(err)
		}
	} else {
		goldenFrag, err := os.ReadFile(goldenFragPath)
		if err != nil {
			t.Error(err)
		}
		diff := deep.Equal(goldenFrag, bufFrag.Bytes())
		if diff != nil {
			t.Errorf("Generated dump different from %s", goldenFragPath)
		}
	}
}

func TestFragmentifyOwnsData(t *testing.T) {
	data, err := os.ReadFile("testdata/1.m4s")
	if err != nil {
		t.Fatal(err)
	}
	f, err := mp4.DecodeFileSR(bits.NewFixedSliceReader(data))
	if err != nil {
		t.Fatal(err)
	}
	fragments, err := f.Segments[0].Fragmentify(90000, nil, 45000)
	if err != nil {
		t.Fatal(err)
	}
	want := make([][]byte, len(fragments))
	for i, frag := range fragments {
		want[i] = encodeFragment(t, frag)
	}
	clear(data)
	for i, frag := range fragments {
		if !bytes.Equal(encodeFragment(t, frag), want[i]) {
			t.Errorf("fragment %d changed after overwriting the input", i)
		}
		capacity := cap(frag.Mdat.Data)
		if err := frag.Reset(1); err != nil {
			t.Fatal(err)
		}
		if cap(frag.Mdat.Data) != capacity {
			t.Errorf("fragment %d lost its payload storage after Reset", i)
		}
	}
}

func TestFragmentifyReusesSamples(t *testing.T) {
	want := fullSamplesFixture("contiguous", 4, 0)
	seg := mp4.NewMediaSegment()
	for _, samples := range [][]mp4.FullSample{want[:3], want[3:]} {
		frag, err := mp4.CreateFragment(1, 1)
		if err != nil {
			t.Fatal(err)
		}
		frag.AddFullSamples(samples)
		seg.AddFragment(frag)
	}
	out, err := seg.Fragmentify(90000, nil, ^uint32(0))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("got %d fragments, want 1", len(out))
	}
	got, err := out[0].GetFullSamples(nil)
	if err != nil {
		t.Fatal(err)
	}
	compareFullSamples(t, got, want)
}

func TestFragmentifySelectedTrack(t *testing.T) {
	want := fullSamplesFixture("contiguous", 3, 9000)
	seg := mp4.NewMediaSegment()
	first, err := mp4.CreateFragment(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	first.AddFullSample(want[0])
	seg.AddFragment(first)
	second, err := mp4.CreateMultiTrackFragment(2, []uint32{2, 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range want[1:] {
		if err := second.AddFullSampleToTrack(sample, 1); err != nil {
			t.Fatal(err)
		}
	}
	seg.AddFragment(second)

	trex := &mp4.TrexBox{TrackID: 1}
	out, err := seg.Fragmentify(90000, trex, 2*want[0].Dur)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 {
		t.Fatalf("got %d fragments, want 2", len(out))
	}
	for i, samples := range [][]mp4.FullSample{want[:2], want[2:]} {
		got, err := out[i].GetFullSamples(trex)
		if err != nil {
			t.Fatal(err)
		}
		compareFullSamples(t, got, samples)
	}
}

func TestFragmentifyAllocations(t *testing.T) {
	allocs := func(nrSamples int) float64 {
		frag, err := mp4.CreateFragment(1, 1)
		if err != nil {
			t.Fatal(err)
		}
		frag.AddFullSamples(fullSamplesFixture("contiguous", nrSamples, 0))
		seg := mp4.NewMediaSegment()
		seg.AddFragment(frag)
		return testing.AllocsPerRun(10, func() {
			if _, err := seg.Fragmentify(90000, nil, ^uint32(0)); err != nil {
				t.Fatal(err)
			}
		})
	}
	one, many := allocs(1), allocs(64)
	if many > one+2 {
		t.Errorf("Fragmentify allocations grow with sample count: %.0f for one sample, %.0f for 64", one, many)
	}
}

func TestDoubleDecodeEncodeOptimize(t *testing.T) {
	inFile := "testdata/1.m4s"

	fd, err := os.Open(inFile)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()

	enc1 := decodeEncode(t, fd, mp4.OptimizeTrun)
	buf1 := bytes.NewBuffer(enc1)
	enc2 := decodeEncode(t, buf1, mp4.OptimizeTrun)
	diff := deep.Equal(enc2, enc1)
	if diff != nil {
		t.Errorf("Second write gives diff %s", diff)
	}
}

func TestDecodeEncodeNoOptimize(t *testing.T) {

	inFile := "testdata/1.m4s"

	data, err := os.ReadFile(inFile)
	if err != nil {
		t.Fatal(err)
	}
	buf0 := bytes.NewBuffer(data)
	enc := decodeEncode(t, buf0, mp4.OptimizeNone)
	diff := deep.Equal(enc, data)
	if diff != nil {
		t.Errorf("First encode gives diff %s", diff)
	}
}

func decodeEncode(t *testing.T, r io.Reader, optimize mp4.EncOptimize) []byte {
	f, err := mp4.DecodeFile(r)
	if err != nil {
		t.Fatal(err)
	}

	buf := bytes.Buffer{}
	f.EncOptimize = optimize
	err = f.Encode(&buf)
	if err != nil {
		t.Error(err)
	}
	return buf.Bytes()
}

func TestMoofEncrypted(t *testing.T) {

	inFile := "testdata/moof_enc.m4s"
	inFileGoldenDumpPath := "testdata/golden_moof_enc_m4s_dump.txt"
	fd, err := os.Open(inFile)
	if err != nil {
		t.Fatal(err)
	}
	defer fd.Close()

	f, err := mp4.DecodeFile(fd)
	if err != io.EOF && err != nil {
		t.Error(err)
	}

	var bufOut bytes.Buffer
	f.FragEncMode = mp4.EncModeBoxTree
	err = f.Encode(&bufOut)
	if err != nil {
		t.Error(err)
	}

	inSeg, err := os.ReadFile(inFile)
	if err != nil {
		t.Fatal(err)
	}

	diff := deep.Equal(inSeg, bufOut.Bytes())
	if diff != nil {
		tmpOutput := "testdata/moof_enc_tmp.mp4"
		err := writeGolden(t, tmpOutput, bufOut.Bytes())
		if err == nil {
			t.Errorf("Encoded output not same as input for %s. Wrote %s", inFile, tmpOutput)
		} else {
			t.Errorf("Encoded output not same as input for %s, but error %s when writing  %s", inFile, err, tmpOutput)
		}
	}

	err = compareOrUpdateInfo(t, f, inFileGoldenDumpPath)
	if err != nil {
		t.Error(err)
	}
}

func TestDecodeEncodeCencFragmentedFile(t *testing.T) {
	inData, err := os.ReadFile("testdata/prog_8s_enc_dashinit.mp4")
	if err != nil {
		t.Fatal(err)
	}
	inBuf := bytes.NewBuffer(inData)
	decFile, err := mp4.DecodeFile(inBuf)
	if err != nil {
		t.Error(err)
	}
	outSlice := make([]byte, 0, len(inData))
	outBuf := bytes.NewBuffer(outSlice)
	decFile.FragEncMode = mp4.EncFragFileMode(mp4.EncModeBoxTree)
	err = decFile.Encode(outBuf)
	if err != nil {
		t.Error(err)
	}
	outData := outBuf.Bytes()
	if !bytes.Equal(inData, outData) {
		t.Errorf("generated bytes differ from input")
	}
}

func TestCommonSampleDuration(t *testing.T) {
	cases := []struct {
		inFile          string
		trackID         uint32
		wantedCommonDur uint32
		wantedError     string
	}{
		{"testdata/1.m4s", 2, 3000, ""},
		{"testdata/golden_1_frag.m4s", 2, 3000, ""},
		{"testdata/1.m4s", 1, 0, "fragment.CommonSampleDuration: no track with trex trackID=1"},
	}
	for _, c := range cases {
		fd, err := os.Open(c.inFile)
		if err != nil {
			t.Fatal(err)
		}
		defer fd.Close()
		f, err := mp4.DecodeFile(fd)
		if err != nil {
			t.Fatal(err)
		}
		trex := &mp4.TrexBox{
			TrackID: c.trackID,
		}
		for _, s := range f.Segments {
			gotCommonDur, err := s.CommonSampleDuration(trex)
			if c.wantedError != "" {
				if err == nil {
					t.Errorf("case %s: wanted error %s, got nil", c.inFile, c.wantedError)
				}
				if err.Error() != c.wantedError {
					t.Errorf("case %q: wanted error %q, got %q", c.inFile, c.wantedError, err.Error())
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if gotCommonDur != c.wantedCommonDur {
				t.Errorf("case %s: got commonDur %d, wanted %d", c.inFile, gotCommonDur, c.wantedCommonDur)
			}
		}
	}
}

// TestFragmentifyMissingBoxes - Fragmentify skips a fragment without traf, which has no samples, and returns an error
// for one without mfhd.
func TestFragmentifyMissingBoxes(t *testing.T) {
	orig, err := os.ReadFile("testdata/v300_multiple_segments.mp4")
	if err != nil {
		t.Fatal(err)
	}
	f, err := mp4.DecodeFile(bytes.NewReader(withBoxRenamed(t, orig, "traf")))
	if err != nil {
		t.Fatal(err)
	}
	trex := f.Init.Moov.Mvex.Trex
	frags, err := f.Segments[0].Fragmentify(90000, trex, 90000)
	if err != nil {
		t.Errorf("Fragmentify without traf: %v", err)
	}
	if len(frags) != 0 {
		t.Errorf("got %d fragments, want 0", len(frags))
	}
	f, err = mp4.DecodeFile(bytes.NewReader(withBoxRenamed(t, orig, "mfhd")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Segments[0].Fragmentify(90000, trex, 90000); err == nil || !strings.Contains(err.Error(), "mfhd") {
		t.Errorf("got error %v, want one about mfhd", err)
	}
}

// withSidxBoxesAfterStyp returns a copy of data, a sequence of top-level boxes, with nrSidx sidx boxes after
// each styp box.
func withSidxBoxesAfterStyp(t *testing.T, data []byte, nrSidx int) []byte {
	t.Helper()
	var sidx bytes.Buffer
	box := &mp4.SidxBox{ReferenceID: 1, Timescale: 1000, SidxRefs: []mp4.SidxRef{{ReferencedSize: 1}}}
	if err := box.Encode(&sidx); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 0, len(data))
	for pos := 0; pos < len(data); {
		if len(data)-pos < 8 {
			t.Fatalf("no box header at %d", pos)
		}
		size := int(binary.BigEndian.Uint32(data[pos:]))
		if size < 8 || pos+size > len(data) {
			t.Fatalf("box at %d has the size %d", pos, size)
		}
		out = append(out, data[pos:pos+size]...)
		if string(data[pos+4:pos+8]) == "styp" {
			for i := 0; i < nrSidx; i++ {
				out = append(out, sidx.Bytes()...)
			}
		}
		pos += size
	}
	return out
}

// TestMediaSegmentSizeWithSidxBoxes checks that the size of a segment counts all its sidx boxes.
func TestMediaSegmentSizeWithSidxBoxes(t *testing.T) {
	data, err := os.ReadFile("testdata/v300_multiple_segments.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for nrSidx := 0; nrSidx <= 2; nrSidx++ {
		in := withSidxBoxesAfterStyp(t, data, nrSidx)
		f, err := mp4.DecodeFile(bytes.NewReader(in))
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Segments) != 4 {
			t.Fatalf("%d sidx boxes: got %d segments, want 4", nrSidx, len(f.Segments))
		}
		for i, seg := range f.Segments {
			if len(seg.Sidxs) != nrSidx {
				t.Fatalf("segment %d has %d sidx boxes, want %d", i+1, len(seg.Sidxs), nrSidx)
			}
			end := uint64(len(in))
			if i+1 < len(f.Segments) {
				end = f.Segments[i+1].StartPos
			}
			if got, want := seg.Size(), end-seg.StartPos; got != want {
				t.Errorf("%d sidx boxes: segment %d has the size %d, want %d", nrSidx, i+1, got, want)
			}
		}
	}
}
