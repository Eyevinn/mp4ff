package mp4_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/Eyevinn/mp4ff/aac"
	"github.com/Eyevinn/mp4ff/bits"
	"github.com/Eyevinn/mp4ff/mp4"
	"github.com/go-test/deep"
)

func TestDecodeFileWithLazyMdatOption(t *testing.T) {

	// load a segment
	file, err := os.Open("./testdata/1.m4s")
	if err != nil {
		t.Error(err)
	}

	parsedFile, err := mp4.DecodeFile(file, mp4.WithDecodeMode(mp4.DecModeLazyMdat))
	if err != nil {
		t.Error(err)
	}

	for _, seg := range parsedFile.Segments {
		for _, frag := range seg.Fragments {
			if frag.Mdat.GetLazyDataSize() == 0 {
				t.Error("lazyDataSize is expected to be greater than 0")
			}
			if frag.Mdat.Data != nil {
				t.Error("Mdat Data is expected to be nil")
			}
		}
	}

}

func TestDecodeFileWithNoLazyMdatOption(t *testing.T) {

	// load a segment
	file, err := os.Open("./testdata/1.m4s")
	if err != nil {
		t.Error(err)
	}

	parsedFile, err := mp4.DecodeFile(file)
	if err != nil {
		t.Error(err)
	}

	for _, seg := range parsedFile.Segments {
		for _, frag := range seg.Fragments {
			if frag.Mdat.IsLazy() {
				t.Error("mdat box is expected to be non-lazy")
			}
			if len(frag.Mdat.Data) == 0 {
				t.Error("Mdat Data is expected to be non-nil")
			}
		}
	}
}

// TestCopyTrackSampleData checks that full early read and lazy with and without workSpace gives good and same result.
func TestCopyTrackSampleData(t *testing.T) {
	// load a progressive file
	testCases := []struct {
		lazy          bool
		workSpaceSize int
	}{
		{lazy: false, workSpaceSize: 0},
		{lazy: true, workSpaceSize: 0},
		{lazy: true, workSpaceSize: 256},
	}
	sampleDataRead := make([][]byte, 0, len(testCases))
	for j, tc := range testCases {
		fd, err := os.Open("./testdata/prog_8s.mp4")
		if err != nil {
			t.Error(err)
		}
		defer fd.Close()
		var mp4f *mp4.File
		var workSpace []byte
		if tc.lazy {
			mp4f, err = mp4.DecodeFile(fd, mp4.WithDecodeMode(mp4.DecModeLazyMdat))
			workSpace = make([]byte, tc.workSpaceSize)
		} else {
			mp4f, err = mp4.DecodeFile(fd)
		}
		if err != nil {
			t.Error(err)
		}
		var startSampleNr uint32 = 31
		var endSampleNr uint32 = 60

		for _, trak := range mp4f.Moov.Traks {
			totSize := 0
			stsz := trak.Mdia.Minf.Stbl.Stsz
			for i := startSampleNr; i <= endSampleNr; i++ {
				totSize += int(stsz.GetSampleSize(int(i)))
			}
			sampleData := bytes.Buffer{}

			err := mp4f.CopySampleData(&sampleData, fd, trak, startSampleNr, endSampleNr, workSpace)
			if err != nil {
				t.Error(err)
			}
			if sampleData.Len() != int(totSize) {
				t.Errorf("Got %d bytes instead of %d", sampleData.Len(), totSize)
			}
			if trak.Tkhd.TrackID == 1 {
				sampleDataRead = append(sampleDataRead, sampleData.Bytes())
				if len(sampleDataRead) > 1 {
					if res := bytes.Compare(sampleDataRead[j], sampleDataRead[0]); res != 0 {
						t.Errorf("sample data read differs %d", res)
					}
				}
			}
		}
	}
}

func TestDecodeEncode(t *testing.T) {
	testFiles := []string{
		"./testdata/prog_8s.mp4",
		"./testdata/multi_sidx_segment.m4s",
		"./testdata/interleaved_sidxs_segment.m4s",
		"./testdata/opus.mp4",
		"./testdata/init_with_colr.mp4",
		"./testdata/iamf.mp4",
	}

	for _, testFile := range testFiles {
		rawInput, err := os.ReadFile(testFile)
		if err != nil {
			t.Error(err)
		}
		rawOutput := make([]byte, len(rawInput))
		inBuf := bytes.NewBuffer(rawInput)
		parsedFile, err := mp4.DecodeFile(inBuf)
		if err != nil {
			t.Error(err)
		}

		// SliceWriter case:
		sw := bits.NewFixedSliceWriterFromSlice(rawOutput)
		err = parsedFile.EncodeSW(sw)
		if err != nil {
			t.Error(err)
		}
		if !bytes.Equal(rawOutput, rawInput) {
			t.Errorf("encode differs from input for EncodeSW() and %s", testFile)
			outf := fmt.Sprintf("bad_encode_sw_%s", path.Base(testFile))
			fmt.Printf("writing bad encode sw to %s\n", outf)
			_ = os.WriteFile(outf, rawOutput, 0644)
			for i, b := range rawInput {
				if rawOutput[i] != b {
					t.Errorf("block data byte %d: got 0x%02x, expected 0x%02x", i, rawOutput[i], b)
				}
			}
		}

		// io.Writer case
		rawOutput = rawOutput[:0]
		outBuf := bytes.NewBuffer(rawOutput)
		err = parsedFile.Encode(outBuf)
		if err != nil {
			t.Error(err)
		}
		if !bytes.Equal(outBuf.Bytes(), rawInput) {
			t.Errorf("encode differs from input for Encode() and %s", testFile)
			for i, b := range rawInput {
				if outBuf.Bytes()[i] != b {
					t.Errorf("block data byte %d: got 0x%02x, expected 0x%02x", i, outBuf.Bytes()[i], b)
				}
			}
		}
	}
}

func TestFilesWithEmsg(t *testing.T) {
	// File with ftyp, moov, styp, emsg, emsg, moof, mdat, moof, mdat
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(uint32(48000), "audio", "en")
	trak := init.Moov.Trak
	err := trak.SetAACDescriptor(aac.AAClc, 48000)
	if err != nil {
		t.Error(err)
	}
	data := make([]byte, 0, init.Size())
	buf := bytes.NewBuffer(data)
	err = init.Encode(buf)
	if err != nil {
		t.Error(err)
	}
	seg := mp4.NewMediaSegment()
	frag := createFragment(t, 1, 1024, 0)
	frag.AddEmsg(&mp4.EmsgBox{ID: 1})
	frag.AddEmsg(&mp4.EmsgBox{ID: 2})
	seg.AddFragment(frag)
	frag = createFragment(t, 2, 1024, 1024)
	seg.AddFragment(frag)
	err = seg.Encode(buf)
	if err != nil {
		t.Error(err)
	}
	encData := buf.Bytes()
	sr := bits.NewFixedSliceReader(encData)
	decFile, err := mp4.DecodeFileSR(sr)
	if err != nil {
		t.Error(err)
	}
	if len(decFile.Segments) != 1 {
		t.Error("not 1 segment in file")
	}
	if len(decFile.Segments[0].Fragments) != 2 {
		t.Error("not 2 fragments in segment")
	}
	dFrag := decFile.Segments[0].Fragments[0]
	if len(dFrag.Emsgs) != 2 {
		t.Error("not 2 emsg boxes in fragment 0")
	}
	if dFrag.Emsgs[0].ID != 1 {
		t.Error("first emsg box does not have index 1")
	}
	if dFrag.Emsgs[1].ID != 2 {
		t.Error("second emsg box does not have index 2")
	}
	sw := bits.NewFixedSliceWriter(int(decFile.Size()))
	err = decFile.EncodeSW(sw)
	if err != nil {
		t.Error(err)
	}
	reEncData := sw.Bytes()
	if !bytes.Equal(reEncData, encData) {
		t.Errorf("re-encoded bytes differ from encoded bytes")
	}
}

func TestSegmentWith2Fragments(t *testing.T) {
	// File styp, moof, mdat, moof, mdat
	seg := mp4.NewMediaSegment()
	frag := createFragment(t, 1, 1024, 0)
	seg.AddFragment(frag)
	frag = createFragment(t, 2, 1024, 1024)
	seg.AddFragment(frag)
	buf := bytes.Buffer{}
	err := seg.Encode(&buf)
	if err != nil {
		t.Error(err)
	}
	encData := buf.Bytes()
	sr := bits.NewFixedSliceReader(encData)
	decFile, err := mp4.DecodeFileSR(sr)
	if err != nil {
		t.Error(err)
	}
	if len(decFile.Segments) != 1 {
		t.Error("not 1 segment in file")
	}
	if len(decFile.Segments[0].Fragments) != 2 {
		t.Error("not 2 fragments in segment")
	}
	sw := bits.NewFixedSliceWriter(int(decFile.Size()))
	err = decFile.EncodeSW(sw)
	if err != nil {
		t.Error(err)
	}
	reEncData := sw.Bytes()
	if !bytes.Equal(reEncData, encData) {
		t.Errorf("re-encoded bytes differ from encoded bytes")
	}
}

// preMoofFragment returns a fragment with sequence number seqNr whose moof is preceded by the boxes in pre.
func preMoofFragment(t *testing.T, seqNr uint32, pre ...mp4.Box) *mp4.Fragment {
	t.Helper()
	frag := mp4.NewFragment()
	for _, b := range pre {
		frag.AddChild(b)
	}
	for _, c := range createFragment(t, seqNr, 1024, uint64(seqNr-1)*1024).Children {
		frag.AddChild(c)
	}
	return frag
}

func testEmsg(id uint32) *mp4.EmsgBox {
	return &mp4.EmsgBox{Version: 1, TimeScale: 90000, SchemeIDURI: "urn:mp4ff:test", Value: "1", ID: id}
}

func testPrft(trackID, flags uint32) *mp4.PrftBox {
	return mp4.CreatePrftBox(1, flags, trackID, 0xe9b2c1a5_80000000, 90000)
}

// testUUID returns a C2PA 'uuid' box with box_purpose merkle, as C2PA places before each moof of a fragmented file.
func testUUID() *mp4.UUIDBox {
	u := &mp4.UUIDBox{UnknownPayload: append([]byte{0, 0, 0, 0}, "merkle\x00\xa0"...)}
	if err := u.SetUUID("d8fec3d6-1b0e-483c-9297-5828877ec481"); err != nil {
		panic(err)
	}
	return u
}

// fragmentSummary lists the top-level boxes of frag, then the IDs of its Emsgs and the reference track IDs and flags
// of its Prfts.
func fragmentSummary(frag *mp4.Fragment) string {
	var parts []string
	for _, c := range frag.Children {
		parts = append(parts, c.Type())
	}
	for _, e := range frag.Emsgs {
		parts = append(parts, fmt.Sprintf("emsg%d", e.ID))
	}
	for _, p := range frag.Prfts {
		parts = append(parts, fmt.Sprintf("prft%d/%d", p.ReferenceTrackID, p.Flags))
	}
	if len(frag.Prfts) > 0 && frag.Prft != frag.Prfts[0] {
		parts = append(parts, "Prft is not Prfts[0]")
	}
	if len(frag.Prfts) == 0 && frag.Prft != nil {
		parts = append(parts, "Prft without Prfts")
	}
	return strings.Join(parts, " ")
}

