package mp4

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"github.com/Eyevinn/mp4ff/bits"
)

// File - an MPEG-4 file asset
//
// A progressive MPEG-4 file contains three main boxes:
//
//	ftyp : the file type box
//	moov : the movie box (meta-data)
//	mdat : the media data (chunks and samples). Only used for pror
//
// where mdat may come before moov.
// If fragmented, there are many more boxes and they are collected
// in the InitSegment, Segment and Segments structures.
// The sample metadata in the fragments in the Segments will be
// optimized unless EncModeBoxTree is set.
// To Encode the same data as Decoded, this flag must therefore be set.
// In all cases, Children contain all top-level boxes.
//
// A decoded fragmented file is encoded with its top-level boxes in decoded order: the Init segment, the
// PreSegmentBoxes, the Segments and the Mfra. Only boxes after the mfra are moved, see MisplacedBox.
// The PreSegmentBoxes are written as they are while their sidx boxes are Sidxs, in that order. Otherwise, such as
// after Sidxs has been changed, Encode writes the other PreSegmentBoxes and then Sidxs.
type File struct {
	Ftyp  *FtypBox
	Moov  *MoovBox
	Mdat  *MdatBox     // mdat box for non-fragmented files. Extra empty boxes allowed.
	Meta  *MetaBox     // First top-level meta box, with the items of a HEIF or AVIF image file
	Init  *InitSegment // Init data (ftyp + moov for fragmented file)
	Sidx  *SidxBox     // The first sidx box for a DASH OnDemand file
	Sidxs []*SidxBox   // All sidx boxes for a DASH OnDemand file
	// PreSegmentBoxes are the top-level boxes between the init segment, or the start of a file without one, and the
	// first media segment, in order: the file-level sidx boxes, and boxes before or between them. In a file without
	// init segment, they include the ftyp and the boxes before the first styp or sidx.
	PreSegmentBoxes []Box
	tfra            *TfraBox        // Single tfra box read first if DecISMFlag set
	Mfra            *MfraBox        // MfraBox for ISM files
	Segments        []*MediaSegment // Media segments
	Children        []Box           // All top-level boxes in order
	MisplacedBoxes  []MisplacedBox  // Boxes that Encode does not write at their decoded position
	FragEncMode     EncFragFileMode // Determine how fragmented files are encoded
	EncOptimize     EncOptimize     // Bit field with optimizations being done at encoding
	fileDecFlags    DecFileFlags    // Bit field with flags for decoding
	isFragmented    bool
	fileDecMode     DecFileMode
	preMoofBoxes    []Box    // boxes outside the segment structure, such as emsg, prft and uuid, waiting for a moof
	preMoofPos      []uint64 // start positions of preMoofBoxes
	nrMisplaced     int      // number of preMoofBoxes already in MisplacedBoxes
}

// MisplacedBox is a top-level box of a fragmented file that Encode does not write at its decoded position: a box after
// the mfra, which Encode writes before the mfra, so that readers find the mfra from the end of the file. The mfra keeps
// its size, and the tfra offsets of the moof boxes before it stay valid.
type MisplacedBox struct {
	Type string // Box type
	Pos  uint64 // Start position in the decoded file
}

// EncFragFileMode - mode for writing file
type EncFragFileMode byte

const (
	// EncModeSegment - only encode boxes that are part of Init and MediaSegments
	EncModeSegment = EncFragFileMode(0)
	// EncModeBoxTree - encode all boxes in file tree
	EncModeBoxTree = EncFragFileMode(1)
)

// DecFileMode - mode for decoding file
type DecFileMode byte

const (
	// DecModeNormal - read Mdat data into memory during file decoding.
	DecModeNormal DecFileMode = iota
	// DecModeLazyMdat - do not read the payload of mdat, free and skip boxes into memory.
	// Thus, decode process requires less memory and faster.
	DecModeLazyMdat
)

// DecFileFlags can be combined for special decoding options
type DecFileFlags uint32

const (
	DecNoFlags DecFileFlags = 0
	// DecISMFlag tries to read mfra box at end to find segment boundaries (for ISM files)
	DecISMFlag DecFileFlags = (1 << 0)
	// DecStartOnMoof starts a segment at each moof boundary
	// This is provided no styp, or sidx/mfra box gives other information
	DecStartOnMoof = (1 << 1)
	// if no styp box, or sidx/mfra strudture
)

// EncOptimize - encoder optimization mode
type EncOptimize uint32

const (
	// OptimizeNone - no optimization
	OptimizeNone = EncOptimize(0)
	// OptimizeTrun - optimize trun box by moving default values to tfhd
	OptimizeTrun = EncOptimize(1 << 0)
)

func (eo EncOptimize) String() string {
	var optList []string
	msg := "OptimizeNone"
	if eo&OptimizeTrun != 0 {
		optList = append(optList, "OptimizeTrun")
	}
	if len(optList) > 0 {
		msg = strings.Join(optList, " | ")
	}
	return msg
}

// NewFile - create MP4 file
func NewFile() *File {
	return &File{
		FragEncMode: EncModeSegment,
		EncOptimize: OptimizeNone,
		fileDecMode: DecModeNormal,
		Children:    make([]Box, 0, 8), // Reasonable number of children
	}
}

// ReadMP4File - read an mp4 file from path
func ReadMP4File(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	mp4Root, err := DecodeFile(f, WithDecodeFlags(DecISMFlag))
	if err != nil {
		return mp4Root, err
	}
	return mp4Root, nil
}

