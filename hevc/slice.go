package hevc

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/Eyevinn/mp4ff/bits"
)

// This parser based on Rec. ITU-T H.265 v5 (02/2018) and ISO/IEC 23008-2 Ed. 5
// It implements specification 7.3.6 . Annex F/I extensions aren't supported yet.

// SliceType - HEVC slice type
type SliceType uint

func (s SliceType) String() string {
	switch s {
	case SLICE_I:
		return "I"
	case SLICE_P:
		return "P"
	case SLICE_B:
		return "B"
	default:
		return ""
	}
}

// HEVC slice types
const (
	SLICE_B = SliceType(0)
	SLICE_P = SliceType(1)
	SLICE_I = SliceType(2)
)

type SliceHeader struct {
	SliceType                         SliceType
	FirstSliceSegmentInPicFlag        bool
	NoOutputOfPriorPicsFlag           bool
	PicParameterSetId                 uint32
	DependentSliceSegmentFlag         bool
	SegmentAddress                    uint
	PicOutputFlag                     bool
	ColourPlaneId                     uint8
	PicOrderCntLsb                    uint16
	ShortTermRefPicSetSpsFlag         bool
	ShortTermRefPicSet                ShortTermRPS
	ShortTermRefPicSetIdx             byte
	NumLongTermSps                    uint8
	NumLongTermPics                   uint
	LongTermRefPicSets                []LongTermRPS
	TemporalMvpEnabledFlag            bool
	SaoLumaFlag                       bool
	SaoChromaFlag                     bool
	NumRefIdxActiveOverrideFlag       bool
	NumRefIdxL0ActiveMinus1           uint8
	NumRefIdxL1ActiveMinus1           uint8
	RefPicListsModification           *RefPicListsModification
	MvdL1ZeroFlag                     bool
	CabacInitFlag                     bool
	CollocatedFromL0Flag              bool
	CollocatedRefIdx                  uint8
	PredWeightTable                   *PredWeightTable
	FiveMinusMaxNumMergeCand          uint8
	UseIntegerMvFlag                  bool
	QpDelta                           int
	CbQpOffset                        int8
	CrQpOffset                        int8
	ActYQpOffset                      int8
	ActCbQpOffset                     int8
	ActCrQpOffset                     int8
	CuChromaQpOffsetEnabledFlag       bool
	DeblockingFilterOverrideFlag      bool
	DeblockingFilterDisabledFlag      bool
	BetaOffsetDiv2                    int8
	TcOffsetDiv2                      int8
	LoopFilterAcrossSlicesEnabledFlag bool
	NumEntryPointOffsets              uint
	OffsetLenMinus1                   uint8
	EntryPointOffsetMinus1            []uint32
	SegmentHeaderExtensionLength      uint16
	SegmentHeaderExtensionDataByte    []byte
	Size                              uint32
}

type RefPicListsModification struct {
	RefPicListModificationFlagL0 bool
	ListEntryL0                  []uint8
	RefPicListModificationFlagL1 bool
	ListEntryL1                  []uint8
}

type PredWeightTable struct {
	LumaLog2WeightDenom        uint8
	DeltaChromaLog2WeightDenom int8
	WeightsL0                  []WeightingFactors
	WeightsL1                  []WeightingFactors
}

// WeightingFactors fields described in specification 7.4.7.3 (Weighted prediction parameters semantics)
type WeightingFactors struct {
	LumaWeightFlag    bool
	ChromaWeightFlag  bool
	DeltaLumaWeight   int8
	LumaOffset        int
	DeltaChromaWeight [2]int8
	DeltaChromaOffset [2]int
}

