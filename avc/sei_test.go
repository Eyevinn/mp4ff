package avc_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/Eyevinn/mp4ff/avc"
	"github.com/Eyevinn/mp4ff/sei"
	"github.com/go-test/deep"
)

func TestParseSEINaluTruncatedType4(t *testing.T) {
	// A NAL unit carrying a type-4 (T.35) SEI whose payload is shorter than the
	// 8-byte T.35 header must return an error, not panic.
	nalu, err := avc.CreateSEINalu([]sei.SEIMessage{
		sei.NewSEIData(sei.SEIUserDataRegisteredITUtT35Type, []byte{0xb5, 0x00, 0x31}),
	})
	if err != nil {
		t.Fatalf("CreateSEINalu failed: %v", err)
	}
	if _, err := avc.ParseSEINalu(nalu, nil); err == nil {
		t.Error("expected error parsing truncated type-4 SEI NAL unit, got nil")
	}
}

func TestCreateSEINaluRoundTrip(t *testing.T) {
	testCases := []struct {
		desc string
		msgs []sei.SEIMessage
	}{
		{
			desc: "single registered ITU-T T.35 message",
			msgs: []sei.SEIMessage{
				sei.NewSEIData(sei.SEIUserDataRegisteredITUtT35Type, []byte{0xb5, 0x00, 0x31, 0x11, 0x22, 0x33, 0x44, 0x55}),
			},
		},
		{
			desc: "single unregistered message",
			msgs: []sei.SEIMessage{
				sei.NewSEIData(sei.SEIUserDataUnregisteredType, []byte("0123456789abcdef")),
			},
		},
		{
			desc: "multiple messages in one NAL unit",
			msgs: []sei.SEIMessage{
				sei.NewSEIData(sei.SEIUserDataRegisteredITUtT35Type, []byte{0xb5, 0x00, 0x31, 0x11, 0x22, 0x33, 0x44, 0x55}),
				sei.NewSEIData(sei.SEIUserDataUnregisteredType, []byte("0123456789abcdef")),
			},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			nalu, err := avc.CreateSEINalu(tc.msgs)
			if err != nil {
				t.Fatalf("CreateSEINalu failed: %v", err)
			}
			if avc.GetNaluType(nalu[0]) != avc.NALU_SEI {
				t.Errorf("expected NAL unit type %d, got %d", avc.NALU_SEI, avc.GetNaluType(nalu[0]))
			}
			msgs, err := avc.ParseSEINalu(nalu, nil)
			if err != nil {
				t.Fatalf("ParseSEINalu failed: %v", err)
			}
			if len(msgs) != len(tc.msgs) {
				t.Fatalf("expected %d messages, got %d", len(tc.msgs), len(msgs))
			}
			for i, msg := range msgs {
				if msg.Type() != tc.msgs[i].Type() {
					t.Errorf("message %d: expected type %d, got %d", i, tc.msgs[i].Type(), msg.Type())
				}
				if !bytes.Equal(msg.Payload(), tc.msgs[i].Payload()) {
					t.Errorf("message %d: expected payload %x, got %x", i, tc.msgs[i].Payload(), msg.Payload())
				}
			}
		})
	}
}

func TestSEIParsing(t *testing.T) {
	testCases := []struct {
		desc              string
		spsNALUHex        string
		seiNALUHex        string
		expectedMsgs      []sei.SEIMessage
		expectedTimeStamp string
		expectedErr       error
	}{
		{
			desc:              "Test SEI pic_timing with SPS HRD params",
			spsNALUHex:        "6764002aac2cac0780227e5c04f000003e90001d4c0e6a000337ec001bcef5ef80f8442370",
			seiNALUHex:        "06010e0000030000030000030002120806ff0b80",
			expectedMsgs:      []sei.SEIMessage{&sei.PicTimingAvcSEI{}},
			expectedTimeStamp: "11:56:31:03 offset=0",
			expectedErr:       sei.ErrRbspTrailingBitsMissing,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			spsBytes, err := hex.DecodeString(tc.spsNALUHex)
			if err != nil {
				t.Error(err)
			}
			sps, err := avc.ParseSPSNALUnit(spsBytes, true)
			if err != nil {
				t.Fatalf("ParseSPSNALU failed: %v", err)
			}
			seiBytes, err := hex.DecodeString(tc.seiNALUHex)
			if err != nil {
				t.Error(err)
			}
			msgs, err := avc.ParseSEINalu(seiBytes, sps)
			if err != tc.expectedErr {
				t.Fatalf("expected err %q got : %v", tc.expectedErr, err)
			}
			if len(msgs) != len(tc.expectedMsgs) {
				t.Fatalf("Expected %d messages, got %d", len(tc.expectedMsgs), len(msgs))
			}
			for i, msg := range msgs {
				msgType := msg.Type()
				if msgType != tc.expectedMsgs[i].Type() {
					t.Errorf("Expected message type %d, got %d", tc.expectedMsgs[i].Type(), msg.Type())
				}
				if (msg.Type() == sei.SEIPicTimingType) && tc.expectedTimeStamp != "" {
					picTimeSEI := msg.(*sei.PicTimingAvcSEI)
					gotTimestamp := picTimeSEI.Clocks[0].String()
					if gotTimestamp != tc.expectedTimeStamp {
						t.Errorf("Expected timestamp %s, got %s", tc.expectedTimeStamp, gotTimestamp)
					}
				}
			}
		})
	}
}