// TestDecodePreMoofBoxes checks that boxes before a moof, such as emsg, prft, free and uuid, are added to the fragment
// of that moof, also when there are several of them and in every fragment, and that the file encodes to the same
// bytes. Boxes that no moof follows stay in the children of the last fragment, so that they are still encoded.
func TestDecodePreMoofBoxes(t *testing.T) {
	cases := []struct {
		desc     string
		styp     bool
		segments [][][]mp4.Box // the boxes before the moof of each fragment of each segment
		trailing []mp4.Box
		want     [][]string // fragmentSummary of each fragment of each segment
	}{
		{
			desc:     "prft",
			segments: [][][]mp4.Box{{{testPrft(1, 24)}}},
			want:     [][]string{{"prft moof mdat prft1/24"}},
		},
		{
			desc:     "emsg and prft",
			segments: [][][]mp4.Box{{{testEmsg(1), testPrft(1, 24)}}},
			want:     [][]string{{"emsg prft moof mdat emsg1 prft1/24"}},
		},
		{
			desc:     "prfts for two flags values and two tracks",
			segments: [][][]mp4.Box{{{testPrft(1, 4), testPrft(1, 24), testPrft(2, 24)}}},
			want:     [][]string{{"prft prft prft moof mdat prft1/4 prft1/24 prft2/24"}},
		},
		{
			desc: "emsg and prft in every fragment",
			segments: [][][]mp4.Box{{
				{testEmsg(1), testPrft(1, 24)}, {}, {testEmsg(3), testPrft(1, 24)},
			}},
			want: [][]string{{
				"emsg prft moof mdat emsg1 prft1/24", "moof mdat", "emsg prft moof mdat emsg3 prft1/24",
			}},
		},
		{
			desc: "segments with styp",
			styp: true,
			segments: [][][]mp4.Box{
				{{testPrft(1, 24)}, {testEmsg(2), testPrft(1, 24)}},
				{{testPrft(1, 24)}},
			},
			want: [][]string{
				{"prft moof mdat prft1/24", "emsg prft moof mdat emsg2 prft1/24"},
				{"prft moof mdat prft1/24"},
			},
		},
		{
			desc:     "trailing emsg and prft",
			segments: [][][]mp4.Box{{{testPrft(1, 24)}}},
			trailing: []mp4.Box{testEmsg(2), testPrft(1, 24)},
			want:     [][]string{{"prft moof mdat emsg prft prft1/24"}},
		},
		{
			desc:     "uuid",
			segments: [][][]mp4.Box{{{testUUID()}, {testUUID()}}},
			want:     [][]string{{"uuid moof mdat", "uuid moof mdat"}},
		},
		{
			desc:     "free, uuid and prft",
			segments: [][][]mp4.Box{{{mp4.NewFreeBox([]byte("pad")), testUUID(), testPrft(1, 24)}, {}}},
			want:     [][]string{{"free uuid prft moof mdat prft1/24", "moof mdat"}},
		},
		{
			desc:     "uuid in segments with styp",
			styp:     true,
			segments: [][][]mp4.Box{{{testUUID()}}, {{testUUID()}}},
			want:     [][]string{{"uuid moof mdat"}, {"uuid moof mdat"}},
		},
		{
			desc:     "trailing uuid",
			segments: [][][]mp4.Box{{{}, {}}},
			trailing: []mp4.Box{testUUID()},
			want:     [][]string{{"moof mdat", "moof mdat uuid"}},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			var buf bytes.Buffer
			seqNr := uint32(1)
			for _, seg := range c.segments {
				if c.styp {
					if err := mp4.CreateStyp().Encode(&buf); err != nil {
						t.Fatal(err)
					}
				}
				for _, pre := range seg {
					if err := preMoofFragment(t, seqNr, pre...).Encode(&buf); err != nil {
						t.Fatal(err)
					}
					seqNr++
				}
			}
			for _, b := range c.trailing {
				if err := b.Encode(&buf); err != nil {
					t.Fatal(err)
				}
			}
			data := buf.Bytes()

			decoders := []struct {
				name   string
				decode func() (*mp4.File, error)
			}{
				{"DecodeFile", func() (*mp4.File, error) { return mp4.DecodeFile(bytes.NewReader(data)) }},
				{"DecodeFileSR", func() (*mp4.File, error) { return mp4.DecodeFileSR(bits.NewFixedSliceReader(data)) }},
				{"DecodeFile lazy", func() (*mp4.File, error) {
					return mp4.DecodeFile(bytes.NewReader(data), mp4.WithDecodeMode(mp4.DecModeLazyMdat))
				}},
			}
			for _, d := range decoders {
				f, err := d.decode()
				if err != nil {
					t.Fatalf("%s: %v", d.name, err)
				}
				var got [][]string
				for _, seg := range f.Segments {
					var frags []string
					for _, frag := range seg.Fragments {
						frags = append(frags, fragmentSummary(frag))
					}
					got = append(got, frags)
				}
				if diff := deep.Equal(got, c.want); diff != nil {
					t.Errorf("%s: got %q, diff %v", d.name, got, diff)
				}
				if len(f.MisplacedBoxes) > 0 {
					t.Errorf("%s: misplaced boxes %v", d.name, f.MisplacedBoxes)
				}
				if d.name == "DecodeFile lazy" {
					continue // mdat data is not read
				}
				var out bytes.Buffer
				if err := f.Encode(&out); err != nil {
					t.Fatalf("%s: encode: %v", d.name, err)
				}
				if !bytes.Equal(out.Bytes(), data) {
					t.Errorf("%s: encoded %d bytes differ from the %d input bytes", d.name, out.Len(), len(data))
				}
			}

			if c.styp || len(c.trailing) > 0 {
				return // the stream decoder keeps styp in the fragment and does not handle trailing boxes
			}
			var got []string
			sf, err := mp4.InitDecodeStream(bytes.NewReader(data),
				mp4.WithFragmentCallback(func(frag *mp4.Fragment, _ mp4.SampleAccessor) error {
					got = append(got, fragmentSummary(frag))
					return nil
				}))
			if err != nil {
				t.Fatal(err)
			}
			if err := sf.ProcessFragments(); err != nil {
				t.Fatal(err)
			}
			if diff := deep.Equal(got, c.want[0]); diff != nil {
				t.Errorf("stream: got %q, diff %v", got, diff)
			}
		})
	}
}

// TestDecodeStartOnMoofWithEmsg checks that DecStartOnMoof starts a segment at the first emsg or prft of a
// fragment, instead of putting those boxes in a segment and fragment of their own, without moof.
func TestDecodeStartOnMoofWithEmsg(t *testing.T) {
	var buf bytes.Buffer
	for seqNr := uint32(1); seqNr <= 2; seqNr++ {
		if err := preMoofFragment(t, seqNr, testEmsg(seqNr), testPrft(1, 24)).Encode(&buf); err != nil {
			t.Fatal(err)
		}
	}
	data := buf.Bytes()
	f, err := mp4.DecodeFile(bytes.NewReader(data), mp4.WithDecodeFlags(mp4.DecStartOnMoof))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Segments) != 2 {
		t.Fatalf("got %d segments, want 2", len(f.Segments))
	}
	for i, seg := range f.Segments {
		if len(seg.Fragments) != 1 {
			t.Fatalf("segment %d has %d fragments, want 1", i+1, len(seg.Fragments))
		}
		want := fmt.Sprintf("emsg prft moof mdat emsg%d prft1/24", i+1)
		if got := fragmentSummary(seg.Fragments[0]); got != want {
			t.Errorf("segment %d: got %q, want %q", i+1, got, want)
		}
		if seg.StartPos != seg.Fragments[0].StartPos {
			t.Errorf("segment %d starts at %d, its fragment at %d", i+1, seg.StartPos, seg.Fragments[0].StartPos)
		}
	}
	var out bytes.Buffer
	if err := f.Encode(&out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Errorf("encoded %d bytes differ from the %d input bytes", out.Len(), len(data))
	}
}

// TestDecodeStartOnMoofWithStyp checks that with DecStartOnMoof, a styp box and the moof box after it are in
// the same segment, which starts at the styp box, and that a moof box without styp box starts a segment too.
func TestDecodeStartOnMoofWithStyp(t *testing.T) {
	data, err := os.ReadFile("testdata/v300_multiple_segments.mp4")
	if err != nil {
		t.Fatal(err)
	}
	// The media segments of the file. Each one is a styp, a moof and a mdat box.
	const stypSize = 24
	segStarts := []uint64{715, 26307, 62909, 100768}
	// The same file with only two segments, where the second one has no styp box.
	oneStyp := append([]byte{}, data[:segStarts[1]]...)
	oneStyp = append(oneStyp, data[segStarts[1]+stypSize:segStarts[2]]...)

	cases := []struct {
		desc       string
		data       []byte
		wantStarts []uint64
		wantStyp   []bool
	}{
		{
			desc:       "styp box before each moof box",
			data:       data,
			wantStarts: segStarts,
			wantStyp:   []bool{true, true, true, true},
		},
		{
			desc:       "second moof box without styp box",
			data:       oneStyp,
			wantStarts: segStarts[:2],
			wantStyp:   []bool{true, false},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			f, err := mp4.DecodeFile(bytes.NewReader(c.data), mp4.WithDecodeFlags(mp4.DecStartOnMoof))
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Segments) != len(c.wantStarts) {
				t.Fatalf("got %d segments, want %d", len(f.Segments), len(c.wantStarts))
			}
			for i, seg := range f.Segments {
				if seg.StartPos != c.wantStarts[i] {
					t.Errorf("segment %d starts at %d, want %d", i+1, seg.StartPos, c.wantStarts[i])
				}
				if hasStyp := seg.Styp != nil; hasStyp != c.wantStyp[i] {
					t.Errorf("segment %d: has styp box is %t, want %t", i+1, hasStyp, c.wantStyp[i])
				}
				if len(seg.Fragments) != 1 {
					t.Errorf("segment %d has %d fragments, want 1", i+1, len(seg.Fragments))
				}
			}
			var out bytes.Buffer
			if err := f.Encode(&out); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), c.data) {
				t.Errorf("encoded %d bytes differ from the %d input bytes", out.Len(), len(c.data))
			}
		})
	}
}

