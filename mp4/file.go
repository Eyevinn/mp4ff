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
// In all cases, Children contain all top-level boxes
type File struct {
	Ftyp           *FtypBox
	Moov           *MoovBox
	Mdat           *MdatBox        // mdat box for non-fragmented files. Extra empty boxes allowed.
	Meta           *MetaBox        // First top-level meta box, with the items of a HEIF or AVIF image file
	Init           *InitSegment    // Init data (ftyp + moov for fragmented file)
	Sidx           *SidxBox        // The first sidx box for a DASH OnDemand file
	Sidxs          []*SidxBox      // All sidx boxes for a DASH OnDemand file
	tfra           *TfraBox        // Single tfra box read first if DecISMFlag set
	Mfra           *MfraBox        // MfraBox for ISM files
	Segments       []*MediaSegment // Media segments
	Children       []Box           // All top-level boxes in order
	MisplacedBoxes []MisplacedBox  // Boxes that Encode does not write at their decoded position
	FragEncMode    EncFragFileMode // Determine how fragmented files are encoded
	EncOptimize    EncOptimize     // Bit field with optimizations being done at encoding
	fileDecFlags   DecFileFlags    // Bit field with flags for decoding
	isFragmented   bool
	fileDecMode    DecFileMode
	preMoofBoxes   []Box    // boxes outside the segment structure, such as emsg, prft and uuid, waiting for a moof
	preMoofPos     []uint64 // start positions of preMoofBoxes
	nrMisplaced    int      // number of preMoofBoxes already in MisplacedBoxes
}

