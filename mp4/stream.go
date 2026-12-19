package mp4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/Eyevinn/mp4ff/bits"
)

// TrailingBoxesError indicates that there are unexpected boxes after the last fragment.
type TrailingBoxesError struct {
	BoxNames []string
}

func (e *TrailingBoxesError) Error() string {
	return fmt.Sprintf("trailing boxes found after last fragment: %v", e.BoxNames)
}

// TrailingBoxesErrror is an alias of TrailingBoxesError.
//
// Deprecated: Use TrailingBoxesError.
type TrailingBoxesErrror = TrailingBoxesError

// InitDecodeStream reads and parses only the init segment, which holds all boxes up to and including the moov.
// Stops as soon as it peeks a box after the moov, or a box that belongs to a fragment (styp, sidx, moof, emsg,
// prft) in a stream without moov.
// Returns a StreamFile ready for ProcessFragments to consume fragments.
func InitDecodeStream(r io.Reader, options ...StreamOption) (*StreamFile, error) {
	f := NewFile()
	f.fileDecMode = DecModeLazyMdat

	bsr := NewBoxSeekReader(r, 64*1024) // Start with 64KB, will grow as needed

	sf := &StreamFile{
		File:          f,
		reader:        r,
		boxSeekReader: bsr,
		maxFragments:  3,
	}

	for _, opt := range options {
		opt(sf)
	}

	for {
		// Peek at next box header to see what's coming
		hdr, boxStartPos, err := bsr.PeekBoxHeader()
		if err == io.EOF {
			// Reached EOF before any fragments - file may be init-only
			sf.streamPos = boxStartPos
			if f.Moov != nil {
				sf.finishInit()
			}
			break
		}
		if err != nil {
			return nil, fmt.Errorf("peek box header at %d: %w", boxStartPos, err)
		}

		boxType := hdr.Name
		boxSize := hdr.Size

		// Check if this box belongs to fragments - if so, stop here
		// The header is in the buffer, leave it there for ProcessFragments
		fragmentBox := f.Moov != nil // Boxes after the moov belong to the fragments
		switch boxType {
		case "styp", "moof", "sidx", "emsg", "prft":
			// These boxes indicate start of fragments
			fragmentBox = true
		case "mdat":
			return nil, fmt.Errorf("unexpected mdat box at position %d before fragments", boxStartPos)
		}
		if fragmentBox {
			// Header bytes are in buffer, currentPos points after header
			// Reset currentPos to boxStartPos so ProcessFragments can re-peek
			bsr.currentPos = boxStartPos
			f.isFragmented = true
			sf.finishInit()
			sf.streamPos = boxStartPos
			return sf, nil
		}

		// This box is part of the init segment - read and parse it
		boxData, err := bsr.ReadFullBox(boxSize)
		if err != nil {
			return nil, fmt.Errorf("read %s box at %d: %w", boxType, boxStartPos, err)
		}

		box, err := decodeBufferedBox(boxStartPos, boxData)
		if err != nil {
			return nil, fmt.Errorf("decode %s box at %d: %w", boxType, boxStartPos, err)
		}

		// Clear buffer for next box now that we're done parsing
		bsr.ResetBuffer()

		switch boxType {
		case "ftyp":
			ftypBox := box.(*FtypBox)
			f.Ftyp = ftypBox.Copy()
			f.Children = append(f.Children, f.Ftyp)
		case "moov":
			f.Moov = box.(*MoovBox)
			f.Children = append(f.Children, box)
			stts := f.Moov.firstTrackStts()
			switch {
			case stts == nil:
				return nil, fmt.Errorf("moov has no track, or its first track has no stts box")
			case len(stts.SampleCount) != 0:
				return nil, fmt.Errorf("file is progressive, not supported for streaming")
			}
			f.isFragmented = true
		default:
			// Unknown boxes in init segment - keep them
			f.Children = append(f.Children, box)
		}

		// Update stream position
		sf.streamPos = boxStartPos + boxSize
	}

	return sf, nil
}

// finishInit makes the init segment of all boxes read before the fragments, so that it also holds boxes such as
// a C2PA manifest box between ftyp and moov. In a stream without moov, the boxes other than ftyp precede the first
// moof instead, so they are kept for its fragment.
func (sf *StreamFile) finishInit() {
	f := sf.File
	if f.Moov == nil {
		for _, c := range f.Children {
			if _, ok := c.(*FtypBox); !ok {
				sf.preFragmentBoxes = append(sf.preFragmentBoxes, c)
			}
		}
		return
	}
	if f.Init == nil {
		f.Init = NewMP4Init()
		for _, c := range f.Children {
			f.Init.AddChild(c)
		}
	}
}