// BoxStructure represent a box or similar entity such as a Segment
type BoxStructure interface {
	Encode(w io.Writer) error
}

// WriteToFile - write a box structure to a file at filePath.
// The output is buffered, since the many small boxes of a moof would
// otherwise cost one write syscall each. A large mdat payload is not slowed
// down by the buffer: once the buffer is empty, bufio.Writer passes a write
// larger than the buffer directly to the file rather than copying it.
func WriteToFile(boxStructure BoxStructure, filePath string) error {
	ofd, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer ofd.Close()
	w := bufio.NewWriter(ofd)
	if err := boxStructure.Encode(w); err != nil {
		return err
	}
	return w.Flush()
}

// AddMediaSegment - add a mediasegment to file f
func (f *File) AddMediaSegment(m *MediaSegment) {
	f.Segments = append(f.Segments, m)
}

// DecodeFile - parse and decode a file from reader r with optional file options.
// For example, the file options overwrite the default decode or encode mode.
// On decode problems, the returned File may contain some top-level boxes, but not all.
func DecodeFile(r io.Reader, options ...Option) (*File, error) {
	f := NewFile()

	// apply options to change the default decode or encode mode
	f.ApplyOptions(options...)
	var sidxStarts sidxSegmentStarts

	var boxStartPos uint64 = 0
	lastBoxType := ""

	var rs io.ReadSeeker
	if f.fileDecMode == DecModeLazyMdat {
		ok := false
		rs, ok = r.(io.ReadSeeker)
		if !ok {
			return nil, fmt.Errorf("expecting readseeker when decoding file lazily, but got %T", r)
		}
	}

	if (f.fileDecFlags & DecISMFlag) != 0 {
		err := f.findAndReadMfra(r)
		if err != nil {
			return f, fmt.Errorf("checkMfra: %w", err)
		}
	}

LoopBoxes:
	for {
		var box Box
		var err error
		switch f.fileDecMode {
		case DecModeLazyMdat:
			box, err = DecodeBoxLazyMdat(boxStartPos, rs)
		case DecModeNormal:
			box, err = DecodeBox(boxStartPos, r)
		default:
			return nil, fmt.Errorf("unknown DecFileMode=%d", f.fileDecMode)
		}
		if err == io.EOF {
			break LoopBoxes
		}
		if err != nil {
			return f, err
		}
		boxType, boxSize := box.Type(), box.Size()
		switch boxType {
		case "mdat":
			if f.isFragmented {
				if lastBoxType != "moof" {
					return f, fmt.Errorf("does not support %v between moof and mdat", lastBoxType)
				}
			} else {
				if f.Mdat != nil {
					oldPayloadSize := f.Mdat.Size() - f.Mdat.HeaderSize()
					newMdat := box.(*MdatBox)
					newPayloadSize := newMdat.Size() - newMdat.HeaderSize()
					if oldPayloadSize > 0 && newPayloadSize > 0 {
						return f, fmt.Errorf("only one non-empty mdat box supported (payload sizes %d and %d)",
							oldPayloadSize, newPayloadSize)
					}
				}
			}
		case "moof":
			moof := box.(*MoofBox)
			for _, traf := range moof.Trafs {
				if ok, parsed := traf.ContainsSencBox(); ok && !parsed {
					defaultIVSize := byte(0)
					if f.Moov != nil {
						trackID := traf.Tfhd.TrackID
						if !f.Moov.IsEncrypted(trackID) {
							continue
						}
						sinf := f.Moov.GetSinf(trackID)
						if sinf != nil && sinf.Schi != nil && sinf.Schi.Tenc != nil {
							defaultIVSize = sinf.Schi.Tenc.DefaultPerSampleIVSize
						}
					}
					err = traf.ParseReadSenc(defaultIVSize, moof.StartPos)
					if err != nil {
						if f.Moov == nil {
							// No moov and heuristic failed.
							// Leave senc deferred for caller to parse later with init info.
							continue
						}
						return f, err
					}
				}
			}
		}
		f.addChild(box, boxStartPos, &sidxStarts)
		lastBoxType = boxType
		boxStartPos += boxSize
	}
	f.addFinalPreMoofBoxes()
	f.tfra = nil // Not needed anymore
	return f, nil
}

// Size - total size of all boxes
func (f *File) Size() uint64 {
	var totSize uint64 = 0
	for _, f := range f.Children {
		totSize += f.Size()
	}
	return totSize
}

// AddChild - add child with start position.
//
// In a fragmented file, boxes outside the segment structure (ftyp, moov, styp, sidx, moof, mdat, mfra), such as
// emsg, prft, free or uuid, are kept with the boxes around them, so that Encode writes them where they were:
//   - before the moov, in the init segment;
//   - before a moof, in the fragment of that moof;
//   - between the styp and the last sidx of a segment, in the StartBoxes of the segment;
//   - before the first media segment, in the PreSegmentBoxes of the file, or in the init segment if no file-level
//     sidx precedes them;
//   - otherwise, after the mdat of the last fragment.
//
// An ftyp in a file without moov is one of the PreSegmentBoxes, and a later ftyp is kept like the boxes above.
// Boxes after the mfra are listed in MisplacedBoxes.
//
// A styp starts a new media segment, unless it is the styp of a CMAF chunk or fragment that does not start a CMAF
// segment: its brands include cmfl, cmfr or cmff, but not cmfs (ISO/IEC 23000-19:2024 7.3.2.3 to 7.3.2.5 and
// 7.3.3.1). After a fragment, such a chunk styp is kept like the boxes above, in the fragment of the next moof. If it
// is the first of the boxes before a sidx or moof that starts a new segment anyway, it is the Styp of that segment
// instead. A sidx after an mdat starts a segment, and so does a moof where a sidx or tfra puts a segment boundary, or
// every moof with DecStartOnMoof.
func (f *File) AddChild(child Box, boxStartPos uint64) {
	// Callers can edit Sidxs between calls, so each call makes its own segment start positions.
	f.addChild(child, boxStartPos, &sidxSegmentStarts{})
}

