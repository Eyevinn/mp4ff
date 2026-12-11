package mp4

import (
	"fmt"
	"io"
	"slices"

	"github.com/Eyevinn/mp4ff/bits"
)

// MediaSegment is an MP4 Media Segment with one or more Fragments.
//
// A decoded segment lists its top-level boxes before the first fragment in StartBoxes, in decoded order: the styp,
// the sidx boxes, and boxes before or between them, such as a C2PA manifest box. Boxes after the last sidx, or after
// the styp of a segment without sidx, belong to the first fragment, where the first sidx reference starts.
// Encode writes StartBoxes as they are while their styp and sidx boxes are Styp and Sidxs, in that order.
// Otherwise, such as for a segment built in code or after Styp or Sidxs have been changed, it writes Styp, the other
// StartBoxes and then Sidxs.
type MediaSegment struct {
	Styp        *StypBox
	Sidx        *SidxBox   // The first sidx box in a segment
	Sidxs       []*SidxBox // All sidx boxes in a segment
	StartBoxes  []Box      // Top-level boxes before the first fragment, including Styp and Sidxs, in order
	Fragments   []*Fragment
	EncOptimize EncOptimize
	StartPos    uint64 // Start position in file
}

// NewMediaSegment - create empty MediaSegment with CMAF styp box
func NewMediaSegment() *MediaSegment {
	return &MediaSegment{
		Styp:        CreateStyp(),
		Fragments:   nil,
		EncOptimize: OptimizeNone,
	}
}

// NewMediaSegmentWithStyp - create empty MediaSegment with styp box
func NewMediaSegmentWithStyp(styp *StypBox) *MediaSegment {
	return &MediaSegment{
		Styp:        styp,
		Fragments:   nil,
		EncOptimize: OptimizeNone,
	}
}

// NewMediaSegmentWithoutStyp - create empty media segment with no styp box
func NewMediaSegmentWithoutStyp() *MediaSegment {
	return &MediaSegment{
		Styp:        nil,
		Fragments:   nil,
		EncOptimize: OptimizeNone,
	}
}

// AddSidx adds a sidx box to the MediaSegment.
func (s *MediaSegment) AddSidx(sidx *SidxBox) {
	if len(s.Sidxs) == 0 {
		s.Sidx = sidx
	}
	s.Sidxs = append(s.Sidxs, sidx)
}

// AddFragment - Add a fragment to a MediaSegment
func (s *MediaSegment) AddFragment(f *Fragment) {
	s.Fragments = append(s.Fragments, f)
}

// LastFragment returns the currently last fragment, or nil if no fragments.
func (s *MediaSegment) LastFragment() *Fragment {
	if len(s.Fragments) == 0 {
		return nil
	}
	return s.Fragments[len(s.Fragments)-1]
}

// startBoxesAsDecoded reports whether the styp and sidx boxes in StartBoxes are Styp and Sidxs, in that order, so
// that StartBoxes can be written as it is.
func (s *MediaSegment) startBoxesAsDecoded() bool {
	if len(s.StartBoxes) == 0 {
		return false
	}
	stypFound, nrSidx := false, 0
	for _, b := range s.StartBoxes {
		switch box := b.(type) {
		case *StypBox:
			if stypFound || box != s.Styp {
				return false
			}
			stypFound = true
		case *SidxBox:
			if nrSidx == len(s.Sidxs) || box != s.Sidxs[nrSidx] {
				return false
			}
			nrSidx++
		}
	}
	return stypFound == (s.Styp != nil) && nrSidx == len(s.Sidxs)
}

// forEachStartBox calls fn for each box before the fragments, in the order that Encode writes them, and stops at the
// first error.
func (s *MediaSegment) forEachStartBox(fn func(b Box) error) error {
	if s.startBoxesAsDecoded() {
		for _, b := range s.StartBoxes {
			if err := fn(b); err != nil {
				return err
			}
		}
		return nil
	}
	if s.Styp != nil {
		if err := fn(s.Styp); err != nil {
			return err
		}
	}
	for _, b := range s.StartBoxes {
		switch b.(type) {
		case *StypBox, *SidxBox:
			continue
		}
		if err := fn(b); err != nil {
			return err
		}
	}
	for _, sidx := range s.Sidxs {
		if err := fn(sidx); err != nil {
			return err
		}
	}
	return nil
}

// ParseSenc parses any deferred senc boxes in all fragments using encryption info from the init segment.
// This is needed when the init segment is in a separate file and was not available during decoding.
func (s *MediaSegment) ParseSenc(init *InitSegment) error {
	for _, frag := range s.Fragments {
		err := frag.ParseSenc(init)
		if err != nil {
			return err
		}
	}
	return nil
}

// Size - return size of media segment
func (s *MediaSegment) Size() uint64 {
	var size uint64 = 0
	_ = s.forEachStartBox(func(b Box) error {
		size += b.Size()
		return nil
	})
	for _, f := range s.Fragments {
		size += f.Size()
	}
	return size
}

