package mp4_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/Eyevinn/mp4ff/mp4"
)

func TestFragmentEncryptorCencBoundaries(t *testing.T) {
	kid, _ := mp4.NewUUIDFromString("11112222333344445555666677778888")
	// Audio encrypts every byte, including a partial final block. Video protects
	// several ranges in one sample, leaving the NALU headers and short NALUs clear.
	var audio [][]byte
	for _, n := range []int{0, 1, 15, 16, 17, 127, 128, 129, 0, 144, 513, 65537, 1} {
		audio = append(audio, bytes.Repeat([]byte{byte(n)}, n))
	}
	video := [][]byte{{0, 0, 0, 0}}
	for _, sizes := range [][]int{{113}, {112, 97, 128}, {112, 112, 112, 112, 112, 112, 112, 112}, {65537}, {113}} {
		var data []byte
		for _, n := range sizes {
			nalu := bytes.Repeat([]byte{0x65}, n+4)
			binary.BigEndian.PutUint32(nalu, uint32(n))
			data = append(data, nalu...)
		}
		video = append(video, data)
	}
	// A long clear NALU splits its clear prefix into several subsample entries.
	clearNalu := bytes.Repeat([]byte{0x06}, 65541)
	binary.BigEndian.PutUint32(clearNalu, uint32(len(clearNalu)-4))
	video = append(video, append(clearNalu, video[1]...))
	for _, keySize := range []int{16, 24, 32} {
		key := bytes.Repeat([]byte{0x79}, keySize)
		for _, tc := range []struct {
			name, init string
			samples    [][]byte
		}{
			{"audio", "testdata/aac_init.mp4", audio},
			{"video", "testdata/init.mp4", video},
		} {
			for _, ivSize := range []int{8, 16} {
				t.Run(fmt.Sprintf("key%d/%s/iv%d", keySize, tc.name, ivSize), func(t *testing.T) {
					t.Parallel()
					init, err := mp4.ReadMP4File(tc.init)
					if err != nil {
						t.Fatal(err)
					}
					iv := bytes.Repeat([]byte{0xff}, ivSize)
					ipd, err := mp4.InitProtect(init.Init, key, iv, "cenc", kid, nil)
					if err != nil {
						t.Fatal(err)
					}
					e, err := ipd.NewFragmentEncryptor(key, iv)
					if err != nil {
						t.Fatal(err)
					}
					// Keep the previous fragments alive while the next ones use the same encryptor.
					var frags []*mp4.Fragment
					for i, data := range tc.samples {
						f, err := mp4.CreateFragment(uint32(i+1), ipd.Trex.TrackID)
						if err != nil {
							t.Fatal(err)
						}
						f.AddFullSample(mp4.FullSample{Sample: mp4.Sample{Size: uint32(len(data)), Dur: 1024}, Data: bytes.Clone(data)})
						if err := e.EncryptFragment(f); err != nil {
							t.Fatal(err)
						}
						frags = append(frags, f)
					}
					wantIV := bytes.Clone(iv)
					for i, f := range frags {
						samples, err := f.GetFullSamples(ipd.Trex)
						if err != nil {
							t.Fatal(err)
						}
						senc := f.Moof.Traf.Senc
						if !bytes.Equal(senc.IVs[0], wantIV) {
							t.Fatalf("sample %d IV: got %x, want %x", i, senc.IVs[0], wantIV)
						}
						var patterns []mp4.SubSamplePattern
						if len(senc.SubSamples) != 0 {
							patterns = senc.SubSamples[0]
						}
						ctrIV := make([]byte, 16)
						copy(ctrIV, wantIV)
						want := bytes.Clone(tc.samples[i])
						if err := mp4.CryptSampleCenc(want, key, ctrIV, patterns); err != nil {
							t.Fatal(err)
						}
						if !bytes.Equal(samples[0].Data, want) {
							t.Fatalf("sample %d ciphertext differs", i)
						}
						blocks := (len(want) + 15) / 16
						if len(patterns) != 0 {
							blocks = 0
							for _, p := range patterns {
								blocks += int(p.BytesOfProtectedData / 16)
							}
						}
						if ivSize == 8 {
							blocks = 1
						}
						wantIV = addToIV(wantIV, uint64(blocks))
					}
					if !bytes.Equal(e.IV(), wantIV) {
						t.Fatalf("next IV: got %x, want %x", e.IV(), wantIV)
					}
				})
			}
		}
	}
}