func (f *File) addChild(child Box, boxStartPos uint64, sidxStarts *sidxSegmentStarts) {
	lastChildType := ""
	// The boxes waiting for a moof are the last children, so look at the box before them
	if n := len(f.Children) - len(f.preMoofBoxes); n > 0 {
		lastChildType = f.Children[n-1].Type()
	}
	afterMfra := f.Mfra != nil
	pending := false // child waits for a moof
	if meta, ok := child.(*MetaBox); ok && f.Meta == nil {
		f.Meta = meta
	}
	switch box := child.(type) {
	case *FtypBox:
		f.Ftyp = box
		if f.Init == nil && len(f.Segments) == 0 {
			// The init segment takes it if a moov follows
			f.addTrailingPreMoofBoxes()
			f.PreSegmentBoxes = append(f.PreSegmentBoxes, box)
		} else {
			f.addPreMoofBox(child, boxStartPos)
			pending = true
		}
	case *MoovBox:
		f.Moov = box
		if stts := f.Moov.firstTrackStts(); stts != nil && len(stts.SampleCount) == 0 {
			f.isFragmented = true
			// The init segment holds the boxes before the moov, such as a C2PA manifest box after the ftyp
			f.Init = NewMP4Init()
			for _, c := range f.Children {
				if _, ok := c.(*FtypBox); ok || !isSegmentStructureBox(c) {
					f.Init.AddChild(c)
				}
			}
			f.Init.AddChild(f.Moov)
		}
		f.clearPreMoofBoxes() // They belong to the init segment, or to the progressive file
		f.PreSegmentBoxes = nil
	case *SidxBox:
		// sidx boxes are either added to the File or to a later media segment.
		// Since sidx boxes for a segment come before the moof, it is important that a new
		// segment is started with a styp box for the sidx to be associated with the
		// right segment. An alternative is that the sidx box is coming after
		// an mdat box. This is the end of a fragment or segment, but since the sidx box
		// should not be inside a segment, a new segment is started.
		//
		// A more general solution could possibly be implemented by looking at the
		// sidx details like reference_ID to understand the sidx chain structure,
		// and/or by waiting with associating the sidx box until more boxes are read.
		// Given the rareness of multiple sidx boxes and the complexity of implementing
		// and testing such a solution, that track is not deemed worth the effort for now.
		switch {
		case len(f.Segments) == 0 && lastChildType != "mdat":
			f.addTrailingPreMoofBoxes()
			f.AddSidx(box)
			f.PreSegmentBoxes = append(f.PreSegmentBoxes, box)
		case lastChildType == "mdat":
			// Start a new segment since we cannot have sidx later in a segment. A waiting chunk styp starts it, and
			// otherwise the boxes before the sidx trail the last fragment.
			if f.waitingStyp() == nil {
				f.addTrailingPreMoofBoxes()
			}
			f.startSegment(boxStartPos)
			fallthrough
		default:
			f.addTrailingPreMoofBoxes() // To the StartBoxes of a segment without fragment
			currSeg := f.Segments[len(f.Segments)-1]
			currSeg.AddSidx(box)
			currSeg.StartBoxes = append(currSeg.StartBoxes, box)
		}
	case *StypBox:
		if seg := f.LastSegment(); seg != nil && seg.LastFragment() != nil && isChunkStyp(box) {
			// Waits for the next moof, which decides whether the styp starts a segment
			f.addPreMoofBox(child, boxStartPos)
			pending = true
			break
		}
		// Starts a new segment
		f.addTrailingPreMoofBoxes()
		f.isFragmented = true
		f.AddMediaSegment(&MediaSegment{Styp: box, StartBoxes: []Box{box}, StartPos: boxStartPos})
	case *MoofBox:
		f.isFragmented = true
		moof := box
		moof.StartPos = boxStartPos
		fragStart := f.fragmentStart(boxStartPos)
		// A segment without fragment was started by a styp or sidx box, and this moof belongs to it.
		// A sidx references the first box of a fragment, while a tfra points to its moof
		lastSeg := f.LastSegment()
		if lastSeg == nil || (len(lastSeg.Fragments) > 0 && (f.segmentStartsAt(fragStart, sidxStarts) ||
			(fragStart != boxStartPos && f.segmentStartsAt(boxStartPos, sidxStarts)))) {
			f.startSegment(boxStartPos)
			fragStart = f.fragmentStart(boxStartPos) // after a waiting chunk styp that now starts the segment
		}
		frag := &Fragment{StartPos: fragStart, Children: make([]Box, 0, len(f.preMoofBoxes)+2)}
		for _, b := range f.preMoofBoxes {
			frag.AddChild(b)
		}
		f.clearPreMoofBoxes()
		frag.AddChild(moof)
		f.LastSegment().AddFragment(frag)
	case *MdatBox:
		if !f.isFragmented { // Only add if previous mdat is nil or empty
			if f.Mdat == nil || f.Mdat.Size()-f.Mdat.HeaderSize() == 0 {
				f.Mdat = box
			}
		} else {
			lastSeg := f.LastSegment()
			if lastSeg == nil {
				break
			}
			currentFragment := lastSeg.LastFragment()
			if currentFragment == nil {
				break
			}
			currentFragment.AddChild(box)
		}
	case *MfraBox:
		f.addFinalPreMoofBoxes()
		f.Mfra = box
	default:
		// Boxes of a progressive file need no attribution, since the file is encoded from its children
		if f.Moov != nil && !f.isFragmented {
			break
		}
		f.addPreMoofBox(child, boxStartPos)
		pending = true
	}
	if afterMfra && f.isFragmented {
		// Encode writes the mfra last, since readers find it from the end of the file
		if pending {
			f.markPreMoofBoxesMisplaced()
		} else {
			f.MisplacedBoxes = append(f.MisplacedBoxes, MisplacedBox{Type: child.Type(), Pos: boxStartPos})
		}
	}
	f.Children = append(f.Children, child)
}