// StreamFile wraps File with streaming capabilities for processing fragments incrementally.
type StreamFile struct {
	*File
	reader           io.Reader
	boxSeekReader    *BoxSeekReader
	onFragmentReady  FragmentCallback
	onFragmentDone   FragmentDoneCallback
	onTrailingBoxes  TrailingBoxesCallback
	maxFragments     int
	streamPos        uint64
	preFragmentBoxes []Box // Boxes read by InitDecodeStream that precede the first moof
}

// FragmentCallback is called when a fragment's moof box has been parsed and mdat is ready to be accessed.
// The SampleAccessor provides lazy access to sample data.
type FragmentCallback func(f *Fragment, sa SampleAccessor) error

// FragmentDoneCallback is called after a fragment has been fully processed.
type FragmentDoneCallback func(f *Fragment) error

// TrailingBoxesCallback is called at the end of the stream with the boxes that follow the mdat of the last
// fragment, such as a box that signs the whole segment. They are also added to the children of that fragment.
type TrailingBoxesCallback func(lastFrag *Fragment, boxes []Box) error

// SampleAccessor provides access to samples within a fragment.
// The decode times of a traf without tfdt are relative to the start of the fragment, as in Fragment.GetFullSamples.
type SampleAccessor interface {
	GetSample(trackID uint32, sampleNr uint32) (*FullSample, error)
	GetSampleRange(trackID uint32, startSampleNr, endSampleNr uint32) ([]FullSample, error)
	GetSamples(trackID uint32) ([]FullSample, error)
	ReadMdatData(dst []byte) (int, error)
	// AppendSamples is GetSamples with caller-provided storage. It appends the track's samples to dst and their
	// data to buf, and returns both extended slices. The Data of each appended sample is a view into the
	// returned buf, and the data of consecutive samples are adjacent there, so Fragment.AddFullSamples adds them
	// to a new fragment as a single data part without copying. Nothing is allocated when dst and buf have enough
	// capacity, so pass samples[:0] and buf[:0] to reuse the storage of a previous fragment once its samples are
	// no longer needed.
	AppendSamples(dst []FullSample, buf []byte, trackID uint32) ([]FullSample, []byte, error)
	// AppendSampleRange is GetSampleRange with caller-provided storage, see AppendSamples.
	AppendSampleRange(dst []FullSample, buf []byte, trackID uint32, startSampleNr, endSampleNr uint32) (
		[]FullSample, []byte, error)
}

// StreamOption configures streaming behavior.
type StreamOption func(*StreamFile)

// WithFragmentCallback sets the callback invoked when a fragment is ready for processing.
// This corresponds to the point after the moof box has been parsed and mdat is ready to be accessed.
func WithFragmentCallback(cb FragmentCallback) StreamOption {
	return func(sf *StreamFile) { sf.onFragmentReady = cb }
}

// WithFragmentDone sets the callback invoked after fragment processing completes.
func WithFragmentDone(cb FragmentDoneCallback) StreamOption {
	return func(sf *StreamFile) { sf.onFragmentDone = cb }
}

// WithTrailingBoxesCallback sets the callback invoked with the boxes after the last fragment.
// Without it, ProcessFragments returns a TrailingBoxesError for them.
func WithTrailingBoxesCallback(cb TrailingBoxesCallback) StreamOption {
	return func(sf *StreamFile) { sf.onTrailingBoxes = cb }
}

// WithMaxFragments sets the maximum number of fragments to retain in memory (sliding window).
// Default is 3. Set to 0 to keep all fragments.
func WithMaxFragments(max int) StreamOption {
	return func(sf *StreamFile) { sf.maxFragments = max }
}

// fragmentSampleAccessor implements SampleAccessor for a fragment using the boxSeekReader.
type fragmentSampleAccessor struct {
	fragment      *Fragment
	boxSeekReader io.ReadSeeker
	mvex          *MvexBox
}

// trex returns the trex box of the track, or nil if there is none.
func (fsa *fragmentSampleAccessor) trex(trackID uint32) *TrexBox {
	if fsa.mvex == nil {
		return nil
	}
	trex, _ := fsa.mvex.GetTrex(trackID)
	return trex
}

