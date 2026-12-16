### Fixed

- `bits.Writer.Flush` and `bits.FixedSliceWriter.FlushBits` empty the bit buffer, so a second flush adds no byte and
  later writes start a new byte. `bits.EBSPWriter.BitsInBuffer` returns only the bits not yet written
