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
	// PresentationTime is the earliest presentation time of the samples, where the presentation
	// time of a sample is its decode time plus its composition time offset. It is not always that
	// of the first sample, and it is negative if a negative offset is larger than the decode time.
	// Edit lists are not applied.
	PresentationTime int64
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
					dur, earliest := trunTimes(trun, traf.Tfhd, trex)
					presentationTime := int64(nextTime) + earliest
					if !hasSamples {
						hasSamples = true
						sr.DecodeTime = nextTime
						sr.PresentationTime = presentationTime
					}
					sr.PresentationTime = min(sr.PresentationTime, presentationTime)
					sr.Duration += dur
					nextTime += dur
				}
			}
		}
		if !hasSamples {
			sr.DecodeTime, sr.PresentationTime = nextTime, int64(nextTime)
		}
		layout.Segments = append(layout.Segments, sr)
	}
	return layout, nil
}

// trunTimes returns the duration of the samples of a trun box, and their earliest presentation
// time relative to the decode time of the first sample. The trun box must have samples and is
// not changed.
func trunTimes(trun *TrunBox, tfhd *TfhdBox, trex *TrexBox) (dur uint64, earliest int64) {
	var defaultDur uint32
	switch {
	case trun.HasSampleDuration():
	case tfhd.HasDefaultSampleDuration():
		defaultDur = tfhd.DefaultSampleDuration
	case trex != nil:
		defaultDur = trex.DefaultSampleDuration
	}
	if !trun.HasSampleCompositionTimeOffset() {
		// Decode order is presentation order, so the first sample is the earliest
		if !trun.HasSampleDuration() {
			return uint64(len(trun.Samples)) * uint64(defaultDur), 0
		}
		for _, s := range trun.Samples {
			dur += uint64(s.Dur)
		}
		return dur, 0
	}
	earliest = int64(trun.Samples[0].CompositionTimeOffset)
	for _, s := range trun.Samples {
		earliest = min(earliest, int64(dur)+int64(s.CompositionTimeOffset))
		if trun.HasSampleDuration() {
			dur += uint64(s.Dur)
		} else {
			dur += uint64(defaultDur)
		}
	}
	return dur, earliest
}
