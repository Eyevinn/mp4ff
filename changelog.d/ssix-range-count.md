### Fixed

- `DecodeSsixSR` never reads beyond the end of the `ssix` box, and `ssix` subsegments with fewer than two ranges
  are rejected
