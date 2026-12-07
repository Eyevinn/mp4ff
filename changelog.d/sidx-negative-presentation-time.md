### Fixed

- `File.UpdateSidx` with `nonZeroEPT` returns an error for a negative earliest presentation time, instead of
  writing a time near 2^64