func TestFragmentEncryptorCencAllocationGrowth(t *testing.T) {
	for _, tc := range []struct {
		name, init string
		ivSize     int
		data       []byte
	}{
		{"clear", "testdata/init.mp4", 8, make([]byte, 4)},
		{"continuous", "testdata/aac_init.mp4", 16, make([]byte, 1025)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			init, err := mp4.ReadMP4File(tc.init)
			if err != nil {
				t.Fatal(err)
			}
			key, iv := make([]byte, 16), make([]byte, tc.ivSize)
			ipd, err := mp4.InitProtect(init.Init, key, iv, "cenc", make(mp4.UUID, 16), nil)
			if err != nil {
				t.Fatal(err)
			}
			measure := func(n int) float64 {
				e, err := ipd.NewFragmentEncryptor(key, iv)
				if err != nil {
					t.Fatal(err)
				}
				f, err := mp4.CreateFragment(1, ipd.Trex.TrackID)
				if err != nil {
					t.Fatal(err)
				}
				return testing.AllocsPerRun(10, func() {
					if err := f.Reset(1); err != nil {
						t.Fatal(err)
					}
					for i := 0; i < n; i++ {
						f.AddFullSample(mp4.FullSample{Sample: mp4.Sample{Size: uint32(len(tc.data)), Dur: 1024},
							DecodeTime: uint64(i) * 1024, Data: tc.data})
					}
					if err := e.EncryptFragment(f); err != nil {
						t.Fatal(err)
					}
				})
			}
			small, large := measure(8), measure(64)
			if large > small+1 {
				t.Errorf("allocations grow with sample count: 8 samples %.0f, 64 samples %.0f", small, large)
			}
		})
	}
}

func TestFragmentEncryptorCencAfterError(t *testing.T) {
	init, err := mp4.ReadMP4File("testdata/init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	key, iv := make([]byte, 16), make([]byte, 16)
	ipd, err := mp4.InitProtect(init.Init, key, iv, "cenc", make(mp4.UUID, 16), nil)
	if err != nil {
		t.Fatal(err)
	}
	e, err := ipd.NewFragmentEncryptor(key, iv)
	if err != nil {
		t.Fatal(err)
	}
	fragment := func(data ...[]byte) *mp4.Fragment {
		f, err := mp4.CreateFragment(1, ipd.Trex.TrackID)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range data {
			f.AddFullSample(mp4.FullSample{Sample: mp4.Sample{Size: uint32(len(d)), Dur: 1024}, Data: bytes.Clone(d)})
		}
		return f
	}
	large := bytes.Repeat([]byte{0x65}, 1028)
	binary.BigEndian.PutUint32(large, 1024)
	bad := []byte{0, 0, 0, 1, 0x65, 0, 0, 0, 50, 0x65}
	if err := e.EncryptFragment(fragment(large, bad)); err == nil {
		t.Fatal("accepted a truncated NALU")
	}
	// A failed fragment does not commit its IV. The next fragment starts there,
	// not at the counter reached while encrypting the failed fragment's first sample.
	small := bytes.Repeat([]byte{0x65}, 117)
	binary.BigEndian.PutUint32(small, 113)
	f := fragment(small)
	if err := e.EncryptFragment(f); err != nil {
		t.Fatal(err)
	}
	samples, err := f.GetFullSamples(ipd.Trex)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(small)
	if err := mp4.CryptSampleCenc(want, key, iv, f.Moof.Traf.Senc.SubSamples[0]); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(samples[0].Data, want) {
		t.Fatal("ciphertext after failed fragment differs")
	}
	if err := e.EncryptFragment(fragment(small, bad)); err == nil {
		t.Fatal("accepted a truncated NALU after a smaller fragment")
	}
}
