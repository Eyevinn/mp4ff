package mp4_test

import (
	"bytes"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Eyevinn/mp4ff/mp4"
	"github.com/go-test/deep"
)

func TestTopBoxInfo(t *testing.T) {
	testfile := "testdata/init_prog.mp4"

	testCases := []struct {
		name        string
		stopBoxType string
		wantedTBI   []mp4.TopBoxInfo
	}{
		{
			"before moov", "moov", []mp4.TopBoxInfo{{"ftyp", 24, 0}},
		},
		{
			"all", "", []mp4.TopBoxInfo{{"ftyp", 24, 0}, {"moov", 5089, 24}},
		},
	}

	for _, tc := range testCases {
		fh, err := os.Open(testfile)
		if err != nil {
			t.Error(err)
		}
		gotTBI, err := mp4.GetTopBoxInfoList(fh, tc.stopBoxType)
		if err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(gotTBI, tc.wantedTBI) {
			diff := deep.Equal(gotTBI, tc.wantedTBI)
			if diff != nil {
				t.Errorf("test case: %q, diff: %v", tc.name, diff)
			}
		}
		fh.Close()
	}
}

func TestGetTopBoxInfoListOffsetBounds(t *testing.T) {
	testCases := []struct {
		name        string
		mdatSize    uint64
		stopBoxType string
		want        []mp4.TopBoxInfo
		wantErr     bool
	}{
		{
			name:     "wrap to zero",
			mdatSize: ^uint64(7),
			wantErr:  true,
		},
		{
			name:     "exact MaxInt64 end",
			mdatSize: math.MaxInt64 - 8,
			want: []mp4.TopBoxInfo{
				{Type: "free", Size: 8, StartPos: 0},
				{Type: "mdat", Size: math.MaxInt64 - 8, StartPos: 8},
			},
		},
		{
			name:        "stop before overflowing mdat",
			mdatSize:    ^uint64(7),
			stopBoxType: "mdat",
			want:        []mp4.TopBoxInfo{{Type: "free", Size: 8, StartPos: 0}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := mp4.EncodeHeaderWithSize("free", 8, false, &buf); err != nil {
				t.Fatal(err)
			}
			if err := mp4.EncodeHeaderWithSize("mdat", tc.mdatSize, true, &buf); err != nil {
				t.Fatal(err)
			}
			rs := &countingReadSeeker{ReadSeeker: bytes.NewReader(buf.Bytes()), maxOps: 50}
			got, err := mp4.GetTopBoxInfoList(rs, tc.stopBoxType)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "largest file offset") {
					t.Fatalf("got error %v, want one about largest file offset", err)
				}
				if got != nil {
					t.Fatalf("got boxes %+v on error, want nil", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if diff := deep.Equal(got, tc.want); diff != nil {
				t.Errorf("diff: %v", diff)
			}
		})
	}
}
