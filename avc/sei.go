package avc

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/Eyevinn/mp4ff/sei"
)

var (
	ErrNotSEINalu = errors.New("not an SEI NAL unit")
)

// CreateSEINalu creates an SEI NAL unit (header + EBSP payload) from SEI messages.
// It is the inverse of ParseSEINalu.
func CreateSEINalu(msgs []sei.SEIMessage) ([]byte, error) {
	buf := bytes.Buffer{}
	// AVC NAL unit header (1 byte): forbidden_zero_bit(1)=0 | nal_ref_idc(2)=0 |
	// nal_unit_type(5)=NALU_SEI(6). The byte value equals NALU_SEI = 0x06.
	buf.WriteByte(byte(NALU_SEI))
	if err := sei.WriteSEIMessages(&buf, msgs); err != nil {
		return nil, fmt.Errorf("writing SEI messages: %w", err)
	}
	return buf.Bytes(), nil
}

// ParseSEINalu - parse SEI NAL unit (incl header) and return messages given SPS.
// The messages are decoded as by DecodeSEIMessage. For pic_timing messages, sps should be parsed
// with parseVUIBeyondAspectRatio set.
// Returns sei.ErrRbspTrailingBitsMissing if the NALU is missing the trailing bits.
func ParseSEINalu(nalu []byte, sps *SPS) ([]sei.SEIMessage, error) {
	if len(nalu) < 1 { // AVC NAL unit header is 1 byte
		return nil, ErrNotSEINalu
	}
	if GetNaluType(nalu[0]) != NALU_SEI {
		return nil, ErrNotSEINalu
	}
	seiBytes := nalu[1:] // Skip NALU header
	buf := bytes.NewReader(seiBytes)
	seiDatas, err := sei.ExtractSEIData(buf)
	missingRbspTrailingBits := false
	if err != nil {
		if errors.Is(err, sei.ErrRbspTrailingBitsMissing) {
			missingRbspTrailingBits = true
		} else {
			return nil, fmt.Errorf("extracting SEI data: %w", err)
		}
	}

	seiMsgs := make([]sei.SEIMessage, 0, len(seiDatas))
	for _, seiData := range seiDatas {
		seiMsg, err := DecodeSEIMessage(&seiData, sps)
		if err != nil {
			return nil, fmt.Errorf("sei decode: %w", err)
		}
		seiMsgs = append(seiMsgs, seiMsg)
	}
	if missingRbspTrailingBits {
		return seiMsgs, sei.ErrRbspTrailingBitsMissing
	}
	return seiMsgs, nil
}

// DecodeSEIMessage decodes an SEI message of an AVC stream. A pic_timing message is decoded with
// the HRD parameters and pic_struct_present_flag of sps, the active SPS, which may be nil.
// An SPS without HRD parameters and with pic_struct_present_flag 0 allows no pic_timing messages.
// Such an SPS is taken to be one whose VUI was not parsed beyond the aspect ratio, and a
// pic_timing message is then decoded without it, as by sei.DecodeSEIMessage.
func DecodeSEIMessage(sd *sei.SEIData, sps *SPS) (sei.SEIMessage, error) {
	if sd.Type() == sei.SEIPicTimingType {
		par := picTimingParams(sps)
		if par.CpbDpbDelaysPresentFlag || par.PicStructPresentFlag {
			return sei.DecodePicTimingAvcSEIWithParams(sd, par)
		}
	}
	return sei.DecodeSEIMessage(sd, sei.AVC)
}

// picTimingParams returns the values of sps that are needed to decode a pic_timing SEI message.
// time_offset_length is 24 if there are no HRD parameters, as specified in ISO/IEC 14496-10 E.2.2.
func picTimingParams(sps *SPS) sei.AVCPicTimingParams {
	var par sei.AVCPicTimingParams
	if sps == nil || sps.VUI == nil {
		return par
	}
	par.PicStructPresentFlag = sps.VUI.PicStructPresentFlag
	par.TimeOffsetLength = 24
	hrd := sps.VUI.VclHrdParameters
	if hrd == nil {
		hrd = sps.VUI.NalHrdParameters
	}
	if hrd != nil {
		par.CpbDpbDelaysPresentFlag = true
		par.CpbRemovalDelayLengthMinus1 = byte(hrd.CpbRemovalDelayLengthMinus1)
		par.DpbOutputDelayLengthMinus1 = byte(hrd.DpbOutputDelayLengthMinus1)
		par.TimeOffsetLength = byte(hrd.TimeOffsetLength)
	}
	return par
}