// TestDecodePreMoofBoxesSegmentIndex checks the segment starts of fragments that begin with a prft, when they are
// found from a sidx, whose references start at the prft, and from the tfra of an ISM file, which points at the moof.
func TestDecodePreMoofBoxesSegmentIndex(t *testing.T) {
	var frags [][]byte
	for seqNr := uint32(1); seqNr <= 2; seqNr++ {
		var buf bytes.Buffer
		if err := preMoofFragment(t, seqNr, testPrft(1, 24)).Encode(&buf); err != nil {
			t.Fatal(err)
		}
		frags = append(frags, buf.Bytes())
	}
	prftSize := int(testPrft(1, 24).Size())

	sidx := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024}
	for _, frag := range frags {
		sidx.SidxRefs = append(sidx.SidxRefs, mp4.SidxRef{ReferencedSize: uint32(len(frag)), SubSegmentDuration: 1024,
			StartsWithSAP: 1, SAPType: 1})
	}
	var sidxFile bytes.Buffer
	if err := sidx.Encode(&sidxFile); err != nil {
		t.Fatal(err)
	}
	sidxSize := sidxFile.Len()
	for _, frag := range frags {
		sidxFile.Write(frag)
	}

	var ismFile bytes.Buffer
	tfra := &mp4.TfraBox{Version: 1, TrackID: 1}
	for i, frag := range frags {
		tfra.Entries = append(tfra.Entries, mp4.TfraEntry{Time: uint64(i) * 1024,
			MoofOffset: uint64(ismFile.Len() + prftSize), TrafNumber: 1, TrunNumber: 1, SampleNumber: 1})
		ismFile.Write(frag)
	}
	mfra := &mp4.MfraBox{}
	if err := mfra.AddChild(tfra); err != nil {
		t.Fatal(err)
	}
	mfro := &mp4.MfroBox{}
	if err := mfra.AddChild(mfro); err != nil {
		t.Fatal(err)
	}
	mfro.ParentSize = uint32(mfra.Size())
	if err := mfra.Encode(&ismFile); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		desc     string
		data     []byte
		flags    mp4.DecFileFlags
		firstPos uint64 // start of the first fragment
	}{
		{"sidx", sidxFile.Bytes(), 0, uint64(sidxSize)},
		{"tfra", ismFile.Bytes(), mp4.DecISMFlag, 0},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			f, err := mp4.DecodeFile(bytes.NewReader(c.data), mp4.WithDecodeFlags(c.flags))
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Segments) != len(frags) {
				t.Fatalf("got %d segments, want %d", len(f.Segments), len(frags))
			}
			pos := c.firstPos
			for i, seg := range f.Segments {
				if len(seg.Fragments) != 1 {
					t.Fatalf("segment %d has %d fragments, want 1", i+1, len(seg.Fragments))
				}
				frag := seg.Fragments[0]
				if got, want := fragmentSummary(frag), "prft moof mdat prft1/24"; got != want {
					t.Errorf("segment %d: got %q, want %q", i+1, got, want)
				}
				if seg.StartPos != pos || frag.StartPos != pos {
					t.Errorf("segment %d starts at %d and its fragment at %d, want %d", i+1, seg.StartPos,
						frag.StartPos, pos)
				}
				pos += uint64(len(frags[i]))
			}
			var out bytes.Buffer
			if err := f.Encode(&out); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), c.data) {
				t.Errorf("encoded %d bytes differ from the %d input bytes", out.Len(), len(c.data))
			}
			sw := bits.NewFixedSliceWriter(int(f.Size()))
			if err := f.EncodeSW(sw); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(sw.Bytes(), c.data) {
				t.Errorf("EncodeSW gave %d bytes that differ from the %d input bytes", len(sw.Bytes()), len(c.data))
			}
		})
	}
}

// encodeAll writes the boxes and fragments in order, as the bytes of a file.
func encodeAll(t *testing.T, items ...mp4.BoxStructure) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, it := range items {
		if err := it.Encode(&buf); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

// segmentSummaries lists the StartBoxes of each segment, followed by the fragmentSummary of its fragments.
func segmentSummaries(f *mp4.File) [][]string {
	var got [][]string
	for _, seg := range f.Segments {
		var parts []string
		for _, b := range seg.StartBoxes {
			parts = append(parts, b.Type())
		}
		for _, frag := range seg.Fragments {
			parts = append(parts, fragmentSummary(frag))
		}
		got = append(got, parts)
	}
	return got
}

// TestDecodeTrailingBoxes checks that boxes after the last mdat of a segment, which no moof follows before the
// styp or sidx that starts the next segment, trail the last fragment of their segment instead of moving to the
// next one, and that the file encodes to the same bytes.
func TestDecodeTrailingBoxes(t *testing.T) {
	sidx := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, SidxRefs: []mp4.SidxRef{
		{ReferencedSize: 1000, SubSegmentDuration: 1024, StartsWithSAP: 1, SAPType: 1}}}
	cases := []struct {
		desc  string
		items []mp4.BoxStructure
		want  [][]string
	}{
		{
			desc: "before styp",
			items: []mp4.BoxStructure{mp4.CreateStyp(), preMoofFragment(t, 1), testUUID(),
				mp4.CreateStyp(), preMoofFragment(t, 2)},
			want: [][]string{{"styp", "moof mdat uuid"}, {"styp", "moof mdat"}},
		},
		{
			desc:  "before sidx",
			items: []mp4.BoxStructure{preMoofFragment(t, 1), testUUID(), sidx, preMoofFragment(t, 2)},
			want:  [][]string{{"moof mdat uuid"}, {"sidx", "moof mdat"}},
		},
		{
			desc: "emsg before styp",
			items: []mp4.BoxStructure{mp4.CreateStyp(), preMoofFragment(t, 1), testEmsg(1),
				mp4.CreateStyp(), preMoofFragment(t, 2, testEmsg(2))},
			want: [][]string{{"styp", "moof mdat emsg"}, {"styp", "emsg moof mdat emsg2"}},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			data := encodeAll(t, c.items...)
			decoders := []struct {
				name   string
				decode func() (*mp4.File, error)
			}{
				{"DecodeFile", func() (*mp4.File, error) { return mp4.DecodeFile(bytes.NewReader(data)) }},
				{"DecodeFileSR", func() (*mp4.File, error) { return mp4.DecodeFileSR(bits.NewFixedSliceReader(data)) }},
			}
			for _, d := range decoders {
				f, err := d.decode()
				if err != nil {
					t.Fatalf("%s: %v", d.name, err)
				}
				got := segmentSummaries(f)
				if diff := deep.Equal(got, c.want); diff != nil {
					t.Errorf("%s: got %q, diff %v", d.name, got, diff)
				}
				if len(f.MisplacedBoxes) > 0 {
					t.Errorf("%s: misplaced boxes %v", d.name, f.MisplacedBoxes)
				}
				var out bytes.Buffer
				if err := f.Encode(&out); err != nil {
					t.Fatalf("%s: encode: %v", d.name, err)
				}
				if !bytes.Equal(out.Bytes(), data) {
					t.Errorf("%s: encoded %d bytes differ from the %d input bytes", d.name, out.Len(), len(data))
				}
			}
		})
	}
}

// chunkSummaries lists the StartBoxes of each segment, followed by the top-level boxes of each of its fragments, with
// the major brand of each styp.
func chunkSummaries(f *mp4.File) [][]string {
	name := func(b mp4.Box) string {
		if styp, ok := b.(*mp4.StypBox); ok {
			return "styp:" + styp.MajorBrand()
		}
		return b.Type()
	}
	var got [][]string
	for _, seg := range f.Segments {
		var parts []string
		for _, b := range seg.StartBoxes {
			parts = append(parts, name(b))
		}
		for _, frag := range seg.Fragments {
			var boxes []string
			for _, c := range frag.Children {
				boxes = append(boxes, name(c))
			}
			parts = append(parts, strings.Join(boxes, " "))
		}
		got = append(got, parts)
	}
	return got
}