// Encode - Write MediaSegment via writer.
// The styp, sidx and other boxes before the fragments are written with one Write call each, and the fragments as
// described for Fragment.Encode, so a buffered writer still saves a few small writes when w is a file.
// See the package documentation section "Writing files and segments efficiently".
func (s *MediaSegment) Encode(w io.Writer) error {
	err := s.forEachStartBox(func(b Box) error { return b.Encode(w) })
	if err != nil {
		return err
	}
	for _, f := range s.Fragments {
		f.EncOptimize = s.EncOptimize
		err := f.Encode(w)
		if err != nil {
			return err
		}
	}
	return nil
}

// EncodeSW - Write MediaSegment via SliceWriter
func (s *MediaSegment) EncodeSW(sw bits.SliceWriter) error {
	err := s.forEachStartBox(func(b Box) error { return b.EncodeSW(sw) })
	if err != nil {
		return err
	}
	for _, f := range s.Fragments {
		f.EncOptimize = s.EncOptimize
		err := f.EncodeSW(sw)
		if err != nil {
			return err
		}
	}
	return nil
}

// Info - write box tree with indent for each level
func (s *MediaSegment) Info(w io.Writer, specificBoxLevels, indent, indentStep string) error {
	err := s.forEachStartBox(func(b Box) error { return b.Info(w, specificBoxLevels, indent, indentStep) })
	if err != nil {
		return err
	}
	for _, f := range s.Fragments {
		err := f.Info(w, specificBoxLevels, indent, indentStep)
		if err != nil {
			return err
		}
	}
	return nil
}

// Fragmentify - Split into multiple fragments. Assume single mdat and trun for now
func (s *MediaSegment) Fragmentify(timescale uint64, trex *TrexBox, duration uint32) ([]*Fragment, error) {
	inFragments := s.Fragments
	outFragments := make([]*Fragment, 0)
	var of *Fragment
	var samples []FullSample

	var cumDur uint32 = 0

	for _, inFrag := range inFragments {
		if inFrag.Moof.Traf == nil {
			continue // No samples to move
		}
		if inFrag.Moof.Mfhd == nil {
			return nil, fmt.Errorf("moof has no mfhd box")
		}
		trackID := inFrag.Moof.Traf.Tfhd.TrackID

		var err error
		samples, err = inFrag.AppendFullSamples(samples[:0], trex)
		if err != nil {
			return nil, err
		}
		for i, s := range samples {
			if cumDur == 0 {
				of, err = CreateFragment(inFrag.Moof.Mfhd.SequenceNumber, trackID)
				if err != nil {
					return nil, err
				}
				outFragments = append(outFragments, of)
			}
			if cumDur == 0 && i+1 < len(samples) {
				// Reserve the part of this input that fits in the new output fragment.
				nrSamples, dataSize := 0, 0
				var batchDur uint32
				for _, next := range samples[i:] {
					nrSamples++
					dataSize += len(next.Data)
					batchDur += next.Dur
					// A zero cumulative duration also starts a new fragment in the append loop.
					if batchDur == 0 || batchDur >= duration {
						break
					}
				}
				if nrSamples > 1 {
					trun := of.Moof.Traf.Trun
					trun.Samples = slices.Grow(trun.Samples, nrSamples)
					of.Mdat.reserveSampleData(dataSize)
				}
			}
			err = of.AddFullSampleToTrack(s, trackID)
			if err != nil {
				return nil, err
			}
			cumDur += s.Dur
			if cumDur >= duration {
				// fmt.Printf("Wrote fragment with duration %d\n", cumDur)
				cumDur = 0
			}
		}
	}
	return outFragments, nil
}

// CommonSampleDuration returns a common non-zero sample duration for a track defined by trex if available.
func (s *MediaSegment) CommonSampleDuration(trex *TrexBox) (uint32, error) {
	if trex == nil {
		return 0, fmt.Errorf("trex not set")
	}
	var commonDur uint32
	for i, frag := range s.Fragments {
		cDur, err := frag.CommonSampleDuration(trex)
		if err != nil {
			return 0, fmt.Errorf("fragment.CommonSampleDuration: %w", err)
		}
		if i == 0 {
			commonDur = cDur
		} else if commonDur != cDur {
			return 0, fmt.Errorf("different common sample duration in fragment %d", i+1)
		}
	}
	return commonDur, nil
}

// FirstBox returns the first box in the segment, or an error if no boxes are found.
func (s *MediaSegment) FirstBox() (Box, error) {
	var first Box
	_ = s.forEachStartBox(func(b Box) error {
		if first == nil {
			first = b
		}
		return nil
	})
	if first != nil {
		return first, nil
	}
	if len(s.Fragments) > 0 {
		if len(s.Fragments[0].Children) > 0 {
			return s.Fragments[0].Children[0], nil
		}
	}
	return nil, fmt.Errorf("no boxes in segment")
}
