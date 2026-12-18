### Fixed

- `hevc.ParseSliceHeader` returns an error for a `slice_segment_header_extension_length` above 256, instead of
  accepting it or wrapping values of 65536 and more