// TestDecodeChunkStyp checks that a styp of a CMAF chunk or fragment, with cmfl, cmfr or cmff but not cmfs, stays
// with the fragment after it instead of starting a segment, unless it comes first or a sidx or DecStartOnMoof starts
// a segment there, and that the file encodes to the same bytes.
func TestDecodeChunkStyp(t *testing.T) {
	cmfs := mp4.NewStyp(mp4.BrandCmfs, 0, []string{mp4.BrandCmfs, mp4.BrandCmff, mp4.BrandCmfl})
	cmff := mp4.NewStyp(mp4.BrandCmff, 0, []string{mp4.BrandCmff, mp4.BrandCmfl})
	cmfl := mp4.NewStyp(mp4.BrandCmfl, 0, []string{mp4.BrandCmfl})
	cmfr := mp4.NewStyp(mp4.BrandCmfr, 0, []string{mp4.BrandCmfr})
	msdh := mp4.NewStyp(mp4.BrandMsdh, 0, []string{mp4.BrandMsdh, mp4.BrandMsix})
	sidx := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, SidxRefs: []mp4.SidxRef{
		{ReferencedSize: 1000, SubSegmentDuration: 1024, StartsWithSAP: 1, SAPType: 1}}}

	// A file-level sidx with one reference per segment of two chunks, where the second segment starts with cmff
	var segs [2][]byte
	for i, first := range []*mp4.StypBox{cmfs, cmff} {
		nr := uint32(2*i + 1)
		segs[i] = encodeAll(t, first, preMoofFragment(t, nr), cmfl, preMoofFragment(t, nr+1))
	}
	fileSidx := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024}
	for _, seg := range segs {
		fileSidx.SidxRefs = append(fileSidx.SidxRefs, mp4.SidxRef{ReferencedSize: uint32(len(seg)),
			SubSegmentDuration: 2048, StartsWithSAP: 1, SAPType: 1})
	}

	cases := []struct {
		desc    string
		data    []byte
		flags   mp4.DecFileFlags
		wantPre []string // types of PreSegmentBoxes
		want    [][]string
	}{
		{
			desc: "chunks of one segment",
			data: encodeAll(t, cmfs, preMoofFragment(t, 1), cmfl, preMoofFragment(t, 2),
				cmfl, preMoofFragment(t, 3), cmfl, preMoofFragment(t, 4)),
			want: [][]string{{"styp:cmfs", "moof mdat", "styp:cmfl moof mdat", "styp:cmfl moof mdat",
				"styp:cmfl moof mdat"}},
		},
		{
			desc: "chunks of fragments in two segments",
			data: encodeAll(t, cmfs, preMoofFragment(t, 1), cmfl, preMoofFragment(t, 2), cmff, preMoofFragment(t, 3),
				cmfs, preMoofFragment(t, 4), cmfr, preMoofFragment(t, 5, testPrft(1, 24))),
			want: [][]string{
				{"styp:cmfs", "moof mdat", "styp:cmfl moof mdat", "styp:cmff moof mdat"},
				{"styp:cmfs", "moof mdat", "styp:cmfr prft moof mdat"},
			},
		},
		{
			desc: "chunk styp first",
			data: encodeAll(t, cmfl, preMoofFragment(t, 1), cmfl, preMoofFragment(t, 2)),
			want: [][]string{{"styp:cmfl", "moof mdat", "styp:cmfl moof mdat"}},
		},
		{
			desc: "styp without CMAF brands",
			data: encodeAll(t, msdh, preMoofFragment(t, 1), msdh, preMoofFragment(t, 2)),
			want: [][]string{{"styp:msdh", "moof mdat"}, {"styp:msdh", "moof mdat"}},
		},
		{
			desc: "chunk styp before sidx",
			data: encodeAll(t, cmfs, sidx, preMoofFragment(t, 1), cmff, testUUID(), sidx, preMoofFragment(t, 2)),
			want: [][]string{{"styp:cmfs", "sidx", "moof mdat"}, {"styp:cmff", "uuid", "sidx", "moof mdat"}},
		},
		{
			desc: "two chunk styps before sidx",
			data: encodeAll(t, cmfs, preMoofFragment(t, 1), cmfl, cmfl, sidx, preMoofFragment(t, 2)),
			want: [][]string{{"styp:cmfs", "moof mdat styp:cmfl styp:cmfl"}, {"sidx", "moof mdat"}},
		},
		{
			desc:  "DecStartOnMoof",
			data:  encodeAll(t, cmfs, preMoofFragment(t, 1), cmfl, preMoofFragment(t, 2)),
			flags: mp4.DecStartOnMoof,
			want:  [][]string{{"styp:cmfs", "moof mdat"}, {"styp:cmfl", "moof mdat"}},
		},
		{
			desc:    "file-level sidx",
			data:    slices.Concat(encodeAll(t, fileSidx), segs[0], segs[1]),
			wantPre: []string{"sidx"},
			want: [][]string{
				{"styp:cmfs", "moof mdat", "styp:cmfl moof mdat"},
				{"styp:cmff", "moof mdat", "styp:cmfl moof mdat"},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			decoders := []struct {
				name   string
				decode func() (*mp4.File, error)
			}{
				{"DecodeFile", func() (*mp4.File, error) {
					return mp4.DecodeFile(bytes.NewReader(c.data), mp4.WithDecodeFlags(c.flags))
				}},
				{"DecodeFileSR", func() (*mp4.File, error) {
					return mp4.DecodeFileSR(bits.NewFixedSliceReader(c.data), mp4.WithDecodeFlags(c.flags))
				}},
			}
			for _, d := range decoders {
				f, err := d.decode()
				if err != nil {
					t.Fatalf("%s: %v", d.name, err)
				}
				if got := boxTypes(f.PreSegmentBoxes); !slices.Equal(got, c.wantPre) {
					t.Errorf("%s: PreSegmentBoxes %q, want %q", d.name, got, c.wantPre)
				}
				if diff := deep.Equal(chunkSummaries(f), c.want); diff != nil {
					t.Errorf("%s: got %q, diff %v", d.name, chunkSummaries(f), diff)
				}
				var pos uint64
				for _, b := range f.PreSegmentBoxes {
					pos += b.Size()
				}
				for i, seg := range f.Segments {
					if seg.StartPos != pos {
						t.Errorf("%s: segment %d starts at %d, want %d", d.name, i+1, seg.StartPos, pos)
					}
					if seg.Styp != nil && seg.StartBoxes[0] != seg.Styp {
						t.Errorf("%s: segment %d: Styp is not the first of StartBoxes", d.name, i+1)
					}
					for _, b := range seg.StartBoxes {
						pos += b.Size()
					}
					for j, frag := range seg.Fragments {
						if frag.StartPos != pos {
							t.Errorf("%s: fragment %d of segment %d starts at %d, want %d", d.name, j+1, i+1,
								frag.StartPos, pos)
						}
						pos += frag.Size()
					}
				}
				var out bytes.Buffer
				if err := f.Encode(&out); err != nil {
					t.Fatalf("%s: encode: %v", d.name, err)
				}
				if !bytes.Equal(out.Bytes(), c.data) {
					t.Errorf("%s: encoded %d bytes differ from the %d input bytes", d.name, out.Len(), len(c.data))
				}
				sw := bits.NewFixedSliceWriter(int(f.Size()))
				if err := f.EncodeSW(sw); err != nil {
					t.Fatalf("%s: EncodeSW: %v", d.name, err)
				}
				if !bytes.Equal(sw.Bytes(), c.data) {
					t.Errorf("%s: EncodeSW gave %d bytes that differ from the %d input bytes", d.name,
						len(sw.Bytes()), len(c.data))
				}
			}
		})
	}
}

// boxTypes lists the types of boxes.
func boxTypes(boxes []mp4.Box) []string {
	var types []string
	for _, b := range boxes {
		types = append(types, b.Type())
	}
	return types
}

// TestDecodeKeepsBoxOrder checks that boxes outside the segment structure are kept where they are, in the StartBoxes of
// a segment, in the PreSegmentBoxes of the file or with a fragment, so that the file encodes to the same bytes and
// a sidx still references the right bytes.
func TestDecodeKeepsBoxOrder(t *testing.T) {
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(1000, "video", "und")
	sidx := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, SidxRefs: []mp4.SidxRef{
		{ReferencedSize: 1000, SubSegmentDuration: 1024, StartsWithSAP: 1, SAPType: 1}}}
	free := mp4.NewFreeBox([]byte("pad"))
	cases := []struct {
		desc     string
		items    []mp4.BoxStructure
		wantPre  []string // types of PreSegmentBoxes
		wantSegs [][]string
	}{
		{
			desc: "between styp and sidx",
			items: []mp4.BoxStructure{mp4.CreateStyp(), testUUID(), sidx, preMoofFragment(t, 1),
				mp4.CreateStyp(), testUUID(), sidx, preMoofFragment(t, 2)},
			wantSegs: [][]string{{"styp", "uuid", "sidx", "moof mdat"}, {"styp", "uuid", "sidx", "moof mdat"}},
		},
		{
			desc:     "prft and emsg between styp and sidx",
			items:    []mp4.BoxStructure{mp4.CreateStyp(), testPrft(1, 24), testEmsg(1), sidx, preMoofFragment(t, 1)},
			wantSegs: [][]string{{"styp", "prft", "emsg", "sidx", "moof mdat"}},
		},
		{
			desc:     "before and after sidx",
			items:    []mp4.BoxStructure{mp4.CreateStyp(), testUUID(), sidx, preMoofFragment(t, 1, free)},
			wantSegs: [][]string{{"styp", "uuid", "sidx", "free moof mdat"}},
		},
		{
			desc:     "between two sidx boxes",
			items:    []mp4.BoxStructure{mp4.CreateStyp(), sidx, testUUID(), sidx, preMoofFragment(t, 1)},
			wantSegs: [][]string{{"styp", "sidx", "uuid", "sidx", "moof mdat"}},
		},
		{
			desc:     "segment without fragment at the end",
			items:    []mp4.BoxStructure{mp4.CreateStyp(), preMoofFragment(t, 1), mp4.CreateStyp(), free},
			wantSegs: [][]string{{"styp", "moof mdat"}, {"styp", "free"}},
		},
		{
			desc:     "segment without fragment",
			items:    []mp4.BoxStructure{mp4.CreateStyp(), free, mp4.CreateStyp(), preMoofFragment(t, 1)},
			wantSegs: [][]string{{"styp", "free"}, {"styp", "moof mdat"}},
		},
		{
			desc:     "before a file-level sidx without init",
			items:    []mp4.BoxStructure{testUUID(), sidx, preMoofFragment(t, 1)},
			wantPre:  []string{"uuid", "sidx"},
			wantSegs: [][]string{{"moof mdat"}},
		},
		{
			desc:     "before the first styp without init",
			items:    []mp4.BoxStructure{testUUID(), mp4.CreateStyp(), preMoofFragment(t, 1)},
			wantPre:  []string{"uuid"},
			wantSegs: [][]string{{"styp", "moof mdat"}},
		},
		{
			desc:     "ftyp without moov",
			items:    []mp4.BoxStructure{init.Ftyp, testUUID(), preMoofFragment(t, 1)},
			wantPre:  []string{"ftyp"},
			wantSegs: [][]string{{"uuid moof mdat"}},
		},
		{
			desc:     "ftyp without moov before styp",
			items:    []mp4.BoxStructure{init.Ftyp, testUUID(), mp4.CreateStyp(), preMoofFragment(t, 1)},
			wantPre:  []string{"ftyp", "uuid"},
			wantSegs: [][]string{{"styp", "moof mdat"}},
		},
		{
			desc:     "between file-level sidx boxes",
			items:    []mp4.BoxStructure{init.Ftyp, init.Moov, sidx, testUUID(), sidx, preMoofFragment(t, 1)},
			wantPre:  []string{"sidx", "uuid", "sidx"},
			wantSegs: [][]string{{"moof mdat"}},
		},
		{
			desc:     "second ftyp",
			items:    []mp4.BoxStructure{init.Ftyp, init.Moov, preMoofFragment(t, 1), init.Ftyp, preMoofFragment(t, 2)},
			wantSegs: [][]string{{"moof mdat", "ftyp moof mdat"}},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			data := encodeAll(t, c.items...)
			decoders := []struct {
				name   string
				decode func() (*mp4.File, error)
			}{
				{"DecodeFile", func() (*mp4.File, error) { return mp4.DecodeFile(bytes.NewReader(data)) }},
				{"DecodeFileSR", func() (*mp4.File, error) { return mp4.DecodeFileSR(bits.NewFixedSliceReader(data)) }},
			}
			for _, d := range decoders {
				f, err := d.decode()
				if err != nil {
					t.Fatalf("%s: %v", d.name, err)
				}
				if got := boxTypes(f.PreSegmentBoxes); !slices.Equal(got, c.wantPre) {
					t.Errorf("%s: PreSegmentBoxes %q, want %q", d.name, got, c.wantPre)
				}
				got := segmentSummaries(f)
				if diff := deep.Equal(got, c.wantSegs); diff != nil {
					t.Errorf("%s: got %q, diff %v", d.name, got, diff)
				}
				if len(f.MisplacedBoxes) > 0 {
					t.Errorf("%s: misplaced boxes %v", d.name, f.MisplacedBoxes)
				}
				var out bytes.Buffer
				if err := f.Encode(&out); err != nil {
					t.Fatalf("%s: encode: %v", d.name, err)
				}
				if !bytes.Equal(out.Bytes(), data) {
					t.Errorf("%s: encoded %d bytes differ from the %d input bytes", d.name, out.Len(), len(data))
				}
				sw := bits.NewFixedSliceWriter(int(f.Size()))
				if err := f.EncodeSW(sw); err != nil {
					t.Fatalf("%s: EncodeSW: %v", d.name, err)
				}
				if !bytes.Equal(sw.Bytes(), data) {
					t.Errorf("%s: EncodeSW gave %d bytes that differ from the %d input bytes", d.name,
						len(sw.Bytes()), len(data))
				}
				var size uint64
				if f.Init != nil {
					size += f.Init.Size()
				}
				for _, b := range f.PreSegmentBoxes {
					size += b.Size()
				}
				for _, seg := range f.Segments {
					size += seg.Size()
				}
				if size != uint64(len(data)) {
					t.Errorf("%s: init, PreSegmentBoxes and segments have %d bytes, want %d", d.name, size, len(data))
				}
			}
		})
	}
}