// GetSample retrieves a specific sample by track ID and sample number (1-based).
func (fsa *fragmentSampleAccessor) GetSample(trackID uint32, sampleNr uint32) (*FullSample, error) {
	moof := fsa.fragment.Moof
	var traf *TrafBox
	for _, tr := range moof.Trafs {
		if tr.Tfhd.TrackID == trackID {
			traf = tr
			break
		}
	}
	if traf == nil {
		return nil, fmt.Errorf("track %d not found in fragment", trackID)
	}

	if sampleNr < 1 {
		return nil, fmt.Errorf("sample number must be >= 1")
	}

	tfhd := traf.Tfhd
	var baseTime uint64
	if traf.Tfdt != nil {
		baseTime = traf.Tfdt.BaseMediaDecodeTime()
	}
	base := tfhd.baseDataOffset(moof.StartPos)
	offset := base
	mdat := fsa.fragment.Mdat
	payloadStart := mdat.PayloadAbsoluteOffset()

	// Find which trun contains this sample and the sample's position
	sampleIdx := uint32(1)
	for _, trun := range traf.Truns {
		trun.AddSampleDefaultValues(tfhd, fsa.trex(tfhd.TrackID))
		samples := trun.GetSamples()

		offset = trunDataOffset(base, offset, trun)
		n := min(sampleNr-sampleIdx, uint32(len(samples)))
		offset, baseTime = skipSamples(payloadStart, offset, baseTime, samples[:n])
		sampleIdx += n
		if n == uint32(len(samples)) {
			continue
		}
		sample := samples[n]

		// Read just this sample's data
		if err := fsa.checkInMdat(offset, uint64(sample.Size)); err != nil {
			return nil, fmt.Errorf("sample %d: %w", sampleNr, err)
		}
		data, err := mdat.ReadData(int64(offset), int64(sample.Size), fsa.boxSeekReader)
		if err != nil {
			return nil, fmt.Errorf("read sample data: %w", err)
		}
		return &FullSample{
			Sample:     sample,
			DecodeTime: baseTime,
			Data:       data,
		}, nil
	}

	return nil, fmt.Errorf("sample number %d not found in fragment", sampleNr)
}

func (fsa *fragmentSampleAccessor) GetSampleRange(trackID uint32, startSampleNr, endSampleNr uint32) ([]FullSample, error) {
	if startSampleNr < 1 {
		return nil, fmt.Errorf("start sample number must be >= 1")
	}
	if endSampleNr < startSampleNr {
		return nil, fmt.Errorf("end sample number %d must be >= start sample number %d", endSampleNr, startSampleNr)
	}

	moof := fsa.fragment.Moof
	var traf *TrafBox
	for _, tr := range moof.Trafs {
		if tr.Tfhd.TrackID == trackID {
			traf = tr
			break
		}
	}
	if traf == nil {
		return nil, fmt.Errorf("track %d not found in fragment", trackID)
	}

	tfhd := traf.Tfhd
	var baseTime uint64
	if traf.Tfdt != nil {
		baseTime = traf.Tfdt.BaseMediaDecodeTime()
	}
	base := tfhd.baseDataOffset(moof.StartPos)
	offset := base
	mdat := fsa.fragment.Mdat
	payloadStart := mdat.PayloadAbsoluteOffset()

	var result []FullSample
	sampleIdx := uint32(1)
	rangeStarted := false

	for _, trun := range traf.Truns {
		trun.AddSampleDefaultValues(tfhd, fsa.trex(tfhd.TrackID))
		samples := trun.GetSamples()

		// Calculate base offset for this trun
		offset = trunDataOffset(base, offset, trun)

		if sampleIdx < startSampleNr {
			n := min(startSampleNr-sampleIdx, uint32(len(samples)))
			offset, baseTime = skipSamples(payloadStart, offset, baseTime, samples[:n])
			sampleIdx += n
			samples = samples[n:]
		}
		if sampleIdx <= endSampleNr {
			fsa.prefetchSampleRun(offset, samples[:min(uint64(len(samples)), uint64(endSampleNr-sampleIdx)+1)])
		}

		for i, sample := range samples {
			currentSampleNr := sampleIdx + uint32(i)

			// If we're past the end of the range, we're done
			if currentSampleNr > endSampleNr {
				return result, nil
			}

			rangeStarted = true

			// Read this sample's data
			if err := fsa.checkInMdat(offset, uint64(sample.Size)); err != nil {
				return nil, fmt.Errorf("sample %d: %w", currentSampleNr, err)
			}
			data, err := mdat.ReadData(int64(offset), int64(sample.Size), fsa.boxSeekReader)
			if err != nil {
				return nil, fmt.Errorf("read sample %d data: %w", currentSampleNr, err)
			}
			result = append(result, FullSample{
				Sample:     sample,
				DecodeTime: baseTime,
				Data:       data,
			})

			baseTime += uint64(sample.Dur)
			offset += uint64(sample.Size)
		}

		sampleIdx += uint32(len(samples))
	}

	if !rangeStarted {
		return nil, fmt.Errorf("start sample %d not found in fragment", startSampleNr)
	}

	return result, nil
}