// MisplacedBox is a top-level box of a fragmented file that the segment structure has no place for at its position:
// a box between a styp and its sidx, or before the first styp or sidx of a file without init segment, which Encode
// writes after that styp or sidx, or not at all when no moof follows, and a box after the mfra, which Encode writes
// before it, since readers find the mfra from the end of the file.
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
		f.AddChild(box, boxStartPos)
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
// emsg, prft, free or uuid, are kept with the boxes around them. Those before the moov belong to the init segment,
// and the others to the fragment of the moof that follows them. Boxes that no moof follows before a styp, a sidx
// that starts a segment, an mfra or the end of the file trail the mdat of the last fragment. Boxes that the segment
// structure has no place for are listed in MisplacedBoxes.
func (f *File) AddChild(child Box, boxStartPos uint64) {
	lastChildType := ""
	// The boxes waiting for a moof are the last children, so look at the box before them
	if n := len(f.Children) - len(f.preMoofBoxes); n > 0 {
		lastChildType = f.Children[n-1].Type()
	}
	afterMfra := f.Mfra != nil
	if meta, ok := child.(*MetaBox); ok && f.Meta == nil {
		f.Meta = meta
	}
	switch box := child.(type) {
	case *FtypBox:
		f.Ftyp = box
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
			if !f.addTrailingPreMoofBoxes() {
				f.markPreMoofBoxesMisplaced() // Encoded after the sidx
			}
			f.AddSidx(box)
		case lastChildType == "mdat":
			// Start a new segment since we cannot have sidx later in a segment
			f.addTrailingPreMoofBoxes()
			f.isFragmented = true
			f.AddMediaSegment(&MediaSegment{Styp: nil, StartPos: boxStartPos})
			fallthrough
		default:
			f.markPreMoofBoxesMisplaced() // Boxes between the styp and the sidx are encoded after the sidx
			currSeg := f.Segments[len(f.Segments)-1]
			currSeg.AddSidx(box)
		}
	case *StypBox:
		// Starts a new segment
		if !f.addTrailingPreMoofBoxes() {
			f.markPreMoofBoxesMisplaced() // Encoded after the styp
		}
		f.isFragmented = true
		f.AddMediaSegment(&MediaSegment{Styp: box, StartPos: boxStartPos})
	case *MoofBox:
		f.isFragmented = true
		moof := box
		moof.StartPos = boxStartPos
		fragStart := boxStartPos
		if len(f.preMoofBoxes) > 0 {
			fragStart = f.preMoofPos[0]
		}
		// A segment without fragment was started by a styp or sidx box, and this moof belongs to it.
		// A sidx references the first box of a fragment, while a tfra points to its moof
		lastSeg := f.LastSegment()
		if lastSeg == nil || (len(lastSeg.Fragments) > 0 && (f.segmentStartsAt(fragStart) ||
			(fragStart != boxStartPos && f.segmentStartsAt(boxStartPos)))) {
			f.startSegment(fragStart)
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
		f.preMoofBoxes = append(f.preMoofBoxes, child)
		f.preMoofPos = append(f.preMoofPos, boxStartPos)
	}
	if afterMfra && f.isFragmented {
		// Encode writes the mfra last, since readers find it from the end of the file
		if isSegmentStructureBox(child) {
			f.MisplacedBoxes = append(f.MisplacedBoxes, MisplacedBox{Type: child.Type(), Pos: boxStartPos})
		} else {
			f.markPreMoofBoxesMisplaced()
		}
	}
	f.Children = append(f.Children, child)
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

// addTrailingPreMoofBoxes adds the boxes that no moof followed to the children of the last fragment, after its
// mdat, so that they are still encoded. They are not added to its Emsgs or Prfts, which only hold the boxes before
// the moof. Before the first fragment, they go to the init segment. Without either, they have no place and keep
// waiting for a moof, which is reported by returning false.
func (f *File) addTrailingPreMoofBoxes() bool {
	if len(f.preMoofBoxes) == 0 {
		return true
	}
	seg := f.LastSegment()
	switch {
	case seg != nil && seg.LastFragment() != nil:
		frag := seg.LastFragment()
		frag.Children = append(frag.Children, f.preMoofBoxes...)
	case seg == nil && f.Init != nil:
		for _, b := range f.preMoofBoxes {
			f.Init.AddChild(b)
		}
	default:
		return false
	}
	f.clearPreMoofBoxes()
	return true
}

// addFinalPreMoofBoxes places the boxes that no moof followed at the end of the file. In a fragmented file, Encode
// does not write the boxes that have no place, so they are misplaced.
func (f *File) addFinalPreMoofBoxes() {
	if !f.addTrailingPreMoofBoxes() && f.isFragmented {
		f.markPreMoofBoxesMisplaced()
	}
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

// segmentStartsAt reports whether a new segment starts with the box at boxStartPos: the first segment, or a
// position that matches the sidx or tfra, or every fragment with DecStartOnMoof.
func (f *File) segmentStartsAt(boxStartPos uint64) bool {
	segStart := false
	segIdx := len(f.Segments)
	switch {
	case f.Sidx != nil:
		idx := 0
	sidxLoop:
		for _, sx := range f.Sidxs {
			startPos := sx.AnchorPoint
			for _, ref := range sx.SidxRefs {
				if ref.ReferenceType == 1 {
					continue sidxLoop
				}
				if boxStartPos == startPos && idx == segIdx {
					segStart = true
					break sidxLoop
				}
				startPos += uint64(ref.ReferencedSize)
				idx++
			}
		}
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

// startSegment starts a new media segment without styp at boxStartPos.
func (f *File) startSegment(boxStartPos uint64) {
	f.isFragmented = true
	ms := MediaSegment{
		Styp:        nil,
		Fragments:   nil,
		EncOptimize: OptimizeNone,
		StartPos:    boxStartPos,
	}
	f.AddMediaSegment(&ms)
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
			if len(f.Sidxs) > 0 {
				for i := range f.Sidxs {
					err := f.Sidxs[i].Encode(w)
					if err != nil {
						return err
					}
				}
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
			if len(f.Sidxs) > 0 {
				for i := range f.Sidxs {
					err := f.Sidxs[i].EncodeSW(sw)
					if err != nil {
						return err
					}
				}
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

func (f *File) UpdateSidx(addIfNotExists, nonZeroEPT bool) error {

	if !f.IsFragmented() {
		return fmt.Errorf("input file is not fragmented")
	}

	initSeg := f.Init
	if initSeg == nil {
		return fmt.Errorf("input file does not have an init segment")
	}

	segs := f.Segments
	if len(segs) == 0 {
		return fmt.Errorf("input file does not have any media segments")
	}
	exists := f.Sidx != nil
	if !exists && !addIfNotExists {
		return nil
	}

	if initSeg.Moov == nil || initSeg.Moov.Mvex == nil {
		return fmt.Errorf("init segment does not have moov/mvex boxes")
	}
	refTrak, err := findReferenceTrak(initSeg)
	if err != nil {
		return err
	}
	if refTrak.Tkhd == nil {
		return fmt.Errorf("reference track has no tkhd box")
	}
	if refTrak.Mdia == nil || refTrak.Mdia.Mdhd == nil {
		return fmt.Errorf("reference track has no mdhd box")
	}
	trex, ok := initSeg.Moov.Mvex.GetTrex(refTrak.Tkhd.TrackID)
	if !ok {
		return fmt.Errorf("no trex box found for track %d", refTrak.Tkhd.TrackID)
	}
	segDatas, err := findSegmentData(segs, refTrak, trex)
	if err != nil {
		return fmt.Errorf("failed to find segment data: %w", err)
	}

	var sidx *SidxBox
	if exists {
		sidx = f.Sidx
	} else {
		sidx = &SidxBox{}
	}
	fillSidx(sidx, refTrak, segDatas, nonZeroEPT)
	if !exists {
		err = insertSidx(f, segDatas, sidx)
		if err != nil {
			return fmt.Errorf("failed to insert sidx box: %w", err)
		}
	}
	return nil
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

type segData struct {
	startPos         uint64
	presentationTime uint64
	baseDecodeTime   uint64
	dur              uint32
	size             uint32
}

// findSegmentData returns a slice of segment media data using a reference track.
func findSegmentData(segs []*MediaSegment, refTrak *TrakBox, trex *TrexBox) ([]segData, error) {
	segDatas := make([]segData, 0, len(segs))
	for _, seg := range segs {
		var firstCompositionTimeOffest int64
		dur := uint32(0)
		var baseTime uint64
		for fIdx, frag := range seg.Fragments {
			for _, traf := range frag.Moof.Trafs {
				tfhd := traf.Tfhd
				if tfhd.TrackID == refTrak.Tkhd.TrackID { // Find track that gives sidx time values
					// Without tfdt, the base time is left at 0. Only the first segment's time is used, and the
					// first fragment of a track starts at 0 when the moov has no samples.
					if fIdx == 0 && traf.Tfdt != nil {
						baseTime = traf.Tfdt.BaseMediaDecodeTime()
					}
					for i, trun := range traf.Truns {
						trun.AddSampleDefaultValues(tfhd, trex)
						samples := trun.GetSamples()
						for j, sample := range samples {
							if fIdx == 0 && i == 0 && j == 0 {
								firstCompositionTimeOffest = int64(sample.CompositionTimeOffset)
							}
							dur += sample.Dur
						}
					}
				}
			}
		}
		sd := segData{
			startPos:         seg.StartPos,
			presentationTime: uint64(int64(baseTime) + firstCompositionTimeOffest),
			baseDecodeTime:   baseTime,
			dur:              dur,
			size:             uint32(seg.Size()),
		}
		segDatas = append(segDatas, sd)
	}
	return segDatas, nil
}

func fillSidx(sidx *SidxBox, refTrak *TrakBox, segDatas []segData, nonZeroEPT bool) {
	ept := uint64(0)
	if nonZeroEPT {
		ept = segDatas[0].presentationTime
	}
	sidx.Version = 1
	sidx.Timescale = refTrak.Mdia.Mdhd.Timescale
	sidx.ReferenceID = refTrak.Tkhd.TrackID
	sidx.EarliestPresentationTime = ept
	sidx.FirstOffset = 0
	sidx.SidxRefs = make([]SidxRef, 0, len(segDatas))

	for _, segData := range segDatas {
		size := segData.size
		sidx.SidxRefs = append(sidx.SidxRefs, SidxRef{
			ReferencedSize:     size,
			SubSegmentDuration: segData.dur,
			StartsWithSAP:      1,
			SAPType:            1,
		})
	}
}

func insertSidx(inFile *File, segDatas []segData, sidx *SidxBox) error {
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
	return nil
}