// isChunkStyp reports whether styp is the styp of a CMAF chunk or fragment that does not start a CMAF segment: its
// brands include the chunk brand cmfl or cmfr, or the fragment brand cmff, but not the segment brand cmfs
// (ISO/IEC 23000-19:2024 7.3.2.3 to 7.3.2.5 and 7.3.3.1).
func isChunkStyp(styp *StypBox) bool {
	return !styp.HasBrand(BrandCmfs) &&
		(styp.HasBrand(BrandCmfl) || styp.HasBrand(BrandCmfr) || styp.HasBrand(BrandCmff))
}

// isSegmentStructureBox reports whether b is one of the top-level boxes that make up the init segment, media
// segments and fragments of a fragmented file, as opposed to boxes such as emsg, prft, free or uuid that
// accompany them.
func isSegmentStructureBox(b Box) bool {
	switch b.(type) {
	case *FtypBox, *MoovBox, *StypBox, *SidxBox, *MoofBox, *MdatBox, *MfraBox:
		return true
	}
	return false
}

// addPreMoofBox adds b at boxStartPos to the boxes waiting for a moof.
func (f *File) addPreMoofBox(b Box, boxStartPos uint64) {
	f.preMoofBoxes = append(f.preMoofBoxes, b)
	f.preMoofPos = append(f.preMoofPos, boxStartPos)
}

// addTrailingPreMoofBoxes places the boxes that no moof followed after the boxes before them: after the mdat of the
// last fragment, in the StartBoxes of a segment without fragment, at the end of the init segment, or in the
// PreSegmentBoxes once there is a file-level sidx or if there is no init segment. Boxes after an mdat are not added
// to the Emsgs or Prfts of its fragment, which only hold the boxes before the moof.
func (f *File) addTrailingPreMoofBoxes() {
	if len(f.preMoofBoxes) == 0 {
		return
	}
	seg := f.LastSegment()
	switch {
	case seg != nil && seg.LastFragment() != nil:
		frag := seg.LastFragment()
		frag.Children = append(frag.Children, f.preMoofBoxes...)
	case seg != nil:
		seg.StartBoxes = append(seg.StartBoxes, f.preMoofBoxes...)
	case f.Init != nil && len(f.PreSegmentBoxes) == 0:
		for _, b := range f.preMoofBoxes {
			f.Init.AddChild(b)
		}
	default:
		f.PreSegmentBoxes = append(f.PreSegmentBoxes, f.preMoofBoxes...)
	}
	f.clearPreMoofBoxes()
}

// addFinalPreMoofBoxes places the boxes that no moof followed at the end of a fragmented file. A file that is not
// fragmented is encoded from its children, so it needs neither them nor PreSegmentBoxes.
func (f *File) addFinalPreMoofBoxes() {
	if !f.isFragmented {
		f.clearPreMoofBoxes()
		f.PreSegmentBoxes = nil
		return
	}
	f.addTrailingPreMoofBoxes()
}

// markPreMoofBoxesMisplaced adds the boxes waiting for a moof to MisplacedBoxes, unless they are already there.
func (f *File) markPreMoofBoxesMisplaced() {
	for i := f.nrMisplaced; i < len(f.preMoofBoxes); i++ {
		f.MisplacedBoxes = append(f.MisplacedBoxes, MisplacedBox{Type: f.preMoofBoxes[i].Type(), Pos: f.preMoofPos[i]})
	}
	f.nrMisplaced = len(f.preMoofBoxes)
}

// clearPreMoofBoxes empties the boxes waiting for a moof.
func (f *File) clearPreMoofBoxes() {
	f.preMoofBoxes, f.preMoofPos, f.nrMisplaced = nil, nil, 0
}

// sidxSegmentStarts holds the start positions of the segments that the file-level sidx boxes reference.
type sidxSegmentStarts struct {
	nrSidxs int      // the number of sidx boxes when starts was made
	starts  []uint64 // start positions in segment order
}

// startsAt reports whether segment number segment (counted from 0) starts at pos, for segments in any order.
// It makes the start positions when the number of sidx boxes has changed since the last call.
func (x *sidxSegmentStarts) startsAt(sidxs []*SidxBox, segment int, pos uint64) bool {
	if x.nrSidxs != len(sidxs) {
		x.starts = x.starts[:0]
		for _, sx := range sidxs {
			startPos := sx.AnchorPoint
			for _, ref := range sx.SidxRefs {
				if ref.ReferenceType == 1 {
					break // Skip the rest of this sidx
				}
				x.starts = append(x.starts, startPos)
				startPos += uint64(ref.ReferencedSize)
			}
		}
		x.nrSidxs = len(sidxs)
	}
	return segment < len(x.starts) && x.starts[segment] == pos
}