// TestEncodeChangedSidx checks the encoded box order after changes to Styp, Sidxs or File.Sidxs.
func TestEncodeChangedSidx(t *testing.T) {
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(1000, "video", "und")
	sidx := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, SidxRefs: []mp4.SidxRef{
		{ReferencedSize: 1000, SubSegmentDuration: 1024, StartsWithSAP: 1, SAPType: 1}}}
	styp, newStyp := mp4.CreateStyp(), mp4.NewStyp("msdh", 0, []string{"msdh", "msix"})
	uuid, frag := testUUID(), preMoofFragment(t, 1)
	first := *sidx
	first.FirstOffset = uuid.Size() + sidx.Size()
	cases := []struct {
		desc        string
		items       []mp4.BoxStructure
		change      func(f *mp4.File)
		want        []mp4.BoxStructure
		checkTarget bool
	}{
		{
			desc:  "segment sidx removed",
			items: []mp4.BoxStructure{styp, uuid, sidx, frag},
			change: func(f *mp4.File) {
				f.Segments[0].Sidx, f.Segments[0].Sidxs = nil, nil
			},
			want: []mp4.BoxStructure{styp, uuid, frag},
		},
		{
			desc:        "styp replaced",
			items:       []mp4.BoxStructure{styp, &first, uuid, sidx, frag},
			change:      func(f *mp4.File) { f.Segments[0].Styp = newStyp },
			want:        []mp4.BoxStructure{newStyp, &first, uuid, sidx, frag},
			checkTarget: true,
		},
		{
			desc:        "styp removed",
			items:       []mp4.BoxStructure{styp, &first, uuid, sidx, frag},
			change:      func(f *mp4.File) { f.Segments[0].Styp = nil },
			want:        []mp4.BoxStructure{&first, uuid, sidx, frag},
			checkTarget: true,
		},
		{
			desc:   "file-level sidx removed",
			items:  []mp4.BoxStructure{init.Ftyp, init.Moov, sidx, uuid, sidx, frag},
			change: func(f *mp4.File) { f.Sidxs = f.Sidxs[:1] },
			want:   []mp4.BoxStructure{init.Ftyp, init.Moov, uuid, sidx, frag},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			f, err := mp4.DecodeFile(bytes.NewReader(encodeAll(t, c.items...)))
			if err != nil {
				t.Fatal(err)
			}
			c.change(f)
			want := encodeAll(t, c.want...)
			sw := bits.NewFixedSliceWriter(len(want))
			if err := f.EncodeSW(sw); err != nil {
				t.Fatal(err)
			}
			for _, got := range [][]byte{encodeAll(t, f), sw.Bytes()} {
				if !bytes.Equal(got, want) {
					t.Fatalf("encoded %d bytes differ from the %d bytes wanted", len(got), len(want))
				}
				if c.checkTarget {
					start := uint64(0)
					if f.Segments[0].Styp != nil {
						start = f.Segments[0].Styp.Size()
					}
					index, err := mp4.DecodeBox(start, bytes.NewReader(got[start:]))
					if err != nil {
						t.Fatal(err)
					}
					target := index.(*mp4.SidxBox).AnchorPoint
					if wantPos := uint64(len(want)) - frag.Size(); target != wantPos || string(got[target+4:target+8]) != "moof" {
						t.Errorf("sidx target %d, want moof at %d", target, wantPos)
					}
				}
			}
			if size := f.Segments[0].Size(); f.Init == nil && size != uint64(len(want)) {
				t.Errorf("segment size %d, want %d", size, len(want))
			}
		})
	}
}

func TestUpdateSidxFirstOffset(t *testing.T) {
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(1000, "video", "und")
	pad, styp, frag := mp4.NewFreeBox([]byte("abcd")), mp4.CreateStyp(), preMoofFragment(t, 1)
	idx := &mp4.SidxBox{ReferenceID: 1, Timescale: 1000, FirstOffset: 0,
		SidxRefs: []mp4.SidxRef{{ReferencedSize: uint32(styp.Size() + frag.Size()), SubSegmentDuration: 1024}}}
	for _, mode := range []mp4.EncFragFileMode{mp4.EncModeSegment, mp4.EncModeBoxTree} {
		for _, existing := range []bool{false, true} {
			boxes := []mp4.BoxStructure{init.Ftyp, init.Moov}
			if existing {
				boxes = append(boxes, idx)
			}
			data := encodeAll(t, append(boxes, pad, styp, frag)...)
			f, err := mp4.DecodeFile(bytes.NewReader(data), mp4.WithEncodeMode(mode))
			if err != nil {
				t.Fatal(err)
			}
			if err := f.UpdateSidx(true, false); err != nil {
				t.Fatal(err)
			}
			if existing && f.Sidx.FirstOffset != pad.Size() {
				t.Fatalf("mode %d: FirstOffset = %d, want %d", mode, f.Sidx.FirstOffset, pad.Size())
			}
			out := encodeAll(t, f)
			sw := bits.NewFixedSliceWriter(len(out))
			if err := f.EncodeSW(sw); err != nil {
				t.Fatal(err)
			}
			for _, encoded := range [][]byte{out, sw.Bytes()} {
				g, err := mp4.DecodeFile(bytes.NewReader(encoded))
				if err != nil {
					t.Fatal(err)
				}
				target := g.Sidx.AnchorPoint
				want := uint64(len(encoded)) - styp.Size() - frag.Size()
				if target != want || string(encoded[target+4:target+8]) != "styp" {
					t.Errorf("mode %d, existing %t: sidx target %d, want styp at %d", mode, existing, target, want)
				}
			}
		}
	}
}

