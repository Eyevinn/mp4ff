package mp4

import "fmt"

// SegmentLayout tells where the init segment and the media segments of a fragmented file
// are, and gives the times of the media segments.
type SegmentLayout struct {
	// Init is the init segment at the start of the file: the ftyp and moov boxes, with the
	// other boxes that belong to them.
	Init DataRange
	// TrackID is the ID of the reference track, whose samples give the times of the segments.
	TrackID uint32
	// Timescale is the timescale of the reference track, and of the times of the segments.
	Timescale uint32
	// Segments are the media segments in file order.
	Segments []SegmentRange
}

// SegmentRange is the byte range of a media segment in a file, with the times of the samples
// of the reference track in the segment.
type SegmentRange struct {
	Offset uint64 // offset in the file
	Size   uint64
	// DecodeTime is the decode time of the first sample.
	DecodeTime uint64
	// PresentationTime is the presentation time of the first sample: its decode time plus
	// its composition time offset.
	PresentationTime uint64
	// Duration is the sum of the sample durations.
	Duration uint64
}

// SegmentLayout returns the layout of the segments of a fragmented file that has an init
// segment, for example to serve the segments one by one from the file. The file is not
// changed.
//
// The media segments are those of the decoded file: [DecodeFile] starts a segment at each
// styp box and where a sidx or tfra box of the file says, or at each moof box with
// DecStartOnMoof. The offsets are the positions of the segments in the decoded file, so
// they are only set for a file that was decoded.
//
// The times come from one track, the reference track. It is the first video track, or else
// the first audio track, or else the first track. A fragment of this track without tfdt box
// starts at the end of the samples before it. A segment without samples of this track has
// the duration 0.
func (f *File) SegmentLayout() (*SegmentLayout, error) {
	if !f.IsFragmented() {
		return nil, fmt.Errorf("input file is not fragmented")
	}
	if f.Init == nil {
		return nil, fmt.Errorf("input file does not have an init segment")
	}
	refTrak, err := findReferenceTrak(f.Init)
	if err != nil {
		return nil, err
	}
	if refTrak.Tkhd == nil {
		return nil, fmt.Errorf("reference track has no tkhd box")
	}
	if refTrak.Mdia == nil || refTrak.Mdia.Mdhd == nil {
		return nil, fmt.Errorf("reference track has no mdhd box")
	}
	trackID := refTrak.Tkhd.TrackID
	var trex *TrexBox // nil without mvex box or without trex box for the track
	if f.Init.Moov.Mvex != nil {
		trex, _ = f.Init.Moov.Mvex.GetTrex(trackID)
	}
	layout := &SegmentLayout{
		Init:      DataRange{Offset: 0, Size: f.Init.Size()},
		TrackID:   trackID,
		Timescale: refTrak.Mdia.Mdhd.Timescale,
		Segments:  make([]SegmentRange, 0, len(f.Segments)),
	}
	var nextTime uint64 // decode time after the samples of the reference track so far
	for _, seg := range f.Segments {
		sr := SegmentRange{Offset: seg.StartPos, Size: seg.Size()}
		hasSamples := false
		for _, frag := range seg.Fragments {
			if frag.Moof == nil {
				continue
			}
			for _, traf := range frag.Moof.Trafs {
				if traf.Tfhd == nil || traf.Tfhd.TrackID != trackID {
					continue
				}
				if traf.Tfdt != nil {
					nextTime = traf.Tfdt.BaseMediaDecodeTime()
				}
				for _, trun := range traf.Truns {
					if len(trun.Samples) == 0 {
						continue
					}
					if !hasSamples {
						hasSamples = true
						sr.DecodeTime = nextTime
						sr.PresentationTime = uint64(int64(nextTime) + int64(trun.Samples[0].CompositionTimeOffset))
					}
					dur := trunDuration(trun, traf.Tfhd, trex)
					sr.Duration += dur
					nextTime += dur
				}
			}
		}
		if !hasSamples {
			sr.DecodeTime, sr.PresentationTime = nextTime, nextTime
		}
		layout.Segments = append(layout.Segments, sr)
	}
	return layout, nil
}

// trunDuration returns the sum of the sample durations of a trun box. Samples without
// duration in the trun box have the default duration of the tfhd box, or else of the trex
// box, which may be nil.
func trunDuration(trun *TrunBox, tfhd *TfhdBox, trex *TrexBox) uint64 {
	if !trun.HasSampleDuration() {
		var defaultDur uint32
		switch {
		case tfhd.HasDefaultSampleDuration():
			defaultDur = tfhd.DefaultSampleDuration
		case trex != nil:
			defaultDur = trex.DefaultSampleDuration
		}
		return uint64(len(trun.Samples)) * uint64(defaultDur)
	}
	var dur uint64
	for _, s := range trun.Samples {
		dur += uint64(s.Dur)
	}
	return dur
}