func ParseSliceHeader(nalu []byte, spsMap map[uint32]*SPS, ppsMap map[uint32]*PPS) (*SliceHeader, error) {
	sh := &SliceHeader{
		CollocatedFromL0Flag: true, // Default according to Section 7.4.7.1
		PicOutputFlag:        true, // Default according to Section 7.4.7.1
	}

	buf := bytes.NewBuffer(nalu)
	r := bits.NewEBSPReader(buf)

	naluHdrBits := r.Read(16)
	naluType := GetNaluType(byte(naluHdrBits >> 8))
	sh.FirstSliceSegmentInPicFlag = r.ReadFlag()
	if naluType >= NALU_BLA_W_LP && naluType <= NALU_IRAP_VCL23 {
		sh.NoOutputOfPriorPicsFlag = r.ReadFlag()
	}
	sh.PicParameterSetId = uint32(r.ReadExpGolomb())
	pps, ok := ppsMap[sh.PicParameterSetId]
	if !ok {
		return nil, fmt.Errorf("pps ID %d unknown", sh.PicParameterSetId)
	}
	sps, ok := spsMap[pps.SeqParameterSetID]
	if !ok {
		return nil, fmt.Errorf("sps ID %d unknown", pps.SeqParameterSetID)
	}

	if !sh.FirstSliceSegmentInPicFlag {
		if pps.DependentSliceSegmentsEnabledFlag {
			sh.DependentSliceSegmentFlag = r.ReadFlag()
		}
		/*
			Pseudocode from standard:

			MinCbLog2SizeY = log2_min_luma_coding_block_size_minus3 + 3
			CtbLog2SizeY = MinCbLog2SizeY + log2_diff_max_min_luma_coding_block_size
			CtbSizeY = 1 << CtbLog2SizeY
			PicWidthInCtbsY = Ceil( pic_width_in_luma_samples ÷ CtbSizeY )
			PicHeightInCtbsY = Ceil( pic_height_in_luma_samples ÷ CtbSizeY )
			PicSizeInCtbsY = PicWidthInCtbsY * PicHeightInCtbsY
		*/
		// An SPS built rather than parsed has not been through ParseSPSNALUnit's check.
		CtbLog2SizeY := uint64(sps.Log2MinLumaCodingBlockSizeMinus3) + 3 + uint64(sps.Log2DiffMaxMinLumaCodingBlockSize)
		if err := checkCtbLog2SizeY(CtbLog2SizeY); err != nil {
			return nil, fmt.Errorf("sps ID %d: %w", pps.SeqParameterSetID, err)
		}
		CtbSizeY := uint(1) << CtbLog2SizeY
		PicSizeInCtbsY := ceilDiv(uint(sps.PicWidthInLumaSamples), CtbSizeY) *
			ceilDiv(uint(sps.PicHeightInLumaSamples), CtbSizeY)
		sh.SegmentAddress = r.Read(bits.CeilLog2(PicSizeInCtbsY))
	}

	if !sh.DependentSliceSegmentFlag {
		/*
				Pseudocode from standard:

				NumPicTotalCurr = 0
				if( nal_unit_type != IDR_W_RADL && nal_unit_type != IDR_N_LP ) {
					for( i = 0; i < NumNegativePics[ CurrRpsIdx ]; i++ ) if( UsedByCurrPicS0[ CurrRpsIdx ][ i ] )
						NumPicTotalCurr++
					for( i = 0; i < NumPositivePics[ CurrRpsIdx ]; i++ ) if( UsedByCurrPicS1[ CurrRpsIdx ][ i ] )
			    		NumPicTotalCurr++
					for( i = 0; i < num_long_term_sps + num_long_term_pics; i++ ) if( UsedByCurrPicLt[ i ] )
						NumPicTotalCurr++
				}
				if( pps_curr_pic_ref_enabled_flag )
					NumPicTotalCurr++
				NumPicTotalCurr += NumActiveRefLayerPics
		*/
		var NumPicTotalCurr uint8

		// The variable ChromaArrayType is derived as equal to 0 when separate_colour_plane_flag is equal to 1
		// and chroma_format_idc is equal to 3.
		ChromaArrayType := sps.ChromaFormatIDC
		if sps.SeparateColourPlaneFlag && sps.ChromaFormatIDC == 3 {
			ChromaArrayType = 0
		}

		// Decoders shall ignore the presence and value of slice_reserved_flag[ i ]
		for i := uint8(0); i < pps.NumExtraSliceHeaderBits; i++ {
			_ = r.ReadFlag()
		}
		sh.SliceType = SliceType(r.ReadExpGolomb())
		if pps.OutputFlagPresentFlag {
			sh.PicOutputFlag = r.ReadFlag()
		}
		if sps.SeparateColourPlaneFlag {
			sh.ColourPlaneId = uint8(r.Read(2))
		}
		if naluType != NALU_IDR_W_RADL && naluType != NALU_IDR_N_LP {
			// value of log2_max_pic_order_cnt_lsb_minus4 shall be in the range of 0 to 12, inclusive
			sh.PicOrderCntLsb = uint16(r.Read(int(sps.Log2MaxPicOrderCntLsbMinus4 + 4)))
			sh.ShortTermRefPicSetSpsFlag = r.ReadFlag()

			if !sh.ShortTermRefPicSetSpsFlag {
				var storage shortTermRPSStorage
				sh.ShortTermRefPicSet = parseShortTermRPS(r, sps.NumShortTermRefPicSets,
					sps.NumShortTermRefPicSets, sps, &storage)
				if r.AccError() != nil {
					return sh, r.AccError()
				}
			} else if sps.NumShortTermRefPicSets > 0 {
				if sps.NumShortTermRefPicSets > 1 {
					sh.ShortTermRefPicSetIdx = byte(r.Read(bits.CeilLog2(uint(sps.NumShortTermRefPicSets))))
				}
				if int(sh.ShortTermRefPicSetIdx) >= len(sps.ShortTermRefPicSets) {
					return sh, fmt.Errorf("short_term_ref_pic_set_idx > num_short_term_ref_pic_sets")
				}
				sh.ShortTermRefPicSet = sps.ShortTermRefPicSets[sh.ShortTermRefPicSetIdx]
			}

			if sps.LongTermRefPicsPresentFlag {
				if sps.NumLongTermRefPics > 0 {
					// value shall be in the range of 0 to num_long_term_ref_pics_sps, inclusive
					numLongTermSps := r.ReadExpGolomb()
					if numLongTermSps > uint(sps.NumLongTermRefPics) {
						return sh, fmt.Errorf("num_long_term_sps %d exceeds num_long_term_ref_pics_sps %d",
							numLongTermSps, sps.NumLongTermRefPics)
					}
					sh.NumLongTermSps = uint8(numLongTermSps)
				}
				sh.NumLongTermPics = r.ReadExpGolomb()
				// The long-term pictures are limited by the DPB size (7.4.7.1).
				if sh.NumLongTermPics > maxRPSEntries || uint(sh.NumLongTermSps)+sh.NumLongTermPics > maxRPSEntries {
					return sh, fmt.Errorf("num_long_term_sps %d + num_long_term_pics %d exceeds %d",
						sh.NumLongTermSps, sh.NumLongTermPics, maxRPSEntries)
				}
				for i := uint(0); i < uint(sh.NumLongTermSps)+sh.NumLongTermPics && r.AccError() == nil; i++ {
					var lt LongTermRPS
					if i < uint(sh.NumLongTermSps) {
						LtIdxSps := uint(0)
						if sps.NumLongTermRefPics > 1 {
							LtIdxSps = r.Read(bits.CeilLog2(uint(sps.NumLongTermRefPics)))
						}
						if int(LtIdxSps) >= len(sps.LongTermRefPicSets) {
							return sh, fmt.Errorf("lt_idx_sps > num_long_term_ref_pics_sps")
						}
						lt = sps.LongTermRefPicSets[LtIdxSps]
					} else {
						lt.PocLsbLt = uint16(r.Read(int(sps.Log2MaxPicOrderCntLsbMinus4 + 4)))
						lt.UsedByCurrPicLtFlag = r.ReadFlag()
					}
					if lt.UsedByCurrPicLtFlag {
						NumPicTotalCurr++
					}
					lt.DeltaPocMsbPresentFlag = r.ReadFlag()
					if lt.DeltaPocMsbPresentFlag {
						lt.DeltaPocMsbCycleLt = r.ReadExpGolomb()
					}
					sh.LongTermRefPicSets = append(sh.LongTermRefPicSets, lt)
				}
			}
			if sps.SpsTemporalMvpEnabledFlag {
				sh.TemporalMvpEnabledFlag = r.ReadFlag()
			}
		}
		if sps.SampleAdaptiveOffsetEnabledFlag {
			sh.SaoLumaFlag = r.ReadFlag()
			if ChromaArrayType != 0 {
				sh.SaoChromaFlag = r.ReadFlag()
			}
		}
		if sh.SliceType == SLICE_P || sh.SliceType == SLICE_B {
			sh.NumRefIdxActiveOverrideFlag = r.ReadFlag()
			// When the current slice is a P or B slice and num_ref_idx_l0_active_minus1 is not present,
			// num_ref_idx_l0_active_minus1 is inferred to be equal to num_ref_idx_l0_default_active_minus1.
			sh.NumRefIdxL0ActiveMinus1 = pps.NumRefIdxL0DefaultActiveMinus1
			sh.NumRefIdxL1ActiveMinus1 = pps.NumRefIdxL1DefaultActiveMinus1
			// 0 specifies that the syntax elements num_ref_idx_l0_active_minus1 and num_ref_idx_l1_active_minus1 are not present.
			if sh.NumRefIdxActiveOverrideFlag {
				var err error
				sh.NumRefIdxL0ActiveMinus1, err = readNumRefIdxActiveMinus1(r, "num_ref_idx_l0_active_minus1")
				if err != nil {
					return sh, err
				}
				if sh.SliceType == SLICE_B {
					sh.NumRefIdxL1ActiveMinus1, err = readNumRefIdxActiveMinus1(r, "num_ref_idx_l1_active_minus1")
					if err != nil {
						return sh, err
					}
				}
			}

			if pps.ListsModificationPresentFlag {
				NumPicTotalCurr += sh.ShortTermRefPicSet.countInUsePics()
				if pps.SccExtension != nil && pps.SccExtension.CurrPicRefEnabledFlag {
					NumPicTotalCurr++
				}
				if NumPicTotalCurr > 1 {
					var err error
					sh.RefPicListsModification, err = parseRefPicListsModification(r, sh.SliceType,
						sh.NumRefIdxL0ActiveMinus1, sh.NumRefIdxL1ActiveMinus1, NumPicTotalCurr)
					if err != nil {
						return sh, err
					}
				}
			}
			if sh.SliceType == SLICE_B {
				sh.MvdL1ZeroFlag = r.ReadFlag()
			}
			if pps.CabacInitPresentFlag {
				sh.CabacInitFlag = r.ReadFlag()
			}
			if sh.TemporalMvpEnabledFlag {
				if sh.SliceType == SLICE_B {
					sh.CollocatedFromL0Flag = r.ReadFlag()
				}
				if (sh.CollocatedFromL0Flag && sh.NumRefIdxL0ActiveMinus1 > 0) ||
					(!sh.CollocatedFromL0Flag && sh.NumRefIdxL1ActiveMinus1 > 0) {
					// value shall be in the range of 0 to num_ref_idx_l0_active_minus1, inclusive
					sh.CollocatedRefIdx = uint8(r.ReadExpGolomb())
				}
			}
			if (pps.WeightedPredFlag && sh.SliceType == SLICE_P) ||
				(pps.WeightedBipredFlag && sh.SliceType == SLICE_B) {
				var err error
				sh.PredWeightTable, err = parsePredWeightTable(r, sh.SliceType,
					sh.NumRefIdxL0ActiveMinus1, sh.NumRefIdxL1ActiveMinus1, ChromaArrayType)
				if err != nil {
					return sh, err
				}
			}
			// MaxNumMergeCand = 5 − five_minus_max_num_merge_cand
			// value of MaxNumMergeCand shall be in the range of 1 to 5, inclusive
			sh.FiveMinusMaxNumMergeCand = uint8(r.ReadExpGolomb())
			if sps.SccExtension != nil && sps.SccExtension.MotionVectorResolutionControlIdc == 2 {
				sh.UseIntegerMvFlag = r.ReadFlag()
			}
		}
		sh.QpDelta = r.ReadSignedGolomb()
		if pps.SliceChromaQpOffsetsPresentFlag {
			// values shall be in the range of −12 to +12, inclusive
			sh.CbQpOffset = int8(r.ReadSignedGolomb())
			sh.CrQpOffset = int8(r.ReadSignedGolomb())
		}
		if pps.SccExtension != nil && pps.SccExtension.SliceActQpOffsetsPresentFlag {
			// values shall be in the range of −12 to +12, inclusive
			sh.ActYQpOffset = int8(r.ReadSignedGolomb())
			sh.ActCbQpOffset = int8(r.ReadSignedGolomb())
			sh.ActCrQpOffset = int8(r.ReadSignedGolomb())
		}
		if pps.RangeExtension != nil && pps.RangeExtension.ChromaQpOffsetListEnabledFlag {
			sh.CuChromaQpOffsetEnabledFlag = r.ReadFlag()
		}
		// When slice_deblocking_filter_disabled_flag, slice_beta_offset_div2 and
		// slice_tc_offset_div2 are not present, they are inferred to be equal to
		// the corresponding pps values.
		sh.DeblockingFilterDisabledFlag = pps.DeblockingFilterDisabledFlag
		sh.BetaOffsetDiv2 = pps.BetaOffsetDiv2
		sh.TcOffsetDiv2 = pps.TcOffsetDiv2
		if pps.DeblockingFilterOverrideEnabledFlag {
			sh.DeblockingFilterOverrideFlag = r.ReadFlag()
		}
		if sh.DeblockingFilterOverrideFlag {
			sh.DeblockingFilterDisabledFlag = r.ReadFlag()
			if !sh.DeblockingFilterDisabledFlag {
				// values shall both be in the range of −6 to 6, inclusive
				sh.BetaOffsetDiv2 = int8(r.ReadSignedGolomb())
				sh.TcOffsetDiv2 = int8(r.ReadSignedGolomb())
			}
		}
		// When slice_loop_filter_across_slices_enabled_flag is not present, it is
		// inferred to be equal to pps_loop_filter_across_slices_enabled_flag.
		sh.LoopFilterAcrossSlicesEnabledFlag = pps.LoopFilterAcrossSlicesEnabledFlag
		if pps.LoopFilterAcrossSlicesEnabledFlag &&
			(sh.SaoLumaFlag || sh.SaoChromaFlag || !sh.DeblockingFilterDisabledFlag) {
			sh.LoopFilterAcrossSlicesEnabledFlag = r.ReadFlag()
		}
	}
	if pps.TilesEnabledFlag || pps.EntropyCodingSyncEnabledFlag {
		numEntryPointOffsets := r.ReadExpGolomb()
		if maxOffsets, ok := maxNumEntryPointOffsets(sps, pps); ok && uint64(numEntryPointOffsets) > maxOffsets {
			return sh, fmt.Errorf("num_entry_point_offsets %d exceeds %d", numEntryPointOffsets, maxOffsets)
		}
		sh.NumEntryPointOffsets = numEntryPointOffsets
		if sh.NumEntryPointOffsets > 0 {
			// value shall be in the range of 0 to 31, inclusive
			offsetLenMinus1 := r.ReadExpGolomb()
			if offsetLenMinus1 > maxOffsetLenMinus1 {
				return sh, fmt.Errorf("offset_len_minus1 %d exceeds %d", offsetLenMinus1, maxOffsetLenMinus1)
			}
			sh.OffsetLenMinus1 = uint8(offsetLenMinus1)
			offsetLen := int(sh.OffsetLenMinus1) + 1
			// Each entry_point_offset_minus1 takes offsetLen bits of the bytes left.
			bitsLeft := max(8*int64(len(nalu))-int64(r.NrBitsRead()), 0)
			if uint64(sh.NumEntryPointOffsets) > uint64(bitsLeft/int64(offsetLen)) {
				return sh, fmt.Errorf("num_entry_point_offsets %d of %d bits exceeds the %d bits left",
					sh.NumEntryPointOffsets, offsetLen, bitsLeft)
			}
			sh.EntryPointOffsetMinus1 = make([]uint32, sh.NumEntryPointOffsets)
			for i := uint(0); i < sh.NumEntryPointOffsets; i++ {
				sh.EntryPointOffsetMinus1[i] = uint32(r.Read(offsetLen))
			}
		}
	}
	if pps.SliceSegmentHeaderExtensionPresentFlag {
		extLen := r.ReadExpGolomb()
		if extLen > maxSegmentHeaderExtensionLength {
			return sh, fmt.Errorf("slice_segment_header_extension_length %d exceeds %d", extLen,
				maxSegmentHeaderExtensionLength)
		}
		sh.SegmentHeaderExtensionLength = uint16(extLen)
		if sh.SegmentHeaderExtensionLength > 0 {
			sh.SegmentHeaderExtensionDataByte = make([]byte, sh.SegmentHeaderExtensionLength)
			for i := uint16(0); i < sh.SegmentHeaderExtensionLength; i++ {
				sh.SegmentHeaderExtensionDataByte[i] = byte(r.Read(8))
			}
		}
	}

	if !r.ReadFlag() {
		return sh, errors.New("alignment bit is not equal to one")
	}
	for r.NrBitsReadInCurrentByte() < 8 {
		if r.ReadFlag() {
			return sh, errors.New("bit after alignment is not equal to zero")
		}
	}

	if r.AccError() != nil {
		return nil, r.AccError()
	}

	// compute the size in bytes. last byte is always aligned
	sh.Size = uint32(r.NrBytesRead())

	return sh, nil
}

