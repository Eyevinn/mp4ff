package mp4_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/Eyevinn/mp4ff/bits"
	"github.com/Eyevinn/mp4ff/mp4"
)

func TestEncDecDec3(t *testing.T) {
	b := &mp4.Dec3Box{DataRate: 448,
		NumIndSub: 0,
		EC3Subs: []mp4.EC3Sub{
			{FSCod: 2}},
		Reserved: []byte{}}
	boxDiffAfterEncodeAndDecode(t, b)
}

func TestEncDecDec3WithJOC(t *testing.T) {
	b := &mp4.Dec3Box{
		DataRate:      768,
		NumIndSub:     0,
		EC3Subs:       []mp4.EC3Sub{{FSCod: 0, BSID: 16, ACMod: 7, LFEOn: 1}},
		JOCComplexity: 16,
		Reserved:      []byte{},
	}
	boxDiffAfterEncodeAndDecode(t, b)
}

func TestGetChannelInfoDec3(t *testing.T) {
	testCases := []struct {
		name             string
		hexIn            string
		wantedNrChannels int
		wantedChannelMap uint16
	}{
		{
			name:             "7+1",
			hexIn:            "0000000e646563330c00200f0202",
			wantedNrChannels: 8,
			wantedChannelMap: 0xfa01,
		},
		{
			name:             "5+1",
			hexIn:            "0000000d646563330800200f00",
			wantedNrChannels: 6,
			wantedChannelMap: 0xf801,
		},
		{
			name:             "2+0",
			hexIn:            "0000000d646563330400200400",
			wantedNrChannels: 2,
			wantedChannelMap: 0xa000,
		},
	}
	for _, tc := range testCases {
		dec3Bytes, err := hex.DecodeString(tc.hexIn)
		if err != nil {
			t.Error(err)
		}
		sr := bits.NewFixedSliceReader(dec3Bytes)
		box, err := mp4.DecodeBoxSR(0, sr)
		if err != nil {
			t.Error(err)
		}
		dec3 := box.(*mp4.Dec3Box)
		gotNrChannels, gotChanmap := dec3.ChannelInfo()
		if gotNrChannels != tc.wantedNrChannels {
			t.Errorf("got %d channels instead of %d", gotNrChannels, tc.wantedNrChannels)
		}
		if gotChanmap != tc.wantedChannelMap {
			t.Errorf("got chanmap %d instead of %d", gotChanmap, tc.wantedChannelMap)
		}
	}
}

func TestDec3JOCComplexity(t *testing.T) {
	testCases := []struct {
		name             string
		hexIn            string
		wantedJOC        uint8
		wantedNrChannels int
		wantedChannelMap uint16
	}{
		{
			name:             "5.1 with JOC complexity 16",
			hexIn:            "0000000f646563331800200f000110",
			wantedJOC:        16,
			wantedNrChannels: 6,
			wantedChannelMap: 0xf801,
		},
		{
			name:             "5.1 without JOC",
			hexIn:            "0000000d646563330800200f00",
			wantedJOC:        0,
			wantedNrChannels: 6,
			wantedChannelMap: 0xf801,
		},
		{
			name:             "5.1 with flag byte but no JOC",
			hexIn:            "0000000e646563330800200f0000",
			wantedJOC:        0,
			wantedNrChannels: 6,
			wantedChannelMap: 0xf801,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dec3Bytes, err := hex.DecodeString(tc.hexIn)
			if err != nil {
				t.Fatal(err)
			}
			sr := bits.NewFixedSliceReader(dec3Bytes)
			box, err := mp4.DecodeBoxSR(0, sr)
			if err != nil {
				t.Fatal(err)
			}
			dec3 := box.(*mp4.Dec3Box)
			if dec3.JOCComplexity != tc.wantedJOC {
				t.Errorf("got JOCComplexity %d, wanted %d", dec3.JOCComplexity, tc.wantedJOC)
			}
			gotNrChannels, gotChanmap := dec3.ChannelInfo()
			if gotNrChannels != tc.wantedNrChannels {
				t.Errorf("got %d channels, wanted %d", gotNrChannels, tc.wantedNrChannels)
			}
			if gotChanmap != tc.wantedChannelMap {
				t.Errorf("got chanmap %04x, wanted %04x", gotChanmap, tc.wantedChannelMap)
			}
		})
	}
}

func TestDec3ReservedAndEmptyDoNotPanic(t *testing.T) {
	// Valid dec3 box with FSCod=3 (reserved) in its independent substream.
	dec3Bytes, err := hex.DecodeString("0000000d646563330800e00f00")
	if err != nil {
		t.Fatal(err)
	}
	box, err := mp4.DecodeBoxSR(0, bits.NewFixedSliceReader(dec3Bytes))
	if err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}
	dec3 := box.(*mp4.Dec3Box)
	var info bytes.Buffer
	if err := dec3.Info(&info, "", "", "  "); err != nil {
		t.Fatalf("Info() returned error: %v", err)
	}

	empty := &mp4.Dec3Box{}
	if ch, cm := empty.ChannelInfo(); ch != 0 || cm != 0 {
		t.Errorf("empty ChannelInfo() = (%d, %04x), want (0, 0000)", ch, cm)
	}
	info.Reset()
	if err := empty.Info(&info, "", "", "  "); err != nil {
		t.Fatalf("empty Info() returned error: %v", err)
	}
}

func TestDec3ChannelInfoHeightLocations(t *testing.T) {
	// 5.1 base (acmod=7, lfeon=1 -> 0xf801) with 1 dependent substream signaling
	// Lvh/Rvh (bit 6 -> 1<<4) and Cvh (bit 7 -> 1<<3) in chan_loc (0x0c0).
	dec3Bytes, err := hex.DecodeString("0000000e646563330c00200f02c0")
	if err != nil {
		t.Fatal(err)
	}
	box, err := mp4.DecodeBox(0, bytes.NewReader(dec3Bytes))
	if err != nil {
		t.Fatalf("DecodeBox error: %v", err)
	}
	dec3 := box.(*mp4.Dec3Box)
	gotCh, gotMap := dec3.ChannelInfo()
	if gotCh != 9 || gotMap != 0xf819 {
		t.Errorf("ChannelInfo() = (%d, %04x), want (9, f819)", gotCh, gotMap)
	}

	// Every bit in EC3ChannelLocationBits must set a distinct non-zero bit in chanmap.
	var seen uint16
	for i := range mp4.EC3ChannelLocationBits {
		b := &mp4.Dec3Box{
			EC3Subs: []mp4.EC3Sub{{ACMod: 1, NumDepSub: 1, ChanLoc: 1 << i}},
		}
		_, cm := b.ChannelInfo()
		bit := cm &^ mp4.CustomChannelMapLocations["C"]
		if bit == 0 {
			t.Errorf("chan_loc bit %d (%s) produced zero chanmap bit", i, mp4.EC3ChannelLocationBits[i])
		}
		if seen&bit != 0 {
			t.Errorf("chan_loc bit %d (%s) collides with an earlier bit: %04x", i, mp4.EC3ChannelLocationBits[i], bit)
		}
		seen |= bit
	}
}