// GetSamples retrieves all samples for a given track ID in the fragment.
// Will not return until the full mdat box has been read.
func (fsa *fragmentSampleAccessor) GetSamples(trackID uint32) ([]FullSample, error) {
	moof := fsa.fragment.Moof
	var traf *TrafBox
	for _, tr := range moof.Trafs {
		if tr.Tfhd.TrackID == trackID {
			traf = tr
			break
		}
	}
	if traf == nil {
		return nil, fmt.Errorf("track %d not found in fragment", trackID)
	}

	tfhd := traf.Tfhd
	var baseTime uint64
	if traf.Tfdt != nil {
		baseTime = traf.Tfdt.BaseMediaDecodeTime()
	}
	base := tfhd.baseDataOffset(moof.StartPos)
	offset := base
	mdat := fsa.fragment.Mdat

	var samples []FullSample
	for _, trun := range traf.Truns {
		trun.AddSampleDefaultValues(tfhd, fsa.trex(tfhd.TrackID))
		offset = trunDataOffset(base, offset, trun)

		fsa.prefetchSampleRun(offset, trun.GetSamples())
		for _, sample := range trun.GetSamples() {
			if err := fsa.checkInMdat(offset, uint64(sample.Size)); err != nil {
				return nil, err
			}
			data, err := mdat.ReadData(int64(offset), int64(sample.Size), fsa.boxSeekReader)
			if err != nil {
				return nil, fmt.Errorf("read sample data: %w", err)
			}
			samples = append(samples, FullSample{
				Sample:     sample,
				DecodeTime: baseTime,
				Data:       data,
			})
			baseTime += uint64(sample.Dur)
			offset += uint64(sample.Size)
		}
	}

	return samples, nil
}

// prefetchSampleRun reads the data of a contiguous run of more than three samples into the stream
// buffer with one forward seek, so that the per-sample reads that follow are served from memory.
// After a read error, the bytes read stay in the buffer and the per-sample reads report the error.
func (fsa *fragmentSampleAccessor) prefetchSampleRun(start uint64, samples []Sample) {
	if len(samples) <= 3 {
		return
	}
	end := start
	for _, s := range samples {
		end += uint64(s.Size)
	}
	if fsa.checkInMdat(start, end-start) == nil {
		_, _ = fsa.boxSeekReader.Seek(int64(end), io.SeekStart)
	}
}

// AppendSamples appends all samples of a track to dst and their data to buf. See SampleAccessor.
func (fsa *fragmentSampleAccessor) AppendSamples(dst []FullSample, buf []byte, trackID uint32) (
	[]FullSample, []byte, error) {
	return fsa.appendSamples(dst, buf, trackID, 1, math.MaxUint32, false)
}

// AppendSampleRange appends the samples startSampleNr to endSampleNr (1-based, inclusive) of a track to dst and
// their data to buf. As for GetSampleRange, a range extending beyond the fragment is cut at its last sample.
// See SampleAccessor.
func (fsa *fragmentSampleAccessor) AppendSampleRange(dst []FullSample, buf []byte, trackID uint32,
	startSampleNr, endSampleNr uint32) ([]FullSample, []byte, error) {
	if startSampleNr < 1 {
		return dst, buf, fmt.Errorf("start sample number must be >= 1")
	}
	if endSampleNr < startSampleNr {
		return dst, buf, fmt.Errorf("end sample number %d must be >= start sample number %d", endSampleNr, startSampleNr)
	}
	return fsa.appendSamples(dst, buf, trackID, startSampleNr, endSampleNr, true)
}