// maxOffsetLenMinus1 is the upper bound of offset_len_minus1 according to Section 7.4.7.1.
const maxOffsetLenMinus1 = 31

// maxSegmentHeaderExtensionLength is the upper bound of slice_segment_header_extension_length according to
// Section 7.4.7.1.
const maxSegmentHeaderExtensionLength = 256

// maxNumEntryPointOffsets returns the upper bound of num_entry_point_offsets according to
// Section 7.4.7.1, which depends on the tiles and the CTB rows of the picture. ok is false if
// the SPS does not give a picture size and a valid CTB size to derive it from.
func maxNumEntryPointOffsets(sps *SPS, pps *PPS) (maxOffsets uint64, ok bool) {
	ctbLog2SizeY := uint64(sps.Log2MinLumaCodingBlockSizeMinus3) + 3 + uint64(sps.Log2DiffMaxMinLumaCodingBlockSize)
	if checkCtbLog2SizeY(ctbLog2SizeY) != nil || sps.PicWidthInLumaSamples == 0 || sps.PicHeightInLumaSamples == 0 {
		return 0, false
	}
	ctbSizeY := uint64(1) << ctbLog2SizeY
	picWidthInCtbsY := (uint64(sps.PicWidthInLumaSamples) + ctbSizeY - 1) / ctbSizeY
	picHeightInCtbsY := (uint64(sps.PicHeightInLumaSamples) + ctbSizeY - 1) / ctbSizeY
	// num_tile_columns_minus1 and num_tile_rows_minus1 are at most PicWidthInCtbsY - 1 and
	// PicHeightInCtbsY - 1 (Section 7.4.3.3.1). Larger values are capped, which keeps the
	// products below from overflowing.
	numTileColumns := min(uint64(pps.NumTileColumnsMinus1), picWidthInCtbsY-1) + 1
	numTileRows := min(uint64(pps.NumTileRowsMinus1), picHeightInCtbsY-1) + 1
	switch {
	case !pps.TilesEnabledFlag && pps.EntropyCodingSyncEnabledFlag:
		return picHeightInCtbsY - 1, true
	case pps.TilesEnabledFlag && !pps.EntropyCodingSyncEnabledFlag:
		return numTileColumns*numTileRows - 1, true
	case pps.TilesEnabledFlag && pps.EntropyCodingSyncEnabledFlag:
		return numTileColumns*picHeightInCtbsY - 1, true
	default:
		return 0, true
	}
}

