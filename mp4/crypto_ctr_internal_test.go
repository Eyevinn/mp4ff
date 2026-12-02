package mp4

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"testing"
)

func TestCencCipherStreamLimit(t *testing.T) {
	block, err := aes.NewCipher(make([]byte, 16))
	if err != nil {
		t.Fatal(err)
	}
	var c sampleCipher
	var nextIV [16]byte
	encrypt := func(size int) {
		iv := bytes.Clone(nextIV[:])
		data := bytes.Repeat([]byte{0x79}, size)
		want := bytes.Clone(data)
		cipher.NewCTR(block, iv).XORKeyStream(want, want)
		if err := c.cryptCenc(block, &nextIV, data, iv, nil); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, want) {
			t.Fatal("ciphertext differs at stream byte limit")
		}
	}
	encrypt(144)
	stream := c.mode
	// Seed the accounting near its limit instead of processing an enormous sequence.
	c.streamBytes = 1<<63 - 16
	encrypt(1)
	if c.mode != stream || c.streamBytes != 1<<63-15 {
		t.Fatal("partial block did not advance the existing stream towards its byte limit")
	}
	encrypt(129)
	if c.mode == stream || c.streamBytes != 129 {
		t.Fatal("stream was not restarted at its byte limit")
	}
}