// appendSamples implements AppendSamples and AppendSampleRange. The samples of a trun are contiguous in the file,
// so the data of the selected samples of each trun are read with a single read. buf grows with the data read, and
// the appended samples are given their views of it once all data is read, so that they view the same backing
// array. On error, dst and buf are returned truncated to their original lengths.
func (fsa *fragmentSampleAccessor) appendSamples(dst []FullSample, buf []byte, trackID uint32,
	startSampleNr, endSampleNr uint32, mustStart bool) ([]FullSample, []byte, error) {
	traf := trafForTrackID(fsa.fragment.Moof, trackID)
	if traf == nil {
		return dst, buf, fmt.Errorf("track %d not found in fragment", trackID)
	}
	tfhd := traf.Tfhd

	// First pass: fill in default values, and count the selected samples and their bytes.
	var nrSamples int
	var nrBytes uint64
	sampleNr := uint32(1)
	for _, trun := range traf.Truns {
		trun.AddSampleDefaultValues(tfhd, fsa.trex(tfhd.TrackID))
		for _, s := range trun.Samples {
			if sampleNr >= startSampleNr && sampleNr <= endSampleNr {
				nrSamples++
				nrBytes += uint64(s.Size)
			}
			sampleNr++
		}
	}
	if mustStart && nrSamples == 0 {
		return dst, buf, fmt.Errorf("start sample %d not found in fragment", startSampleNr)
	}
	// The data of a track's samples cannot exceed the mdat payload since they do not overlap.
	if mdatSize := fsa.fragment.Mdat.GetLazyDataSize(); nrBytes > mdatSize {
		return dst, buf, fmt.Errorf("sample data size %d exceeds mdat payload size %d", nrBytes, mdatSize)
	}
	if nrBytes > uint64(math.MaxInt-len(buf)) {
		return dst, buf, fmt.Errorf("sample data size %d too big", nrBytes)
	}
	origDstLen, origBufLen := len(dst), len(buf)
	dst = slices.Grow(dst, nrSamples)

	// Second pass: read the selected samples of each trun into buf and append views of them.
	var baseTime uint64
	if traf.Tfdt != nil {
		baseTime = traf.Tfdt.BaseMediaDecodeTime()
	}
	sampleNr = 1
	payloadStart := fsa.fragment.Mdat.PayloadAbsoluteOffset()
	base := tfhd.baseDataOffset(fsa.fragment.Moof.StartPos)
	offset := base
	for _, trun := range traf.Truns {
		offset = trunDataOffset(base, offset, trun)
		samples := trun.Samples
		if sampleNr < startSampleNr {
			n := min(startSampleNr-sampleNr, uint32(len(samples)))
			offset, baseTime = skipSamples(payloadStart, offset, baseTime, samples[:n])
			sampleNr += n
			samples = samples[n:]
		}
		first := len(dst)
		readSize := 0
		for _, s := range samples {
			if sampleNr > endSampleNr {
				break
			}
			dst = append(dst, FullSample{Sample: s, DecodeTime: baseTime})
			readSize += int(s.Size)
			baseTime += uint64(s.Dur)
			sampleNr++
		}
		if len(dst) == first {
			continue
		}
		var err error
		if buf, err = fsa.appendReadAt(buf, int64(offset), readSize); err != nil {
			return dst[:origDstLen], buf[:origBufLen], fmt.Errorf("read sample data: %w", err)
		}
		offset += uint64(readSize)
	}
	pos := origBufLen
	for i := origDstLen; i < len(dst); i++ {
		end := pos + int(dst[i].Size)
		dst[i].Data = buf[pos:end]
		pos = end
	}
	return dst, buf, nil
}

// appendReadAt appends the n bytes of stream data at the absolute file position pos to buf.
func (fsa *fragmentSampleAccessor) appendReadAt(buf []byte, pos int64, n int) ([]byte, error) {
	if _, err := fsa.boxSeekReader.Seek(pos, io.SeekStart); err != nil {
		return buf, fmt.Errorf("seek to %d: %w", pos, err)
	}
	l := len(buf)
	buf, err := appendRead(buf, fsa.boxSeekReader, n)
	if errors.Is(err, io.EOF) && len(buf) > l {
		err = io.ErrUnexpectedEOF
	}
	return buf, err
}

