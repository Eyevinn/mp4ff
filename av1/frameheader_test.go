package av1

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestParseFrameHeaderShowExisting(t *testing.T) {
	seq, err := ParseSequenceHeader(mustHex(t, filmGrainSeqHdr))
	if err != nil {
		t.Fatal(err)
	}
	dec, _ := NewFrameHeaderDecoder(seq)
	fh, err := dec.ParseFrameHeader(0, 0, []byte{0x80}) // show_existing_frame = 1
	if err != nil {
		t.Fatal(err)
	}
	if !fh.ShowExistingFrame {
		t.Error("expected ShowExistingFrame")
	}
}

// TestShowExistingKeyFrameRefreshesRefs checks that showing an existing key frame refreshes all
// reference slots. Whether the last frame header has skip_mode_present depends on the order hints of
// the slots. The headers are from aomenc --enable-fwd-kf=1 --fwd-kf-dist=16.
func TestShowExistingKeyFrameRefreshesRefs(t *testing.T) {
	seq, err := ParseSequenceHeader(mustHex(t, "0000000cc4ff6736be6010"))
	if err != nil {
		t.Fatal(err)
	}
	dec, err := NewFrameHeaderDecoder(seq)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		desc            string
		header          string
		wantHeaderBytes int
	}{
		{"hidden key frame in slot 1", "01200109260c18634c148405d741c0", 15},
		{"show existing slot 1", "98", 0},
		{"hidden inter frame in slot 2", "01280109280c1863cf14dd70400100", 15},
		{"inter frame with skip_mode_present", "3241e400108c834b400618f3c5175c078000", 18},
	}
	for _, c := range cases {
		payload := append(mustHex(t, c.header), 0xff) // one byte of tile data
		fh, err := dec.ParseFrameHeader(0, 0, payload)
		if err != nil {
			t.Fatalf("%s: %v", c.desc, err)
		}
		if fh.HeaderBytes != c.wantHeaderBytes {
			t.Errorf("%s: got %d header bytes, want %d", c.desc, fh.HeaderBytes, c.wantHeaderBytes)
		}
	}
}

func TestNewFrameHeaderDecoderErrors(t *testing.T) {
	if _, err := NewFrameHeaderDecoder(nil); err == nil {
		t.Error("expected error for nil sequence header")
	}
	dec, _ := NewFrameHeaderDecoder(&SequenceHeader{})
	if _, err := dec.ParseFrameHeader(0, 0, nil); err == nil {
		t.Error("expected error for empty payload")
	}
}

// TestFrameHeaderDecoderFateVectors parses every frame of every AV1 IVF test vector in
// MP4FF_AV1_TESTVECTORS_DIR in decode order and checks that the frame headers parse, the
// first coded frame is a key frame, and every resolved size is within the sequence maximum.
// Skipped when the dir is unset.
func TestFrameHeaderDecoderFateVectors(t *testing.T) {
	dir := os.Getenv("MP4FF_AV1_TESTVECTORS_DIR")
	if dir == "" {
		t.Skip("set MP4FF_AV1_TESTVECTORS_DIR to an AV1 IVF test-vector directory to run")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.ivf"))
	if len(files) == 0 {
		t.Skipf("no *.ivf files in %s", dir)
	}
	for _, f := range files {
		f := f
		t.Run(filepath.Base(f), func(t *testing.T) {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			frames := ivfFrames(t, data)
			var seq *SequenceHeader
			var dec *FrameHeaderDecoder
			firstCoded := true
			for fi, frame := range frames {
				obus, err := SplitOBUs(frame)
				if err != nil {
					t.Fatalf("frame %d: split: %v", fi, err)
				}
				for _, o := range obus {
					switch o.Header.Type {
					case OBUSequenceHeader:
						seq, err = ParseSequenceHeader(o.Payload)
						if err != nil {
							t.Fatalf("frame %d: sequence header: %v", fi, err)
						}
						dec, _ = NewFrameHeaderDecoder(seq)
					case OBUFrame, OBUFrameHeader:
						if dec == nil {
							t.Fatalf("frame %d: frame before sequence header", fi)
						}
						fh, err := dec.ParseFrameHeader(o.Header.TemporalID, o.Header.SpatialID, o.Payload)
						if err != nil {
							t.Fatalf("frame %d: frame header: %v", fi, err)
						}
						if fh.ShowExistingFrame {
							continue
						}
						if firstCoded {
							if fh.FrameType != FrameTypeKey {
								t.Errorf("first coded frame is %s, want KEY_FRAME", fh.FrameType)
							}
							firstCoded = false
						}
						if fh.UpscaledWidth == 0 || fh.FrameHeight == 0 {
							t.Errorf("frame %d: zero resolution %dx%d", fi, fh.UpscaledWidth, fh.FrameHeight)
						}
						if fh.UpscaledWidth > seq.Width() || fh.FrameHeight > seq.Height() {
							t.Errorf("frame %d: resolution %dx%d exceeds sequence max %dx%d",
								fi, fh.UpscaledWidth, fh.FrameHeight, seq.Width(), seq.Height())
						}
					}
				}
			}
		})
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