// TestEncodeMfraLast checks that a box after the mfra is encoded before it, that the mfro then ends the file with the
// size of the mfra, also when the decoded value was wrong, and that the tfra entries still point at the moof boxes.
func TestEncodeMfraLast(t *testing.T) {
	styp, frag1, frag2 := mp4.CreateStyp(), preMoofFragment(t, 1), preMoofFragment(t, 2)
	moofPos1 := styp.Size()
	moofPos2 := moofPos1 + frag1.Size()
	mfra := &mp4.MfraBox{}
	if err := mfra.AddChild(&mp4.TfraBox{Version: 1, TrackID: 1, Entries: []mp4.TfraEntry{
		{Time: 0, MoofOffset: moofPos1, TrafNumber: 1, TrunNumber: 1, SampleNumber: 1},
		{Time: 1024, MoofOffset: moofPos2, TrafNumber: 1, TrunNumber: 1, SampleNumber: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := mfra.AddChild(&mp4.MfroBox{}); err != nil {
		t.Fatal(err)
	}
	uuid := testUUID()
	data := encodeAll(t, styp, frag1, frag2, mfra, uuid)
	mfroEnd := len(data) - int(uuid.Size())
	binary.BigEndian.PutUint32(data[mfroEnd-4:mfroEnd], 0) // a wrong parent_size

	f, err := mp4.DecodeFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	wantMisplaced := []mp4.MisplacedBox{{Type: "uuid", Pos: uint64(mfroEnd)}}
	if diff := deep.Equal(f.MisplacedBoxes, wantMisplaced); diff != nil {
		t.Errorf("misplaced boxes %v, diff %v", f.MisplacedBoxes, diff)
	}
	out := encodeAll(t, f)
	if got, want := binary.BigEndian.Uint32(out[len(out)-4:]), uint32(mfra.Size()); got != want {
		t.Errorf("mfro parent_size %d, want %d", got, want)
	}
	if !bytes.Equal(out, encodeAll(t, styp, frag1, frag2, uuid, mfra)) {
		t.Errorf("encoded file is not styp, fragments, uuid and mfra")
	}
	g, err := mp4.DecodeFile(bytes.NewReader(out), mp4.WithDecodeFlags(mp4.DecISMFlag))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range g.Mfra.Tfra.Entries {
		if typ := string(out[e.MoofOffset+4 : e.MoofOffset+8]); typ != "moof" {
			t.Errorf("tfra moof_offset %d points at %s", e.MoofOffset, typ)
		}
	}
}

// TestDecodeSegmentWithUUIDBeforeSidx checks that a segment with a C2PA manifest box between its styp and its first
// sidx, where c2pa-rs places it, encodes to the same bytes, so that the first sidx still references the moof.
func TestDecodeSegmentWithUUIDBeforeSidx(t *testing.T) {
	seg, err := os.ReadFile("testdata/interleaved_sidxs_segment.m4s")
	if err != nil {
		t.Fatal(err)
	}
	styp, err := mp4.DecodeBoxSR(0, bits.NewFixedSliceReader(seg))
	if err != nil || styp.Type() != "styp" {
		t.Fatalf("first box: %v, %v", styp, err)
	}
	data := slices.Concat(seg[:styp.Size()], encodeAll(t, testUUID()), seg[styp.Size():])

	f, err := mp4.DecodeFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.MisplacedBoxes) > 0 {
		t.Errorf("misplaced boxes %v", f.MisplacedBoxes)
	}
	if got := segmentSummaries(f)[0][:3]; !slices.Equal(got, []string{"styp", "uuid", "sidx"}) {
		t.Errorf("first segment starts with %q", got)
	}
	var out bytes.Buffer
	if err := f.Encode(&out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), data) {
		t.Errorf("encoded %d bytes differ from the %d input bytes", out.Len(), len(data))
	}
}

// TestDecodeMisplacedBoxes checks that the boxes after the mfra, which Encode writes before it, are listed in
// MisplacedBoxes, once each, with their type and position.
func TestDecodeMisplacedBoxes(t *testing.T) {
	mfra := &mp4.MfraBox{}
	if err := mfra.AddChild(&mp4.TfraBox{Version: 1, TrackID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := mfra.AddChild(&mp4.MfroBox{}); err != nil {
		t.Fatal(err)
	}
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(1000, "video", "und")

	cases := []struct {
		desc      string
		items     []mp4.BoxStructure
		misplaced []int // indices of the misplaced items
	}{
		{
			desc:      "after mfra",
			items:     []mp4.BoxStructure{preMoofFragment(t, 1), mfra, testUUID()},
			misplaced: []int{2},
		},
		{
			desc:      "ftyp and uuid after mfra",
			items:     []mp4.BoxStructure{preMoofFragment(t, 1), mfra, init.Ftyp, testUUID()},
			misplaced: []int{2, 3},
		},
		{
			desc:      "styp after mfra",
			items:     []mp4.BoxStructure{preMoofFragment(t, 1), mfra, mp4.CreateStyp()},
			misplaced: []int{2},
		},
		{
			desc:  "none",
			items: []mp4.BoxStructure{mp4.CreateStyp(), testUUID(), preMoofFragment(t, 1), mfra},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			data := encodeAll(t, c.items...)
			var want []mp4.MisplacedBox
			for _, i := range c.misplaced {
				want = append(want, mp4.MisplacedBox{Type: c.items[i].(mp4.Box).Type(),
					Pos: uint64(len(encodeAll(t, c.items[:i]...)))})
			}
			decoders := []struct {
				name   string
				decode func() (*mp4.File, error)
			}{
				{"DecodeFile", func() (*mp4.File, error) { return mp4.DecodeFile(bytes.NewReader(data)) }},
				{"DecodeFileSR", func() (*mp4.File, error) { return mp4.DecodeFileSR(bits.NewFixedSliceReader(data)) }},
			}
			for _, d := range decoders {
				f, err := d.decode()
				if err != nil {
					t.Fatalf("%s: %v", d.name, err)
				}
				if diff := deep.Equal(f.MisplacedBoxes, want); diff != nil {
					t.Errorf("%s: got %v, diff %v", d.name, f.MisplacedBoxes, diff)
				}
			}
		})
	}
}

// TestDecodeInitBoxes checks that the init segment keeps the boxes between ftyp and moov, such as a C2PA manifest
// box, that boxes between the moov and the first moof go to the first fragment, and that an init segment without
// fragments keeps the boxes after its moov, with both the file and the stream decoders.
func TestDecodeInitBoxes(t *testing.T) {
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(1000, "video", "und")
	free := mp4.NewFreeBox([]byte("pad"))
	cases := []struct {
		desc      string
		items     []mp4.BoxStructure
		wantInit  []string
		wantFrags []string
	}{
		{
			desc:      "with fragments",
			items:     []mp4.BoxStructure{init.Ftyp, testUUID(), init.Moov, free, preMoofFragment(t, 1)},
			wantInit:  []string{"ftyp", "uuid", "moov"},
			wantFrags: []string{"free moof mdat"},
		},
		{
			desc:     "init only",
			items:    []mp4.BoxStructure{init.Ftyp, testUUID(), init.Moov, free},
			wantInit: []string{"ftyp", "uuid", "moov", "free"},
		},
	}
	initSummary := func(is *mp4.InitSegment) []string {
		var types []string
		for _, c := range is.Children {
			types = append(types, c.Type())
		}
		return types
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			data := encodeAll(t, c.items...)
			decoders := []struct {
				name   string
				decode func() (*mp4.File, error)
			}{
				{"DecodeFile", func() (*mp4.File, error) { return mp4.DecodeFile(bytes.NewReader(data)) }},
				{"DecodeFileSR", func() (*mp4.File, error) { return mp4.DecodeFileSR(bits.NewFixedSliceReader(data)) }},
			}
			for _, d := range decoders {
				f, err := d.decode()
				if err != nil {
					t.Fatalf("%s: %v", d.name, err)
				}
				if got := initSummary(f.Init); !slices.Equal(got, c.wantInit) {
					t.Errorf("%s: init boxes %q, want %q", d.name, got, c.wantInit)
				}
				if len(f.MisplacedBoxes) > 0 {
					t.Errorf("%s: misplaced boxes %v", d.name, f.MisplacedBoxes)
				}
				var frags []string
				for _, seg := range f.Segments {
					for _, frag := range seg.Fragments {
						frags = append(frags, fragmentSummary(frag))
					}
				}
				if !slices.Equal(frags, c.wantFrags) {
					t.Errorf("%s: fragments %q, want %q", d.name, frags, c.wantFrags)
				}
				var out bytes.Buffer
				if err := f.Encode(&out); err != nil {
					t.Fatalf("%s: encode: %v", d.name, err)
				}
				if !bytes.Equal(out.Bytes(), data) {
					t.Errorf("%s: encoded %d bytes differ from the %d input bytes", d.name, out.Len(), len(data))
				}
			}

			var frags []string
			sf, err := mp4.InitDecodeStream(bytes.NewReader(data),
				mp4.WithFragmentCallback(func(frag *mp4.Fragment, _ mp4.SampleAccessor) error {
					frags = append(frags, fragmentSummary(frag))
					return nil
				}))
			if err != nil {
				t.Fatal(err)
			}
			if err := sf.ProcessFragments(); err != nil {
				t.Fatal(err)
			}
			if got := initSummary(sf.Init); !slices.Equal(got, c.wantInit) {
				t.Errorf("stream: init boxes %q, want %q", got, c.wantInit)
			}
			if !slices.Equal(frags, c.wantFrags) {
				t.Errorf("stream: fragments %q, want %q", frags, c.wantFrags)
			}
		})
	}
}

func createFragment(t *testing.T, seqNr, dur uint32, decTime uint64) *mp4.Fragment {
	frag, err := mp4.CreateFragment(seqNr, 1)
	if err != nil {
		t.Fail()
	}
	frag.AddFullSample(mp4.FullSample{
		Sample: mp4.Sample{
			Flags:                 0x0,
			Dur:                   dur,
			Size:                  6,
			CompositionTimeOffset: 0,
		},
		DecodeTime: decTime,
		Data:       []byte{0, 1, 2, 3, 4, 5},
	})
	return frag
}

// TestDecodeSidxBoundaries checks an index of indexes, two segments per index
// and a fragment past the last reference. Only the first fragment of a segment
// starts at the indexed position.
func TestDecodeSidxBoundaries(t *testing.T) {
	var media []byte
	for seq := uint32(1); seq <= 9; seq++ {
		media = append(media, encodeAll(t, preMoofFragment(t, seq, testPrft(1, 24)))...)
	}
	size := uint32(len(media) / 9 * 2)
	ref := mp4.SidxRef{ReferencedSize: size, SubSegmentDuration: 2048}
	second := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, EarliestPresentationTime: 4096,
		FirstOffset: uint64(2 * size), SidxRefs: []mp4.SidxRef{ref, ref}}
	first := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, FirstOffset: second.Size(), SidxRefs: []mp4.SidxRef{ref, ref}}
	index := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, SidxRefs: []mp4.SidxRef{
		{ReferenceType: 1, ReferencedSize: uint32(first.Size()), SubSegmentDuration: 4096},
		{ReferenceType: 1, ReferencedSize: uint32(second.Size()), SubSegmentDuration: 4096},
	}}
	header := encodeAll(t, index, first, second)
	data := slices.Concat(header, media)
	f, err := mp4.DecodeFile(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Segments) != 4 {
		t.Fatalf("got %d segments, want 4", len(f.Segments))
	}
	for i, want := range []int{2, 2, 2, 3} {
		seg := f.Segments[i]
		start := uint64(len(header)) + uint64(i)*uint64(size)
		if seg.StartPos != start || len(seg.Fragments) != want {
			t.Errorf("segment %d: start %d, fragments %d, want %d and %d", i, seg.StartPos, len(seg.Fragments), start, want)
		}
	}
	if !bytes.Equal(encodeAll(t, f), data) {
		t.Error("encoded bytes differ from input")
	}
}

// An index reference skips the rest of its sidx, even a media reference.
func TestMixedSidxReferences(t *testing.T) {
	f := mp4.NewFile()
	frag := createFragment(t, 1, 1024, 0)
	size := frag.Size()
	ref := mp4.SidxRef{ReferencedSize: uint32(size), SubSegmentDuration: 1024}
	child := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, EarliestPresentationTime: 1024, SidxRefs: []mp4.SidxRef{ref, ref}}
	parent := &mp4.SidxBox{ReferenceID: 1, Timescale: 1024, SidxRefs: []mp4.SidxRef{
		ref, {ReferenceType: 1, ReferencedSize: uint32(child.Size()), SubSegmentDuration: 2048}, ref,
	}}
	parent.AnchorPoint = parent.Size()
	child.AnchorPoint = parent.Size() + size + child.Size()
	f.AddSidx(parent)
	pos := parent.AnchorPoint
	for i, fragment := range []*mp4.Fragment{frag, createFragment(t, 2, 1024, 1024), createFragment(t, 3, 1024, 2048)} {
		if i == 1 {
			f.AddSidx(child)
			pos += child.Size()
		}
		for _, box := range fragment.Children {
			f.AddChild(box, pos)
			pos += box.Size()
		}
	}
	if len(f.Segments) != 3 || f.Segments[1].StartPos != child.AnchorPoint {
		t.Errorf("expected three segments with the second starting after the child index, got %d", len(f.Segments))
	}
}

func TestGetSegmentBoundariesFromSidx(t *testing.T) {
	file, err := os.Open("./testdata/bbb5s_aac_sidx.mp4")
	if err != nil {
		t.Error(err)
	}

	parsedFile, err := mp4.DecodeFile(file, mp4.WithDecodeFlags(mp4.DecISMFlag))
	if err != nil {
		t.Error(err)
	}
	if len(parsedFile.Segments) != 3 {
		t.Errorf("not 3 segments in file but %d", len(parsedFile.Segments))
	}
}

func TestGetSegmentBoundariesFromMfra(t *testing.T) {
	file, err := os.Open("./testdata/bbb5s_aac.isma")
	if err != nil {
		t.Error(err)
	}

	parsedFile, err := mp4.DecodeFile(file, mp4.WithDecodeFlags(mp4.DecISMFlag))
	if err != nil {
		t.Error(err)
	}
	if len(parsedFile.Segments) != 3 {
		t.Errorf("not 3 segments in file but %d", len(parsedFile.Segments))
	}
}

func TestUpdateSidx(t *testing.T) {
	file, err := os.Open("./testdata/prog_8s_dec_dashinit.mp4")
	if err != nil {
		t.Error(err)
	}

	parsedFile, err := mp4.DecodeFile(file)
	if err != nil {
		t.Error(err)
	}
	err = parsedFile.UpdateSidx(false, false)
	if err != nil {
		t.Error(err)
	}
	if parsedFile.Sidx != nil {
		t.Error("sidx should not be present")
	}
	err = parsedFile.UpdateSidx(true, false)
	if err != nil {
		t.Error(err)
	}
	if parsedFile.Sidx == nil {
		t.Error("sidx should be present")
	}
}

