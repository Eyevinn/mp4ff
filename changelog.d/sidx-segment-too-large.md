### Fixed

- `File.UpdateSidx` returns an error for a segment whose size or duration does not fit a sidx box, instead of
  writing a wrong size or duration