// maxNumRefIdxActiveMinus1 is the upper bound of num_ref_idx_lX_active_minus1 and
// num_ref_idx_lX_default_active_minus1 according to Sections 7.4.7.1 and 7.4.3.3.
const maxNumRefIdxActiveMinus1 = 14

// readNumRefIdxActiveMinus1 reads a num_ref_idx value and checks it against the spec range.
func readNumRefIdxActiveMinus1(r *bits.EBSPReader, name string) (uint8, error) {
	value := r.ReadExpGolomb()
	if value > maxNumRefIdxActiveMinus1 {
		return 0, fmt.Errorf("%s = %d is outside the range 0 to %d", name, value, maxNumRefIdxActiveMinus1)
	}
	return uint8(value), nil
}

func parseRefPicListsModification(r *bits.EBSPReader, sliceType SliceType,
	refIdxL0Minus1, refIdxL1Minus1 uint8, numPicTotalCurr uint8) (*RefPicListsModification, error) {
	rplm := &RefPicListsModification{
		RefPicListModificationFlagL0: r.ReadFlag(),
	}
	if rplm.RefPicListModificationFlagL0 {
		rplm.ListEntryL0 = make([]uint8, refIdxL0Minus1+1)
		for i := uint8(0); i <= refIdxL0Minus1; i++ {
			rplm.ListEntryL0[i] = uint8(r.Read(bits.CeilLog2(uint(numPicTotalCurr))))
		}
	}
	if sliceType == SLICE_B {
		rplm.RefPicListModificationFlagL1 = r.ReadFlag()
		if rplm.RefPicListModificationFlagL1 {
			rplm.ListEntryL1 = make([]uint8, refIdxL1Minus1+1)
			for i := uint8(0); i <= refIdxL1Minus1; i++ {
				rplm.ListEntryL1[i] = uint8(r.Read(bits.CeilLog2(uint(numPicTotalCurr))))
			}
		}
	}

	if r.AccError() != nil {
		return nil, r.AccError()
	}

	return rplm, nil
}