// checkInMdat returns an error unless the size bytes at the absolute file position pos are inside the mdat payload.
// Sample sizes and data offsets come from the moof, so they are checked before a buffer of that size is allocated.
func (fsa *fragmentSampleAccessor) checkInMdat(pos, size uint64) error {
	mdat := fsa.fragment.Mdat
	start, mdatSize := mdat.PayloadAbsoluteOffset(), mdat.GetLazyDataSize()
	if pos < start || size > mdatSize || pos-start > mdatSize-size {
		return fmt.Errorf("sample data at %d, size %d, is outside mdat payload at %d, size %d", pos, size, start, mdatSize)
	}
	return nil
}

// trafForTrackID returns the traf of trackID in moof, or nil if there is none.
func trafForTrackID(moof *MoofBox, trackID uint32) *TrafBox {
	for _, traf := range moof.Trafs {
		if traf.Tfhd.TrackID == trackID {
			return traf
		}
	}
	return nil
}

func (tfhd *TfhdBox) baseDataOffset(moofStartPos uint64) uint64 {
	if tfhd.HasBaseDataOffset() {
		return tfhd.BaseDataOffset
	}
	return moofStartPos
}

// trunDataOffset returns the absolute file position of the first sample of trun.
// With no data offset a run continues at the end of the preceding run,
// or at the traf base for the first run (ISO/IEC 14496-12 Section 8.8.8).
func trunDataOffset(base, next uint64, trun *TrunBox) uint64 {
	if !trun.HasDataOffset() {
		return next
	}
	pos, ok := addTrunOffset(base, trun.DataOffset)
	if !ok {
		return math.MaxUint64 // outside the stream's seek range, even after skipping samples
	}
	return pos
}

// addTrunOffset applies a signed displacement to an unsigned file position.
// The position must decrease exactly when the displacement is negative.
func addTrunOffset(base uint64, delta int32) (uint64, bool) {
	pos := base + uint64(delta)
	return pos, (pos < base) == (delta < 0)
}

// skipSamples advances the file position and decode time past a run or part of it.
// Keep an invalid position from advancing into the mdat before the next read checks it.
func skipSamples(payloadStart, offset, decodeTime uint64, samples []Sample) (uint64, uint64) {
	var size uint64
	for _, s := range samples {
		size += uint64(s.Size)
		decodeTime += uint64(s.Dur)
	}
	if offset < payloadStart || size > math.MaxUint64-offset {
		return offset, decodeTime
	}
	return offset + size, decodeTime
}

// ReadMdatData reads the raw mdat payload of the fragment into dst in a single read.
// The caller must provide a dst slice of at least mdat.GetLazyDataSize() bytes.
// It is intended for bulk access to the media data when using lazy mdat decoding,
// as an alternative to extracting samples one by one.
func (fsa *fragmentSampleAccessor) ReadMdatData(dst []byte) (int, error) {
	mdat := fsa.fragment.Mdat
	if mdat == nil {
		return 0, fmt.Errorf("fragment has no mdat box")
	}
	start := int64(mdat.PayloadAbsoluteOffset())
	if _, err := fsa.boxSeekReader.Seek(start, io.SeekStart); err != nil {
		return 0, fmt.Errorf("seek to mdat payload: %w", err)
	}
	return io.ReadFull(fsa.boxSeekReader, dst)
}

