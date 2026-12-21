### Fixed

- `DecodeSsix` and `DecodeSsixSR` decode `ssix` subsegments without ranges, as `SsixBox.Encode` writes them,
  and `DecodeSsixSR` stops at the declared box size