func parsePredWeightTable(r *bits.EBSPReader, sliceType SliceType,
	refIdxL0Minus1, refIdxL1Minus1 uint8, chromaArrayType byte) (*PredWeightTable, error) {
	pwt := &PredWeightTable{
		// value shall be in the range of 0 to 7, inclusive
		LumaLog2WeightDenom: uint8(r.ReadExpGolomb()),
	}
	if chromaArrayType != 0 {
		// ChromaLog2WeightDenom is derived to be equal to luma_log2_weight_denom + delta_chroma_log2_weight_denom
		// and the value shall be in the range of 0 to 7, inclusive
		pwt.DeltaChromaLog2WeightDenom = int8(r.ReadSignedGolomb())
	}

	pwt.WeightsL0 = make([]WeightingFactors, refIdxL0Minus1+1)
	for i := uint8(0); i <= refIdxL0Minus1; i++ {
		// Not implemented
		// if( ( pic_layer_id( RefPicList0[ i ] ) != nuh_layer_id ) | |
		//( PicOrderCnt( RefPicList0[ i ] ) != PicOrderCnt( CurrPic ) ) )
		pwt.WeightsL0[i].LumaWeightFlag = r.ReadFlag()
	}
	if chromaArrayType != 0 {
		for i := uint8(0); i <= refIdxL0Minus1; i++ {
			// Not implemented
			// if( ( pic_layer_id( RefPicList0[ i ] ) != nuh_layer_id ) | |
			//( PicOrderCnt( RefPicList0[ i ] ) != PicOrderCnt( CurrPic ) ) )
			pwt.WeightsL0[i].ChromaWeightFlag = r.ReadFlag()
		}
	}
	for i := uint8(0); i <= refIdxL0Minus1; i++ {
		if pwt.WeightsL0[i].LumaWeightFlag {
			// value shall be in the range of −128 to 127, inclusive
			pwt.WeightsL0[i].DeltaLumaWeight = int8(r.ReadSignedGolomb())
			pwt.WeightsL0[i].LumaOffset = r.ReadSignedGolomb()
		}
		if pwt.WeightsL0[i].ChromaWeightFlag {
			for j := 0; j < 2; j++ {
				// value shall be in the range of −128 to 127, inclusive
				pwt.WeightsL0[i].DeltaChromaWeight[j] = int8(r.ReadSignedGolomb())
				pwt.WeightsL0[i].DeltaChromaOffset[j] = r.ReadSignedGolomb()
			}
		}
	}
	if sliceType == SLICE_B {
		pwt.WeightsL1 = make([]WeightingFactors, refIdxL1Minus1+1)
		for i := uint8(0); i <= refIdxL1Minus1; i++ {
			// Not implemented
			// if( ( pic_layer_id( RefPicList0[ i ] ) != nuh_layer_id ) | |
			//( PicOrderCnt( RefPicList1[ i ] ) != PicOrderCnt( CurrPic ) ) )
			pwt.WeightsL1[i].LumaWeightFlag = r.ReadFlag()
		}
		if chromaArrayType != 0 {
			for i := uint8(0); i <= refIdxL1Minus1; i++ {
				// Not implemented
				// if( ( pic_layer_id( RefPicList0[ i ] ) != nuh_layer_id ) | |
				//( PicOrderCnt( RefPicList1[ i ] ) != PicOrderCnt( CurrPic ) ) )
				pwt.WeightsL1[i].ChromaWeightFlag = r.ReadFlag()
			}
		}
		for i := uint8(0); i <= refIdxL1Minus1; i++ {
			if pwt.WeightsL1[i].LumaWeightFlag {
				// value shall be in the range of −128 to 127, inclusive
				pwt.WeightsL1[i].DeltaLumaWeight = int8(r.ReadSignedGolomb())
				pwt.WeightsL1[i].LumaOffset = r.ReadSignedGolomb()
			}
			if pwt.WeightsL1[i].ChromaWeightFlag {
				for j := 0; j < 2; j++ {
					// value shall be in the range of −128 to 127, inclusive
					pwt.WeightsL1[i].DeltaChromaWeight[j] = int8(r.ReadSignedGolomb())
					pwt.WeightsL1[i].DeltaChromaOffset[j] = r.ReadSignedGolomb()
				}
			}
		}
	}

	if r.AccError() != nil {
		return nil, r.AccError()
	}

	return pwt, nil
}

func ceilDiv(a, b uint) uint {
	return (a + b - 1) / b
}