// ProcessFragments reads and processes fragments from the stream until EOF.
// Boxes after the last fragment are passed to the callback set with WithTrailingBoxesCallback, or else returned
// in a TrailingBoxesError. In a stream without fragments, they belong to the init segment.
func (sf *StreamFile) ProcessFragments() error {
	// Collect boxes between fragments (styp, sidx, emsg, etc.)
	preFragmentBoxes := sf.preFragmentBoxes
	sf.preFragmentBoxes = nil

	for {
		// Peek at next box header to get type and size
		hdr, boxStartPos, err := sf.boxSeekReader.PeekBoxHeader()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Check if this might be trailing data or end of stream
			if boxStartPos > 0 {
				// We successfully read some fragments, this might just be EOF
				break
			}
			return fmt.Errorf("peek box header at %d: %w", boxStartPos, err)
		}

		boxType := hdr.Name
		boxSize := hdr.Size

		// For non-moof boxes, collect them to include with the next fragment
		if boxType != "moof" {
			if boxType == "mdat" {
				return fmt.Errorf("unexpected mdat box without preceding moof at position %d", boxStartPos)
			}

			// Read entire box into buffer
			boxData, err := sf.boxSeekReader.ReadFullBox(boxSize)
			if err != nil {
				return fmt.Errorf("read %s box at %d: %w", boxType, boxStartPos, err)
			}

			box, err := decodeBufferedBox(boxStartPos, boxData)
			if err != nil {
				return fmt.Errorf("decode %s box at %d: %w", boxType, boxStartPos, err)
			}
			sf.boxSeekReader.ResetBuffer()

			// Copy styp boxes to avoid shared mutable state
			if boxType == "styp" {
				if stypBox, ok := box.(*StypBox); ok {
					box = stypBox.Copy()
				}
			}

			preFragmentBoxes = append(preFragmentBoxes, box)
			sf.streamPos = boxStartPos + boxSize
			continue
		}

		// Read entire moof box into buffer
		moofData, err := sf.boxSeekReader.ReadFullBox(boxSize)
		if err != nil {
			return fmt.Errorf("read moof box at %d: %w", boxStartPos, err)
		}

		moofBox, err := decodeBufferedBox(boxStartPos, moofData)
		if err != nil {
			return fmt.Errorf("decode moof box at %d: %w", boxStartPos, err)
		}
		sf.boxSeekReader.ResetBuffer()

		// Process the fragment (moof + mdat)
		err = sf.processFragment(moofBox.(*MoofBox), boxStartPos, preFragmentBoxes)
		if err != nil {
			return fmt.Errorf("process fragment: %w", err)
		}

		// Clear pre-fragment boxes for next fragment
		preFragmentBoxes = nil

		// processFragment positions stream at end of mdat, ready for next box
		sf.streamPos, _, _ = sf.boxSeekReader.GetBufferInfo()
	}

	if len(preFragmentBoxes) == 0 {
		return nil
	}
	var lastFrag *Fragment
	if seg := sf.LastSegment(); seg != nil {
		lastFrag = seg.LastFragment()
	}
	switch {
	case lastFrag == nil && sf.Init != nil:
		for _, b := range preFragmentBoxes {
			sf.Init.AddChild(b)
		}
	case lastFrag != nil && sf.onTrailingBoxes != nil:
		lastFrag.Children = append(lastFrag.Children, preFragmentBoxes...)
		if err := sf.onTrailingBoxes(lastFrag, preFragmentBoxes); err != nil {
			return fmt.Errorf("trailing boxes callback: %w", err)
		}
	default:
		names := make([]string, 0, len(preFragmentBoxes))
		for _, box := range preFragmentBoxes {
			names = append(names, box.Type())
		}
		return &TrailingBoxesError{BoxNames: names}
	}
	return nil
}

// decodeBufferedBox decodes a box read into the BoxSeekReader buffer, which is reused for the next box and for
// sample data. Decoded boxes can keep slices of the bytes they were decoded from, so the box is decoded from a copy
// unless keepsSlices finds only box types that keep none.
func decodeBufferedBox(startPos uint64, data []byte) (Box, error) {
	if keepsSlices(data) {
		data = slices.Clone(data)
	}
	return DecodeBoxSR(startPos, bits.NewFixedSliceReader(data))
}

// keepsSlices reports whether boxes decoded from data may keep slices of it. That is false only if data consists of
// boxes, at any depth, whose types keep no slices when decoded, such as those of a fragment without encryption.
// Other types, extended sizes and bytes that are not part of a box all count as keeping slices.
func keepsSlices(data []byte) bool {
	for len(data) > 0 {
		if len(data) < boxHeaderSize {
			return true
		}
		size := binary.BigEndian.Uint32(data)
		if size < boxHeaderSize || uint64(size) > uint64(len(data)) {
			return true
		}
		switch string(data[4:8]) {
		case "moof", "traf":
			if keepsSlices(data[boxHeaderSize:size]) {
				return true
			}
		case "styp", "sidx", "prft", "mfhd", "tfhd", "tfdt", "trun", "saiz", "saio", "sbgp", "subs":
		default:
			return true
		}
		data = data[size:]
	}
	return false
}