// The NAL units are from x264 with --nal-hrd vbr, which sets pic_struct_present_flag to 0,
// with --pic-struct, which sets it to 1 and gives no HRD parameters, and with
// --nal-hrd vbr --pulldown double, which gives HRD parameters and pic_struct 7.
const (
	spsHRD       = "6764000dacd94141fa100000030010000003032e480030d40061aa4c30078a14cb"
	seiHRD       = "0601030010a880"
	spsPicStruct = "6764000dacd94141fa1000000300100000030329f1429960"
	seiPicStruct = "0601010480"
	spsDouble    = "6764000dacd94141fa1000000300100000064e480030d40061aa4d380f8a14cb"
	seiDouble    = "060104000011c880"
)

func TestParseSEINaluPicTiming(t *testing.T) {
	testCases := []struct {
		desc      string
		spsHex    string
		fullVUI   bool
		seiHex    string
		wantedSEI *sei.PicTimingAvcSEI
	}{
		{
			desc:    "HRD parameters and pic_struct_present_flag 0",
			spsHex:  spsHRD,
			fullVUI: true,
			seiHex:  seiHRD,
			wantedSEI: &sei.PicTimingAvcSEI{
				CbpDbpDelay: &sei.CbpDbpDelay{
					CpbRemovalDelay:             2,
					DpbOutputDelay:              10,
					CpbRemovalDelayLengthMinus1: 12,
					DpbOutputDelayLengthMinus1:  6,
				},
				NoPicStruct: true,
			},
		},
		{
			desc:    "pic_struct_present_flag 1 and no HRD parameters",
			spsHex:  spsPicStruct,
			fullVUI: true,
			seiHex:  seiPicStruct,
			wantedSEI: &sei.PicTimingAvcSEI{
				TimeOffsetLength: 24,
				Clocks:           []sei.ClockTSAvc{{TimeOffsetLength: 24}},
			},
		},
		{
			desc:    "HRD parameters and frame doubling",
			spsHex:  spsDouble,
			fullVUI: true,
			seiHex:  seiDouble,
			wantedSEI: &sei.PicTimingAvcSEI{
				CbpDbpDelay: &sei.CbpDbpDelay{
					DpbOutputDelay:              4,
					CpbRemovalDelayLengthMinus1: 13,
					DpbOutputDelayLengthMinus1:  7,
				},
				PictStruct: 7,
				Clocks:     []sei.ClockTSAvc{{}, {}},
			},
		},
		{
			desc:      "SPS parsed without the VUI beyond the aspect ratio",
			spsHex:    spsPicStruct,
			fullVUI:   false,
			seiHex:    seiPicStruct,
			wantedSEI: &sei.PicTimingAvcSEI{Clocks: []sei.ClockTSAvc{{}}},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.desc, func(t *testing.T) {
			spsBytes, err := hex.DecodeString(tc.spsHex)
			if err != nil {
				t.Fatal(err)
			}
			sps, err := avc.ParseSPSNALUnit(spsBytes, tc.fullVUI)
			if err != nil {
				t.Fatal(err)
			}
			seiBytes, err := hex.DecodeString(tc.seiHex)
			if err != nil {
				t.Fatal(err)
			}
			msgs, err := avc.ParseSEINalu(seiBytes, sps)
			if err != nil {
				t.Fatal(err)
			}
			if len(msgs) != 1 {
				t.Fatalf("got %d messages, want 1", len(msgs))
			}
			if diff := deep.Equal(msgs[0], tc.wantedSEI); diff != nil {
				t.Error(diff)
			}
		})
	}
}

// TestParseSEINaluPicTimingTimeOffset checks that the time_offset of a pic_timing message is read
// with 24 bits, the time_offset_length of an SPS without HRD parameters.
func TestParseSEINaluPicTimingTimeOffset(t *testing.T) {
	spsBytes, err := hex.DecodeString(spsPicStruct)
	if err != nil {
		t.Fatal(err)
	}
	sps, err := avc.ParseSPSNALUnit(spsBytes, true)
	if err != nil {
		t.Fatal(err)
	}
	want := &sei.PicTimingAvcSEI{
		TimeOffsetLength: 24,
		Clocks: []sei.ClockTSAvc{{
			ClockTimeStampFlag: true,
			FullTimeStampFlag:  true,
			NFrames:            5,
			Seconds:            10,
			Minutes:            20,
			Hours:              1,
			TimeOffsetLength:   24,
			TimeOffsetValue:    -3,
		}},
	}
	nalu, err := avc.CreateSEINalu([]sei.SEIMessage{want})
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := avc.ParseSEINalu(nalu, sps)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1", len(msgs))
	}
	if diff := deep.Equal(msgs[0], want); diff != nil {
		t.Error(diff)
	}
}

func TestParseSEINaluShortInput(t *testing.T) {
	// An empty NAL unit must not panic on the nalu[0] access.
	msgs, err := avc.ParseSEINalu(nil, nil)
	if err != avc.ErrNotSEINalu {
		t.Errorf("expected ErrNotSEINalu, got %v", err)
	}
	if msgs != nil {
		t.Errorf("expected nil messages, got %v", msgs)
	}
}