// segmentStartsAt reports whether a new segment starts with the box at boxStartPos: the first segment, or a
// position that matches the sidx or tfra, or every fragment with DecStartOnMoof.
func (f *File) segmentStartsAt(boxStartPos uint64, sidxStarts *sidxSegmentStarts) bool {
	segStart := false
	segIdx := len(f.Segments)
	switch {
	case f.Sidx != nil:
		return sidxStarts.startsAt(f.Sidxs, segIdx, boxStartPos)
	case f.tfra != nil:
		if len(f.tfra.Entries) > segIdx && boxStartPos == uint64(f.tfra.Entries[segIdx].MoofOffset) {
			segStart = true
		}
	case (f.fileDecFlags & DecStartOnMoof) != 0:
		segStart = true
	default:
		segStart = (segIdx == 0)
	}
	return segStart
}

// fragmentStart returns where the fragment of a moof at moofPos starts: at the first box waiting for the moof, if any.
func (f *File) fragmentStart(moofPos uint64) uint64 {
	if len(f.preMoofBoxes) > 0 {
		return f.preMoofPos[0]
	}
	return moofPos
}

// waitingStyp returns the first box waiting for a moof if it is a styp, which is then a CMAF chunk styp that did not
// start a segment when it was added. It returns nil otherwise, and if another styp waits too, since the StartBoxes of
// a segment hold no styp other than its Styp.
func (f *File) waitingStyp() *StypBox {
	if len(f.preMoofBoxes) == 0 {
		return nil
	}
	styp, ok := f.preMoofBoxes[0].(*StypBox)
	if !ok {
		return nil
	}
	for _, b := range f.preMoofBoxes[1:] {
		if _, ok := b.(*StypBox); ok {
			return nil
		}
	}
	return styp
}

// startSegment starts a new media segment at the first box waiting for a moof, or at boxStartPos if none waits. A
// waiting styp given by waitingStyp becomes the Styp of the segment and no longer waits.
func (f *File) startSegment(boxStartPos uint64) {
	f.isFragmented = true
	if styp := f.waitingStyp(); styp != nil {
		f.AddMediaSegment(&MediaSegment{Styp: styp, StartBoxes: []Box{styp}, StartPos: f.preMoofPos[0]})
		f.preMoofBoxes, f.preMoofPos = f.preMoofBoxes[1:], f.preMoofPos[1:]
		f.nrMisplaced = max(f.nrMisplaced-1, 0)
		return
	}
	f.AddMediaSegment(&MediaSegment{StartPos: f.fragmentStart(boxStartPos)})
}

// findAndReadMfra tries to find a tfra box inside an mfra box at the end of the file
// If no mfro box is found, no error is reported.
func (f *File) findAndReadMfra(r io.Reader) error {
	rs, ok := r.(io.ReadSeeker)
	if !ok {
		return fmt.Errorf("expecting readseeker when decoding ISM file")
	}
	mfroSize := int64(16) // This is the fixed size of the mfro box
	pos, err := rs.Seek(-mfroSize, io.SeekEnd)
	if err != nil {
		return fmt.Errorf("could not seek %d bytes from end: %w", mfroSize, err)
	}
	mfro, err := TryDecodeMfro(uint64(pos), rs) // mfro
	if err != nil {
		// Not an mfro box here, just reset and return
		_, err = rs.Seek(0, io.SeekStart)
		return err
	}
	mfraSize := int64(mfro.ParentSize)
	pos, err = rs.Seek(-mfraSize, io.SeekEnd)
	if err != nil {
		return fmt.Errorf("could not seek %d bytes from end: %w", mfraSize, err)
	}
	b, err := DecodeBox(uint64(pos), rs) // mfra
	if err != nil {
		return fmt.Errorf("could not decode mfra box: %w", err)
	}
	mfra, ok := b.(*MfraBox)
	if !ok {
		return fmt.Errorf("expecting mfra box, but got %T", b)
	}
	f.tfra = mfra.Tfra
	for i := 1; i < len(mfra.Tfras); i++ {
		if mfra.Tfras[i].TrackID == f.tfra.TrackID {
			return fmt.Errorf("only one tfra box per trackID is supported")
		}
		if len(mfra.Tfras[i].Entries) != len(f.tfra.Entries) {
			return fmt.Errorf("tfra boxes with different number of entries are not supported")
		}
		for j := 0; j < len(mfra.Tfras[i].Entries); j++ {
			if mfra.Tfras[i].Entries[j].MoofOffset != f.tfra.Entries[j].MoofOffset {
				return fmt.Errorf("tfra boxes with different moof offsets for different tracks are not supported")
			}
		}
	}
	_, err = rs.Seek(0, io.SeekStart)
	return err
}

// forEachPreSegmentBox calls fn for each of the boxes between the init segment and the media segments, in the order
// that Encode writes them, and stops at the first error.
func (f *File) forEachPreSegmentBox(fn func(b Box) error) error {
	asDecoded, nrSidx := true, 0
	for _, b := range f.PreSegmentBoxes {
		if sidx, ok := b.(*SidxBox); ok {
			if nrSidx == len(f.Sidxs) || sidx != f.Sidxs[nrSidx] {
				asDecoded = false
				break
			}
			nrSidx++
		}
	}
	asDecoded = asDecoded && nrSidx == len(f.Sidxs)
	for _, b := range f.PreSegmentBoxes {
		if _, ok := b.(*SidxBox); ok && !asDecoded {
			continue
		}
		if err := fn(b); err != nil {
			return err
		}
	}
	if !asDecoded {
		for _, sidx := range f.Sidxs {
			if err := fn(sidx); err != nil {
				return err
			}
		}
	}
	return nil
}