// processFragment handles a complete fragment (moof + mdat).
// moofStartPos is the start position of the moof box.
// preFragmentBoxes are boxes that appeared before the moof (sidx, emsg, styp, etc.)
func (sf *StreamFile) processFragment(moof *MoofBox, moofStartPos uint64, preFragmentBoxes []Box) error {
	moof.StartPos = moofStartPos

	// Peek at mdat box header
	// Stream should already be positioned at moofEndPos (right after moof box)
	hdr, mdatStartPos, err := sf.boxSeekReader.PeekBoxHeader()
	if err != nil {
		return fmt.Errorf("peek mdat header: %w", err)
	}
	if hdr.Name != "mdat" {
		return fmt.Errorf("expected mdat box after moof, got %s", hdr.Name)
	}

	// Create lazy mdat box and skip the header in stream
	mdat, err := DecodeMdatLazily(hdr, mdatStartPos)
	if err != nil {
		return fmt.Errorf("decode mdat lazily: %w", err)
	}
	mdatBox := mdat.(*MdatBox)

	// Skip past mdat header to position at payload start
	mdatPayloadStart := mdatStartPos + uint64(hdr.Hdrlen)
	_, err = sf.boxSeekReader.Seek(int64(mdatPayloadStart), io.SeekStart)
	if err != nil {
		return fmt.Errorf("seek to mdat payload: %w", err)
	}

	mdatPayloadSize := mdatBox.GetLazyDataSize()

	// Configure boxSeekReader for this mdat's bounds
	// This also pre-allocates buffer if mdat is small enough
	sf.boxSeekReader.SetMdatBounds(mdatPayloadStart, mdatPayloadSize)

	// Stream is now positioned at start of mdat payload, ready for sample reads
	// Verify position is correct
	if mdatBox.PayloadAbsoluteOffset() != mdatPayloadStart {
		return fmt.Errorf("mdat payload position mismatch: expected %d, got %d",
			mdatPayloadStart, mdatBox.PayloadAbsoluteOffset())
	}

	// Create fragment with all boxes (pre-fragment boxes + moof + mdat). AddChild also sets Emsgs and Prfts.
	frag := &Fragment{
		Children: make([]Box, 0, len(preFragmentBoxes)+2),
		StartPos: moofStartPos,
	}
	for _, b := range preFragmentBoxes {
		frag.AddChild(b)
	}
	frag.AddChild(moof)
	frag.AddChild(mdatBox)

	// Invoke callback if set
	if sf.onFragmentReady != nil {
		var mvex *MvexBox
		if sf.Moov != nil {
			mvex = sf.Moov.Mvex
		}
		accessor := &fragmentSampleAccessor{
			fragment:      frag,
			boxSeekReader: sf.boxSeekReader,
			mvex:          mvex,
		}
		err = sf.onFragmentReady(frag, accessor)
		if err != nil {
			return fmt.Errorf("fragment callback: %w", err)
		}
	}

	// Add to file structure
	if len(sf.Segments) == 0 {
		sf.AddMediaSegment(&MediaSegment{StartPos: moofStartPos})
	}
	lastSeg := sf.LastSegment()
	lastSeg.AddFragment(frag)

	// Invoke done callback and handle cleanup
	if sf.onFragmentDone != nil {
		err = sf.onFragmentDone(frag)
		if err != nil {
			return fmt.Errorf("fragment done callback: %w", err)
		}
	}

	// Drop old fragments if sliding window is enabled
	if sf.maxFragments > 0 {
		totalFragments := 0
		for _, seg := range sf.Segments {
			totalFragments += len(seg.Fragments)
		}
		if totalFragments > sf.maxFragments {
			sf.dropOldestFragment()
		}
	}

	// Skip to end of mdat box to continue to next box
	// mdatBox.Size() includes both header and payload
	// So end position is mdatStartPos + mdatBox.Size()
	mdatEndPos := mdatStartPos + mdatBox.Size()
	_, err = sf.boxSeekReader.Seek(int64(mdatEndPos), io.SeekStart)
	if err != nil {
		return fmt.Errorf("seek past mdat to position %d: %w", mdatEndPos, err)
	}

	// Reset mdat-specific state after seeking (clears mdatActive flag and buffer)
	sf.boxSeekReader.ResetBuffer()

	// Stream is now positioned at mdatEndPos, ready to read next box header
	return nil
}

// dropOldestFragment removes the oldest fragment from the file structure.
func (sf *StreamFile) dropOldestFragment() {
	for i, seg := range sf.Segments {
		if len(seg.Fragments) > 0 {
			seg.Fragments = seg.Fragments[1:]
			if len(seg.Fragments) == 0 {
				sf.Segments = sf.Segments[i+1:]
			}
			return
		}
	}
}

// GetActiveFragments returns the currently retained fragments.
func (sf *StreamFile) GetActiveFragments() []*Fragment {
	var frags []*Fragment
	for _, seg := range sf.Segments {
		frags = append(frags, seg.Fragments...)
	}
	return frags
}