// TestUpdateSidxValues checks the values that UpdateSidx gives a new sidx box, and an existing one.
func TestUpdateSidxValues(t *testing.T) {
	ref := func(size, dur uint32) mp4.SidxRef {
		return mp4.SidxRef{ReferencedSize: size, SubSegmentDuration: dur, StartsWithSAP: 1, SAPType: 1}
	}
	testCases := []struct {
		desc       string
		file       string
		flags      mp4.DecFileFlags
		nonZeroEPT bool
		wantSidx   mp4.SidxBox
	}{
		{
			desc: "segments with styp",
			file: "v300_multiple_segments.mp4",
			wantSidx: mp4.SidxBox{Version: 1, ReferenceID: 2, Timescale: 90000, SidxRefs: []mp4.SidxRef{
				ref(25592, 180000), ref(36602, 180000), ref(37859, 180000), ref(38637, 180000),
			}},
		},
		{
			desc:  "segments with styp, one segment for each moof",
			file:  "v300_multiple_segments.mp4",
			flags: mp4.DecStartOnMoof,
			wantSidx: mp4.SidxBox{Version: 1, ReferenceID: 2, Timescale: 90000, SidxRefs: []mp4.SidxRef{
				ref(25592, 180000), ref(36602, 180000), ref(37859, 180000), ref(38637, 180000),
			}},
		},
		{
			desc:       "earliest presentation time",
			file:       "v300_multiple_segments.mp4",
			nonZeroEPT: true,
			wantSidx: mp4.SidxBox{Version: 1, ReferenceID: 2, Timescale: 90000, EarliestPresentationTime: 6000,
				SidxRefs: []mp4.SidxRef{
					ref(25592, 180000), ref(36602, 180000), ref(37859, 180000), ref(38637, 180000),
				}},
		},
		{
			// The video track gives the times, with the sample durations of its trex box.
			desc:       "two tracks in one segment",
			file:       "prog_8s_dec_dashinit.mp4",
			nonZeroEPT: true,
			wantSidx: mp4.SidxBox{Version: 1, ReferenceID: 2, Timescale: 90000, EarliestPresentationTime: 6000,
				SidxRefs: []mp4.SidxRef{ref(187518, 720000)}},
		},
		{
			desc:       "two tracks, one segment for each moof",
			file:       "prog_8s_dec_dashinit.mp4",
			flags:      mp4.DecStartOnMoof,
			nonZeroEPT: true,
			wantSidx: mp4.SidxBox{Version: 1, ReferenceID: 2, Timescale: 90000, EarliestPresentationTime: 6000,
				SidxRefs: []mp4.SidxRef{ref(111649, 450000), ref(75869, 270000)}},
		},
		{
			// The sidx box of the file is filled in again, and keeps its place.
			desc:       "file with a sidx box",
			file:       "bbb5s_aac_sidx.mp4",
			nonZeroEPT: true,
			wantSidx: mp4.SidxBox{Version: 1, ReferenceID: 3, Timescale: 48000, AnchorPoint: 883, SidxRefs: []mp4.SidxRef{
				ref(32044, 95232), ref(31928, 96256), ref(16326, 49152),
			}},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			f, err := mp4.DecodeFile(bytes.NewReader(data), mp4.WithDecodeFlags(tc.flags))
			if err != nil {
				t.Fatal(err)
			}
			if err := f.UpdateSidx(true, tc.nonZeroEPT); err != nil {
				t.Fatal(err)
			}
			if diff := deep.Equal(f.Sidx, &tc.wantSidx); diff != nil {
				t.Errorf("sidx: %v", diff)
			}
			if len(f.Sidxs) != 1 || f.Sidxs[0] != f.Sidx {
				t.Errorf("got %d sidx boxes, want the one sidx box of the file", len(f.Sidxs))
			}
		})
	}
}

// withLastMdatSize returns the file with a new size in the header of its last mdat box,
// which is the last box of the file.
func withLastMdatSize(t *testing.T, data []byte, size uint32) []byte {
	t.Helper()
	f, err := mp4.DecodeFile(bytes.NewReader(data), mp4.WithDecodeMode(mp4.DecModeLazyMdat))
	if err != nil {
		t.Fatal(err)
	}
	lastSeg := f.Segments[len(f.Segments)-1]
	mdat := lastSeg.Fragments[len(lastSeg.Fragments)-1].Mdat
	if mdat.StartPos+mdat.Size() != uint64(len(data)) {
		t.Fatal("the last mdat box is not the last box of the file")
	}
	out := bytes.Clone(data)
	binary.BigEndian.PutUint32(out[mdat.StartPos:], size)
	return out
}

// TestUpdateSidxSegmentTooLarge checks that UpdateSidx returns an error for a segment whose
// size or duration does not fit a sidx box, and neither adds a sidx box nor changes one.
func TestUpdateSidxSegmentTooLarge(t *testing.T) {
	for _, file := range []string{"v300_multiple_segments.mp4", "bbb5s_aac_sidx.mp4"} {
		t.Run("size, "+file, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + file)
			if err != nil {
				t.Fatal(err)
			}
			// The last segment gets an mdat box of 2^31 bytes, of which the file has only the start.
			f, err := mp4.DecodeFile(bytes.NewReader(withLastMdatSize(t, data, 1<<31)), mp4.WithDecodeMode(mp4.DecModeLazyMdat))
			if err != nil {
				t.Fatal(err)
			}
			layout, err := f.SegmentLayout()
			if err != nil {
				t.Fatal(err)
			}
			if last := layout.Segments[len(layout.Segments)-1]; last.Size <= 1<<31 {
				t.Fatalf("last segment has %d bytes, want more than 2^31", last.Size)
			}
			var before *mp4.SidxBox
			if f.Sidx != nil {
				sidx := *f.Sidx
				sidx.SidxRefs = slices.Clone(sidx.SidxRefs)
				before = &sidx
			}
			err = f.UpdateSidx(true, true)
			wantErr := fmt.Sprintf("segment %d has", len(layout.Segments))
			if err == nil || !strings.Contains(err.Error(), wantErr) || !strings.Contains(err.Error(), "bytes") {
				t.Errorf("error %v, want one with %q about its bytes", err, wantErr)
			}
			if diff := deep.Equal(f.Sidx, before); diff != nil {
				t.Errorf("sidx changed: %v", diff)
			}
		})
	}
	t.Run("duration", func(t *testing.T) {
		var buf bytes.Buffer
		init := mp4.CreateEmptyInit()
		init.AddEmptyTrack(90000, "video", "und")
		if err := init.Encode(&buf); err != nil {
			t.Fatal(err)
		}
		frag, err := mp4.CreateFragment(1, 1)
		if err != nil {
			t.Fatal(err)
		}
		for i := uint64(0); i < 2; i++ {
			frag.AddFullSample(mp4.FullSample{
				Sample:     mp4.Sample{Flags: mp4.SyncSampleFlags, Dur: math.MaxUint32, Size: 4},
				DecodeTime: i * math.MaxUint32,
				Data:       make([]byte, 4),
			})
		}
		if err := frag.Encode(&buf); err != nil {
			t.Fatal(err)
		}
		f, err := mp4.DecodeFile(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		err = f.UpdateSidx(true, true)
		if err == nil || !strings.Contains(err.Error(), "segment 1 has the duration 8589934590") {
			t.Errorf("error %v, want one about the duration of segment 1", err)
		}
		if f.Sidx != nil {
			t.Error("a sidx box was added")
		}
	})
}

func TestEmptyMdat(t *testing.T) {
	testCases := []struct {
		desc          string
		mdatSizes     []uint64
		expectedError string
	}{
		{desc: "2 non-empty", mdatSizes: []uint64{24, 16},
			expectedError: "only one non-empty mdat box supported (payload sizes 16 and 8)"},
		{desc: "empty + normal", mdatSizes: []uint64{8, 16}, expectedError: ""},
		{desc: "normal+empty", mdatSizes: []uint64{16, 8}, expectedError: ""},
		{desc: "empty+normal+empty", mdatSizes: []uint64{8, 16, 8}, expectedError: ""},
	}
	for _, tc := range testCases {
		for _, readSlice := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s_readSlice_%t", tc.desc, readSlice), func(t *testing.T) {
				buf := bytes.Buffer{}
				for _, mdatSize := range tc.mdatSizes {
					mdat := &mp4.MdatBox{}
					if mdatSize > 8 {
						mdat.Data = make([]byte, mdatSize-8)
					}
					err := mdat.Encode(&buf)
					if err != nil {
						t.Error(err)
					}
				}
				var decFile *mp4.File
				var err error
				if readSlice {
					sr := bits.NewFixedSliceReader(buf.Bytes())
					decFile, err = mp4.DecodeFileSR(sr)
				} else {
					decFile, err = mp4.DecodeFile(&buf)
				}
				if tc.expectedError != "" {
					if err == nil {
						t.Error("expected error")
					} else if err.Error() != tc.expectedError {
						t.Errorf("expected error %s, got %s", tc.expectedError, err.Error())
					}
					return
				}
				if err != nil {
					t.Error(err)
				}
				mdat := decFile.Mdat
				if mdat.Size() == 8 {
					t.Error("f.Mdat points to empty file although there is a non-empty mdat")
				}
			})
		}
	}
}

