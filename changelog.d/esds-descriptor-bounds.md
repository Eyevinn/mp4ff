### Fixed

- `esds` boxes with an empty SLConfigDescriptor decode and are written back unchanged, and
  `DecodeESDescriptor` returns an error if the descriptor size exceeds `descSize`
