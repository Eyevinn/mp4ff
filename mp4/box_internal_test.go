package mp4

import (
	"bytes"
	"encoding/binary"
	"io"
	"maps"
	"slices"
	"testing"
)

// countingReader counts the bytes read from r.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// TestDecodeBoxReadsOnlyItsBox checks that every registered decoder reads exactly its own box from an io.Reader,
// so that the next box is decoded from the right position. Each box has a zero-filled payload and is followed by
// zero bytes, which a decoder that reads too far takes as part of its payload.
func TestDecodeBoxReadsOnlyItsBox(t *testing.T) {
	trailer := make([]byte, 64)
	for _, boxType := range slices.Sorted(maps.Keys(decoders)) {
		if len(boxType) != 4 {
			continue
		}
		for _, payloadLen := range []int{0, 4, 32} {
			boxLen := boxHeaderSize + payloadLen
			data := make([]byte, boxLen, boxLen+len(trailer))
			binary.BigEndian.PutUint32(data, uint32(boxLen))
			copy(data[4:8], boxType)
			data = append(data, trailer...)
			cr := &countingReader{r: bytes.NewReader(data)}
			if _, err := DecodeBox(0, cr); err != nil {
				continue // a box that fails to decode ends the decoding, so its read length does not matter
			}
			if cr.n != boxLen {
				t.Errorf("%s with %d-byte payload: read %d bytes of a %d-byte box", boxType, payloadLen, cr.n, boxLen)
			}
		}
	}
}