func TestDecodeTrunctedFile(t *testing.T) {
	file, err := os.Open("./testdata/init_truncated.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	// Attempt to decode the file
	boxTree, err := mp4.DecodeFile(file)
	if err == nil {
		t.Error("expected error for truncated file, but got nil")
	} else {
		t.Logf("expected error for truncated file: %s", err)
	}
	if boxTree == nil {
		t.Fatal("expected boxTree to be returned for truncated file")
	}
	if boxTree != nil && boxTree.Ftyp == nil {
		t.Error("expected styp box to be present in truncated file")
	}
}

func TestAddChildMoovWithNilChain(t *testing.T) {
	// A moov with nil Trak should not panic
	f := mp4.NewFile()
	moov := &mp4.MoovBox{}
	f.AddChild(moov, 0)
	if f.Moov != moov {
		t.Error("expected Moov to be set")
	}
}

func TestAddChildMoovWithoutFtyp(t *testing.T) {
	// Moov arriving before ftyp should not panic on nil Ftyp
	f := mp4.NewFile()
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(48000, "audio", "en")
	moov := init.Moov
	// Clear stts to trigger fragmented path
	moov.Trak.Mdia.Minf.Stbl.Stts.SampleCount = nil
	f.AddChild(moov, 0)
	if !f.IsFragmented() {
		t.Error("expected file to be fragmented")
	}
}

func TestAddChildMdatFragmentedNoSegments(t *testing.T) {
	// An mdat in fragmented mode with no segments should not panic
	f := mp4.NewFile()
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(48000, "audio", "en")
	moov := init.Moov
	moov.Trak.Mdia.Minf.Stbl.Stts.SampleCount = nil
	f.AddChild(moov, 0)
	// Now add an mdat without any moof/segment - should not panic
	mdat := &mp4.MdatBox{}
	f.AddChild(mdat, 100)
}

func TestCopySampleDataNilMdat(t *testing.T) {
	f := mp4.NewFile()
	trak := &mp4.TrakBox{}
	buf := &bytes.Buffer{}
	err := f.CopySampleData(buf, nil, trak, 1, 1, nil)
	if err == nil {
		t.Error("expected error for nil mdat")
	}
}

// TestCopySampleDataExternalData checks that a track whose sample data are in
// another file, through a dref url entry, gives an error instead of reading
// this file's mdat box.
func TestCopySampleDataExternalData(t *testing.T) {
	for _, name := range []string{"testdata/prog_8s_dref.mp4", "testdata/prog_8s.mp4"} {
		t.Run(name, func(t *testing.T) {
			fd, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer fd.Close()
			f, err := mp4.DecodeFile(fd, mp4.WithDecodeMode(mp4.DecModeLazyMdat))
			if err != nil {
				t.Fatal(err)
			}
			trak := f.Moov.Traks[0]
			if name == "testdata/prog_8s.mp4" {
				// Same track, but data in this file's mdat: replace the dref
				// entry to check that the dref, not a missing mdat, gives the error.
				dref := &mp4.DrefBox{}
				dref.AddChild(&mp4.URLBox{Location: "prog_8s.mp4"})
				trak.Mdia.Minf.Dinf.Dref = dref
			}
			err = f.CopySampleData(&bytes.Buffer{}, fd, trak, 1, 1, nil)
			if err == nil || !strings.Contains(err.Error(), "has its data outside this file") {
				t.Errorf("expected external data error, got %v", err)
			}
		})
	}
}

func TestNilMdatReadAndCopyData(t *testing.T) {
	var mdat *mp4.MdatBox
	if _, err := mdat.ReadData(0, 1, nil); err == nil {
		t.Error("expected error from ReadData on nil mdat")
	}
	if _, err := mdat.CopyData(0, 1, nil, &bytes.Buffer{}); err == nil {
		t.Error("expected error from CopyData on nil mdat")
	}
}

func TestCopySampleDataIncompleteTrak(t *testing.T) {
	f := mp4.NewFile()
	mdat := &mp4.MdatBox{Data: []byte{0}}
	f.AddChild(mdat, 0)
	trak := &mp4.TrakBox{} // No Mdia
	buf := &bytes.Buffer{}
	err := f.CopySampleData(buf, nil, trak, 1, 1, nil)
	if err == nil {
		t.Error("expected error for incomplete trak structure")
	}
}

func TestCopySampleDataMissingSampleTableBoxes(t *testing.T) {
	orig, err := os.ReadFile("testdata/prog_8s.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for _, boxType := range []string{"stsc", "stsz", "stco"} {
		t.Run(boxType, func(t *testing.T) {
			data := bytes.Clone(orig)
			idx := bytes.Index(data, []byte(boxType))
			if idx < 0 {
				t.Fatalf("box %q not found in test file", boxType)
			}
			copy(data[idx:idx+4], "free")
			f, err := mp4.DecodeFile(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeFile: %v", err)
			}
			err = f.CopySampleData(&bytes.Buffer{}, bytes.NewReader(data), f.Moov.Traks[0], 1, 1, nil)
			if err == nil {
				t.Error("expected error for a track without " + boxType)
			}
		})
	}
}

func TestUpdateSidxNilMvex(t *testing.T) {
	f := mp4.NewFile()
	// Build a minimal fragmented file with no mvex
	init := mp4.CreateEmptyInit()
	init.AddEmptyTrack(48000, "audio", "en")
	moov := init.Moov
	moov.Mvex = nil
	moov.Trak.Mdia.Minf.Stbl.Stts.SampleCount = nil
	f.AddChild(init.Ftyp, 0)
	f.AddChild(moov, uint64(init.Ftyp.Size()))

	seg := mp4.NewMediaSegment()
	frag := createFragment(t, 1, 1024, 0)
	seg.AddFragment(frag)
	f.AddMediaSegment(seg)

	err := f.UpdateSidx(true, false)
	if err == nil {
		t.Error("expected error for nil mvex")
	}
}

// TestCopySampleDataCorruptTables checks that chunk offsets or sample sizes
// pointing outside the mdat data give an error instead of a panic.
func TestCopySampleDataCorruptTables(t *testing.T) {
	cases := []struct {
		desc    string
		corrupt func(stbl *mp4.StblBox)
	}{
		{
			desc: "chunk offset beyond mdat",
			corrupt: func(stbl *mp4.StblBox) {
				for i := range stbl.Stco.ChunkOffset {
					stbl.Stco.ChunkOffset[i] += 1 << 28
				}
			},
		},
		{
			desc: "chunk offset before mdat payload",
			corrupt: func(stbl *mp4.StblBox) {
				for i := range stbl.Stco.ChunkOffset {
					stbl.Stco.ChunkOffset[i] = 0
				}
			},
		},
		{
			desc: "sample size beyond mdat",
			corrupt: func(stbl *mp4.StblBox) {
				stbl.Stsz.SampleSize[0] = 0xffffffff
			},
		},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			fd, err := os.Open("testdata/bbb_prog_10s.mp4")
			if err != nil {
				t.Fatal(err)
			}
			defer fd.Close()
			f, err := mp4.DecodeFile(fd)
			if err != nil {
				t.Fatal(err)
			}
			trak := f.Moov.Trak
			c.corrupt(trak.Mdia.Minf.Stbl)
			var buf bytes.Buffer
			if err := f.CopySampleData(&buf, fd, trak, 1, 10, nil); err == nil {
				t.Error("expected error for corrupt sample tables, got nil")
			}
		})
	}
}

// TestWriteToFile checks that WriteToFile produces exactly the bytes that
// Encode does. A segment exercises the many small boxes of a moof, and a
// progressive file exercises a large mdat payload. A missing Flush of the
// write buffer would show up here as a truncated file.
func TestWriteToFile(t *testing.T) {
	for _, name := range []string{"1.m4s", "bbb_prog_10s.mp4"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(path.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			f, err := mp4.DecodeFile(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := f.Encode(&buf); err != nil {
				t.Fatal(err)
			}
			outPath := path.Join(t.TempDir(), name)
			if err := mp4.WriteToFile(f, outPath); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(outPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, buf.Bytes()) {
				t.Errorf("WriteToFile gave %d bytes, Encode gave %d", len(got), len(buf.Bytes()))
			}
		})
	}
}

// TestDecodeFileLazyMdatSizeAboveMaxInt64 checks that a lazy mdat whose size does not fit in an int64 is an error.
// As a seek offset, this size goes back to the moof before the mdat, which would then be decoded over and over.
func TestDecodeFileLazyMdatSizeAboveMaxInt64(t *testing.T) {
	initData, err := os.ReadFile("testdata/init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	frag, err := mp4.CreateFragment(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	frag.AddFullSample(mp4.FullSample{
		Sample: mp4.Sample{Flags: mp4.SyncSampleFlags, Dur: 1000, Size: 4},
		Data:   []byte{1, 2, 3, 4},
	})
	var fragData bytes.Buffer
	if err := frag.Encode(&fragData); err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	data.Write(initData)
	moofStart := data.Len()
	data.Write(fragData.Bytes()[:frag.Moof.Size()])
	mdatSize := uint64(int64(moofStart - data.Len()))
	if err := mp4.EncodeHeaderWithSize("mdat", mdatSize, true, &data); err != nil {
		t.Fatal(err)
	}

	r := &countingReadSeeker{ReadSeeker: bytes.NewReader(data.Bytes()), maxOps: 1000}
	_, err = mp4.DecodeFile(r, mp4.WithDecodeMode(mp4.DecModeLazyMdat))
	if err == nil || !strings.Contains(err.Error(), "larger than the largest file offset") {
		t.Errorf("got error %v, want one about the mdat size", err)
	}
}

// TestUpdateSidxReferenceID checks that the reference ID of the sidx box is the ID of the reference track:
// the first video track, or else the first audio track.
func TestUpdateSidxReferenceID(t *testing.T) {
	testCases := []struct {
		desc   string
		file   string
		wantID uint32
	}{
		{desc: "video track 2", file: "testdata/v300_multiple_segments.mp4", wantID: 2},
		{desc: "audio track 3 with a sidx box in the file", file: "testdata/bbb5s_aac_sidx.mp4", wantID: 3},
		{desc: "video track 2 and audio track 1", file: "testdata/prog_8s_dec_dashinit.mp4", wantID: 2},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			f, _ := decodeTestFile(t, tc.file)
			if err := f.UpdateSidx(true, false); err != nil {
				t.Fatal(err)
			}
			if f.Sidx.ReferenceID != tc.wantID {
				t.Errorf("got reference ID %d, want %d", f.Sidx.ReferenceID, tc.wantID)
			}
		})
	}
}

// withBoxRenamed returns a copy of data in which the first occurrence of boxType, which must be the type of a box,
// is replaced by free, so that the box is missing for the decoder.
func withBoxRenamed(t *testing.T, data []byte, boxType string) []byte {
	t.Helper()
	i := bytes.Index(data, []byte(boxType))
	if i < 4 {
		t.Fatalf("no %s box", boxType)
	}
	out := bytes.Clone(data)
	copy(out[i:], "free")
	return out
}

// TestDecodeEncryptedFragmentsWithIncompleteTrak - encrypted fragments decode when the moov track lacks a box on
// the way to its sample entry. The track does not count as encrypted then, so its senc is parsed as without moov.
func TestDecodeEncryptedFragmentsWithIncompleteTrak(t *testing.T) {
	orig, err := os.ReadFile("testdata/prog_8s_enc_dashinit.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for _, boxType := range []string{"tkhd", "mdia", "minf", "stbl", "stsd"} {
		t.Run(boxType, func(t *testing.T) {
			data := withBoxRenamed(t, orig, boxType)
			if _, err := mp4.DecodeFile(bytes.NewReader(data)); err != nil {
				t.Errorf("DecodeFile: %v", err)
			}
			f, err := mp4.DecodeFileSR(bits.NewFixedSliceReader(data))
			if err != nil {
				t.Fatalf("DecodeFileSR: %v", err)
			}
			d := mp4.FragmentDecoder{Moov: f.Moov}
			n := 0
			decodeAllFragments(t, &d, data[bytes.Index(data, []byte("moof"))-4:], func(int, *mp4.Fragment) { n++ })
			if n == 0 {
				t.Error("FragmentDecoder decoded no fragment")
			}
		})
	}
}

// TestUpdateSidxMissingBoxes - UpdateSidx returns an error when the reference track has no tkhd or mdhd, and gives
// the same sidx when the first traf, which starts at decode time 0, has no tfdt.
func TestUpdateSidxMissingBoxes(t *testing.T) {
	orig, err := os.ReadFile("testdata/v300_multiple_segments.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for _, boxType := range []string{"tkhd", "mdhd"} {
		t.Run(boxType, func(t *testing.T) {
			f, err := mp4.DecodeFile(bytes.NewReader(withBoxRenamed(t, orig, boxType)))
			if err != nil {
				t.Fatal(err)
			}
			if err := f.UpdateSidx(true, true); err == nil || !strings.Contains(err.Error(), boxType) {
				t.Errorf("got error %v, want one about %s", err, boxType)
			}
		})
	}
	t.Run("tfdt", func(t *testing.T) {
		// The first tfdt of the file has baseMediaDecodeTime 0, so the sidx is the same without it.
		want, err := mp4.DecodeFile(bytes.NewReader(orig))
		if err != nil {
			t.Fatal(err)
		}
		if err := want.UpdateSidx(true, true); err != nil {
			t.Fatal(err)
		}
		f, err := mp4.DecodeFile(bytes.NewReader(withBoxRenamed(t, orig, "tfdt")))
		if err != nil {
			t.Fatal(err)
		}
		if f.Segments[0].Fragments[0].Moof.Traf.Tfdt != nil {
			t.Fatal("first traf still has a tfdt")
		}
		if err := f.UpdateSidx(true, true); err != nil {
			t.Fatal(err)
		}
		if diff := deep.Equal(f.Sidx, want.Sidx); diff != nil {
			t.Errorf("sidx differs: %v", diff)
		}
	})
}