// AddSidx adds a sidx box to the File and not a MediaSegment.
func (f *File) AddSidx(sidx *SidxBox) {
	if len(f.Sidxs) == 0 {
		f.Sidx = sidx
	}
	f.Sidxs = append(f.Sidxs, sidx)
}

// Encode - encode a file to a Writer
// Fragmented files are encoded based on InitSegment and MediaSegments, unless EncModeBoxTree is set.
// Most boxes are written with one Write call each, and fragments as described for Fragment.Encode,
// so a buffered writer should be used when w is a file.
// See the package documentation section "Writing files and segments efficiently".
func (f *File) Encode(w io.Writer) error {
	if f.isFragmented {
		switch f.FragEncMode {
		case EncModeSegment:
			if f.Init != nil {
				err := f.Init.Encode(w)
				if err != nil {
					return err
				}
			}
			err := f.forEachPreSegmentBox(func(b Box) error { return b.Encode(w) })
			if err != nil {
				return err
			}
			for _, seg := range f.Segments {
				if f.EncOptimize&OptimizeTrun != 0 {
					seg.EncOptimize = f.EncOptimize
				}
				err := seg.Encode(w)
				if err != nil {
					return err
				}
			}
			if f.Mfra != nil {
				err := f.Mfra.Encode(w)
				if err != nil {
					return err
				}
			}
		case EncModeBoxTree:
			for _, b := range f.Children {
				err := b.Encode(w)
				if err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unknown FragEncMode=%d", f.FragEncMode)
		}
		return nil
	}
	// Progressive file
	for _, b := range f.Children {
		err := b.Encode(w)
		if err != nil {
			return err
		}
	}
	return nil
}

// EncodeSW - encode a file to a SliceWriter
// Fragmented files are encoded based on InitSegment and MediaSegments, unless EncModeBoxTree is set.
// See the package documentation section "Writing files and segments efficiently" for when this
// is faster than Encode to a buffered writer.
func (f *File) EncodeSW(sw bits.SliceWriter) error {
	if f.isFragmented {
		switch f.FragEncMode {
		case EncModeSegment:
			if f.Init != nil {
				err := f.Init.EncodeSW(sw)
				if err != nil {
					return err
				}
			}
			err := f.forEachPreSegmentBox(func(b Box) error { return b.EncodeSW(sw) })
			if err != nil {
				return err
			}
			for _, seg := range f.Segments {
				if f.EncOptimize&OptimizeTrun != 0 {
					seg.EncOptimize = f.EncOptimize
				}
				err := seg.EncodeSW(sw)
				if err != nil {
					return err
				}
			}
			if f.Mfra != nil {
				err := f.Mfra.EncodeSW(sw)
				if err != nil {
					return err
				}
			}
		case EncModeBoxTree:
			for _, b := range f.Children {
				err := b.EncodeSW(sw)
				if err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unknown FragEncMode=%d", f.FragEncMode)
		}
		return nil
	}
	// Progressive file
	for _, b := range f.Children {
		err := b.EncodeSW(sw)
		if err != nil {
			return err
		}
	}
	return nil
}

// Info - write box tree with indent for each level
func (f *File) Info(w io.Writer, specificBoxLevels, indent, indentStep string) error {
	for _, box := range f.Children {
		err := box.Info(w, specificBoxLevels, indent, indentStep)
		if err != nil {
			return err
		}
	}
	return nil
}

// LastSegment - Currently last segment
func (f *File) LastSegment() *MediaSegment {
	if len(f.Segments) == 0 {
		return nil
	}
	return f.Segments[len(f.Segments)-1]
}

// IsFragmented - is file made of multiple segments (Mp4 fragments)
func (f *File) IsFragmented() bool {
	return f.isFragmented
}

// ApplyOptions - applies options for decoding or encoding a file
func (f *File) ApplyOptions(opts ...Option) {
	for _, opt := range opts {
		opt(f)
	}
}

// Option is function signature of file options.
// The design follows functional options pattern.
type Option func(f *File)

// WithEncodeMode sets up EncFragFileMode
func WithEncodeMode(mode EncFragFileMode) Option {
	return func(f *File) { f.FragEncMode = mode }
}

// WithDecodeMode sets up DecFileMode
func WithDecodeMode(mode DecFileMode) Option {
	return func(f *File) { f.fileDecMode = mode }
}

// WithDecodeFlags sets up DecodeFlags
func WithDecodeFlags(flags DecFileFlags) Option {
	return func(f *File) { f.fileDecFlags = flags }
}

// CopySampleData copies sample data from a track in a progressive mp4 file to w.
// Use rs for lazy read and workSpace as an intermediate storage to avoid memory allocations.
func (f *File) CopySampleData(w io.Writer, rs io.ReadSeeker, trak *TrakBox,
	startSampleNr, endSampleNr uint32, workSpace []byte) error {
	if f.isFragmented {
		return fmt.Errorf("only available for progressive files")
	}
	if err := trak.CheckDataIsSelfContained(); err != nil {
		return err
	}
	mdat := f.Mdat
	if mdat == nil {
		return fmt.Errorf("no mdat box in file")
	}

	if mdat.IsLazy() && rs == nil {
		return fmt.Errorf("no ReadSeeker for lazy mdat")
	}

	if trak.Mdia == nil || trak.Mdia.Minf == nil || trak.Mdia.Minf.Stbl == nil {
		return fmt.Errorf("trak does not have a complete mdia/minf/stbl structure")
	}
	stbl := trak.Mdia.Minf.Stbl
	if stbl.Stsc == nil || stbl.Stsz == nil {
		return fmt.Errorf("trak has no stsc or stsz box")
	}
	if _, err := stbl.Stsz.GetTotalSampleSize(startSampleNr, endSampleNr); err != nil {
		return fmt.Errorf("sample interval %d-%d: %w", startSampleNr, endSampleNr, err)
	}
	chunks, err := stbl.GetContainingChunks(startSampleNr, endSampleNr)
	if err != nil {
		return err
	}
	var getChunkOffset func(chunkNr int) (uint64, error)
	switch {
	case stbl.Stco != nil:
		getChunkOffset = stbl.Stco.GetOffset
	case stbl.Co64 != nil:
		getChunkOffset = stbl.Co64.GetOffset
	default:
		return fmt.Errorf("neither stco nor co64 available")
	}
	var startNr, endNr uint32
	var offset uint64
	workPos := 0
	workLen := len(workSpace)
	for i, chunk := range chunks {
		startNr = chunk.StartSampleNr
		endNr = startNr + chunk.NrSamples - 1
		offset, err = getChunkOffset(int(chunk.ChunkNr))
		if err != nil {
			return fmt.Errorf("getChunkOffset: %w", err)
		}
		if i == 0 {
			skipped, err := stbl.Stsz.GetTotalSampleSize(startNr, startSampleNr-1)
			if err != nil {
				return err
			}
			offset += skipped
			startNr = startSampleNr
		}

		if i == len(chunks)-1 {
			endNr = endSampleNr
		}
		chunkSize, err := stbl.Stsz.GetTotalSampleSize(startNr, endNr)
		if err != nil {
			return err
		}
		if offset > math.MaxInt64 || chunkSize > math.MaxInt64-offset {
			return fmt.Errorf("data range of %d bytes at offset %d is too large", chunkSize, offset)
		}
		size := int64(chunkSize)
		if mdat.IsLazy() {
			_, err := rs.Seek(int64(offset), io.SeekStart)
			if err != nil {
				return err
			}
			if workLen == 0 {
				n, err := io.CopyN(w, rs, size)
				if err != nil {
					return fmt.Errorf("copyN: %w", err)
				}
				if n != size {
					return fmt.Errorf("wrote %d instead of %d bytes", n, size)
				}
			} else {
				nrLeft := size
				nrRead := 0
				for {
					end := workPos + int(min(int64(workLen-workPos), nrLeft))
					n, err := rs.Read(workSpace[workPos:end])
					if err != nil {
						return err
					}
					nrLeft -= int64(n)
					workPos += n
					nrRead += n
					if nrLeft == 0 {
						break
					}
					if workPos == workLen {
						n, err := w.Write(workSpace)
						if n != workPos {
							return fmt.Errorf("finished match %d written instead of instead of %d", n, workPos)
						}
						if err != nil {
							return fmt.Errorf("write error: %w", err)
						}
						workPos = 0
					}
				}
			}
		} else {
			n, err := mdat.CopyData(int64(offset), size, rs, w)
			if err != nil {
				return fmt.Errorf("copyData: %w", err)
			}
			if n != size {
				return fmt.Errorf("copied %d bytes instead of %d", n, size)
			}
		}
	}
	if workPos > 0 {
		n, err := w.Write(workSpace[:workPos])
		if n != workPos {
			return fmt.Errorf("finished match %d written instead of instead of %d", n, workPos)
		}
		if err != nil {
			return fmt.Errorf("write error: %w", err)
		}
	}
	return nil
}

// UpdateSidx fills in the first sidx box of a fragmented file, with one reference for each
// media segment. The sizes and durations of the segments and the timescale are those of
// [File.SegmentLayout], so the times come from its reference track: the first video track,
// or else the first audio track, or else the first track.
//
// UpdateSidx returns an error, and does not change the file, if a segment has more than
// 2^31-1 bytes or a duration of more than 2^32-1, which a sidx box cannot hold. It does
// the same if nonZeroEPT is set and the earliest presentation time is negative.
//
// An existing sidx stays in place. Its FirstOffset counts the bytes between the end of the
// box and the start of the first media segment.
// A file without sidx box gets one before its first media segment if addIfNotExists is set,
// and is not changed otherwise. The earliest presentation time is that of the samples of the
// first segment if nonZeroEPT is set, and 0 otherwise.
func (f *File) UpdateSidx(addIfNotExists, nonZeroEPT bool) error {

	if !f.IsFragmented() {
		return fmt.Errorf("input file is not fragmented")
	}

	initSeg := f.Init
	if initSeg == nil {
		return fmt.Errorf("input file does not have an init segment")
	}

	if len(f.Segments) == 0 {
		return fmt.Errorf("input file does not have any media segments")
	}
	exists := f.Sidx != nil
	if !exists && !addIfNotExists {
		return nil
	}

	if initSeg.Moov == nil || initSeg.Moov.Mvex == nil {
		return fmt.Errorf("init segment does not have moov/mvex boxes")
	}
	layout, err := f.SegmentLayout()
	if err != nil {
		return err
	}
	if _, ok := initSeg.Moov.Mvex.GetTrex(layout.TrackID); !ok {
		return fmt.Errorf("no trex box found for track %d", layout.TrackID)
	}

	var sidx *SidxBox
	if exists {
		sidx = f.Sidx
	} else {
		sidx = &SidxBox{}
	}
	var firstOffset uint64 // A new sidx is inserted immediately before the first segment.
	if exists {
		firstOffset, err = f.firstSegmentOffset(sidx)
		if err != nil {
			return err
		}
	}
	if err := fillSidx(sidx, layout, nonZeroEPT, firstOffset); err != nil {
		return err
	}
	if !exists {
		err = insertSidx(f, sidx)
		if err != nil {
			return fmt.Errorf("failed to insert sidx box: %w", err)
		}
	}
	return nil
}

// firstSegmentOffset counts the encoded bytes after sidx up to the first media segment.
func (f *File) firstSegmentOffset(sidx *SidxBox) (uint64, error) {
	var offset uint64
	found := false
	count := func(b Box) error {
		if found {
			offset += b.Size()
		} else if b == sidx {
			found = true
		}
		return nil
	}
	switch f.FragEncMode {
	case EncModeSegment:
		_ = f.forEachPreSegmentBox(count)
	case EncModeBoxTree:
		first, err := f.Segments[0].FirstBox()
		if err != nil {
			return 0, err
		}
		for _, b := range f.Children {
			if b == first && found {
				return offset, nil
			}
			_ = count(b)
		}
		return 0, fmt.Errorf("could not find sidx followed by first segment in file children")
	default:
		return 0, fmt.Errorf("unknown FragEncMode=%d", f.FragEncMode)
	}
	if !found {
		return 0, fmt.Errorf("could not find file sidx before first segment")
	}
	return offset, nil
}

func findReferenceTrak(initSeg *InitSegment) (*TrakBox, error) {
	if initSeg.Moov == nil || len(initSeg.Moov.Traks) == 0 {
		return nil, fmt.Errorf("no traks in init segment moov")
	}
	for _, trak := range initSeg.Moov.Traks {
		if trak.Mdia != nil && trak.Mdia.Hdlr != nil && trak.Mdia.Hdlr.HandlerType == "vide" {
			return trak, nil
		}
	}
	for _, trak := range initSeg.Moov.Traks {
		if trak.Mdia != nil && trak.Mdia.Hdlr != nil && trak.Mdia.Hdlr.HandlerType == "soun" {
			return trak, nil
		}
	}
	return initSeg.Moov.Traks[0], nil
}

// maxSidxReferencedSize is the largest size that a reference of a sidx box can hold, in 31 bits.
const maxSidxReferencedSize = 1<<31 - 1

// fillSidx sets the values of a sidx box for the media segments of layout. It returns an
// error, and leaves the box as it is, if the size or the duration of a segment does not
// fit a reference of a sidx box, or if the earliest presentation time is asked for and
// is negative.
func fillSidx(sidx *SidxBox, layout *SegmentLayout, nonZeroEPT bool, firstOffset uint64) error {
	refs := make([]SidxRef, 0, len(layout.Segments))
	for i, seg := range layout.Segments {
		if seg.Size > maxSidxReferencedSize {
			return fmt.Errorf("segment %d has %d bytes, a sidx box holds at most %d for a segment",
				i+1, seg.Size, maxSidxReferencedSize)
		}
		if seg.Duration > math.MaxUint32 {
			return fmt.Errorf("segment %d has the duration %d, a sidx box holds at most %d for a segment",
				i+1, seg.Duration, uint32(math.MaxUint32))
		}
		refs = append(refs, SidxRef{
			ReferencedSize:     uint32(seg.Size),
			SubSegmentDuration: uint32(seg.Duration),
			StartsWithSAP:      1,
			SAPType:            1,
		})
	}
	ept := uint64(0)
	if nonZeroEPT {
		presentationTime := layout.Segments[0].PresentationTime
		if presentationTime < 0 {
			return fmt.Errorf("the earliest presentation time is %d, a sidx box holds no negative time", presentationTime)
		}
		ept = uint64(presentationTime)
	}
	sidx.Version = 1
	sidx.Timescale = layout.Timescale
	sidx.ReferenceID = layout.TrackID
	sidx.EarliestPresentationTime = ept
	sidx.FirstOffset = firstOffset
	sidx.SidxRefs = refs
	return nil
}

func insertSidx(inFile *File, sidx *SidxBox) error {
	// insert sidx box before first media segment
	// TODO. Handle case where startPos is not reliable. Maybe first box of first segment
	firstMediaBox, err := inFile.Segments[0].FirstBox()
	if err != nil {
		return fmt.Errorf("could not find position to insert sidx box: %w", err)
	}
	var mediaStartIdx = 0
	for i, ch := range inFile.Children {
		if ch == firstMediaBox {
			mediaStartIdx = i
			break
		}
	}
	if mediaStartIdx == 0 {
		return fmt.Errorf("could not find position to insert sidx box")
	}
	inFile.Children = append(inFile.Children[:mediaStartIdx], append([]Box{sidx}, inFile.Children[mediaStartIdx:]...)...)
	inFile.Sidx = sidx
	inFile.Sidxs = []*SidxBox{sidx}
	inFile.PreSegmentBoxes = append(inFile.PreSegmentBoxes, sidx)
	return nil
}
