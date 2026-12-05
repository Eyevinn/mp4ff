package mp4_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/Eyevinn/mp4ff/bits"
	"github.com/Eyevinn/mp4ff/mp4"
)

func TestEncodeDedodeAC3(t *testing.T) {
	t.Run("normal-dac3", func(t *testing.T) {
		dac3 := &mp4.Dac3Box{FSCod: 1, BSID: 2, ACMod: 3, LFEOn: 1, BitRateCode: 7}
		boxDiffAfterEncodeAndDecode(t, dac3)
	})
	t.Run("weird-dac3", func(t *testing.T) {
		dac3 := &mp4.Dac3Box{FSCod: 1, BSID: 2, ACMod: 3, LFEOn: 1, BitRateCode: 7, InitialZeroes: 4}
		boxDiffAfterEncodeAndDecode(t, dac3)
	})
}

func TestGetChannelInfo(t *testing.T) {
	dac3Hex := "0000000b646163330c3dc0"
	dac3Bytes, err := hex.DecodeString(dac3Hex)
	if err != nil {
		t.Error(err)
	}
	sr := bits.NewFixedSliceReader(dac3Bytes)
	box, err := mp4.DecodeBoxSR(0, sr)
	if err != nil {
		t.Error(err)
	}
	dac3 := box.(*mp4.Dac3Box)
	gotNrChannels, gotChanmap := dac3.ChannelInfo()
	if gotNrChannels != 6 {
		t.Errorf("%d channels instead of 6", gotNrChannels)
	}
	expectedChanmap := uint16(0xf801)
	if gotChanmap != expectedChanmap {
		t.Errorf("got chanmap %d instead of %d", gotChanmap, expectedChanmap)
	}
}

func TestDac3PayloadLength(t *testing.T) {
	for _, tc := range []struct {
		payloadLen int
		wantErr    bool
	}{
		{payloadLen: 2, wantErr: true},
		{payloadLen: 3},
		{payloadLen: 258},
		{payloadLen: 259, wantErr: true},
	} {
		data := make([]byte, 8+tc.payloadLen)
		binary.BigEndian.PutUint32(data, uint32(len(data)))
		copy(data[4:8], "dac3")
		if tc.payloadLen >= 3 {
			copy(data[len(data)-3:], []byte{0x0c, 0x3d, 0xc0})
		}
		for _, path := range []string{"io", "sr"} {
			var box mp4.Box
			var err error
			if path == "io" {
				box, err = mp4.DecodeBox(0, bytes.NewReader(data))
			} else {
				box, err = mp4.DecodeBoxSR(0, bits.NewFixedSliceReader(data))
			}
			if tc.wantErr {
				if err == nil {
					t.Errorf("%s: %d-byte payload: no error", path, tc.payloadLen)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %d-byte payload: %v", path, tc.payloadLen, err)
				continue
			}
			if box.Size() != uint64(len(data)) {
				t.Errorf("%s: %d-byte payload: size %d instead of %d", path, tc.payloadLen, box.Size(), len(data))
			}
			if acmod := box.(*mp4.Dac3Box).ACMod; acmod != 7 {
				t.Errorf("%s: %d-byte payload: acmod %d instead of 7", path, tc.payloadLen, acmod)
			}
		}
	}
}

func TestDac3ReservedCodesDoNotPanic(t *testing.T) {
	// 3-byte payload with FSCod=3 (bits 0..1 = 11) and BitRateCode=31 (bits 14..18 = 11111).
	data := []byte{0x00, 0x00, 0x00, 0x0b, 'd', 'a', 'c', '3', 0xc0, 0x03, 0xe0}
	box, err := mp4.DecodeBoxSR(0, bits.NewFixedSliceReader(data))
	if err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}
	dac3 := box.(*mp4.Dac3Box)
	if got := dac3.SamplingFrequency(); got != 0 {
		t.Errorf("SamplingFrequency() = %d, want 0 for reserved fscod", got)
	}
	if got := dac3.BitrateBps(); got != 0 {
		t.Errorf("BitrateBps() = %d, want 0 for reserved bit_rate_code", got)
	}
	var info bytes.Buffer
	if err := dac3.Info(&info, "", "", "  "); err != nil {
		t.Fatalf("Info() returned error: %v", err)
	}
	if got := mp4.GetChannelListFromACMod(8); got != nil {
		t.Errorf("GetChannelListFromACMod(8) = %v, want nil", got)
	}
}
